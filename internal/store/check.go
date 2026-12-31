package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/salmoriadev/brasa/internal/finding"
)

// This file has the rules that every implementation of Findings shares, so that
// they accept, refuse and order the same things.

const (
	// MaxNameBytes limits identifiers and service names, which become keys.
	MaxNameBytes = 512
	// MaxEntryBytes limits one finding or attempt as JSON. DynamoDB refuses
	// items over 400 KB. A caller with a longer Detail must shorten it.
	MaxEntryBytes = 256 << 10
)

// CheckCollection validates one collection and returns its findings with one
// entry per fingerprint, ordered by fingerprint. Of two findings with the same
// fingerprint, the one with the larger share stays.
func CheckCollection(c Collected, findings []finding.Finding) ([]finding.Finding, error) {
	if err := checkName("collection", c.ID); err != nil {
		return nil, err
	}
	if err := checkName("service", c.Service); err != nil {
		return nil, err
	}
	if err := checkTime("collection time", c.CollectedAt); err != nil {
		return nil, err
	}
	for _, f := range findings {
		if err := checkName("fingerprint", f.Fingerprint); err != nil {
			return nil, err
		}
		if f.Service != c.Service {
			return nil, fmt.Errorf("finding %s belongs to service %q, not to %q", f.Fingerprint, f.Service, c.Service)
		}
		if err := checkSize("finding "+f.Fingerprint, f); err != nil {
			return nil, err
		}
	}
	sorted := slices.Clone(findings)
	slices.SortStableFunc(sorted, func(a, b finding.Finding) int {
		return cmp.Or(cmp.Compare(a.Fingerprint, b.Fingerprint), cmp.Compare(b.Share, a.Share))
	})
	return slices.CompactFunc(sorted, func(a, b finding.Finding) bool {
		return a.Fingerprint == b.Fingerprint
	}), nil
}

var ruleName = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// CheckRules validates the arguments of SaveChecks.
func CheckRules(c Collected, rules []finding.RuleID) error {
	for _, rule := range rules {
		if len(rule) > 64 || !ruleName.MatchString(string(rule)) {
			return fmt.Errorf("invalid rule %q", rule)
		}
	}
	_, err := CheckCollection(c, nil)
	return err
}

// CheckMove validates what can be known before looking at the stored finding.
func CheckMove(l Lease, to State, attempt *Attempt) error {
	if !CanMove(l.State, to) {
		return fmt.Errorf("%w: cannot move from %s to %s", ErrConflict, l.State, to)
	}
	if attempt == nil {
		return nil
	}
	if err := checkName("attempt", attempt.ID); err != nil {
		return err
	}
	if err := checkTime("attempt time", attempt.At); err != nil {
		return err
	}
	return checkSize("attempt "+attempt.ID, attempt)
}

// CheckAcquire validates the arguments of Acquire.
func CheckAcquire(owner string, ttl time.Duration) error {
	return errors.Join(checkName("owner", owner), CheckDuration(ttl))
}

// CheckDuration refuses a lease or visibility that would already be over.
func CheckDuration(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("the duration must be positive, got %s", d)
	}
	return nil
}

// Holding is who works on a stored finding.
type Holding struct {
	State     State
	Token     string
	ExpiresAt time.Time
}

// Expired says whether the lease is over. It ends exactly at ExpiresAt.
func (h Holding) Expired(now time.Time) bool { return !now.Before(h.ExpiresAt) }

// Check says whether a lease still gives the right to act on the finding.
func (h Holding) Check(l Lease, now time.Time) error {
	if !h.State.Working() || h.Token != l.Token || h.Expired(now) {
		return fmt.Errorf("%w: finding %s", ErrLeaseLost, l.Fingerprint)
	}
	if h.State != l.State {
		return fmt.Errorf("%w: finding %s is %s, not %s", ErrConflict, l.Fingerprint, h.State, l.State)
	}
	return nil
}

// CheckAvailable says whether the finding can be acquired.
func (h Holding) CheckAvailable(fingerprint string, now time.Time) error {
	if CanMove(h.State, StateProposing) || h.State.Working() && h.Expired(now) {
		return nil
	}
	return fmt.Errorf("%w: finding %s is %s", ErrConflict, fingerprint, h.State)
}

// SortAttempts orders attempts from the oldest.
func SortAttempts(attempts []Attempt) {
	slices.SortFunc(attempts, func(a, b Attempt) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID))
	})
}

func checkName(what, s string) error {
	switch {
	case s == "":
		return fmt.Errorf("the %s is empty", what)
	case len(s) > MaxNameBytes:
		return fmt.Errorf("the %s has %d bytes, over the limit of %d", what, len(s), MaxNameBytes)
	case !utf8.ValidString(s):
		return fmt.Errorf("the %s is not valid UTF-8", what)
	}
	return nil
}

// checkTime refuses times that do not fit in Unix nanoseconds.
func checkTime(what string, t time.Time) error {
	if year := t.UTC().Year(); year < 1970 || year > 2200 {
		return fmt.Errorf("the %s is missing or out of range: %s", what, t)
	}
	return nil
}

func checkSize(what string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if len(data) > MaxEntryBytes {
		return fmt.Errorf("%s has %d bytes, over the limit of %d", what, len(data), MaxEntryBytes)
	}
	return nil
}
