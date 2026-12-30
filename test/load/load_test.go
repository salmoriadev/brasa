package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/store"
)

func small(t *testing.T) config {
	return config{
		root: filepath.Join("..", ".."), storage: t.TempDir(),
		services: 8, rounds: 1, collecting: 4, workers: 2, concurrency: 1,
		visibility: 500 * time.Millisecond, log: slog.New(slog.DiscardHandler),
		// Long, because a slow machine must not look like a loss.
		quiet: 20 * time.Second,
	}
}

func result(t *testing.T, c config) (report, *counter) {
	t.Helper()
	r, count, err := simulate(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return r, count
}

// The collector and the workers stop in the middle of the load, and nothing is
// lost or duplicated.
func TestNothingIsLostWhenPartsStop(t *testing.T) {
	t.Parallel()
	c := small(t)
	c.services, c.rounds, c.collectorStops, c.workers, c.concurrency, c.workerStops = 40, 2, 1, 3, 2, 6
	r, count := result(t, c)
	if !r.OK() {
		t.Errorf("report %+v", r)
	}
	// Without these, the test would prove nothing.
	if r.CollectorStops != 1 || r.Complete != 2 || r.Cut != 1 || r.NotCollected == 0 {
		t.Errorf("the collector was not stopped in the middle: %+v", r)
	}
	for _, kind := range stopKinds {
		if r.WorkerStops[kind.String()] != 2 {
			t.Errorf("worker stops %v", r.WorkerStops)
		}
	}
	if r.Totals.Again < 2 || r.Totals.Repeated < 1 {
		t.Errorf("no message came back after a worker was cut off: %+v", r.Totals)
	}
	// 10 services of each model, with 2, 2, 1 and 0 findings.
	if r.Expected != 80+40-r.NotCollected || r.StoredExpected != 50 || r.Stored != 50 {
		t.Errorf("report %+v", r)
	}

	var details bytes.Buffer
	if err := count.writeDetails(&details); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&details).ReadAll()
	if err != nil || len(rows) != 1+3*40 {
		t.Errorf("%d rows, %v", len(rows), err)
	}
}

// faultyQueue does something wrong with the message of one service and says that
// all went well.
type faultyQueue struct {
	store.Queue
	copies int
}

func (q faultyQueue) Send(ctx context.Context, m store.Collected) error {
	copies := 1
	if m.Service == serviceName(0) {
		copies = q.copies
	}
	for range copies {
		if err := q.Queue.Send(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

type faultyFindings struct {
	store.Findings
	record func(s store.Findings, m store.Collected, found []finding.Finding) (bool, error)
}

func (f faultyFindings) Record(ctx context.Context, m store.Collected, found []finding.Finding) (bool, error) {
	if m.Service == serviceName(0) {
		return f.record(f.Findings, m, found)
	}
	return f.Findings.Record(ctx, m, found)
}

// Each fault is caused on purpose in simulated-00000, which has two findings. The
// counter must notice it, and nothing else.
func TestCounterDetects(t *testing.T) {
	t.Parallel()
	type wrong struct {
		notSent, notProcessed, sentTwice, recordedTwice, dead, wrongFindings, missing, extra int
		losses, duplicates                                                                   int
		timedOut                                                                             bool
	}
	copies := func(n int) func(store.Queue) store.Queue {
		return func(q store.Queue) store.Queue { return faultyQueue{q, n} }
	}
	record := func(f func(store.Findings, store.Collected, []finding.Finding) (bool, error)) func(store.Findings) store.Findings {
		return func(s store.Findings) store.Findings { return faultyFindings{s, f} }
	}
	for name, tt := range map[string]struct {
		queue    func(store.Queue) store.Queue
		findings func(store.Findings) store.Findings
		want     wrong
	}{
		"no fault":         {want: wrong{}},
		"a lost message":   {queue: copies(0), want: wrong{notProcessed: 1, missing: 2, losses: 3, timedOut: true}},
		"a second message": {queue: copies(2), want: wrong{sentTwice: 1, duplicates: 1}},
		"a collection recorded twice": {
			queue: copies(2),
			findings: record(func(s store.Findings, m store.Collected, found []finding.Finding) (bool, error) {
				_, err := s.Record(context.Background(), m, found)
				return true, err
			}),
			want: wrong{sentTwice: 1, recordedTwice: 1, duplicates: 2},
		},
		"findings that were not stored": {
			findings: record(func(store.Findings, store.Collected, []finding.Finding) (bool, error) { return true, nil }),
			want:     wrong{missing: 2, losses: 2},
		},
		"a dead letter": {
			findings: record(func(store.Findings, store.Collected, []finding.Finding) (bool, error) { panic("broken on purpose") }),
			want:     wrong{dead: 1, missing: 2, losses: 2},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := small(t)
			c.visibility = 2 * time.Second // nor may a message come back while it is handled
			c.breakQueue, c.breakFindings = tt.queue, tt.findings
			r, _ := result(t, c)
			got := wrong{
				r.NotSent, r.NotProcessed, r.SentTwice, r.RecordedTwice, r.DeadLetters, r.WrongFindings, r.StoredMissing, r.StoredExtra,
				r.Losses(), r.Duplicates(), r.TimedOut,
			}
			if got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			if r.OK() != (tt.want == wrong{}) {
				t.Errorf("OK is %v", r.OK())
			}
			var text bytes.Buffer
			if err := r.write(&text); err != nil || !strings.HasPrefix(text.String(), "simulated services ") {
				t.Errorf("text %q, %v", text.String(), err)
			}
		})
	}
}

// A collector that skips a service sends nothing to compare with, so only the
// services know about it.
func TestCounterDetectsWhatWasNeverSent(t *testing.T) {
	want := []expected{{rule: finding.RuleGCPressure}}
	c := newCounter(2, func(int) []expected { return want })
	c.begin(0)
	c.complete(0)
	var r report
	c.judge(&r, nil)
	if r.NotSent != 2 || r.Losses() != 2 || r.Expected != 2 || r.OK() {
		t.Errorf("report %+v", r)
	}
}

func TestDifferences(t *testing.T) {
	want := []expected{{finding.RuleRegexHot, "f"}, {finding.RuleGCPressure, ""}}
	regex := finding.Finding{Rule: finding.RuleRegexHot, Function: "f"}
	other := finding.Finding{Rule: finding.RuleRegexHot, Function: "g"}
	gc := finding.Finding{Rule: finding.RuleGCPressure}
	for _, tt := range []struct {
		found []finding.Finding
		want  int
	}{
		{[]finding.Finding{gc, regex}, 0},
		{[]finding.Finding{regex}, 1},
		{[]finding.Finding{regex, gc, gc}, 1},
		{[]finding.Finding{other, gc}, 2},
		{nil, 2},
	} {
		if got := differences(want, tt.found); got != tt.want {
			t.Errorf("%v: %d differences, want %d", tt.found, got, tt.want)
		}
	}
}

func TestMarkKeepsTheProfile(t *testing.T) {
	models, err := loadModels(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		for _, file := range [][]byte{m.cpu, m.heap} {
			marked, err := mark(file, "simulated 1 2 heap")
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(marked, file) {
				t.Error("the file did not change")
			}
			original, err := profile.Read(bytes.NewReader(file), profile.DefaultLimits())
			if err != nil {
				t.Fatal(err)
			}
			got, err := profile.Read(bytes.NewReader(marked), profile.DefaultLimits())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, original) {
				t.Errorf("the profile of %s changed", m.name)
			}
		}
	}
	if _, err := mark([]byte("not gzip at all"), "x"); err == nil {
		t.Error("a file that is not gzip was accepted")
	}
}

func TestInterrupted(t *testing.T) {
	t.Parallel()
	c := small(t)
	c.hold = time.Second
	c.services = 1000
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, _, err := simulate(ctx, c); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v", err)
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	details := filepath.Join(t.TempDir(), "details.csv")
	var out bytes.Buffer
	if err := run(t.Context(), []string{"-root", root, "-services=4", "-rounds=1", "-collector-stops=0", "-worker-stops=0", "-details", details}, &out, io.Discard); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if data, err := os.ReadFile(details); err != nil || !strings.Contains(string(data), "simulated-00003") {
		t.Errorf("details %q, %v", data, err)
	}
	for _, args := range [][]string{
		{"extra"}, {"-services=0"}, {"-rounds=0"}, {"-collector-stops=9"}, {"-workers=0"}, {"-worker-stops=-1"},
		{"-cpu-time=1500ms"}, {"-quiet=1s"}, {"-root", t.TempDir()},
	} {
		if err := run(t.Context(), append([]string{"-root", root}, args...), io.Discard, io.Discard); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestEmulatorFlagsRequireBothEndpoints(t *testing.T) {
	for _, args := range [][]string{
		{"-moto-endpoint=http://127.0.0.1:1"},
		{"-dynamodb-endpoint=http://127.0.0.1:1"},
		{"-moto-endpoint=", "-dynamodb-endpoint="},
	} {
		if err := run(t.Context(), args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "both -moto-endpoint") {
			t.Errorf("args %v: %v", args, err)
		}
	}
}
