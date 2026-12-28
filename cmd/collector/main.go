// Command collector takes short profiles from one pod of each service of a
// Kubernetes cluster. Several replicas can run, and only the leader collects.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/salmoriadev/brasa/internal/collect"
)

const (
	leaseDuration = 15 * time.Second
	renewDeadline = 10 * time.Second
	retryPeriod   = 2 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stderr)
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "collector:", err)
		os.Exit(1)
	}
}

type config struct {
	schedule       collect.Schedule
	limits         collect.FetchLimits
	namespaces     []string
	leaseName      string
	leaseNamespace string
	identity       string
	testStorage    string
}

// parse reads the flags and the POD_NAME and POD_NAMESPACE variables.
func parse(args []string, getenv func(string) string, stderr io.Writer) (config, error) {
	c := config{schedule: collect.DefaultSchedule(), limits: collect.DefaultFetchLimits(), leaseNamespace: getenv("POD_NAMESPACE")}
	flags := flag.NewFlagSet("collector", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.DurationVar(&c.schedule.Interval, "interval", c.schedule.Interval, "time between the start of two rounds")
	flags.DurationVar(&c.schedule.Spread, "spread", c.schedule.Spread, "largest random delay before each service")
	flags.IntVar(&c.schedule.Concurrency, "concurrency", c.schedule.Concurrency, "services collected at the same time")
	flags.DurationVar(&c.limits.CPUDuration, "cpu-duration", c.limits.CPUDuration, "length of a CPU profile, in whole seconds")
	flags.StringVar(&c.leaseName, "lease", "brasa-collector", "name of the Lease used to elect the leader")
	flags.StringVar(&c.testStorage, "test-storage", "", "`directory` for the profiles, for tests only: the messages stay in this process and are lost with it")
	namespaces := flags.String("namespaces", "", "namespaces to search, separated by commas (default all)")
	if err := flags.Parse(args); err != nil {
		return config{}, err
	}
	if *namespaces != "" {
		c.namespaces = strings.Split(*namespaces, ",")
		slices.Sort(c.namespaces)
		c.namespaces = slices.Compact(c.namespaces)
	}
	pod := getenv("POD_NAME")
	// The random part tells a restarted container from the previous one.
	c.identity = pod + "_" + rand.Text()

	invalidName := func(name string) bool { return len(validation.IsDNS1123Label(name)) > 0 }
	switch {
	case flags.NArg() > 0:
		return config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case c.schedule.Interval < time.Second:
		return config{}, errors.New("-interval must be at least 1s")
	case c.schedule.Spread < 0 || c.schedule.Spread > c.schedule.Interval:
		return config{}, errors.New("-spread must be between 0 and the interval")
	case c.schedule.Concurrency < 1 || c.schedule.Concurrency > 64:
		return config{}, errors.New("-concurrency must be between 1 and 64")
	case c.limits.CPUDuration < time.Second || c.limits.CPUDuration > 30*time.Second || c.limits.CPUDuration%time.Second != 0:
		return config{}, errors.New("-cpu-duration must be a whole number of seconds, from 1 to 30")
	case slices.ContainsFunc(c.namespaces, invalidName):
		return config{}, errors.New("-namespaces has an invalid name")
	case invalidName(c.leaseName):
		return config{}, errors.New("-lease is not a valid name")
	case pod == "" || c.leaseNamespace == "":
		return config{}, errors.New("POD_NAME and POD_NAMESPACE must be set")
	}
	return c, nil
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	c, err := parse(args, getenv, stderr)
	if err != nil {
		return err
	}
	sink, err := newSink(c.testStorage)
	if err != nil {
		return err
	}
	cluster, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	pods, err := client(cluster, 30*time.Second)
	if err != nil {
		return err
	}
	// Two attempts must fit in the renewal deadline.
	leases, err := client(cluster, renewDeadline/2)
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(stderr, nil))
	collector := &collect.Collector{
		Discoverer: &collect.PodDiscoverer{Client: pods, Namespaces: c.namespaces, Log: log},
		Fetcher:    collect.NewHTTPFetcher(c.limits),
		Sink:       sink,
		Schedule:   c.schedule,
		Log:        log,
	}
	election := collect.Election{
		Client: leases.CoordinationV1(), Namespace: c.leaseNamespace, Name: c.leaseName, Identity: c.identity,
		Duration: leaseDuration, RenewDeadline: renewDeadline, RetryPeriod: retryPeriod,
		Log: log,
	}
	return election.Lead(ctx, collector.Run)
}

func client(cluster *rest.Config, timeout time.Duration) (kubernetes.Interface, error) {
	c := rest.CopyConfig(cluster)
	c.Timeout = timeout
	return kubernetes.NewForConfig(c)
}
