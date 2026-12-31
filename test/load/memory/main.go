// Command memory measures the largest memory of the collector while every
// service answers with the worst profile found that the limits accept, or with one that they refuse.
//
// It starts itself again as the collector, so that the services do not count.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/store"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "memory:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("memory", flag.ContinueOnError)
	concurrency := flags.Int("concurrency", collect.DefaultSchedule().Concurrency, "services collected at the same time")
	services := flags.Int("services", 0, "services in the round (default twice the concurrency)")
	goLimit := flags.String("gomemlimit", "400MiB", "GOMEMLIMIT of the collector, as in the chart")
	limit := flags.Int("limit", 512, "largest memory allowed, in MiB, as in the chart")
	refused := flags.Bool("refused", false, "answer with a profile that goes beyond the limits inside one record")
	target := flags.String("collect", "", "internal: collect from this `address`")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *concurrency < 1 || *services < 0 || *limit < 1 || flags.NArg() > 0 {
		return errors.New("invalid flags")
	}
	if *services == 0 {
		*services = 2 * *concurrency
	}
	if *target != "" {
		return child(ctx, *target, *concurrency, *services, stdout)
	}
	return parent(ctx, *concurrency, *services, *goLimit, *limit, *refused, stdout)
}

func parent(ctx context.Context, concurrency, services int, goLimit string, limit int, refused bool, stdout io.Writer) error {
	limits := collect.DefaultFetchLimits().Profile
	cpu, err := worst("cpu", limits, refused)
	if err != nil {
		return err
	}
	heap, err := worst("alloc_space", limits, refused)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/profile", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(cpu) })
	mux.HandleFunc("GET /debug/pprof/heap", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(heap) })
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	self, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.CommandContext(ctx, self, "-collect", listener.Addr().String(), //nolint:gosec // this program
		"-concurrency", strconv.Itoa(concurrency), "-services", strconv.Itoa(services))
	command.Env = append(os.Environ(), "GOMEMLIMIT="+goLimit, "GOMAXPROCS=1")
	command.Stderr = os.Stderr
	out, err := command.Output()
	if err != nil {
		return fmt.Errorf("collector: %w", err)
	}
	peak, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return err
	}
	mib := float64(peak) / (1 << 20)
	_, err = fmt.Fprintf(stdout, "%s, refused=%t, %d at the same time, %d services, two profiles of %.2f MiB each, GOMEMLIMIT=%s: peak of %.0f MiB, limit of %d MiB\n",
		runtime.GOOS, refused, concurrency, services, float64(len(cpu))/(1<<20), goLimit, mib, limit)
	if err != nil {
		return err
	}
	if mib > float64(limit) {
		return errors.New("over the limit")
	}
	return nil
}

// child runs one round and prints its largest resident memory, in bytes.
func child(ctx context.Context, address string, concurrency, services int, stdout io.Writer) error {
	var targets discovery
	for i := range services {
		targets = append(targets, collect.Target{Service: strconv.Itoa(i), BaseURL: "http://" + address + "/debug/pprof"})
	}
	limits := collect.DefaultFetchLimits()
	limits.CPUDuration = time.Second
	// The services answer at once. The parsing is one at a time, so the last of
	// the round waits for all the others with its profile in memory.
	limits.Grace = time.Minute
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	fetcher := &counted{Fetcher: collect.NewHTTPFetcher(limits), stop: stop}
	fetcher.left.Store(int64(services))
	collector := collect.Collector{
		Discoverer: targets, Fetcher: fetcher, Sink: collect.Sink{Profiles: sink{}, Queue: sink{}},
		Schedule: collect.Schedule{Interval: time.Hour, Concurrency: concurrency},
		Log:      slog.New(slog.DiscardHandler),
	}
	timeout := time.AfterFunc(45*time.Second, stop)
	defer timeout.Stop()
	collector.Run(ctx)
	if left := fetcher.left.Load(); left != 0 {
		return fmt.Errorf("%d services were not collected", left)
	}
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return err
	}
	peak := usage.Maxrss
	if runtime.GOOS == "linux" {
		peak *= 1024 // Linux counts in KiB, and macOS in bytes
	}
	_, err := fmt.Fprintln(stdout, peak)
	return err
}

type discovery []collect.Target

func (d discovery) Discover(context.Context) ([]collect.Target, error) { return d, nil }

// counted stops the collector after the last service, whatever its result.
type counted struct {
	collect.Fetcher
	stop func()
	left atomic.Int64
}

func (c *counted) Fetch(ctx context.Context, t collect.Target) ([]byte, []byte, error) {
	cpu, heap, err := c.Fetcher.Fetch(ctx, t)
	if ctx.Err() == nil && c.left.Add(-1) == 0 {
		c.stop()
	}
	return cpu, heap, err
}

// sink forgets everything.
type sink struct {
	store.Profiles
	store.Queue
}

func (sink) Put(_ context.Context, data []byte) (store.ProfileID, error) {
	return store.ProfileID(strconv.Itoa(len(data))), nil
}

func (sink) Send(context.Context, store.Collected) error { return nil }

// worst returns a profile at every limit that the collector has: both sizes, the
// records and the frames. The refused one goes beyond them inside one record: a
// location with millions of lines, each of two bytes in the file.
func worst(sampleType string, limits profile.Limits, refused bool) ([]byte, error) {
	base := &pprof.Profile{SampleType: []*pprof.ValueType{{Type: sampleType, Unit: "count"}}}
	var encoded bytes.Buffer
	if err := base.WriteUncompressed(&encoded); err != nil {
		return nil, err
	}
	const room = 128 << 10 // for the headers and for what does compress
	noise := make([]byte, limits.FileBytes-room)
	if _, err := rand.NewChaCha8([32]byte{1}).Read(noise); err != nil { // the same bytes in every run
		return nil, err
	}
	data := field(encoded.Bytes(), 6, noise) // string_table
	if refused {
		lines := bytes.Repeat([]byte{4<<3 | 2, 0}, int(limits.DecodedBytes-int64(len(data))-room)/2)
		data = field(data, 4, append([]byte{1 << 3, 1}, lines...))
	} else {
		data = field(data, 4, []byte{1 << 3, 1}) // location 1
		// Each sample has one value and four times the same location.
		sample := field(nil, 2, []byte{1<<3 | 2, 4, 1, 1, 1, 1, 2 << 3, 1})
		data = append(data, bytes.Repeat(sample, min(limits.Records-100, limits.Frames/4))...)
		data = field(data, 6, make([]byte, limits.DecodedBytes-int64(len(data))-room))
	}

	var file bytes.Buffer
	gz := gzip.NewWriter(&file)
	if _, err := gz.Write(data); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	// The measure is only about what it says it is.
	_, err := profile.Read(bytes.NewReader(file.Bytes()), limits)
	if refused != errors.Is(err, profile.ErrTooLarge) || (!refused && err != nil) {
		return nil, fmt.Errorf("unexpected answer to the profile: %w", err)
	}
	return file.Bytes(), nil
}

func field(to []byte, number uint64, content []byte) []byte {
	to = binary.AppendUvarint(to, number<<3|2)
	to = binary.AppendUvarint(to, uint64(len(content)))
	return append(to, content...)
}
