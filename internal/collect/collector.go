package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

const (
	deliveryAttempts = 3
	deliveryTimeout  = 10 * time.Second
)

// Schedule says how often and how gently to collect.
type Schedule struct {
	// Interval is the time between the start of two rounds. A round that takes
	// longer delays the next one: they never overlap.
	Interval time.Duration
	// Spread is the largest random delay before each service of a round.
	Spread time.Duration
	// Concurrency is how many services are collected at the same time.
	Concurrency int
}

// DefaultSchedule returns the values used when none is chosen. With 24 at the
// same time, a round of 1,000 services fits in the interval, and the memory stays
// below the limit of the chart: test/load/memory measures it.
func DefaultSchedule() Schedule {
	return Schedule{Interval: 5 * time.Minute, Spread: time.Minute, Concurrency: 24}
}

// Collector takes the profiles of every service, round after round.
type Collector struct {
	Discoverer Discoverer
	Fetcher    Fetcher
	// Meter is nil when the CPU limits are not measured.
	Meter    Meter
	Sink     Sink
	Schedule Schedule
	Log      *slog.Logger

	// retryDelay is the wait before the second delivery attempt.
	retryDelay time.Duration
}

// Run collects until ctx ends, and only returns when no collection is running.
func (c *Collector) Run(ctx context.Context) {
	for ctx.Err() == nil {
		next := time.Now().Add(c.Schedule.Interval)
		c.round(ctx)
		sleep(ctx, time.Until(next))
	}
}

func (c *Collector) round(ctx context.Context) {
	start := time.Now()
	targets, err := c.Discoverer.Discover(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		// Some targets may have been found even so.
		c.Log.Error("discovery failed", "error", err)
	}
	throttling := c.measure(ctx, targets)
	slots := make(chan struct{}, max(c.Schedule.Concurrency, 1))
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Go(func() {
			sleep(ctx, randomDelay(c.Schedule.Spread))
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			var limit *finding.Throttling
			if t, ok := throttling[target.Service]; ok {
				limit = &t
			}
			c.collect(ctx, target, limit)
		})
	}
	wg.Wait()
	took := time.Since(start)
	c.Log.Info("round finished", "services", len(targets), "took", took)
	if took > c.Schedule.Interval && ctx.Err() == nil {
		c.Log.Warn("the round took longer than the interval, so the next one is late: raise the concurrency or the interval",
			"took", took, "interval", c.Schedule.Interval, "concurrency", c.Schedule.Concurrency)
	}
}

// measure asks the meter about all the services. The profiles are collected
// whatever happens here, and it takes at most the time limit of the meter.
func (c *Collector) measure(ctx context.Context, targets []Target) (measured map[string]finding.Throttling) {
	if c.Meter == nil {
		return nil
	}
	defer func() {
		if v := recover(); v != nil {
			c.Log.Error("measuring the CPU limits panicked", "panic", v, "stack", string(debug.Stack()))
		}
	}()
	measured, err := c.Meter.Measure(ctx, targets)
	if err != nil && ctx.Err() == nil {
		// Some services may have been measured even so.
		c.Log.Warn("CPU limits not measured everywhere", "error", err)
	}
	return measured
}

// collect handles one service. Nothing that goes wrong here leaves it.
func (c *Collector) collect(ctx context.Context, t Target, throttling *finding.Throttling) {
	log := c.Log.With("service", t.Service, "pod", t.Pod)
	defer func() {
		if v := recover(); v != nil {
			log.Error("collection panicked", "panic", v, "stack", string(debug.Stack()))
		}
	}()
	if ctx.Err() != nil {
		return
	}
	at := time.Now().UTC()
	cpu, heap, err := c.Fetcher.Fetch(ctx, t)
	if ctx.Err() != nil {
		return // not the leader anymore, or shutting down
	}
	if err != nil {
		log.Warn("fetch failed", "error", err, "cpu", cpu != nil, "heap", heap != nil)
	}
	message, err := c.deliver(ctx, store.Collected{
		Service: t.Service, Module: t.Module, Replicas: len(t.Pods), Throttling: throttling, CollectedAt: at,
	}, cpu, heap)
	if err != nil {
		log.Error("delivery failed", "error", err)
	}
	if message.ID != "" {
		log.Info("collected", "id", message.ID, "cpu", message.CPU, "heap", message.Heap,
			"replicas", message.Replicas, "throttling", message.Throttling)
	}
}

// deliver stores the profiles and then sends the message that names them, so a
// message never points to a profile that is not there. It returns the message
// if it was sent, also when one of the profiles could not be stored. Without
// profiles, it is only sent if the CPU limit was measured: a service that is
// held back may be too slow to give a profile.
func (c *Collector) deliver(ctx context.Context, m store.Collected, cpu, heap []byte) (store.Collected, error) {
	var errs []error
	put := func(data []byte, id *store.ProfileID) {
		if data == nil {
			return
		}
		err := c.retry(ctx, func(ctx context.Context) (err error) {
			*id, err = c.Sink.Profiles.Put(ctx, data)
			return err
		})
		if err != nil {
			*id = ""
			errs = append(errs, fmt.Errorf("store profile: %w", err))
		}
	}
	put(cpu, &m.CPU)
	put(heap, &m.Heap)
	if m.CPU == "" && m.Heap == "" && m.Throttling == nil {
		return store.Collected{}, errors.Join(errs...)
	}
	id, err := collectionID(m)
	if err != nil {
		return store.Collected{}, err
	}
	m.ID = id
	// Every attempt sends the same message. One that seemed to fail may have
	// arrived, and the consumer recognizes the repetition by the ID.
	if err := c.retry(ctx, func(ctx context.Context) error { return c.Sink.Queue.Send(ctx, m) }); err != nil {
		return store.Collected{}, errors.Join(append(errs, fmt.Errorf("send message: %w", err))...)
	}
	return m, errors.Join(errs...)
}

// collectionID depends only on the content of the message.
func collectionID(m store.Collected) (string, error) {
	m.ID = ""
	data, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("identify collection: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// retry never starts an attempt after ctx ended.
func (c *Collector) retry(ctx context.Context, do func(context.Context) error) error {
	delay := c.retryDelay
	if delay == 0 {
		delay = 500 * time.Millisecond
	}
	var err error
	for attempt := range deliveryAttempts {
		if attempt > 0 {
			sleep(ctx, delay<<(attempt-1))
		}
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		attemptCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
		err = do(attemptCtx)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

func randomDelay(limit time.Duration) time.Duration {
	if limit <= 0 {
		return 0
	}
	return rand.N(limit) //nolint:gosec // spreads the load, not security
}

// sleep waits for d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
