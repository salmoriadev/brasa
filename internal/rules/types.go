// Package rules detects known waste patterns in pprof profiles.
package rules

import (
	"io/fs"

	"github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
)

// Status is the outcome of one rule for one service.
type Status string

// A profile with too little evidence is never reported as a finding, and never
// as clean either.
const (
	StatusFound            Status = "found"
	StatusClean            Status = "clean"
	StatusInsufficientData Status = "insufficient_data"
)

// Input is everything a rule may look at.
type Input struct {
	Service string
	// Module is the module path of the service, empty when unknown.
	Module string
	// CPU and Heap are nil when that profile was not collected.
	CPU  *profile.Profile
	Heap *profile.Profile
	// Throttling is nil when it was not measured, or when there is no CPU limit.
	Throttling *finding.Throttling
	// Source is the module root of the service, nil when unavailable.
	// concat-loop needs it, because a profile does not show loops.
	Source fs.FS
}

// Thresholds are calibrated with measurements, not chosen by the rules.
// Shares go from 0 to 1.
type Thresholds struct {
	MinSamples  int64   `json:"min_samples"`
	RegexShare  float64 `json:"regex_share"`
	ConcatShare float64 `json:"concat_share"`
	GCShare     float64 `json:"gc_share"`
	// MinPeriods and ThrottledShare are for cpu-throttled.
	MinPeriods     int64   `json:"min_periods"`
	ThrottledShare float64 `json:"throttled_share"`
}

// Outcome is what a rule concluded.
type Outcome struct {
	Rule   finding.RuleID `json:"rule"`
	Status Status         `json:"status"`
	// Detail explains the status in one sentence.
	Detail   string            `json:"detail,omitempty"`
	Findings []finding.Finding `json:"findings,omitempty"`
	// Partial means that something the rule needs was missing, so a finding that
	// is not here may still exist.
	Partial bool `json:"partial,omitempty"`
}

// Complete says whether a finding that is not in the outcome was really not
// there, among what the profile sampled.
func (o Outcome) Complete() bool { return o.Status != StatusInsufficientData && !o.Partial }

// Rule evaluates one waste pattern. Implementations are pure: same input, same
// outcome.
type Rule interface {
	ID() finding.RuleID
	Evaluate(in Input, limits Thresholds) Outcome
}
