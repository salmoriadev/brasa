// Command load runs the real collector, storage and analyzer worker against many
// simulated services, and counts what is lost or duplicated on the way.
//
// The services are simulated: one HTTP server answers for all of them with the
// real profiles in testdata/profiles. The local lab also tests subprocess crashes.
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
	"runtime"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var err error
	if len(os.Args) == 2 && os.Args[1] == "crash-child" {
		err = crashChild(ctx)
	} else {
		err = run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	}
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
}

var errNotOK = errors.New("the result is not the expected one")

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	var c config
	flags := flag.NewFlagSet("load", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.BoolVar(&c.target.Live, "aws", false, "use existing resources on AWS (requires account, region and run)")
	flags.StringVar(&c.target.Account, "account", "", "expected AWS account")
	flags.StringVar(&c.target.Region, "region", "", "explicit AWS region")
	flags.StringVar(&c.target.Run, "run", "", "isolated lab run ID")
	flags.BoolVar(&c.crashes, "kill-processes", false, "kill local lab collector and analyzer subprocesses")
	flags.StringVar(&c.moto, "moto-endpoint", "", "disposable Moto server for simulated services (http://IP:port, requires -dynamodb-endpoint)")
	flags.StringVar(&c.dynamo, "dynamodb-endpoint", "", "disposable DynamoDB Local (http://IP:port, requires -moto-endpoint)")
	flags.StringVar(&c.root, "root", ".", "root `directory` of the repository")
	flags.IntVar(&c.services, "services", 1000, "simulated services")
	flags.IntVar(&c.rounds, "rounds", 3, "complete rounds of collection")
	flags.IntVar(&c.collectorStops, "collector-stops", 1, "times the collector is stopped in the middle of a round, which is then an extra one")
	flags.IntVar(&c.collecting, "collecting", 8, "services collected at the same time")
	flags.DurationVar(&c.hold, "cpu-time", 0, "how long each service takes to answer with the CPU profile, in whole seconds; 0 answers at once")
	flags.IntVar(&c.workers, "workers", 4, "analyzer workers")
	flags.IntVar(&c.concurrency, "concurrency", 2, "messages processed at the same time by each worker")
	flags.IntVar(&c.workerStops, "worker-stops", 6, "times a worker is stopped and replaced")
	flags.DurationVar(&c.visibility, "visibility", 5*time.Second, "time a message stays hidden after a worker is cut off")
	flags.DurationVar(&c.quiet, "quiet", time.Minute, "how long to wait for messages that show no sign of life")
	details := flags.String("details", "", "write the counts of every service and round to a CSV `file`")
	verbose := flags.Bool("v", false, "show the log of the collector and of the workers")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if c.hold < 0 || c.hold%time.Second != 0 {
		return errors.New("-cpu-time must be in whole seconds")
	}
	c.log = slog.New(slog.DiscardHandler)
	if *verbose {
		c.log = slog.New(slog.NewJSONHandler(stderr, nil))
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if given["run"] || given["account"] || given["region"] || given["aws"] || c.crashes {
		c.target.Moto, c.target.Dynamo = c.moto, c.dynamo
		if err := c.target.Validate(); err != nil {
			return err
		}
		if c.target.Live && (given["moto-endpoint"] || given["dynamodb-endpoint"] || c.crashes) || !c.target.Live && (given["account"] || given["region"]) {
			return errors.New("mixed AWS and emulator options")
		}
		if c.services != 10 && c.services != 1000 {
			return errors.New("lab requires 10 or 1000 simulated services")
		}
		if c.crashes && c.collectorStops != 1 {
			return errors.New("process test requires one interrupted round")
		}
		args = []string{"-run", c.target.Run, "-services", fmt.Sprint(c.services)}
		if c.target.Live {
			args = append(args, "-aws")
		}
		if c.crashes {
			args = append(args, "-kill-processes")
		}
	} else if given["moto-endpoint"] || given["dynamodb-endpoint"] {
		if c.moto == "" || c.dynamo == "" {
			return errors.New("both -moto-endpoint and -dynamodb-endpoint must be explicit and nonempty")
		}
		if _, err := fmt.Fprintln(stdout, "Simulated services with Moto and DynamoDB Local. Collector and workers stop within one process, without SIGKILL."); err != nil {
			return err
		}
	} else {
		if c.storage, err = os.MkdirTemp("", "brasa-load-"); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(c.storage)) }()
	}

	if _, err := fmt.Fprintf(stdout, "%s, %s %s/%s, %d CPUs\nload %s\n\n", time.Now().UTC().Format(time.RFC3339),
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), strings.Join(args, " ")); err != nil {
		return err
	}
	r, count, err := simulate(ctx, c)
	if err != nil {
		return err
	}
	if err := r.write(stdout); err != nil {
		return err
	}
	if *details != "" {
		f, err := os.Create(*details)
		if err != nil {
			return err
		}
		if err := errors.Join(count.writeDetails(f), f.Close()); err != nil {
			return err
		}
	}
	if !r.OK() {
		return errNotOK
	}
	return nil
}
