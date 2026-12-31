// Package store keeps profiles, messages and findings. Every implementation of
// an interface passes the same tests.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

// Errors, to be matched with errors.Is.
var (
	ErrNotFound = errors.New("not found")
	// ErrConflict means another owner won, or the state is not the expected one.
	ErrConflict = errors.New("the state changed or belongs to another owner")
	// ErrLeaseLost means the lease expired and someone else may have the work.
	ErrLeaseLost = errors.New("the lease is no longer valid")
)

// ProfileID is the lowercase hexadecimal SHA-256 of the stored bytes.
type ProfileID string

// Profiles stores raw profiles by content. Putting the same bytes twice is not
// an error and keeps one copy.
type Profiles interface {
	Put(ctx context.Context, data []byte) (ProfileID, error)
	// Get returns ErrNotFound for an unknown profile, and an error when the
	// bytes no longer match the identifier.
	Get(ctx context.Context, id ProfileID) ([]byte, error)
}

// Collected is the message from the collector to the analyzer: the profiles and
// the CPU limit of one service, taken together.
type Collected struct {
	// ID identifies the collection. A redelivered message has the same one.
	ID      string `json:"id"`
	Service string `json:"service"`
	// Module is the Go module path, empty when unknown.
	Module string `json:"module,omitempty"`
	// CPU and Heap are empty when that profile was not collected.
	CPU  ProfileID `json:"cpu,omitempty"`
	Heap ProfileID `json:"heap,omitempty"`
	// Replicas is the number of ready pods, 0 when unknown.
	Replicas int `json:"replicas,omitempty"`
	// Throttling is the most throttled container among the pods of the service.
	// It is nil when it was not measured, or when there is no CPU limit.
	Throttling  *finding.Throttling `json:"throttling,omitempty"`
	CollectedAt time.Time           `json:"collected_at"`
}

// Delivery is one attempt to process a message.
type Delivery struct {
	Message Collected
	// Receipt identifies this delivery, not the message.
	Receipt string
	// Attempt starts at 1.
	Attempt int
}

// Queue delivers each message at least once, so consumers must be idempotent. A
// message that is not acknowledged in time is delivered again, and goes to the
// dead letters after the maximum number of attempts.
type Queue interface {
	Send(ctx context.Context, m Collected) error
	// Receive waits for a message until ctx ends. The message stays hidden from
	// other consumers for the visibility time.
	Receive(ctx context.Context, visibility time.Duration) (Delivery, error)
	// Extend hides the message for longer. ErrLeaseLost after it expired.
	Extend(ctx context.Context, receipt string, visibility time.Duration) error
	// Ack removes the message. ErrLeaseLost after the visibility expired.
	Ack(ctx context.Context, receipt string) error
	// DeadLetters lists up to limit messages that were given up.
	DeadLetters(ctx context.Context, limit int) ([]Collected, error)
	// Resend moves up to limit messages that were given up back to the queue, as
	// new ones, and says how many. None is lost if it stops halfway, but one may
	// then be delivered twice, which Findings.Record already allows for.
	Resend(ctx context.Context, limit int) (int, error)
}

// State is where a finding is on the way to a pull request.
type State string

// States. The allowed transitions are in CanMove.
const (
	StateOpen      State = "open"
	StateProposing State = "proposing"
	StateVerifying State = "verifying"
	StatePROpen    State = "pr_open"
	StateRejected  State = "rejected"
	// StateFailed is a failure of Brasa, not of the patch. It can be retried.
	StateFailed State = "failed"
)

// CanMove says whether a transition is allowed.
func CanMove(from, to State) bool {
	switch from {
	case StateOpen, StateFailed:
		return to == StateProposing
	case StateProposing:
		return to == StateVerifying || to == StateRejected || to == StateFailed
	case StateVerifying:
		return to == StatePROpen || to == StateRejected || to == StateFailed
	}
	return false
}

// Working says whether a state belongs to an owner with a lease.
func (s State) Working() bool { return s == StateProposing || s == StateVerifying }

// Occurrence is a finding in one service, as last seen.
type Occurrence struct {
	Finding   finding.Finding `json:"finding"`
	FirstSeen time.Time       `json:"first_seen"`
	LastSeen  time.Time       `json:"last_seen"`
}

// Attempt is one patch and its fate.
type Attempt struct {
	ID     string        `json:"id"`
	Author verify.Author `json:"author"`
	// Reason is the code of the gate, empty when it did not get there.
	Reason  verify.Reason `json:"reason,omitempty"`
	Detail  string        `json:"detail,omitempty"`
	PullURL string        `json:"pull_url,omitempty"`
	At      time.Time     `json:"at"`
}

// Record is a finding across the fleet.
type Record struct {
	Fingerprint string         `json:"fingerprint"`
	Rule        finding.RuleID `json:"rule"`
	State       State          `json:"state"`
	// Occurrences has one entry per service, ordered by service.
	Occurrences []Occurrence `json:"occurrences"`
	// Attempts are ordered from the oldest.
	Attempts []Attempt `json:"attempts,omitempty"`
}

// Lease is the right to work on a finding until it expires.
type Lease struct {
	Fingerprint string
	Owner       string
	State       State
	// Token changes on every acquisition, so an old owner cannot act.
	Token     string
	ExpiresAt time.Time
}

// Findings stores findings and controls who works on each one.
type Findings interface {
	// Record saves the findings of one collection. Repeating a collection
	// changes nothing and returns false, also when an earlier call stopped
	// halfway: then the rest is saved first and the answer is true. An older
	// collection never replaces a newer occurrence.
	Record(ctx context.Context, c Collected, findings []finding.Finding) (recorded bool, err error)
	Get(ctx context.Context, fingerprint string) (Record, error)
	// SaveChecks remembers that these rules had a complete answer about the
	// service at the time of the collection, with findings or not. Without it, a
	// service that was fixed looks the same as one that is not collected anymore.
	// It can be repeated, and an older collection never replaces a newer one.
	SaveChecks(ctx context.Context, c Collected, rules []finding.RuleID) error
	// Checks returns the last time of each rule for a service, empty when unknown.
	Checks(ctx context.Context, service string) (map[finding.RuleID]time.Time, error)
	// ByService lists the findings of a service, ordered by fingerprint.
	ByService(ctx context.Context, service string) ([]Record, error)
	// ByState lists up to limit findings, ordered by fingerprint.
	ByState(ctx context.Context, state State, limit int) ([]Record, error)

	// Acquire takes a finding that is open or failed, moving it to proposing. It
	// also takes over one that is being worked on with an expired lease, which
	// goes back to proposing. Otherwise it returns ErrConflict.
	Acquire(ctx context.Context, fingerprint, owner string, ttl time.Duration) (Lease, error)
	// Renew extends a valid lease.
	Renew(ctx context.Context, l Lease, ttl time.Duration) (Lease, error)
	// Move changes the state under a valid lease. Leaving the working states
	// ends the lease. A non-nil attempt is saved in the same operation.
	Move(ctx context.Context, l Lease, to State, attempt *Attempt) (Lease, error)
}
