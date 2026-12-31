// Package analyze turns the messages of the collector into recorded findings.
package analyze

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
)

const (
	// workTimeout limits one message, so that a storage that hangs does not hold
	// it forever.
	workTimeout = 5 * time.Minute
	// settleTimeout limits the last call about a message.
	settleTimeout = 10 * time.Second
	// receivePause is the wait after the queue fails.
	receivePause = time.Second
	// shutdownGrace fits in the 30 seconds that Kubernetes gives by default.
	shutdownGrace = 20 * time.Second
)

// errHopeless marks a message that will fail in every attempt. It only makes the
// attempts closer to each other: a wrong guess here loses no message.
var errHopeless = errors.New("trying again will not help")

// Storage is everything the worker reads and writes.
type Storage struct {
	Profiles store.Profiles
	Queue    store.Queue
	Findings store.Findings
}

// Worker takes messages from the queue and records what the rules find.
//
// A message is only acknowledged after its findings are recorded, and recording
// the same collection again changes nothing. So a crash at any point, a repeated
// message or a delivery that expired lead to the same findings as a single run.
//
// The queue has no way to refuse a message. One that fails is left there, hidden
// for a while, and goes to the dead letters after the maximum of attempts. While
// hidden it does not take the place of others.
type Worker struct {
	Analyzer
	profiles store.Profiles
	queue    store.Queue
	findings store.Findings
	// concurrency is how many messages are processed at the same time. Each one
	// may hold two whole profiles in memory.
	concurrency int
	// visibility is how long a message stays hidden without news from here. It
	// is extended while the work goes on.
	visibility time.Duration
	// grace is how long the work in progress may take after a request to stop.
	grace time.Duration
	log   *slog.Logger
}

// NewWorker returns a worker with every rule, also the one that reads the CPU
// limit measured by the collector.
func NewWorker(s Storage, sources SourceProvider, concurrency int, visibility time.Duration, log *slog.Logger) *Worker {
	return &Worker{
		Analyzer: Analyzer{Rules: rules.WithThrottling(), Limits: rules.DefaultThresholds(), Sources: sources},
		profiles: s.Profiles, queue: s.Queue, findings: s.Findings,
		concurrency: concurrency, visibility: visibility, grace: shutdownGrace, log: log,
	}
}

// Run works until ctx ends, and only returns when nothing is in progress.
func (w *Worker) Run(ctx context.Context) {
	work, abort := context.WithCancel(context.WithoutCancel(ctx))
	defer abort()
	defer context.AfterFunc(ctx, func() {
		timer := time.NewTimer(w.grace)
		defer timer.Stop()
		select {
		case <-timer.C:
			abort()
		case <-work.Done():
		}
	})()

	var wg sync.WaitGroup
	for range max(w.concurrency, 1) {
		wg.Go(func() {
			for ctx.Err() == nil {
				d, err := w.queue.Receive(ctx, w.visibility)
				if err == nil {
					// Even if ctx has just ended: the message is ours now.
					w.handle(work, d)
					continue
				}
				if ctx.Err() == nil {
					w.log.Error("receive failed", "error", err)
					sleep(ctx, receivePause)
				}
			}
		})
	}
	wg.Wait()
}

// handle processes one delivery. Nothing that goes wrong here leaves it.
func (w *Worker) handle(ctx context.Context, d store.Delivery) {
	log := w.log.With("id", d.Message.ID, "service", d.Message.Service, "attempt", d.Attempt)

	workCtx, cancel := context.WithCancelCause(ctx)
	workCtx, stop := context.WithTimeout(workCtx, workTimeout)
	var extending sync.WaitGroup
	extending.Go(func() { w.keepHidden(workCtx, cancel, d.Receipt, log) })
	err := w.process(workCtx, d.Message, log)
	if cause := context.Cause(workCtx); err != nil && cause != nil {
		err = cause
	}
	// Nothing may extend the message after the calls below.
	stop()
	cancel(nil)
	extending.Wait()

	if ctx.Err() != nil {
		log.Warn("stopped before the end, the message will be delivered again")
		return
	}
	ctx, done := context.WithTimeout(ctx, settleTimeout)
	defer done()
	if err == nil {
		// If this fails, the message comes back and changes nothing.
		if err := w.queue.Ack(ctx, d.Receipt); err != nil {
			log.Warn("recorded but not acknowledged, the message may be delivered again", "error", err)
		}
		return
	}
	// The error may quote names from a profile.
	log.Error("analysis failed", "error", fleet.Printable(err.Error()))
	if errors.Is(err, store.ErrLeaseLost) {
		return // someone else may have the message
	}
	if err := w.queue.Extend(ctx, d.Receipt, retryDelay(err, d.Attempt)); err != nil {
		log.Warn("the next attempt was not scheduled, it waits for the visibility to end", "error", err)
	}
}

// retryDelay gives a storage that failed some time to recover.
func retryDelay(err error, attempt int) time.Duration {
	if errors.Is(err, errHopeless) {
		return time.Second
	}
	const first, longest = 30 * time.Second, 15 * time.Minute
	if attempt > 5 {
		return longest
	}
	return min(first<<max(attempt-1, 0), longest)
}

// keepHidden extends the visibility until ctx ends. When the delivery is lost, it
// cancels the work: another consumer has the message.
func (w *Worker) keepHidden(ctx context.Context, cancel context.CancelCauseFunc, receipt string, log *slog.Logger) {
	ticker := time.NewTicker(max(w.visibility/3, time.Millisecond))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		err := w.queue.Extend(ctx, receipt, w.visibility)
		switch {
		case err == nil || ctx.Err() != nil:
		case errors.Is(err, store.ErrLeaseLost):
			cancel(err)
			return
		default:
			log.Warn("could not extend the visibility", "error", err) // there is time for another try
		}
	}
}

// process does the work of one message, without touching the queue.
func (w *Worker) process(ctx context.Context, m store.Collected, log *slog.Logger) (err error) {
	defer func() {
		if v := recover(); v != nil {
			log.Error("analysis panicked", "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			err = fmt.Errorf("%w: panic: %v", errHopeless, v)
		}
	}()
	if _, err := store.CheckCollection(m, nil); err != nil {
		return fmt.Errorf("%w: %w", errHopeless, err)
	}
	// Both profiles or nothing: a collection is recorded once, so findings from
	// half of it would hide the other half forever.
	cpu, err := w.load(ctx, m.CPU)
	if err != nil {
		return fmt.Errorf("CPU profile: %w", err)
	}
	heap, err := w.load(ctx, m.Heap)
	if err != nil {
		return fmt.Errorf("heap profile: %w", err)
	}
	outcomes, err := w.Evaluate(ctx, m, cpu, heap)
	if err != nil {
		return err
	}
	findings := FindingsOf(outcomes)
	if _, err := store.CheckCollection(m, findings); err != nil {
		return fmt.Errorf("%w: %w", errHopeless, err)
	}
	recorded, err := w.findings.Record(ctx, m, findings)
	if err != nil {
		return fmt.Errorf("record: %w", err)
	}
	// After the findings, so that none of them looks fixed for a moment. A
	// repeated message does it again, in case the first one stopped here.
	if err := w.findings.SaveChecks(ctx, m, Answered(outcomes)); err != nil {
		return fmt.Errorf("save the checks: %w", err)
	}
	for _, o := range outcomes {
		if o.Status == rules.StatusInsufficientData {
			// Only the log has this: the storage keeps findings.
			log.Warn("insufficient data", "rule", o.Rule, "detail", fleet.Printable(o.Detail))
		}
	}
	log.Info("analyzed", "findings", len(findings), "repeated", !recorded)
	return nil
}

// load returns nil for a profile that was not collected.
func (w *Worker) load(ctx context.Context, id store.ProfileID) (*pprof.Profile, error) {
	if id == "" {
		return nil, nil
	}
	data, err := w.profiles.Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		// The collector stores the profile before it sends the message.
		return nil, fmt.Errorf("%w: %w", errHopeless, err)
	}
	if err != nil {
		return nil, err
	}
	p, err := profile.Read(bytes.NewReader(data), profile.DefaultLimits())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errHopeless, err)
	}
	return p, nil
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
