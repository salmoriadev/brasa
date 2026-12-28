package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// tally is what happened to one service in one round.
type tally struct {
	CPU, Heap int // profiles served
	Sent      int // messages the collector sent
	Delivered int // messages delivered for the first time
	Again     int // deliveries of a message that came back
	Recorded  int // collections the storage took as new
	Repeated  int // collections the storage already had
	Findings  int // findings recorded
	Wrong     int // findings missing or not expected, in a recorded collection
	Acked     bool
	Dead      bool
	at        time.Time
}

// place is where a stored profile came from.
type place struct {
	round, service int
	cpu            bool
}

// counter watches the calls between the parts of the system and the storage. It
// recognizes a message only by the profiles it names, which the simulated
// services marked, and never by what the system says about itself.
type counter struct {
	services int
	expected func(service int) []expected

	mu       sync.Mutex
	places   map[store.ProfileID]place
	rounds   [][]tally
	finished map[int]bool
	strange  int // messages that do not match what was served
	last     time.Time
}

func newCounter(services int, want func(int) []expected) *counter {
	return &counter{services: services, expected: want, places: map[store.ProfileID]place{}, finished: map[int]bool{}, last: time.Now()}
}

// begin is called for the rounds in order.
func (c *counter) begin(round int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.rounds) <= round {
		c.rounds = append(c.rounds, make([]tally, c.services))
	}
}

func (c *counter) complete(round int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finished[round] = true
}

// offer registers the content of a profile before it leaves.
func (c *counter) offer(file []byte, round, service int, cpu bool) {
	sum := sha256.Sum256(file)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.places[store.ProfileID(hex.EncodeToString(sum[:]))] = place{round, service, cpu}
}

func (c *counter) served(round, service int, cpu bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cpu {
		c.rounds[round][service].CPU++
	} else {
		c.rounds[round][service].Heap++
	}
}

// count changes the tally of a message.
func (c *counter) count(m store.Collected, change func(t *tally, service int)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = time.Now()
	cpu, okCPU := c.places[m.CPU]
	heap, okHeap := c.places[m.Heap]
	if !okCPU || !okHeap || !cpu.cpu || heap.cpu || cpu.round != heap.round || cpu.service != heap.service ||
		!strings.HasSuffix(m.Service, "-"+padded(cpu.service)) {
		c.strange++
		return
	}
	change(&c.rounds[cpu.round][cpu.service], cpu.service)
}

// waiting returns how many of the messages sent are not settled, and the time of
// the last sign of life.
func (c *counter) waiting(dead []store.Collected) (int, time.Time) {
	for _, m := range dead {
		c.mu.Lock()
		if p, ok := c.places[m.CPU]; ok {
			c.rounds[p.round][p.service].Dead = true
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, round := range c.rounds {
		for _, t := range round {
			if t.Sent > 0 && !t.Acked && !t.Dead {
				n++
			}
		}
	}
	return n, c.last
}

// countedQueue counts what goes through a queue.
type countedQueue struct {
	store.Queue
	counter *counter

	mu       sync.Mutex
	receipts map[string]store.Collected
}

func (q *countedQueue) Send(ctx context.Context, m store.Collected) error {
	err := q.Queue.Send(ctx, m)
	if err == nil {
		q.counter.count(m, func(t *tally, _ int) {
			t.Sent++
			t.at = m.CollectedAt
		})
	}
	return err
}

func (q *countedQueue) Receive(ctx context.Context, visibility time.Duration) (store.Delivery, error) {
	d, err := q.Queue.Receive(ctx, visibility)
	if err != nil {
		return d, err
	}
	q.mu.Lock()
	q.receipts[d.Receipt] = d.Message
	q.mu.Unlock()
	q.counter.count(d.Message, func(t *tally, _ int) {
		if d.Attempt == 1 {
			t.Delivered++
		} else {
			t.Again++
		}
	})
	return d, nil
}

func (q *countedQueue) Ack(ctx context.Context, receipt string) error {
	err := q.Queue.Ack(ctx, receipt)
	if err == nil {
		q.mu.Lock()
		m := q.receipts[receipt]
		delete(q.receipts, receipt)
		q.mu.Unlock()
		q.counter.count(m, func(t *tally, _ int) { t.Acked = true })
	}
	return err
}

// countedFindings counts what is recorded.
type countedFindings struct {
	store.Findings
	counter *counter
}

func (f countedFindings) Record(ctx context.Context, m store.Collected, found []finding.Finding) (bool, error) {
	recorded, err := f.Findings.Record(ctx, m, found)
	if err == nil {
		f.counter.count(m, func(t *tally, service int) {
			if !recorded {
				t.Repeated++
				return
			}
			t.Recorded++
			t.Findings += len(found)
			t.Wrong += differences(f.counter.expected(service), found)
		})
	}
	return recorded, err
}

// differences is how many findings are missing plus how many should not be there.
func differences(want []expected, found []finding.Finding) int {
	left := slices.Clone(want)
	extra := 0
	for _, f := range found {
		i := slices.IndexFunc(left, func(e expected) bool {
			return e.rule == f.Rule && (e.function == "" || e.function == f.Function)
		})
		if i < 0 {
			extra++
			continue
		}
		left = slices.Delete(left, i, i+1)
	}
	return extra + len(left)
}
