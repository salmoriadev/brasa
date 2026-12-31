package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/verify"
)

// TestFindings runs the tests of store.Findings. Each one calls setup, which
// returns an empty store that reads the time from now.
func TestFindings(t *testing.T, setup func(t *testing.T, now func() time.Time) store.Findings) {
	for name, test := range map[string]func(*testing.T, store.Findings, *Clock){
		"saves a collection":           savesCollection,
		"repeated collection":          repeatedCollection,
		"concurrent repetition":        concurrentRepetition,
		"older collection":             olderCollection,
		"groups services":              groupsServices,
		"same finding twice":           sameFindingTwice,
		"invalid collection":           invalidCollection,
		"lists by state":               listsByState,
		"acquires once":                acquiresOnce,
		"takes over an expired lease":  takesOver,
		"renews a lease":               renews,
		"goes through the states":      goesThroughStates,
		"retries a failure":            retriesFailure,
		"one winner of a transition":   oneTransition,
		"refuses a wrong transition":   wrongTransition,
		"keeps the state when seen":    keepsState,
		"remembers the checks":         remembersChecks,
		"unknown finding":              unknownFinding,
		"attempts are ordered":         ordersAttempts,
		"refused move saves nothing":   refusedMove,
		"invalid lease arguments":      invalidLease,
		"does not share memory":        doesNotShare,
		"names with separators":        separators,
		"concurrent services and work": servicesWhileWorking,
	} {
		t.Run(name, func(t *testing.T) {
			clock := NewClock()
			test(t, setup(t, clock.Now), clock)
		})
	}
}

const ttl = time.Minute

// Collection is a valid message of a service, for tests of implementations.
func Collection(id, service string, at time.Time) store.Collected {
	return store.Collected{ID: id, Service: service, Module: "example.com/" + service, CPU: "c1", CollectedAt: at}
}

// Finding is a valid finding, for tests of implementations.
func Finding(fingerprint, service string) finding.Finding {
	return finding.Finding{
		Rule: finding.RuleRegexHot, Service: service, Module: "example.com/shared",
		Function: "example.com/shared.Parse", File: "parse.go", Line: 12,
		Stack: []string{"regexp.Compile", "example.com/shared.Parse"}, Fingerprint: fingerprint,
		Resource: finding.ResourceCPU, Share: 0.25, Samples: 100,
	}
}

func record(t *testing.T, s store.Findings, c store.Collected, findings ...finding.Finding) {
	t.Helper()
	ok, err := s.Record(context.Background(), c, findings)
	noError(t, err)
	equal(t, ok, true)
}

func get(t *testing.T, s store.Findings, fingerprint string) store.Record {
	t.Helper()
	r, err := s.Get(context.Background(), fingerprint)
	noError(t, err)
	return r
}

func acquire(t *testing.T, s store.Findings, fingerprint string) store.Lease {
	t.Helper()
	l, err := s.Acquire(context.Background(), fingerprint, "w1", ttl)
	noError(t, err)
	return l
}

func move(t *testing.T, s store.Findings, l store.Lease, to store.State, a *store.Attempt) store.Lease {
	t.Helper()
	l, err := s.Move(context.Background(), l, to, a)
	noError(t, err)
	equal(t, l.State, to)
	return l
}

func fingerprints(records []store.Record, err error) ([]string, error) {
	list := []string{}
	for _, r := range records {
		list = append(list, r.Fingerprint)
	}
	return list, err
}

func savesCollection(t *testing.T, s store.Findings, _ *Clock) {
	a, b := Finding("aa", "checkout"), Finding("bb", "checkout")
	b.Rule, b.Stack, b.Function = finding.RuleGCPressure, nil, ""
	// The zone does not matter, only the moment.
	at := Start.In(time.FixedZone("BRT", -3*60*60))
	record(t, s, Collection("c1", "checkout", at), b, a)
	want := []store.Record{
		{Fingerprint: "aa", Rule: a.Rule, State: store.StateOpen,
			Occurrences: []store.Occurrence{{Finding: a, FirstSeen: Start, LastSeen: Start}}},
		{Fingerprint: "bb", Rule: b.Rule, State: store.StateOpen,
			Occurrences: []store.Occurrence{{Finding: b, FirstSeen: Start, LastSeen: Start}}},
	}
	equal(t, get(t, s, "aa"), want[0])
	eventually(t, want, func() ([]store.Record, error) { return s.ByService(context.Background(), "checkout") })
	eventually(t, []string{}, func() ([]string, error) {
		return fingerprints(s.ByService(context.Background(), "check"))
	})
}

func repeatedCollection(t *testing.T, s store.Findings, clock *Clock) {
	c := Collection("c1", "checkout", Start)
	record(t, s, c, Finding("aa", "checkout"))
	before := get(t, s, "aa")
	clock.Advance(time.Hour)
	for range 3 {
		ok, err := s.Record(context.Background(), c, []finding.Finding{Finding("aa", "checkout")})
		noError(t, err)
		equal(t, ok, false)
	}
	equal(t, get(t, s, "aa"), before)
	// A collection with nothing in it is also remembered.
	empty := Collection("c2", "checkout", Start)
	record(t, s, empty)
	ok, err := s.Record(context.Background(), empty, nil)
	noError(t, err)
	equal(t, ok, false)
}

func concurrentRepetition(t *testing.T, s store.Findings, _ *Clock) {
	lost := errors.New("not recorded")
	errs := race(12, func(int) error {
		ok, err := s.Record(context.Background(), Collection("c1", "checkout", Start),
			[]finding.Finding{Finding("aa", "checkout"), Finding("bb", "checkout")})
		if err == nil && !ok {
			return lost
		}
		return err
	})
	oneWinner(t, errs, lost)
	equal(t, len(get(t, s, "aa").Occurrences), 1)
	equal(t, len(get(t, s, "bb").Occurrences), 1)
}

func olderCollection(t *testing.T, s store.Findings, _ *Clock) {
	seen := func(share float64) finding.Finding {
		f := Finding("aa", "checkout")
		f.Share = share
		return f
	}
	check := func(share float64, first, last time.Time) {
		t.Helper()
		equal(t, get(t, s, "aa").Occurrences, []store.Occurrence{{Finding: seen(share), FirstSeen: first, LastSeen: last}})
	}
	record(t, s, Collection("c3", "checkout", Start), seen(0.3))
	record(t, s, Collection("c5", "checkout", Start.Add(2*time.Hour)), seen(0.5))
	check(0.5, Start, Start.Add(2*time.Hour))
	// In the middle: nothing to change.
	record(t, s, Collection("c4", "checkout", Start.Add(time.Hour)), seen(0.4))
	check(0.5, Start, Start.Add(2*time.Hour))
	// Before everything: only the first time changes.
	record(t, s, Collection("c1", "checkout", Start.Add(-time.Hour)), seen(0.1))
	check(0.5, Start.Add(-time.Hour), Start.Add(2*time.Hour))
	// At the same time: the first one to arrive stays.
	record(t, s, Collection("c5b", "checkout", Start.Add(2*time.Hour)), seen(0.9))
	check(0.5, Start.Add(-time.Hour), Start.Add(2*time.Hour))
	// One nanosecond is enough to be newer.
	record(t, s, Collection("c6", "checkout", Start.Add(2*time.Hour+1)), seen(0.6))
	check(0.6, Start.Add(-time.Hour), Start.Add(2*time.Hour+1))
}

func groupsServices(t *testing.T, s store.Findings, _ *Clock) {
	services := []string{"shipping", "checkout", "billing", "invoices", "search"}
	for _, service := range services {
		record(t, s, Collection("c-"+service, service, Start), Finding("aa", service), Finding("only-"+service, service))
	}
	var got []string
	for _, o := range get(t, s, "aa").Occurrences {
		got = append(got, o.Finding.Service)
	}
	equal(t, got, []string{"billing", "checkout", "invoices", "search", "shipping"})
	eventually(t, []string{"aa", "only-billing"}, func() ([]string, error) {
		return fingerprints(s.ByService(context.Background(), "billing"))
	})
}

func sameFindingTwice(t *testing.T, s store.Findings, _ *Clock) {
	small, large := Finding("aa", "checkout"), Finding("aa", "checkout")
	large.Share, large.Line = 0.5, 99
	record(t, s, Collection("c1", "checkout", Start), small, large, small)
	equal(t, get(t, s, "aa").Occurrences, []store.Occurrence{{Finding: large, FirstSeen: Start, LastSeen: Start}})
}

func invalidCollection(t *testing.T, s store.Findings, _ *Clock) {
	huge := Finding("aa", "checkout")
	huge.Stack = []string{strings.Repeat("x", store.MaxEntryBytes)}
	for name, test := range map[string]struct {
		c store.Collected
		f finding.Finding
	}{
		"no collection":  {Collection("", "checkout", Start), Finding("aa", "checkout")},
		"no service":     {Collection("c1", "", Start), Finding("aa", "")},
		"long service":   {Collection("c1", strings.Repeat("x", 600), Start), Finding("aa", strings.Repeat("x", 600))},
		"no time":        {Collection("c1", "checkout", time.Time{}), Finding("aa", "checkout")},
		"no fingerprint": {Collection("c1", "checkout", Start), Finding("", "checkout")},
		"other service":  {Collection("c1", "checkout", Start), Finding("aa", "billing")},
		"huge finding":   {Collection("c1", "checkout", Start), huge},
	} {
		// The valid finding must not be saved either.
		if ok, err := s.Record(context.Background(), test.c, []finding.Finding{Finding("00", "checkout"), test.f}); err == nil || ok {
			t.Errorf("%s: got %t and no error", name, ok)
		}
	}
	_, err := s.Get(context.Background(), "00")
	wantError(t, err, store.ErrNotFound)
}

func listsByState(t *testing.T, s store.Findings, _ *Clock) {
	var all []finding.Finding
	var names []string
	for i := range 30 {
		names = append(names, fmt.Sprintf("f%02d", i))
		all = append(all, Finding(names[i], "checkout"))
	}
	record(t, s, Collection("c1", "checkout", Start), all...)
	list := func(state store.State, limit int) func() ([]string, error) {
		return func() ([]string, error) { return fingerprints(s.ByState(context.Background(), state, limit)) }
	}
	eventually(t, names, list(store.StateOpen, 100))
	eventually(t, names[:7], list(store.StateOpen, 7))
	eventually(t, []string{}, list(store.StateOpen, 0))
	eventually(t, []string{}, list(store.StateProposing, 100))
	acquire(t, s, names[3])
	move(t, s, acquire(t, s, names[5]), store.StateRejected, nil)
	eventually(t, []string{names[3]}, list(store.StateProposing, 100))
	eventually(t, []string{names[5]}, list(store.StateRejected, 100))
	eventually(t, []string{names[0], names[1], names[2], names[4], names[6]}, list(store.StateOpen, 5))
}

func acquiresOnce(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	leases := make([]store.Lease, 12)
	errs := race(len(leases), func(i int) (err error) {
		leases[i], err = s.Acquire(context.Background(), "aa", fmt.Sprint("w", i), ttl)
		return err
	})
	oneWinner(t, errs, store.ErrConflict)
	for i, err := range errs {
		if err != nil {
			continue
		}
		l := leases[i]
		if l.Token == "" {
			t.Fatal("lease without a token")
		}
		equal(t, l, store.Lease{Fingerprint: "aa", Owner: fmt.Sprint("w", i), State: store.StateProposing,
			Token: l.Token, ExpiresAt: Start.Add(ttl)})
		// The winner is the one that can work.
		move(t, s, l, store.StateVerifying, nil)
	}
}

func takesOver(t *testing.T, s store.Findings, clock *Clock) {
	ctx := context.Background()
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	old := move(t, s, acquire(t, s, "aa"), store.StateVerifying, nil)
	clock.Advance(ttl - 1)
	_, err := s.Acquire(ctx, "aa", "w2", ttl)
	wantError(t, err, store.ErrConflict)
	clock.Advance(1)
	// Expired, and nobody took it yet: the owner is already late.
	_, err = s.Renew(ctx, old, ttl)
	wantError(t, err, store.ErrLeaseLost)
	_, err = s.Move(ctx, old, store.StatePROpen, nil)
	wantError(t, err, store.ErrLeaseLost)

	leases := make([]store.Lease, 8)
	errs := race(len(leases), func(i int) (err error) {
		leases[i], err = s.Acquire(ctx, "aa", "w2", ttl)
		return err
	})
	oneWinner(t, errs, store.ErrConflict)
	equal(t, get(t, s, "aa").State, store.StateProposing)
	// The old owner comes back, even with the same name as the new one.
	old.Owner = "w2"
	_, err = s.Renew(ctx, old, ttl)
	wantError(t, err, store.ErrLeaseLost)
	_, err = s.Move(ctx, old, store.StatePROpen, &store.Attempt{ID: "late", At: Start})
	wantError(t, err, store.ErrLeaseLost)
	for i, err := range errs {
		if err != nil {
			continue
		}
		if leases[i].Token == old.Token {
			t.Fatal("the token did not change")
		}
		move(t, s, leases[i], store.StateVerifying, nil)
	}
	equal(t, len(get(t, s, "aa").Attempts), 0)
}

func renews(t *testing.T, s store.Findings, clock *Clock) {
	ctx := context.Background()
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	first := acquire(t, s, "aa")
	clock.Advance(ttl / 2)
	l, err := s.Renew(ctx, first, ttl)
	noError(t, err)
	equal(t, l.ExpiresAt, Start.Add(ttl/2+ttl))
	equal(t, l.Token, first.Token)
	clock.Advance(ttl / 2)
	// The first term is over, the renewed one is not.
	_, err = s.Acquire(ctx, "aa", "w2", ttl)
	wantError(t, err, store.ErrConflict)
	l = move(t, s, l, store.StateVerifying, nil)
	equal(t, l.ExpiresAt, Start.Add(ttl/2+ttl))
	l, err = s.Renew(ctx, l, ttl)
	noError(t, err)
	l = move(t, s, l, store.StateRejected, nil)
	_, err = s.Renew(ctx, l, ttl)
	wantError(t, err, store.ErrLeaseLost)
}

func goesThroughStates(t *testing.T, s store.Findings, _ *Clock) {
	ctx := context.Background()
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	a := store.Attempt{ID: "a1", Author: verify.AuthorAI, At: Start}
	l := move(t, s, acquire(t, s, "aa"), store.StateVerifying, &a)
	equal(t, get(t, s, "aa").Attempts, []store.Attempt{a})
	// The fate of the same attempt.
	a.Reason, a.Detail, a.PullURL = verify.ReasonAccepted, "10% faster", "https://example.com/pull/1"
	working := l
	l = move(t, s, l, store.StatePROpen, &a)
	equal(t, l.Token, "")
	equal(t, l.ExpiresAt, time.Time{})
	r := get(t, s, "aa")
	equal(t, r.State, store.StatePROpen)
	equal(t, r.Attempts, []store.Attempt{a})
	// The work is over, also for a copy of the lease.
	_, err := s.Move(ctx, working, store.StateRejected, nil)
	wantError(t, err, store.ErrLeaseLost)
	_, err = s.Acquire(ctx, "aa", "w1", ttl)
	wantError(t, err, store.ErrConflict)
}

func retriesFailure(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	first := acquire(t, s, "aa")
	move(t, s, first, store.StateFailed, &store.Attempt{ID: "a1", Author: verify.AuthorFixed, At: Start})
	second := acquire(t, s, "aa")
	if second.Token == first.Token {
		t.Fatal("the token did not change")
	}
	_, err := s.Move(context.Background(), first, store.StateVerifying, nil)
	wantError(t, err, store.ErrLeaseLost)
	move(t, s, second, store.StateVerifying, nil)
}

func oneTransition(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	l := move(t, s, acquire(t, s, "aa"), store.StateVerifying, nil)
	targets := []store.State{store.StatePROpen, store.StateRejected, store.StateFailed}
	errs := race(12, func(i int) error {
		_, err := s.Move(context.Background(), l, targets[i%len(targets)],
			&store.Attempt{ID: fmt.Sprint("a", i), At: Start})
		return err
	})
	oneWinner(t, errs, store.ErrConflict, store.ErrLeaseLost)
	r := get(t, s, "aa")
	equal(t, len(r.Attempts), 1)
	for i, err := range errs {
		if err == nil {
			equal(t, r.State, targets[i%len(targets)])
			equal(t, r.Attempts[0].ID, fmt.Sprint("a", i))
		}
	}
}

func wrongTransition(t *testing.T, s store.Findings, _ *Clock) {
	ctx := context.Background()
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	l := acquire(t, s, "aa")
	_, err := s.Move(ctx, l, store.StatePROpen, nil)
	wantError(t, err, store.ErrConflict)
	moved := move(t, s, l, store.StateVerifying, nil)
	// The same lease, from before the move.
	_, err = s.Move(ctx, l, store.StateVerifying, nil)
	wantError(t, err, store.ErrConflict)
	// A lease that lies about the state.
	moved.State = store.StateProposing
	_, err = s.Move(ctx, moved, store.StateFailed, nil)
	wantError(t, err, store.ErrConflict)
	equal(t, get(t, s, "aa").State, store.StateVerifying)
}

func keepsState(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	l := acquire(t, s, "aa")
	record(t, s, Collection("c2", "billing", Start.Add(time.Hour)), Finding("aa", "billing"))
	r := get(t, s, "aa")
	equal(t, r.State, store.StateProposing)
	equal(t, len(r.Occurrences), 2)
	move(t, s, l, store.StateRejected, nil)
	record(t, s, Collection("c3", "checkout", Start.Add(2*time.Hour)), Finding("aa", "checkout"))
	equal(t, get(t, s, "aa").State, store.StateRejected)
}

func unknownFinding(t *testing.T, s store.Findings, _ *Clock) {
	ctx := context.Background()
	for _, fingerprint := range []string{"", "nope"} {
		_, err := s.Get(ctx, fingerprint)
		wantError(t, err, store.ErrNotFound)
		_, err = s.Acquire(ctx, fingerprint, "w1", ttl)
		wantError(t, err, store.ErrNotFound)
		l := store.Lease{Fingerprint: fingerprint, Owner: "w1", State: store.StateProposing, Token: "x", ExpiresAt: Start.Add(ttl)}
		_, err = s.Renew(ctx, l, ttl)
		wantError(t, err, store.ErrNotFound)
		_, err = s.Move(ctx, l, store.StateFailed, nil)
		wantError(t, err, store.ErrNotFound)
		// Nothing was created by trying.
		_, err = s.Get(ctx, fingerprint)
		wantError(t, err, store.ErrNotFound)
	}
}

func ordersAttempts(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	for i, id := range []string{"z", "a", "m"} {
		l := acquire(t, s, "aa")
		move(t, s, l, store.StateFailed, &store.Attempt{ID: id, At: Start.Add(time.Duration(i) * time.Second)})
	}
	var got []string
	for _, a := range get(t, s, "aa").Attempts {
		got = append(got, a.ID)
	}
	equal(t, got, []string{"z", "a", "m"})
}

func refusedMove(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	l := acquire(t, s, "aa")
	forged := l
	forged.Token = "guess"
	_, err := s.Move(context.Background(), forged, store.StateFailed, &store.Attempt{ID: "a1", At: Start})
	wantError(t, err, store.ErrLeaseLost)
	r := get(t, s, "aa")
	equal(t, r.State, store.StateProposing)
	equal(t, len(r.Attempts), 0)
	for name, a := range map[string]store.Attempt{
		"no identifier": {At: Start},
		"no time":       {ID: "a1"},
		"huge":          {ID: "a1", At: Start, Detail: strings.Repeat("x", store.MaxEntryBytes)},
	} {
		if _, err := s.Move(context.Background(), l, store.StateFailed, &a); err == nil {
			t.Errorf("%s: the attempt was accepted", name)
		}
	}
	move(t, s, l, store.StateFailed, nil)
}

func invalidLease(t *testing.T, s store.Findings, _ *Clock) {
	ctx := context.Background()
	record(t, s, Collection("c1", "checkout", Start), Finding("aa", "checkout"))
	if _, err := s.Acquire(ctx, "aa", "", ttl); err == nil {
		t.Error("a lease without an owner was accepted")
	}
	if _, err := s.Acquire(ctx, "aa", "w1", 0); err == nil {
		t.Error("a lease without time was accepted")
	}
	// No lease was ever given, so an empty token opens nothing.
	_, err := s.Move(ctx, store.Lease{Fingerprint: "aa", State: store.StateProposing}, store.StateFailed, nil)
	wantError(t, err, store.ErrLeaseLost)
	l := acquire(t, s, "aa")
	if _, err := s.Renew(ctx, l, -ttl); err == nil {
		t.Error("a renewal without time was accepted")
	}
	_, err = s.Get(canceled(), "aa")
	wantError(t, err, context.Canceled)
}

func doesNotShare(t *testing.T, s store.Findings, _ *Clock) {
	f := Finding("aa", "checkout")
	record(t, s, Collection("c1", "checkout", Start), f)
	f.Stack[0] = "changed by the caller"
	r := get(t, s, "aa")
	r.Occurrences[0].Finding.Stack[1] = "changed by the reader"
	equal(t, get(t, s, "aa").Occurrences[0].Finding, Finding("aa", "checkout"))
}

func separators(t *testing.T, s store.Findings, _ *Clock) {
	names := []string{"a", "a#b", "a#", "META", "SERVICE#a", "STATE#open#0", "ação"}
	for i, name := range names {
		record(t, s, Collection(fmt.Sprint("#", i), name, Start), Finding(name, name))
	}
	for _, name := range names {
		equal(t, len(get(t, s, name).Occurrences), 1)
		eventually(t, []string{name}, func() ([]string, error) {
			return fingerprints(s.ByService(context.Background(), name))
		})
	}
}

// servicesWhileWorking has the whole fleet reporting the same finding while its
// owner works on it.
func servicesWhileWorking(t *testing.T, s store.Findings, _ *Clock) {
	record(t, s, Collection("c", "checkout", Start), Finding("aa", "checkout"))
	const n = 12
	for _, err := range race(n+1, func(i int) error {
		if i == n {
			l, err := s.Acquire(context.Background(), "aa", "w1", ttl)
			if err != nil {
				return err
			}
			_, err = s.Move(context.Background(), l, store.StateVerifying, nil)
			return err
		}
		service := fmt.Sprintf("s%02d", i)
		_, err := s.Record(context.Background(), Collection("c-"+service, service, Start),
			[]finding.Finding{Finding("aa", service)})
		return err
	}) {
		noError(t, err)
	}
	r := get(t, s, "aa")
	equal(t, r.State, store.StateVerifying)
	equal(t, len(r.Occurrences), n+1)
}

func remembersChecks(t *testing.T, s store.Findings, _ *Clock) {
	ctx := context.Background()
	checks := func(service string) map[finding.RuleID]time.Time {
		t.Helper()
		got, err := s.Checks(ctx, service)
		noError(t, err)
		return got
	}
	save := func(at time.Time, rules ...finding.RuleID) {
		t.Helper()
		// The same call again changes nothing.
		for range 2 {
			noError(t, s.SaveChecks(ctx, Collection("c"+at.String(), "checkout", at), rules))
		}
	}
	equal(t, len(checks("checkout")), 0)
	later, latest := Start.Add(time.Hour), Start.Add(2*time.Hour)
	save(later, finding.RuleRegexHot, finding.RuleGCPressure, finding.RuleRegexHot)
	want := map[finding.RuleID]time.Time{finding.RuleRegexHot: later, finding.RuleGCPressure: later}
	equal(t, checks("checkout"), want)
	save(latest, finding.RuleRegexHot)
	save(latest)
	want[finding.RuleRegexHot] = latest
	equal(t, checks("checkout"), want)
	// Out of order: news for one rule, old for another.
	save(later.Add(time.Minute), finding.RuleRegexHot, finding.RuleGCPressure, finding.RuleConcatLoop)
	want[finding.RuleGCPressure], want[finding.RuleConcatLoop] = later.Add(time.Minute), later.Add(time.Minute)
	equal(t, checks("checkout"), want)
	equal(t, len(checks("check")), 0)
	// It is not a finding.
	records, err := s.ByService(ctx, "checkout")
	noError(t, err)
	equal(t, len(records), 0)
	for _, rule := range []finding.RuleID{"", "a_b", "A", "a = b"} {
		if err := s.SaveChecks(ctx, Collection("c", "checkout", Start), []finding.RuleID{rule}); err == nil {
			t.Errorf("the rule %q was accepted", rule)
		}
	}
	if err := s.SaveChecks(ctx, Collection("c", "", Start), nil); err == nil {
		t.Error("a collection without a service was accepted")
	}
}
