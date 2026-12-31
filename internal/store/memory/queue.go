// Package memory keeps messages and findings in the process. Everything is lost
// when it ends.
package memory

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
)

// Clock tells the time and wakes up a consumer that waits.
type Clock interface {
	Now() time.Time
	// At returns a channel that receives once t is reached. It takes a moment
	// and not a duration, so that time passing before the call is not lost.
	At(t time.Time) <-chan time.Time
}

// SystemClock is the real time.
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time { return time.Now() }

// At implements Clock.
func (SystemClock) At(t time.Time) <-chan time.Time { return time.After(time.Until(t)) }

// Queue is a store.Queue for one process. Among the visible messages, the oldest
// one is delivered first.
type Queue struct {
	clock       Clock
	maxAttempts int

	mu       sync.Mutex
	messages []*message
	dead     []store.Collected
	// sent is closed and replaced when a message arrives.
	sent chan struct{}
}

var _ store.Queue = (*Queue)(nil)

type message struct {
	content store.Collected
	attempt int
	// receipt is the last delivery. It is empty before the first one.
	receipt   string
	visibleAt time.Time
}

// NewQueue creates a queue that gives up a message after maxAttempts deliveries.
func NewQueue(clock Clock, maxAttempts int) (*Queue, error) {
	if maxAttempts < 1 {
		return nil, fmt.Errorf("the maximum of attempts must be positive, got %d", maxAttempts)
	}
	return &Queue{clock: clock, maxAttempts: maxAttempts, sent: make(chan struct{})}, nil
}

// Send implements store.Queue.
func (q *Queue) Send(ctx context.Context, m store.Collected) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = append(q.messages, &message{content: m})
	close(q.sent)
	q.sent = make(chan struct{})
	return nil
}

// Receive implements store.Queue.
func (q *Queue) Receive(ctx context.Context, visibility time.Duration) (store.Delivery, error) {
	if err := store.CheckDuration(visibility); err != nil {
		return store.Delivery{}, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return store.Delivery{}, err
		}
		d, next, sent := q.take(visibility)
		if d != nil {
			return *d, nil
		}
		// A nil channel never receives: with no hidden message, only a new one
		// can wake this up.
		var visible <-chan time.Time
		if !next.IsZero() {
			visible = q.clock.At(next)
		}
		select {
		case <-ctx.Done():
		case <-sent:
		case <-visible:
		}
	}
}

// take delivers a visible message. Without one, it returns when the next will be
// visible and the channel that announces a new message.
func (q *Queue) take(visibility time.Duration) (d *store.Delivery, next time.Time, sent <-chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.clock.Now()
	q.bury(now)
	for _, m := range q.messages {
		if now.Before(m.visibleAt) {
			if next.IsZero() || m.visibleAt.Before(next) {
				next = m.visibleAt
			}
			continue
		}
		m.attempt++
		m.receipt = rand.Text()
		m.visibleAt = now.Add(visibility)
		return &store.Delivery{Message: m.content, Receipt: m.receipt, Attempt: m.attempt}, time.Time{}, nil
	}
	return nil, next, q.sent
}

// bury moves to the dead letters the messages whose last attempt is over.
func (q *Queue) bury(now time.Time) {
	q.messages = slices.DeleteFunc(q.messages, func(m *message) bool {
		over := m.attempt >= q.maxAttempts && !now.Before(m.visibleAt)
		if over {
			q.dead = append(q.dead, m.content)
		}
		return over
	})
}

// Extend implements store.Queue.
func (q *Queue) Extend(ctx context.Context, receipt string, visibility time.Duration) error {
	if err := store.CheckDuration(visibility); err != nil {
		return err
	}
	return q.withDelivery(ctx, receipt, func(i int, now time.Time) {
		q.messages[i].visibleAt = now.Add(visibility)
	})
}

// Ack implements store.Queue.
func (q *Queue) Ack(ctx context.Context, receipt string) error {
	return q.withDelivery(ctx, receipt, func(i int, _ time.Time) {
		q.messages = slices.Delete(q.messages, i, i+1)
	})
}

// withDelivery runs f on the message of a receipt that is still valid.
func (q *Queue) withDelivery(ctx context.Context, receipt string, f func(i int, now time.Time)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.clock.Now()
	i := slices.IndexFunc(q.messages, func(m *message) bool {
		return m.receipt != "" && m.receipt == receipt && now.Before(m.visibleAt)
	})
	if i < 0 {
		return fmt.Errorf("%w: delivery", store.ErrLeaseLost)
	}
	f(i, now)
	return nil
}

// DeadLetters implements store.Queue.
func (q *Queue) DeadLetters(ctx context.Context, limit int) ([]store.Collected, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.bury(q.clock.Now())
	return slices.Clone(q.dead[:min(max(limit, 0), len(q.dead))]), nil
}

// Resend implements store.Queue.
func (q *Queue) Resend(ctx context.Context, limit int) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.bury(q.clock.Now())
	n := min(max(limit, 0), len(q.dead))
	if n == 0 {
		return 0, nil
	}
	for _, m := range q.dead[:n] {
		q.messages = append(q.messages, &message{content: m})
	}
	q.dead = slices.Delete(q.dead, 0, n)
	close(q.sent)
	q.sent = make(chan struct{})
	return n, nil
}
