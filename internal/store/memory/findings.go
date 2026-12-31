package memory

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// Findings is a store.Findings for one process.
type Findings struct {
	now func() time.Time

	mu          sync.Mutex
	collections map[string]bool
	entries     map[string]*entry
	checks      map[string]map[finding.RuleID]time.Time
}

var _ store.Findings = (*Findings)(nil)

type entry struct {
	rule        finding.RuleID
	occurrences map[string]store.Occurrence
	attempts    map[string]store.Attempt
	holding     store.Holding
}

// NewFindings creates an empty store that reads the time from now.
func NewFindings(now func() time.Time) *Findings {
	return &Findings{now: now, collections: map[string]bool{}, entries: map[string]*entry{}, checks: map[string]map[finding.RuleID]time.Time{}}
}

// Record implements store.Findings.
func (s *Findings) Record(ctx context.Context, c store.Collected, findings []finding.Finding) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	findings, err := store.CheckCollection(c, findings)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.collections[c.ID] {
		return false, nil
	}
	at := c.CollectedAt.Round(0).UTC()
	for _, f := range findings {
		e := s.entries[f.Fingerprint]
		if e == nil {
			e = &entry{
				rule:        f.Rule,
				occurrences: map[string]store.Occurrence{},
				attempts:    map[string]store.Attempt{},
				holding:     store.Holding{State: store.StateOpen},
			}
			s.entries[f.Fingerprint] = e
		}
		o, seen := e.occurrences[c.Service]
		if !seen || at.Before(o.FirstSeen) {
			o.FirstSeen = at
		}
		if !seen || at.After(o.LastSeen) {
			o.LastSeen = at
			o.Finding = clone(f)
		}
		e.occurrences[c.Service] = o
	}
	s.collections[c.ID] = true
	return true, nil
}

// Get implements store.Findings.
func (s *Findings) Get(ctx context.Context, fingerprint string) (store.Record, error) {
	if err := ctx.Err(); err != nil {
		return store.Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.find(fingerprint)
	if err != nil {
		return store.Record{}, err
	}
	return e.record(fingerprint), nil
}

// SaveChecks implements store.Findings.
func (s *Findings) SaveChecks(ctx context.Context, c store.Collected, rules []finding.RuleID) error {
	if err := errors.Join(ctx.Err(), store.CheckRules(c, rules)); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	checks := s.checks[c.Service]
	if checks == nil {
		checks = map[finding.RuleID]time.Time{}
		s.checks[c.Service] = checks
	}
	at := c.CollectedAt.Round(0).UTC()
	for _, rule := range rules {
		if at.After(checks[rule]) {
			checks[rule] = at
		}
	}
	return nil
}

// Checks implements store.Findings.
func (s *Findings) Checks(ctx context.Context, service string) (map[finding.RuleID]time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	checks := map[finding.RuleID]time.Time{}
	maps.Copy(checks, s.checks[service])
	return checks, nil
}

// ByService implements store.Findings.
func (s *Findings) ByService(ctx context.Context, service string) ([]store.Record, error) {
	return s.list(ctx, func(e *entry) bool {
		_, ok := e.occurrences[service]
		return ok
	})
}

// ByState implements store.Findings.
func (s *Findings) ByState(ctx context.Context, state store.State, limit int) ([]store.Record, error) {
	records, err := s.list(ctx, func(e *entry) bool { return e.holding.State == state })
	return records[:min(max(limit, 0), len(records))], err
}

func (s *Findings) list(ctx context.Context, keep func(*entry) bool) ([]store.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var records []store.Record
	for _, fingerprint := range slices.Sorted(maps.Keys(s.entries)) {
		if e := s.entries[fingerprint]; keep(e) {
			records = append(records, e.record(fingerprint))
		}
	}
	return records, nil
}

// Acquire implements store.Findings.
func (s *Findings) Acquire(ctx context.Context, fingerprint, owner string, ttl time.Duration) (store.Lease, error) {
	if err := ctx.Err(); err != nil {
		return store.Lease{}, err
	}
	if err := store.CheckAcquire(owner, ttl); err != nil {
		return store.Lease{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.find(fingerprint)
	if err != nil {
		return store.Lease{}, err
	}
	now := s.time()
	if err := e.holding.CheckAvailable(fingerprint, now); err != nil {
		return store.Lease{}, err
	}
	e.holding = store.Holding{State: store.StateProposing, Token: rand.Text(), ExpiresAt: now.Add(ttl)}
	return store.Lease{
		Fingerprint: fingerprint, Owner: owner, State: e.holding.State,
		Token: e.holding.Token, ExpiresAt: e.holding.ExpiresAt,
	}, nil
}

// Renew implements store.Findings.
func (s *Findings) Renew(ctx context.Context, l store.Lease, ttl time.Duration) (store.Lease, error) {
	if err := ctx.Err(); err != nil {
		return store.Lease{}, err
	}
	if err := store.CheckDuration(ttl); err != nil {
		return store.Lease{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, now, err := s.held(l)
	if err != nil {
		return store.Lease{}, err
	}
	e.holding.ExpiresAt = now.Add(ttl)
	l.ExpiresAt = e.holding.ExpiresAt
	return l, nil
}

// Move implements store.Findings. An attempt with a known identifier replaces
// the earlier one, so that its fate can be added later.
func (s *Findings) Move(ctx context.Context, l store.Lease, to store.State, attempt *store.Attempt) (store.Lease, error) {
	if err := ctx.Err(); err != nil {
		return store.Lease{}, err
	}
	if err := store.CheckMove(l, to, attempt); err != nil {
		return store.Lease{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, _, err := s.held(l)
	if err != nil {
		return store.Lease{}, err
	}
	if attempt != nil {
		a := *attempt
		a.At = a.At.Round(0).UTC()
		e.attempts[a.ID] = a
	}
	l.State, l.ExpiresAt = to, e.holding.ExpiresAt
	if !to.Working() {
		l.Token, l.ExpiresAt = "", time.Time{}
	}
	e.holding = store.Holding{State: to, Token: l.Token, ExpiresAt: l.ExpiresAt}
	return l, nil
}

// held returns the finding of a lease that is still valid.
func (s *Findings) held(l store.Lease) (*entry, time.Time, error) {
	now := s.time()
	e, err := s.find(l.Fingerprint)
	if err != nil {
		return nil, now, err
	}
	return e, now, e.holding.Check(l, now)
}

func (s *Findings) find(fingerprint string) (*entry, error) {
	e := s.entries[fingerprint]
	if e == nil {
		return nil, fmt.Errorf("%w: finding %q", store.ErrNotFound, fingerprint)
	}
	return e, nil
}

// time drops the monotonic clock, which has no meaning in a stored time.
func (s *Findings) time() time.Time { return s.now().Round(0).UTC() }

// record copies the entry, so that the caller cannot change what is stored.
func (e *entry) record(fingerprint string) store.Record {
	r := store.Record{Fingerprint: fingerprint, Rule: e.rule, State: e.holding.State}
	for _, service := range slices.Sorted(maps.Keys(e.occurrences)) {
		o := e.occurrences[service]
		o.Finding = clone(o.Finding)
		r.Occurrences = append(r.Occurrences, o)
	}
	r.Attempts = slices.Collect(maps.Values(e.attempts))
	store.SortAttempts(r.Attempts)
	return r
}

func clone(f finding.Finding) finding.Finding {
	f.Stack = slices.Clone(f.Stack)
	return f
}
