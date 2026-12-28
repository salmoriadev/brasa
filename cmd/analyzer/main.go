// Command analyzer finds waste in the profiles that the collector took.
//
// As a worker, it takes messages from a queue until it is asked to stop. With
// -profiles, it analyzes a directory once and prints the report of the fleet.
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

	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/rules"
)

// shutdownGrace fits in the 30 seconds that Kubernetes gives by default.
const shutdownGrace = 20 * time.Second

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
	profiles    string
	format      string
	testStorage string
	sources     []string
	modules     map[string]string
	concurrency int
	visibility  time.Duration
}

func parse(args []string, stderr io.Writer) (config, error) {
	c := config{modules: map[string]string{}}
	flags := flag.NewFlagSet("analyzer", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&c.profiles, "profiles", "", "analyze a `directory` with one subdirectory per service, print the report and stop")
	flags.StringVar(&c.format, "format", "text", "`format` of the report: text or json, only with -profiles")
	flags.StringVar(&c.testStorage, "test-storage", "", "run the worker with the profiles of a `directory`, for tests only: the queue is in this process and starts empty, and a collector cannot send to it")
	flags.IntVar(&c.concurrency, "concurrency", 2, "messages processed at the same time by the worker")
	flags.DurationVar(&c.visibility, "visibility", time.Minute, "time a message stays hidden if the worker stops without warning")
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
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	switch {
	case flags.NArg() > 0:
		return config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case given["profiles"] && (given["test-storage"] || given["concurrency"] || given["visibility"]):
		return config{}, errors.New("-profiles does not start the worker, so its flags cannot be used")
	case given["profiles"] && c.profiles == "":
		return config{}, errors.New("-profiles is empty")
	case !given["profiles"] && (given["format"] || given["module"]):
		return config{}, errors.New("-format and -module need -profiles")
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
	sources, err := openSources(c.sources)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, sources.Close()) }()
	a := analyzer{rules: rules.All(), limits: rules.DefaultThresholds(), sources: sources}
	if c.profiles != "" {
		return printFleet(ctx, a, c, stdout)
	}

	s, err := newStorage(c.testStorage)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	log.Warn("test storage: the queue is empty and only this process can send to it")
	w := &worker{
		analyzer: a, profiles: s.profiles, queue: s.queue, findings: s.findings,
		concurrency: c.concurrency, visibility: c.visibility, grace: shutdownGrace, log: log,
	}
	w.run(ctx)
	log.Info("stopped")
	return nil
}

// printFleet prints the report even when some services failed, and then returns
// the failures.
func printFleet(ctx context.Context, a analyzer, c config, stdout io.Writer) error {
	report, failures, err := analyzeDirectory(ctx, a, c.profiles, c.modules)
	if err != nil {
		return err
	}
	out := report.Text()
	if c.format == "json" {
		if out, err = report.JSON(); err != nil {
			return err
		}
	}
	if _, err := stdout.Write(out); err != nil {
		failures = append(failures, fmt.Errorf("write the report: %w", err))
	}
	return errors.Join(failures...)
}
