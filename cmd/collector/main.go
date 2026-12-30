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

	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/store/aws"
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
	target         cloudlab.Target
	schedule       collect.Schedule
	limits         collect.FetchLimits
	namespaces     []string
	leaseName      string
	leaseNamespace string
	identity       string
	testStorage    string
	// kubelet is nil when the CPU limits are not measured.
	kubelet *collect.KubeletOptions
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
	aws.StorageFlags(flags, &c.target)
	flags.StringVar(&c.testStorage, "test-storage", "", "`directory` for the profiles, for tests only: the messages stay in this process and are lost with it")
	kubelet := collect.DefaultKubeletOptions()
	measure := flags.Bool("kubelet-metrics", false, "measure how much the CPU limits hold back the services, which needs \"get\" on \"nodes/metrics\"")
	port := flags.Uint("kubelet-port", uint(kubelet.Port), "port of the kubelets")
	flags.BoolVar(&kubelet.InsecureSkipVerify, "kubelet-insecure-tls", false, "accept any certificate from a kubelet: whoever answers at the address of a node gets the token of the collector and can invent the metrics")
	namespaces := flags.String("namespaces", "", "namespaces to search, separated by commas (default all)")
	if err := flags.Parse(args); err != nil {
		return config{}, err
	}
	if err := aws.ValidateFlags(flags, c.target); err != nil {
		return config{}, err
	}
	if *namespaces != "" {
		c.namespaces = strings.Split(*namespaces, ",")
		slices.Sort(c.namespaces)
		c.namespaces = slices.Compact(c.namespaces)
	}
	if *measure {
		c.kubelet = &kubelet
	}
	pod := getenv("POD_NAME")
	// The random part tells a restarted container from the previous one.
	c.identity = pod + "_" + rand.Text()

	invalidName := func(name string) bool { return len(validation.IsDNS1123Label(name)) > 0 }
	switch {
	case c.target.Run == "" && c.target.Dynamo != "":
		return config{}, errors.New("-dynamodb-endpoint requires -run")
	case c.testStorage != "" && c.target.Moto != "":
		return config{}, errors.New("-moto-endpoint cannot be combined with -test-storage")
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
	case *port < 1 || *port > 65535:
		return config{}, errors.New("-kubelet-port must be between 1 and 65535")
	case kubelet.InsecureSkipVerify && !*measure:
		return config{}, errors.New("-kubelet-insecure-tls needs -kubelet-metrics")
	case slices.ContainsFunc(c.namespaces, invalidName):
		return config{}, errors.New("-namespaces has an invalid name")
	case invalidName(c.leaseName):
		return config{}, errors.New("-lease is not a valid name")
	case pod == "" || c.leaseNamespace == "":
		return config{}, errors.New("POD_NAME and POD_NAMESPACE must be set")
	}
	kubelet.Port = uint16(*port) //nolint:gosec // checked above
	return c, nil
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	c, err := parse(args, getenv, stderr)
	if err != nil {
		return err
	}
	sink, err := newSink(ctx, c)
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
	if c.kubelet == nil {
		return election.Lead(ctx, collector.Run)
	}
	c.kubelet.TokenFile, c.kubelet.CAFile = cluster.BearerTokenFile, cluster.CAFile
	if c.kubelet.InsecureSkipVerify {
		log.Warn("the certificates of the kubelets are not checked")
	}
	// Built here too, so that a bad certificate authority stops the program.
	if _, err := collect.NewKubeletMeter(*c.kubelet); err != nil {
		return err
	}
	return election.Lead(ctx, func(ctx context.Context) {
		// Each leadership starts without readings. The ones of a previous
		// leadership would cover the time when another replica was measuring.
		meter, err := collect.NewKubeletMeter(*c.kubelet)
		if err != nil {
			log.Error("CPU limits will not be measured", "error", err)
			collector.Meter = nil
		} else {
			collector.Meter = meter
		}
		collector.Run(ctx)
	})
}

func client(cluster *rest.Config, timeout time.Duration) (kubernetes.Interface, error) {
	c := rest.CopyConfig(cluster)
	c.Timeout = timeout
	return kubernetes.NewForConfig(c)
}
