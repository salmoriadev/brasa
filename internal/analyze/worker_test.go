package analyze

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/profile/profiletest"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

// The tests run in synctest bubbles: the time only passes when everything waits,
// so minutes of visibility take no time and nothing depends on the machine.

const (
	visibility = time.Minute
	attempts   = 4
)

var collected = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// env is what survives the crash of a worker.
type env struct {
	profiles store.Profiles
	queue    *memory.Queue
	findings store.Findings
}

func newEnv(t *testing.T) *env {
	t.Helper()
	profiles, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = profiles.Close() })
	queue, err := memory.NewQueue(memory.SystemClock{}, attempts)
	if err != nil {
		t.Fatal(err)
	}
	return &env{profiles: profiles, queue: queue, findings: memory.NewFindings(time.Now)}
}

func (e *env) worker() *Worker {
	s := Storage{Profiles: e.profiles, Queue: e.queue, Findings: e.findings}
	return NewWorker(s, (*LocalSources)(nil), 1, visibility, slog.New(slog.DiscardHandler))
}

func (e *env) put(t *testing.T, p *pprof.Profile) store.ProfileID {
	t.Helper()
	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil {
		t.Fatal(err)
	}
	id, err := e.profiles.Put(t.Context(), buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) send(t *testing.T, messages ...store.Collected) {
	t.Helper()
	for _, m := range messages {
		if err := e.queue.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) records(t *testing.T) []store.Record {
	t.Helper()
	records, _, err := fleet.Load(t.Context(), e.findings, 100)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func (e *env) dead(t *testing.T) []string {
	t.Helper()
	messages, err := e.queue.DeadLetters(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	return ids
}

// runFor runs a worker for some time and then stops it.
func runFor(t *testing.T, w *Worker, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	w.Run(ctx)
}

// message is a collection of a service whose code spends CPU in two places: 30%
// and 20% of 4 seconds, in 2 seconds.
func (e *env) message(t *testing.T, id, service string, at time.Time) store.Collected {
	t.Helper()
	p := profiletest.CPU(
		profiletest.S(120, "regexp.Compile", "regexp.MustCompile", "example.com/lib.Parse@/go/pkg/mod/example.com/lib@v1.0.0/lib.go:7", "main.main"),
		profiletest.S(80, "regexp.Compile", "example.com/"+service+".Own", "main.main"),
		profiletest.S(200, "main.work", "main.main"),
	)
	p.DurationNanos = (2 * time.Second).Nanoseconds()
	return store.Collected{
		ID: id, Service: service, Module: "example.com/" + service, CPU: e.put(t, p), Replicas: 3, CollectedAt: at,
	}
}

func bubble(t *testing.T, test func(t *testing.T)) {
	t.Helper()
	synctest.Test(t, test)
}

func TestWorkerRecordsAndAcknowledges(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "1", "a", collected), e.message(t, "2", "b", collected))
		w := e.worker()
		w.concurrency = 2
		runFor(t, w, time.Hour)

		report := fleet.New(e.records(t))
		if len(report.SameCode) != 3 || len(e.dead(t)) != 0 {
			t.Fatalf("report %+v, dead letters %v", report, e.dead(t))
		}
		// 30% of 2 cores in 3 pods, in each of the 2 services.
		lib := report.SameCode[0]
		if lib.Code.Function != "example.com/lib.Parse" || !slices.Equal(lib.Services, []string{"a", "b"}) || !near(lib.KnownCores, 3.6) {
			t.Errorf("library %+v %+v", lib, lib.Code)
		}
		if pattern := report.SamePattern[0]; pattern.Places != 3 || !near(pattern.KnownCores, 6) {
			t.Errorf("pattern %+v", pattern)
		}
	})
}

// The collector sends a message without profiles when only the limit was measured.
func TestWorkerReportsThrottling(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		limited := e.message(t, "1", "limited", collected)
		limited.Throttling = &finding.Throttling{Pod: "p", Container: "c", Periods: 1000, Throttled: 600}
		slow := store.Collected{
			ID: "2", Service: "slow", CollectedAt: collected,
			Throttling: &finding.Throttling{Pod: "p", Container: "c", Periods: 1000, Throttled: 900},
		}
		roomy := store.Collected{
			ID: "3", Service: "roomy", CollectedAt: collected,
			Throttling: &finding.Throttling{Pod: "p", Container: "c", Periods: 1000, Throttled: 1},
		}
		e.send(t, limited, slow, roomy)
		runFor(t, e.worker(), time.Hour)

		report := fleet.New(e.records(t))
		if len(e.dead(t)) != 0 || len(report.Signals) != 1 {
			t.Fatalf("report %+v, dead letters %v", report, e.dead(t))
		}
		signal := report.Signals[0]
		if signal.Rule != finding.RuleCPUThrottled || !slices.Equal(signal.Services, []string{"limited", "slow"}) || signal.KnownCores != 0 {
			t.Errorf("signal %+v", signal)
		}
		// The same message still gives the findings of its profile, and only them
		// count as wasted cores: 50% of 2 cores in 3 pods.
		if len(report.SamePattern) != 1 || !near(report.SamePattern[0].KnownCores, 3) {
			t.Errorf("patterns %+v", report.SamePattern)
		}
	})
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

// dying is a storage of a worker that dies at one point. From there on nothing
// answers, until the test ends the worker.
type dying struct {
	store.Queue
	store.Findings
	point string
	die   context.CancelFunc
}

func (d *dying) at(ctx context.Context, point string) error {
	if d.point == point {
		d.die()
	}
	if point == d.point || ctx.Err() != nil {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

type dyingProfiles struct {
	store.Profiles
	*dying
}

func (d dyingProfiles) Get(ctx context.Context, id store.ProfileID) ([]byte, error) {
	if err := d.at(ctx, "before get"); err != nil {
		return nil, err
	}
	return d.Profiles.Get(ctx, id)
}

func (d *dying) Record(ctx context.Context, c store.Collected, f []finding.Finding) (bool, error) {
	if err := d.at(ctx, "before record"); err != nil {
		return false, err
	}
	if d.point == "inside record" {
		// DynamoDB can stop after some of the findings, without the mark that the
		// collection is done. Another identifier leaves the same state here.
		half := c
		half.ID += "-half"
		if _, err := d.Findings.Record(ctx, half, f[:1]); err != nil {
			return false, err
		}
		return false, d.at(ctx, "inside record")
	}
	recorded, err := d.Findings.Record(ctx, c, f)
	if err := d.at(ctx, "after record"); err != nil {
		return false, err
	}
	return recorded, err
}

func (d *dying) Ack(ctx context.Context, receipt string) error {
	if err := d.at(ctx, "before ack"); err != nil {
		return err
	}
	err := d.Queue.Ack(ctx, receipt)
	return errors.Join(err, d.at(ctx, "after ack"))
}

func TestCrashAtAnyPoint(t *testing.T) {
	for _, point := range []string{"none", "before get", "before record", "inside record", "after record", "before ack", "after ack"} {
		t.Run(point, func(t *testing.T) {
			bubble(t, func(t *testing.T) {
				clean := newEnv(t)
				clean.send(t, clean.message(t, "1", "a", collected))
				runFor(t, clean.worker(), time.Hour)
				want := clean.records(t)
				if len(want) != 2 {
					t.Fatalf("%d findings, want 2", len(want))
				}

				e := newEnv(t)
				e.send(t, e.message(t, "1", "a", collected))
				ctx, die := context.WithTimeout(t.Context(), time.Hour)
				defer die()
				d := &dying{Queue: e.queue, Findings: e.findings, point: point, die: die}
				w := e.worker()
				w.profiles, w.queue, w.findings, w.grace = dyingProfiles{e.profiles, d}, d, d, 0
				start := time.Now()
				w.Run(ctx)
				if point != "none" && time.Since(start) != 0 {
					t.Fatal("the worker did not die at the chosen point")
				}
				runFor(t, e.worker(), time.Hour)

				if got := e.records(t); !reflect.DeepEqual(got, want) {
					t.Errorf("got  %+v\nwant %+v", got, want)
				}
				if dead := e.dead(t); len(dead) != 0 {
					t.Errorf("dead letters %v", dead)
				}
			})
		})
	}
}

func TestRepeatedAndOutOfOrder(t *testing.T) {
	bubble(t, func(t *testing.T) {
		var want []store.Record
		for i, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}, {0, 0, 1, 2, 1, 2}, {2, 2, 0, 1, 0}} {
			e := newEnv(t)
			var messages []store.Collected
			for n, id := range []string{"1", "2", "3"} {
				m := e.message(t, id, "a", collected.Add(time.Duration(n)*time.Hour))
				m.Replicas = n + 1 // tells which collection the finding came from
				messages = append(messages, m)
			}
			for _, n := range order {
				e.send(t, messages[n])
			}
			w := e.worker()
			w.concurrency = 3
			runFor(t, w, time.Hour)
			got := e.records(t)
			if i == 0 {
				want = got
				if o := got[0].Occurrences[0]; o.FirstSeen != messages[0].CollectedAt || o.LastSeen != messages[2].CollectedAt {
					t.Errorf("seen from %s to %s", o.FirstSeen, o.LastSeen)
				}
				if g := fleet.New(got).SamePattern[0]; !near(g.KnownCores, 0.5*2*3) {
					t.Errorf("cores %v, want the ones of the newest collection", g.KnownCores)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("order %v:\ngot  %+v\nwant %+v", order, got, want)
			}
			if dead := e.dead(t); len(dead) != 0 {
				t.Errorf("order %v: dead letters %v", order, dead)
			}
		}
	})
}

// slowProfiles takes longer than the visibility.
type slowProfiles struct {
	store.Profiles
	delay time.Duration
	calls atomic.Int32
}

func (s *slowProfiles) Get(ctx context.Context, id store.ProfileID) ([]byte, error) {
	s.calls.Add(1)
	sleep(ctx, s.delay)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Profiles.Get(ctx, id)
}

func TestLongWorkKeepsTheMessage(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "1", "a", collected))
		slow := &slowProfiles{Profiles: e.profiles, delay: 4 * visibility}
		w := e.worker()
		w.profiles, w.concurrency = slow, 2 // the second one would take an expired message
		runFor(t, w, time.Hour)
		if calls := slow.calls.Load(); calls != 1 {
			t.Errorf("processed %d times", calls)
		}
		if len(e.records(t)) != 2 || len(e.dead(t)) != 0 {
			t.Error("the finding was not recorded, or the message was given up")
		}
	})
}

// A storage that hangs gives the message back in the end.
func TestWorkHasALimit(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "1", "a", collected))
		w := e.worker()
		w.profiles = &slowProfiles{Profiles: e.profiles, delay: 1000 * time.Hour}
		runFor(t, w, 3*time.Hour)
		if dead := e.dead(t); !slices.Equal(dead, []string{"1"}) {
			t.Errorf("dead letters %v", dead)
		}
	})
}

// noExtend fails every extension, as when the network to the queue is gone.
type noExtend struct {
	store.Queue
	err error
}

func (q noExtend) Extend(context.Context, string, time.Duration) error { return q.err }

func TestExpiredDelivery(t *testing.T) {
	for name, err := range map[string]error{"unknown failure": errors.New("no route"), "lost": store.ErrLeaseLost} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T) {
				e := newEnv(t)
				e.send(t, e.message(t, "1", "a", collected))
				// This one takes the message first, and finishes after it expired.
				late := e.worker()
				late.profiles = &slowProfiles{Profiles: e.profiles, delay: 2 * visibility}
				late.queue = noExtend{e.queue, err}
				late.grace = time.Hour
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() { defer close(done); late.Run(ctx) }()
				synctest.Wait()
				// It finishes this message but takes no other. Otherwise the two
				// would compete for the message once it expires.
				cancel()

				other := e.worker()
				runFor(t, other, visibility+time.Second)
				want := e.records(t)
				if len(want) != 2 {
					t.Fatalf("the other worker recorded %d findings", len(want))
				}
				<-done
				if got := e.records(t); !reflect.DeepEqual(got, want) {
					t.Errorf("the late worker changed the findings:\ngot  %+v\nwant %+v", got, want)
				}
				if dead := e.dead(t); len(dead) != 0 {
					t.Errorf("dead letters %v", dead)
				}
			})
		})
	}
}

func TestHopelessMessagesDoNotBlock(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		damaged, err := e.profiles.Put(t.Context(), []byte("not a profile"))
		if err != nil {
			t.Fatal(err)
		}
		good := e.message(t, "good", "a", collected)
		missing, broken, halfBroken, noName := good, good, good, good
		missing.ID, missing.CPU = "missing", store.ProfileID(strings.Repeat("0", 64))
		broken.ID, broken.CPU = "broken", damaged
		halfBroken.ID, halfBroken.Heap = "half", damaged
		noName.ID, noName.Service = "no name", ""
		e.send(t, missing, broken, halfBroken, noName, good)

		w := e.worker() // only one at a time, so a blocked one would stop the last
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		synctest.Wait()
		if n := len(e.records(t)); n != 2 {
			t.Errorf("%d findings before any time passed, want the 2 of the good message", n)
		}
		time.Sleep(time.Minute)
		cancel()
		<-done
		dead := e.dead(t)
		slices.Sort(dead)
		if !slices.Equal(dead, []string{"broken", "half", "missing", "no name"}) {
			t.Errorf("dead letters %v", dead)
		}
	})
}

// failing fails a number of times before it works.
type failing struct {
	store.Findings
	left int
}

func (f *failing) Record(ctx context.Context, c store.Collected, found []finding.Finding) (bool, error) {
	if f.left > 0 {
		f.left--
		return false, errors.New("storage is down")
	}
	return f.Findings.Record(ctx, c, found)
}

func TestTemporaryFailureIsRetried(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "1", "a", collected))
		w := e.worker()
		w.findings = &failing{Findings: e.findings, left: attempts - 1}
		start := time.Now()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		// 30 s, 1 min and 2 min between the attempts.
		time.Sleep(3*time.Minute + 29*time.Second)
		synctest.Wait()
		if n := len(e.records(t)); n != 0 {
			t.Errorf("recorded too early, after %s", time.Since(start))
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if n := len(e.records(t)); n != 2 {
			t.Errorf("%d findings after the storage came back", n)
		}
		cancel()
		<-done
		if dead := e.dead(t); len(dead) != 0 {
			t.Errorf("dead letters %v", dead)
		}
	})
}

func TestRetryDelay(t *testing.T) {
	for attempt, want := range map[int]time.Duration{0: 30 * time.Second, 1: 30 * time.Second, 5: 8 * time.Minute, 6: 15 * time.Minute, 1000: 15 * time.Minute} {
		if got := retryDelay(errors.New("x"), attempt); got != want {
			t.Errorf("attempt %d: %s, want %s", attempt, got, want)
		}
	}
}

type funcRule func(rules.Input) rules.Outcome

func (funcRule) ID() finding.RuleID                                          { return "test-rule" }
func (r funcRule) Evaluate(in rules.Input, _ rules.Thresholds) rules.Outcome { return r(in) }

func TestPanicDoesNotStopTheWorker(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "bad", "bad", collected), e.message(t, "good", "good", collected))
		w := e.worker()
		w.Rules = append(w.Rules, funcRule(func(in rules.Input) rules.Outcome {
			if in.Service == "bad" {
				panic("bug in a rule")
			}
			return rules.Outcome{Rule: "test-rule", Status: rules.StatusClean}
		}))
		runFor(t, w, time.Hour)
		if len(e.records(t)) != 2 || !slices.Equal(e.dead(t), []string{"bad"}) {
			t.Errorf("records %+v, dead letters %v", e.records(t), e.dead(t))
		}
	})
}

func TestShutdown(t *testing.T) {
	for name, tt := range map[string]struct {
		work     time.Duration
		takes    time.Duration
		recorded int
	}{
		"finishes the work": {10 * time.Second, 10 * time.Second, 2},
		"gives up in time":  {time.Hour, shutdownGrace, 0},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T) {
				e := newEnv(t)
				e.send(t, e.message(t, "1", "a", collected), e.message(t, "2", "b", collected))
				w := e.worker()
				w.profiles = &slowProfiles{Profiles: e.profiles, delay: tt.work}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() { defer close(done); w.Run(ctx) }()
				synctest.Wait() // the first message is in progress
				start := time.Now()
				cancel()
				<-done
				if took := time.Since(start); took != tt.takes {
					t.Errorf("took %s to stop, want %s", took, tt.takes)
				}
				if n := len(e.records(t)); n != tt.recorded {
					t.Errorf("%d findings, want %d", n, tt.recorded)
				}
				// What was left is still in the queue.
				runFor(t, e.worker(), time.Hour)
				if n := len(e.records(t)); n != 3 {
					t.Errorf("%d findings in the end, want 3", n)
				}
			})
		})
	}
}

// brokenQueue fails to receive before it works.
type brokenQueue struct {
	store.Queue
	left int
}

func (q *brokenQueue) Receive(ctx context.Context, v time.Duration) (store.Delivery, error) {
	if q.left > 0 {
		q.left--
		return store.Delivery{}, errors.New("no route")
	}
	return q.Queue.Receive(ctx, v)
}

func TestQueueFailureIsRetried(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.send(t, e.message(t, "1", "a", collected))
		w := e.worker()
		w.queue = &brokenQueue{Queue: e.queue, left: 3}
		runFor(t, w, time.Minute)
		if len(e.records(t)) != 2 {
			t.Error("the message was not processed")
		}
	})
}

type fakeSources map[string]fs.FS

func (s fakeSources) Source(module string) fs.FS { return s[module] }

func TestRulesReceiveEverything(t *testing.T) {
	limit := &finding.Throttling{Pod: "p", Periods: 10, Throttled: 5}
	var got rules.Input
	a := Analyzer{
		Rules: []rules.Rule{funcRule(func(in rules.Input) rules.Outcome {
			got = in
			return rules.Outcome{Status: rules.StatusFound, Findings: []finding.Finding{
				{Resource: finding.ResourcePeriods, Share: 0.5, Cores: 7},
				{Resource: finding.ResourceAlloc, Share: 0.5, Cores: 7},
				{Resource: finding.ResourceCPU, Share: 0.5, Cores: 7},
			}}
		})},
		Sources: fakeSources{"m": fs.FS(nil)},
	}
	cpu := profiletest.CPU(profiletest.S(400, "main.main"))
	for _, tt := range []struct {
		duration time.Duration
		replicas int
		want     float64
	}{
		{2 * time.Second, 3, 3},
		{2 * time.Second, 0, 1},
		{2 * time.Second, -1, 1},
		{0, 3, 0},
		{-time.Second, 3, 0},
		{1, 3, 0}, // a duration that cannot be true
	} {
		cpu.DurationNanos = tt.duration.Nanoseconds()
		m := store.Collected{Service: "s", Module: "m", Replicas: tt.replicas, Throttling: limit}
		outcomes, err := a.Evaluate(t.Context(), m, cpu, nil)
		if err != nil {
			t.Fatal(err)
		}
		f := FindingsOf(outcomes)
		if f[0].Cores != 0 || f[1].Cores != 0 || !near(f[2].Cores, tt.want) {
			t.Errorf("%s and %d pods: cores %v, %v and %v, want 0, 0 and %v", tt.duration, tt.replicas, f[0].Cores, f[1].Cores, f[2].Cores, tt.want)
		}
	}
	if got.Throttling != limit || got.CPU != cpu || got.Heap != nil || got.Service != "s" || got.Module != "m" || got.Source != nil {
		t.Errorf("input %+v", got)
	}
	outcomes, err := a.Evaluate(t.Context(), store.Collected{Throttling: limit}, nil, nil)
	if err != nil || FindingsOf(outcomes)[2].Cores != 0 {
		t.Errorf("cores without a profile: %+v, %v", outcomes, err)
	}
}

// One service is fixed, one stops being collected and one is not enough to tell.
func TestReportAfterAFix(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		for _, s := range []string{"fixed", "stopped", "idle", "same"} {
			e.send(t, e.message(t, s+"-1", s, collected))
		}
		runFor(t, e.worker(), time.Minute)
		later := collected.Add(20 * time.Minute)
		clean := profiletest.CPU(profiletest.S(400, "main.work", "main.main"))
		few := profiletest.CPU(profiletest.S(2, "main.work", "main.main"))
		e.send(t,
			store.Collected{ID: "fixed-2", Service: "fixed", CPU: e.put(t, clean), CollectedAt: later},
			store.Collected{ID: "idle-2", Service: "idle", CPU: e.put(t, few), CollectedAt: later},
			e.message(t, "same-2", "same", later))
		runFor(t, e.worker(), time.Minute)

		records := e.records(t)
		checks, err := fleet.LoadChecks(t.Context(), e.findings, records)
		if err != nil {
			t.Fatal(err)
		}
		services := func(list []fleet.Gone) (names []string) {
			for _, g := range list {
				if g.Rule == finding.RuleRegexHot {
					names = append(names, g.Service)
				}
			}
			slices.Sort(names)
			return slices.Compact(names)
		}
		report := fleet.NewAt(records, checks, later.Add(50*time.Minute))
		if got := services(report.Fixed); !slices.Equal(got, []string{"fixed"}) {
			t.Errorf("fixed %v", got)
		}
		if got := services(report.NotSeen); !slices.Equal(got, []string{"idle", "stopped"}) {
			t.Errorf("not seen %v", got)
		}
		if len(report.SamePattern) != 1 || !slices.Equal(report.SamePattern[0].Services, []string{"same"}) {
			t.Errorf("current %+v", report.SamePattern)
		}
	})
}

// uncheckable fails to save the checks once.
type uncheckable struct {
	store.Findings
	failed atomic.Bool
}

func (u *uncheckable) SaveChecks(ctx context.Context, c store.Collected, r []finding.RuleID) error {
	if !u.failed.Swap(true) {
		return errors.New("busy")
	}
	return u.Findings.SaveChecks(ctx, c, r)
}

func TestChecksAreSavedOnTheNextAttempt(t *testing.T) {
	bubble(t, func(t *testing.T) {
		e := newEnv(t)
		e.findings = &uncheckable{Findings: e.findings}
		e.send(t, e.message(t, "1", "a", collected))
		runFor(t, e.worker(), time.Hour)
		checks, err := e.findings.Checks(t.Context(), "a")
		if err != nil || !checks[finding.RuleRegexHot].Equal(collected) || len(e.dead(t)) != 0 {
			t.Errorf("checks %v, dead letters %v, error %v", checks, e.dead(t), err)
		}
	})
}
