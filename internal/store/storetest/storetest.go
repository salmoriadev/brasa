// Package storetest has one set of tests per interface of package store. Every
// implementation runs the same ones, local or not.
package storetest

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// Start is where the clock of the tests begins.
var Start = time.Date(2026, 1, 2, 3, 4, 5, 678901234, time.UTC)

// Clock is a clock that only moves when told to. It also wakes up who waits, as
// memory.Clock asks.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	alarms []alarm
}

type alarm struct {
	at time.Time
	ch chan time.Time
}

// NewClock returns a clock stopped at Start.
func NewClock() *Clock { return &Clock{now: Start} }

// Now returns the current time of the clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// At returns a channel that receives once the clock reaches t.
func (c *Clock) At(t time.Time) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := alarm{at: t, ch: make(chan time.Time, 1)}
	c.alarms = append(c.alarms, a)
	c.ring()
	return a.ch
}

// Advance moves the clock forward.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	c.ring()
}

func (c *Clock) ring() {
	var waiting []alarm
	for _, a := range c.alarms {
		if c.now.Before(a.at) {
			waiting = append(waiting, a)
			continue
		}
		a.ch <- c.now
	}
	c.alarms = waiting
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func wantError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// eventually repeats a read until it gives what is wanted, because the lists of
// a cloud service can be a moment behind.
func eventually[T any](t *testing.T, want T, read func() (T, error)) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := read()
		noError(t, err)
		if reflect.DeepEqual(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// race calls f from several goroutines at once and returns their errors.
func race(n int, f func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = f(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// oneWinner checks that one call worked and that the others lost for an
// expected reason.
func oneWinner(t *testing.T, errs []error, expected ...error) {
	t.Helper()
	winners := 0
	for _, err := range errs {
		if err == nil {
			winners++
			continue
		}
		known := false
		for _, e := range expected {
			known = known || errors.Is(err, e)
		}
		if !known {
			t.Errorf("unexpected error of a loser: %v", err)
		}
	}
	if winners != 1 {
		t.Fatalf("%d winners, want 1", winners)
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
