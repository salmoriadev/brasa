package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/analyze"
	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/aws"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

// maxAttempts is the one of cmd/analyzer.
const maxAttempts = 5

// maxRecords is more than what the largest fleet accepted here can leave.
const maxRecords = 1_000_000

type config struct {
	target       cloudlab.Target
	crashes      bool
	root         string // of the repository
	storage      string // directory of the profiles
	moto, dynamo string // disposable endpoints, empty for the original storage
	services     int
	// rounds are complete, and each stop of the collector adds one that is cut.
	rounds         int
	collectorStops int
	collecting     int // services at the same time
	hold           time.Duration
	workers        int
	concurrency    int // messages of each worker
	workerStops    int
	visibility     time.Duration
	// quiet is how long to wait for messages that show no sign of life.
	quiet time.Duration
	log   *slog.Logger

	// The tests put a fault between the counter and the real storage.
	breakQueue    func(store.Queue) store.Queue
	breakFindings func(store.Findings) store.Findings
}

func (c config) check() error {
	switch {
	case c.services < 1 || c.services > 100_000:
		return errors.New("the number of services must be between 1 and 100000")
	case c.rounds < 1 || c.collectorStops < 0 || c.collectorStops > c.rounds:
		return errors.New("there must be a complete round, and at least one for each stop of the collector")
	case c.collecting < 1 || c.workers < 1 || c.concurrency < 1 || c.workerStops < 0:
		return errors.New("the collector and the workers need at least one task")
	case c.visibility <= 0 || c.quiet <= c.visibility:
		return errors.New("the wait for quiet messages must be longer than the visibility")
	}
	return nil
}

// stopKind is how a worker ends before it is replaced.
type stopKind int

const (
	// orderly is a request to stop: the worker finishes what it has.
	orderly stopKind = iota
	// afterReceive takes the storage away from the worker when it has just
	// received a message.
	afterReceive
	// afterRecord does it when the findings are recorded and the message is not
	// acknowledged yet.
	afterRecord
)

var stopKinds = []stopKind{orderly, afterReceive, afterRecord}

func (k stopKind) String() string {
	return [...]string{"orderly", "cut off after receiving", "cut off after recording"}[k]
}

// stops decides when the workers stop: after so many deliveries, spread over the
// messages that are expected.
type stops struct {
	every    int64
	limit    int64
	received atomic.Int64

	mu   sync.Mutex
	done map[string]int
}

// next returns the stop of the worker that got the latest delivery, if any.
func (s *stops) next() (stopKind, bool) {
	n := s.received.Add(1)
	if s.every == 0 || n%s.every != 0 || n/s.every > s.limit {
		return 0, false
	}
	return stopKinds[(n/s.every-1)%int64(len(stopKinds))], true
}

func (s *stops) count(kind stopKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done[kind.String()]++
}

var errCut = errors.New("the simulator cut this worker off")

// link is the access of one worker to the storage. Once cut, every call fails,
// so the worker can neither finish nor give back what it was doing. This is as
// close to a crash as it gets inside one process.
type link struct {
	store.Queue
	store.Findings
	stops *stops
	stop  context.CancelFunc
	cut   atomic.Bool
	// recordFirst cuts at the next collection recorded.
	recordFirst atomic.Bool
}

func (l *link) Receive(ctx context.Context, visibility time.Duration) (store.Delivery, error) {
	if l.cut.Load() {
		return store.Delivery{}, errCut
	}
	d, err := l.Queue.Receive(ctx, visibility)
	if err != nil {
		return d, err
	}
	if kind, ok := l.stops.next(); ok {
		l.stops.count(kind)
		switch kind {
		case orderly:
			l.stop()
		case afterReceive:
			l.cut.Store(true)
			l.stop()
		case afterRecord:
			l.recordFirst.Store(true)
		}
	}
	return d, nil
}

func (l *link) Extend(ctx context.Context, receipt string, visibility time.Duration) error {
	if l.cut.Load() {
		return errCut
	}
	return l.Queue.Extend(ctx, receipt, visibility)
}

func (l *link) Ack(ctx context.Context, receipt string) error {
	if l.cut.Load() {
		return errCut
	}
	return l.Queue.Ack(ctx, receipt)
}

func (l *link) Record(ctx context.Context, m store.Collected, found []finding.Finding) (bool, error) {
	if l.cut.Load() {
		return false, errCut
	}
	recorded, err := l.Findings.Record(ctx, m, found)
	if err == nil && l.recordFirst.Load() {
		l.cut.Store(true)
		l.stop()
		return false, errCut
	}
	return recorded, err
}

// linkedProfiles is apart because its Get is not the one of the findings.
type linkedProfiles struct {
	store.Profiles
	link *link
}

func (p linkedProfiles) Get(ctx context.Context, id store.ProfileID) ([]byte, error) {
	if p.link.cut.Load() {
		return nil, errCut
	}
	return p.Profiles.Get(ctx, id)
}

func padded(service int) string      { return fmt.Sprintf("%05d", service) }
func serviceName(service int) string { return "simulated-" + padded(service) }

// openStorage changes only the stores under the counter and interruption hooks.
func (c config) openStorage(ctx context.Context) (analyze.Storage, func() error, error) {
	if c.target.Run != "" {
		session, err := aws.Connect(ctx, c.target, false)
		if err != nil {
			return analyze.Storage{}, nil, err
		}
		p, q, f, err := session.Open(ctx)
		if err != nil {
			return analyze.Storage{}, nil, err
		}
		return analyze.Storage{Profiles: p, Queue: q, Findings: f}, func() error { return nil }, nil
	}
	if c.moto != "" || c.dynamo != "" {
		p, q, err := aws.Open(ctx, c.moto)
		if err != nil {
			return analyze.Storage{}, nil, err
		}
		f, err := aws.OpenFindings(ctx, c.dynamo)
		if err != nil {
			return analyze.Storage{}, nil, err
		}
		return analyze.Storage{Profiles: p, Queue: q, Findings: f}, func() error { return nil }, nil
	}
	q, err := memory.NewQueue(memory.SystemClock{}, maxAttempts)
	if err != nil {
		return analyze.Storage{}, nil, err
	}
	p, err := files.Open(c.storage)
	if err != nil {
		return analyze.Storage{}, nil, err
	}
	return analyze.Storage{Profiles: p, Queue: q, Findings: memory.NewFindings(time.Now)}, p.Close, nil
}

// simulate runs the fleet until every message is settled.
func simulate(ctx context.Context, c config) (r report, count *counter, err error) {
	if err := c.check(); err != nil {
		return report{}, nil, err
	}
	models, err := loadModels(c.root)
	if err != nil {
		return report{}, nil, err
	}
	var directories []string
	for _, m := range models {
		directories = append(directories, filepath.Join(c.root, "examples", m.name))
	}
	sources, err := analyze.OpenSources(directories)
	if err != nil {
		return report{}, nil, err
	}
	defer func() { err = errors.Join(err, sources.Close()) }()

	// The real storage, seen through the counter.
	storage, closeStorage, err := c.openStorage(ctx)
	if err != nil {
		return report{}, nil, err
	}
	defer func() { err = errors.Join(err, closeStorage()) }()
	fleetServices := &services{
		models: models, count: c.services, hold: c.hold,
		total: c.rounds + c.collectorStops, cut: c.collectorStops, done: make(chan struct{}),
	}
	count = newCounter(c.services, func(i int) []expected { return fleetServices.model(i).findings })
	fleetServices.counter = count
	queue := storage.Queue
	findings := storage.Findings
	if c.breakQueue != nil {
		queue = c.breakQueue(queue)
	}
	if c.breakFindings != nil {
		findings = c.breakFindings(findings)
	}
	queue = &countedQueue{Queue: queue, counter: count, receipts: map[string]store.Collected{}}
	findings = countedFindings{Findings: findings, counter: count}

	var listening net.ListenConfig
	listener, err := listening.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return report{}, nil, err
	}
	fleetServices.address = listener.Addr().String()
	server := &http.Server{Handler: fleetServices.handler(), ReadHeaderTimeout: 10 * time.Second}
	var background sync.WaitGroup
	background.Go(func() { _ = server.Serve(listener) })
	defer background.Wait()
	defer func() { _ = server.Close() }()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := time.Now()
	plan := &stops{limit: int64(c.workerStops), done: map[string]int{}}
	if c.workerStops > 0 {
		plan.every = int64(max(c.services*c.rounds/(c.workerStops+1), 1))
	}

	if c.crashes {
		if err := crashRound(ctx, c, fleetServices); err != nil {
			return report{}, nil, err
		}
		r.Killed = true
		plan.count(afterRecord)
	}
	workCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	var workers sync.WaitGroup
	for range c.workers {
		workers.Go(func() {
			// Every turn is a new worker, in the place of the one that stopped.
			for workCtx.Err() == nil {
				one, stop := context.WithCancel(workCtx)
				l := &link{Queue: queue, Findings: findings, stops: plan, stop: stop}
				s := analyze.Storage{Profiles: linkedProfiles{storage.Profiles, l}, Queue: l, Findings: l}
				analyze.NewWorker(s, sources, c.concurrency, c.visibility, c.log).Run(one)
				stop()
			}
		})
	}

	collectCtx, stopCollector := context.WithCancel(ctx)
	defer stopCollector()
	collectors := 0
	background.Go(func() {
		<-fleetServices.done
		stopCollector()
	})
	for collectCtx.Err() == nil {
		one, stop := context.WithCancel(collectCtx)
		fleetServices.mu.Lock()
		fleetServices.interrupt = stop
		fleetServices.mu.Unlock()
		limits := collect.DefaultFetchLimits()
		limits.CPUDuration = max(c.hold, time.Second)
		collector := &collect.Collector{
			Discoverer: &discovery{services: fleetServices, round: -1},
			Fetcher:    collect.NewHTTPFetcher(limits),
			Sink:       collect.Sink{Profiles: storage.Profiles, Queue: queue},
			Schedule:   collect.Schedule{Concurrency: c.collecting},
			Log:        c.log,
		}
		collector.Run(one)
		stop()
		collectors++
	}
	if ctx.Err() != nil {
		// Interrupted: let the helper above end.
		select {
		case <-fleetServices.done:
		default:
			close(fleetServices.done)
		}
		workers.Wait()
		return report{}, nil, ctx.Err()
	}
	r.Collecting = time.Since(start)
	r.CollectorStops = collectors - 1
	if c.crashes {
		r.CollectorStops++
	}

	for {
		dead, err := storage.Queue.DeadLetters(ctx, maxRecords)
		if err != nil {
			if c.target.Run != "" {
				stopWorkers()
				workers.Wait()
				return report{}, nil, fmt.Errorf("dead letter verification: %w", err)
			}
			break
		}
		left, last := count.waiting(dead)
		if left == 0 {
			break
		}
		if time.Since(last) > c.quiet {
			r.TimedOut = true
			break
		}
		pause := 20 * time.Millisecond
		if c.target.Run != "" {
			pause = time.Second
		}
		wait(ctx, pause)
	}
	r.Total = time.Since(start)
	stopWorkers()
	workers.Wait()
	if ctx.Err() != nil {
		return report{}, nil, ctx.Err()
	}
	// A second copy of a message may still be in the queue.
	for {
		peek := 100 * time.Millisecond
		if c.target.Live {
			peek = 3 * time.Second
		}
		short, done := context.WithTimeout(ctx, peek)
		_, err := queue.Receive(short, c.visibility)
		done()
		if err != nil {
			if c.target.Run != "" && !errors.Is(err, context.DeadlineExceeded) {
				return report{}, nil, fmt.Errorf("queue verification: %w", err)
			}
			break
		}
	}

	records, truncated, err := fleet.Load(ctx, storage.Findings, maxRecords)
	if err != nil {
		return report{}, nil, err
	}
	if truncated {
		return report{}, nil, errors.New("the storage has more findings than could be read")
	}
	count.judge(&r, records)
	r.WorkerStops = plan.done
	for round := range count.rounds {
		for i, t := range count.rounds[round] {
			r.ServedBytes += int64(t.CPU*len(fleetServices.model(i).cpu) + t.Heap*len(fleetServices.model(i).heap))
		}
	}
	r.MaxMemory = maxMemory()
	return r, count, nil
}

// maxMemory is the largest resident memory of this process so far, in bytes.
func maxMemory() int64 {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0
	}
	if runtime.GOOS == "darwin" {
		return int64(usage.Maxrss) //nolint:unconvert // the type depends on the system
	}
	return int64(usage.Maxrss) * 1024 //nolint:unconvert // the type depends on the system
}
