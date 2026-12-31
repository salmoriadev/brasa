// Command analyzer finds waste in the profiles that the collector took.
//
// As a worker, it takes messages from a queue until it is asked to stop. With
// -profiles, it analyzes a directory once and prints the report of the fleet. With
// -resend-dead, it puts messages that were given up back in the queue and stops.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/analyze"
	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/aws"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		// The error may have names from a profile or from a directory.
		fmt.Fprintln(os.Stderr, "analyzer:", fleet.Printable(err.Error()))
		os.Exit(1)
	}
}

type config struct {
	target      cloudlab.Target
	profiles    string
	format      string
	testStorage string
	sources     []string
	modules     map[string]string
	concurrency int
	visibility  time.Duration
	resend      int
	report      bool
}

func parse(args []string, stderr io.Writer) (config, error) {
	c := config{modules: map[string]string{}}
	flags := flag.NewFlagSet("analyzer", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&c.profiles, "profiles", "", "analyze a `directory` with one subdirectory per service, print the report and stop")
	flags.StringVar(&c.format, "format", "text", "`format` of the report: text or json, only with -profiles or -report")
	aws.StorageFlags(flags, &c.target)
	flags.StringVar(&c.testStorage, "test-storage", "", "run the worker with the profiles of a `directory`, for tests only: the queue is in this process and starts empty, and a collector cannot send to it")
	flags.IntVar(&c.concurrency, "concurrency", 2, "messages processed at the same time by the worker")
	flags.DurationVar(&c.visibility, "visibility", time.Minute, "time a message stays hidden if the worker stops without warning")
	flags.IntVar(&c.resend, "resend-dead", 0, "put up to `n` messages that were given up back in the queue and stop. Do it after fixing what made them fail")
	flags.BoolVar(&c.report, "report", false, "print the report of the fleet from the storage and stop")
	flags.Func("source", "module root of a service, a `directory`; concat-loop needs it. It should be the deployed version, which is not checked. Can be repeated", func(dir string) error {
		c.sources = append(c.sources, dir)
		return nil
	})
	flags.Func("module", "module path of a service, as `service=path`, only with -profiles. Can be repeated", func(s string) error {
		service, module, _ := strings.Cut(s, "=")
		if service == "" || module == "" {
			return errors.New("want service=path")
		}
		if c.modules[service] != "" {
			return errors.New("the service was already given")
		}
		c.modules[service] = module
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return config{}, err
	}
	if err := aws.ValidateFlags(flags, c.target); err != nil {
		return config{}, err
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	switch {
	case (given["moto-endpoint"] || given["dynamodb-endpoint"]) && (given["profiles"] || given["test-storage"]):
		return config{}, errors.New("emulator endpoints cannot be combined with -profiles or -test-storage")
	case flags.NArg() > 0:
		return config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case given["profiles"] && (given["test-storage"] || given["concurrency"] || given["visibility"]):
		return config{}, errors.New("-profiles does not start the worker, so its flags cannot be used")
	case given["resend-dead"] && (given["profiles"] || given["test-storage"] || given["concurrency"] || given["visibility"] || given["source"]):
		return config{}, errors.New("-resend-dead only takes the flags of the storage")
	case given["resend-dead"] && (c.resend < 1 || c.resend > maxResend):
		return config{}, fmt.Errorf("-resend-dead must be between 1 and %d", maxResend)
	case given["profiles"] && c.profiles == "":
		return config{}, errors.New("-profiles is empty")
	case c.report && (given["profiles"] || given["test-storage"] || given["resend-dead"] || given["concurrency"] || given["visibility"] || given["source"]):
		return config{}, errors.New("-report only takes -format and the flags of the storage")
	case !given["profiles"] && given["module"]:
		return config{}, errors.New("-module needs -profiles")
	case !given["profiles"] && !c.report && given["format"]:
		return config{}, errors.New("-format needs -profiles or -report")
	case c.format != "text" && c.format != "json":
		return config{}, fmt.Errorf("unknown format %q, want text or json", c.format)
	case c.concurrency < 1 || c.concurrency > 64:
		return config{}, errors.New("-concurrency must be between 1 and 64")
	case c.visibility < 10*time.Second || c.visibility > time.Hour:
		return config{}, errors.New("-visibility must be between 10s and 1h")
	}
	return c, nil
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	c, err := parse(args, stderr)
	if err != nil {
		return err
	}
	sources, err := analyze.OpenSources(c.sources)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, sources.Close()) }()
	if c.profiles != "" {
		// A directory has profiles only, so cpu-throttled has nothing to read there.
		a := analyze.Analyzer{Rules: rules.All(), Limits: rules.DefaultThresholds(), Sources: sources}
		return printFleet(ctx, a, c, stdout)
	}

	s, err := newStorage(ctx, c)
	if err != nil {
		return err
	}
	if c.resend > 0 {
		return resend(ctx, s.Queue, c.resend, stdout)
	}
	if c.report {
		report, err := storedFleet(ctx, s.Findings, time.Now())
		if err != nil {
			return err
		}
		return printReport(report, c.format, stdout)
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	if c.testStorage != "" {
		log.Warn("test storage: the queue is empty and only this process can send to it")
	}
	analyze.NewWorker(s, sources, c.concurrency, c.visibility, log).Run(ctx)
	log.Info("stopped")
	return nil
}

// maxResend bounds one run of -resend-dead.
const maxResend = 10_000

// resend also says how many went back when it stopped halfway.
func resend(ctx context.Context, q store.Queue, limit int, stdout io.Writer) error {
	n, err := q.Resend(ctx, limit)
	more := ""
	if n == limit {
		more = ". There may be more: run it again"
	}
	_, printErr := fmt.Fprintf(stdout, "%d messages back in the queue%s\n", n, more)
	return errors.Join(err, printErr)
}

// printFleet prints the report even when some services failed, and then returns
// the failures.
func printFleet(ctx context.Context, a analyze.Analyzer, c config, stdout io.Writer) error {
	report, failures, err := analyzeDirectory(ctx, a, c.profiles, c.modules)
	if err != nil {
		return err
	}
	return errors.Join(append(failures, printReport(report, c.format, stdout))...)
}

func printReport(report fleet.Report, format string, stdout io.Writer) error {
	out := report.Text()
	if format == "json" {
		var err error
		if out, err = report.JSON(); err != nil {
			return err
		}
	}
	if _, err := stdout.Write(out); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}
	return nil
}

// storedFleet reads what the workers recorded.
func storedFleet(ctx context.Context, findings store.Findings, now time.Time) (fleet.Report, error) {
	records, truncated, err := fleet.Load(ctx, findings, reportLimit)
	if err != nil {
		return fleet.Report{}, err
	}
	checks, err := fleet.LoadChecks(ctx, findings, records)
	if err != nil {
		return fleet.Report{}, err
	}
	report := fleet.NewAt(records, checks, now)
	report.Truncated = truncated
	return report, nil
}
