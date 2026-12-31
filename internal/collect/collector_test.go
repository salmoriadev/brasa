package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

type discoverFunc func(context.Context) ([]Target, error)

func (f discoverFunc) Discover(ctx context.Context) ([]Target, error) { return f(ctx) }

type fetchFunc func(context.Context, Target) ([]byte, []byte, error)

func (f fetchFunc) Fetch(ctx context.Context, t Target) ([]byte, []byte, error) { return f(ctx, t) }

// memory is a sink that remembers the order of the calls. The embedded
// interfaces are nil: the collector must not use their other methods.
type memory struct {
	store.Profiles
	store.Queue
	putErr, sendErr func(call int) error

	mu       sync.Mutex
	puts     int
	stored   map[store.ProfileID]bool
	attempts []store.Collected
	sent     []store.Collected
}

func (m *memory) Put(_ context.Context, data []byte) (store.ProfileID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.puts++
	if m.putErr != nil {
		if err := m.putErr(m.puts); err != nil {
			return "", err
		}
	}
	if m.stored == nil {
		m.stored = map[store.ProfileID]bool{}
	}
	id := store.ProfileID("id-of-" + string(data))
	m.stored[id] = true
	return id, nil
}

func (m *memory) Send(_ context.Context, c store.Collected) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range []store.ProfileID{c.CPU, c.Heap} {
		if id != "" && !m.stored[id] {
			return fmt.Errorf("profile %s was not stored before the message", id)
		}
	}
	m.attempts = append(m.attempts, c)
	if m.sendErr != nil {
		if err := m.sendErr(len(m.attempts)); err != nil {
			return err
		}
	}
	m.sent = append(m.sent, c)
	return nil
}

func (m *memory) services() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for _, c := range m.sent {
		names = append(names, c.Service)
	}
	slices.Sort(names)
	return names
}

func services(names ...string) discoverFunc {
	return func(context.Context) ([]Target, error) {
		var targets []Target
		for _, name := range names {
			targets = append(targets, Target{Service: name, Module: "example.com/" + name})
		}
		return targets, nil
	}
}

func bothProfiles(context.Context, Target) ([]byte, []byte, error) {
	return []byte("cpu"), []byte("heap"), nil
}

func collector(d Discoverer, f Fetcher, m *memory) *Collector {
	return &Collector{
		Discoverer: d, Fetcher: f, Sink: Sink{Profiles: m, Queue: m},
		Schedule: Schedule{Interval: time.Hour, Concurrency: 4},
		Log:      slog.New(slog.DiscardHandler), retryDelay: time.Millisecond,
	}
}

func TestFailingServicesDoNotAffectTheOthers(t *testing.T) {
	fetch := func(_ context.Context, target Target) ([]byte, []byte, error) {
		switch target.Service {
		case "broken":
			return nil, nil, errors.New("connection refused")
		case "panics":
			panic("unexpected")
		case "partial":
			return nil, []byte("heap"), errors.New("cpu: busy")
		}
		return []byte("cpu"), []byte("heap"), nil
	}
	sink := &memory{}
	collector(services("a", "broken", "b", "panics", "partial", "c"), fetchFunc(fetch), sink).round(t.Context())
	if got := sink.services(); !slices.Equal(got, []string{"a", "b", "c", "partial"}) {
		t.Fatalf("collected %v", got)
	}
	for _, c := range sink.sent {
		if (c.CPU == "") != (c.Service == "partial") || c.Heap == "" || c.ID == "" || c.Module != "example.com/"+c.Service {
			t.Errorf("message %+v", c)
		}
	}
}

// The same, with the real fetcher and real servers.
func TestSlowServiceDoesNotBlockTheOthers(t *testing.T) {
	t.Parallel()
	cpu, heap := cpuProfile(t), heapProfile(t)
	hang := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	var targets []Target
	for i := range 5 {
		target := service(t, answer(cpu), answer(heap))
		if i == 0 {
			target = service(t, hang, hang)
		}
		target.Service = fmt.Sprint(i)
		targets = append(targets, target)
	}
	limits := testLimits()
	limits.Grace = 500 * time.Millisecond
	sink := &memory{}
	all := discoverFunc(func(context.Context) ([]Target, error) { return targets, nil })
	collector(all, NewHTTPFetcher(limits), sink).round(t.Context())
	if got := sink.services(); !slices.Equal(got, []string{"1", "2", "3", "4"}) {
		t.Errorf("collected %v", got)
	}
}

func TestPartialDiscoveryIsStillCollected(t *testing.T) {
	sink := &memory{}
	partial := discoverFunc(func(context.Context) ([]Target, error) {
		return []Target{{Service: "a"}}, errors.New("a namespace failed")
	})
	collector(partial, fetchFunc(bothProfiles), sink).round(t.Context())
	if got := sink.services(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("collected %v", got)
	}
}

func TestRetriesSendTheSameMessage(t *testing.T) {
	sink := &memory{sendErr: func(call int) error {
		if call < 3 {
			return errors.New("timeout")
		}
		return nil
	}}
	collector(services("a"), fetchFunc(bothProfiles), sink).round(t.Context())
	if len(sink.attempts) != 3 || len(sink.sent) != 1 {
		t.Fatalf("%d attempts, %d sent", len(sink.attempts), len(sink.sent))
	}
	for _, c := range sink.attempts {
		if c != sink.attempts[0] || c.ID == "" {
			t.Errorf("messages differ: %+v and %+v", c, sink.attempts[0])
		}
	}
}

func TestCollectionsHaveDifferentIDs(t *testing.T) {
	sink := &memory{}
	c := collector(services("a", "b"), fetchFunc(bothProfiles), sink)
	c.round(t.Context())
	time.Sleep(time.Millisecond)
	c.round(t.Context())
	ids := map[string]bool{}
	for _, m := range sink.sent {
		ids[m.ID] = true
	}
	if len(ids) != 4 {
		t.Errorf("%d distinct IDs in 4 collections", len(ids))
	}
}

func TestProfileThatCannotBeStoredIsLeftOut(t *testing.T) {
	// The first profile fails in every attempt; the second is stored.
	sink := &memory{putErr: func(call int) error {
		if call <= deliveryAttempts {
			return errors.New("disk full")
		}
		return nil
	}}
	collector(services("a"), fetchFunc(bothProfiles), sink).round(t.Context())
	if len(sink.sent) != 1 || sink.sent[0].CPU != "" || sink.sent[0].Heap == "" {
		t.Errorf("sent %+v", sink.sent)
	}

	sink = &memory{putErr: func(int) error { return errors.New("disk full") }}
	collector(services("a"), fetchFunc(bothProfiles), sink).round(t.Context())
	if len(sink.attempts) != 0 {
		t.Errorf("a message without profiles was sent: %+v", sink.attempts)
	}
}

func TestNothingIsDeliveredAfterTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	sink := &memory{}
	fetch := func(context.Context, Target) ([]byte, []byte, error) {
		cancel()
		return []byte("cpu"), []byte("heap"), nil
	}
	collector(services("a", "b", "c"), fetchFunc(fetch), sink).Run(ctx)
	if sink.puts != 0 || len(sink.attempts) != 0 {
		t.Errorf("%d profiles and %d messages after the end", sink.puts, len(sink.attempts))
	}

	// Also when it ends between the profiles and the message.
	ctx, cancel = context.WithCancel(t.Context())
	sink = &memory{putErr: func(int) error { cancel(); return nil }}
	collector(services("a"), fetchFunc(bothProfiles), sink).Run(ctx)
	if sink.puts != 1 || len(sink.attempts) != 0 {
		t.Errorf("%d profiles and %d messages", sink.puts, len(sink.attempts))
	}
}

func TestScheduleLimitsConcurrencyAndSpreadsTheRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var starts []time.Duration
		running, highest := 0, 0
		begin := time.Now()
		fetch := func(ctx context.Context, _ Target) ([]byte, []byte, error) {
			mu.Lock()
			starts = append(starts, time.Since(begin))
			running++
			highest = max(highest, running)
			mu.Unlock()
			sleep(ctx, 10*time.Second)
			mu.Lock()
			running--
			mu.Unlock()
			return []byte("cpu"), nil, nil
		}
		names := make([]string, 30)
		for i := range names {
			names[i] = fmt.Sprint(i)
		}
		c := collector(services(names...), fetchFunc(fetch), &memory{})
		c.Schedule = Schedule{Interval: 10 * time.Minute, Spread: time.Minute, Concurrency: 3}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
		defer cancel()
		c.Run(ctx)

		if highest != 3 {
			t.Errorf("%d at the same time, want 3", highest)
		}
		if len(starts) != 60 {
			t.Fatalf("%d collections in two rounds of 30", len(starts))
		}
		if starts[29] >= 10*time.Minute || starts[30] < 10*time.Minute {
			t.Errorf("the rounds did not respect the interval: %v", starts)
		}
		if starts[0] == starts[1] && starts[1] == starts[2] {
			t.Error("the first collections started together")
		}
	})
}

// One service in 20 never answers, and holds its place until the time limits.
func TestARoundOf1000ServicesFitsInTheInterval(t *testing.T) {
	for concurrency, late := range map[int]bool{DefaultSchedule().Concurrency: false, 8: true} {
		t.Run(fmt.Sprint(concurrency), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := DefaultFetchLimits()
				fetch := func(ctx context.Context, target Target) ([]byte, []byte, error) {
					if n, _ := strconv.Atoi(target.Service); n%20 == 0 {
						sleep(ctx, limits.CPUDuration+2*limits.Grace)
						return nil, nil, errors.New("timeout")
					}
					sleep(ctx, limits.CPUDuration+200*time.Millisecond)
					return []byte("cpu"), []byte("heap"), nil
				}
				names := make([]string, 1000)
				for i := range names {
					names[i] = fmt.Sprintf("%04d", i)
				}
				var log bytes.Buffer
				sink := &memory{}
				c := collector(services(names...), fetchFunc(fetch), sink)
				c.Schedule = DefaultSchedule()
				c.Schedule.Concurrency = concurrency
				c.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))
				start := time.Now()
				c.round(t.Context())
				took := time.Since(start)
				t.Logf("%d at the same time: %s", concurrency, took)
				if got := len(sink.sent); got != 950 {
					t.Errorf("%d services collected, want 950", got)
				}
				if (took > c.Schedule.Interval) != late {
					t.Errorf("the round took %s", took)
				}
				if warned := strings.Contains(log.String(), "longer than the interval"); warned != late {
					t.Errorf("warned = %t, want %t", warned, late)
				}
			})
		})
	}
}

type measureFunc func(context.Context, []Target) (map[string]finding.Throttling, error)

func (f measureFunc) Measure(ctx context.Context, t []Target) (map[string]finding.Throttling, error) {
	return f(ctx, t)
}

func TestMessagesHaveTheCPULimitAndTheReplicas(t *testing.T) {
	limited := finding.Throttling{Pod: "a-1", Container: "app", Periods: 200, Throttled: 150, Window: time.Minute}
	targets := discoverFunc(func(context.Context) ([]Target, error) {
		return []Target{{Service: "a", Pods: make([]Pod, 3)}, {Service: "b", Pods: make([]Pod, 1)}}, nil
	})
	cases := map[string]struct {
		meter measureFunc
		want  *finding.Throttling
	}{
		"off": {nil, nil},
		"part of the services": {func(_ context.Context, targets []Target) (map[string]finding.Throttling, error) {
			if len(targets) != 2 {
				t.Errorf("measured %+v", targets)
			}
			return map[string]finding.Throttling{"a": limited}, errors.New("a node failed")
		}, &limited},
		"failure": {func(context.Context, []Target) (map[string]finding.Throttling, error) {
			return nil, errors.New("no token")
		}, nil},
		"panic": {func(context.Context, []Target) (map[string]finding.Throttling, error) { panic("unexpected") }, nil},
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			sink := &memory{}
			c := collector(targets, fetchFunc(bothProfiles), sink)
			if tt.meter != nil {
				c.Meter = measureFunc(func(ctx context.Context, targets []Target) (map[string]finding.Throttling, error) {
					calls++
					return tt.meter(ctx, targets)
				})
			}
			c.round(t.Context())
			if got := sink.services(); !slices.Equal(got, []string{"a", "b"}) {
				t.Fatalf("collected %v", got)
			}
			if tt.meter != nil && calls != 1 {
				t.Errorf("measured %d times in a round", calls)
			}
			for _, m := range sink.sent {
				replicas, want := 3, tt.want
				if m.Service == "b" {
					replicas, want = 1, nil
				}
				if m.Replicas != replicas || !reflect.DeepEqual(m.Throttling, want) {
					t.Errorf("message %+v", m)
				}
			}
		})
	}
}

// A service that is held back may be too slow to give a profile.
func TestTheCPULimitIsSentWithoutProfiles(t *testing.T) {
	sink := &memory{}
	fetch := func(context.Context, Target) ([]byte, []byte, error) { return nil, nil, errors.New("timeout") }
	c := collector(services("a", "b"), fetchFunc(fetch), sink)
	c.Meter = measureFunc(func(context.Context, []Target) (map[string]finding.Throttling, error) {
		return map[string]finding.Throttling{"a": {Periods: 200, Throttled: 150}}, nil
	})
	c.round(t.Context())
	if len(sink.sent) != 1 || sink.sent[0].Service != "a" || sink.sent[0].ID == "" || sink.sent[0].Throttling == nil {
		t.Errorf("sent %+v", sink.sent)
	}
}
