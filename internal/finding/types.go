// Package finding defines the waste found in a service and how equal findings
// are recognized across a fleet.
package finding

import "time"

// RuleID identifies a detection rule. Values are stable: they are part of the
// fingerprint and of published statistics.
type RuleID string

// Rules of the minimum version.
const (
	RuleRegexHot     RuleID = "regex-hot"
	RuleConcatLoop   RuleID = "concat-loop"
	RuleGCPressure   RuleID = "gc-pressure"
	RuleCPUThrottled RuleID = "cpu-throttled"
)

// Resource is what a finding wastes.
type Resource string

// Resources a share can refer to.
const (
	ResourceCPU   Resource = "cpu"
	ResourceAlloc Resource = "alloc_space"
	// ResourcePeriods are the periods of the CPU limit of a container.
	ResourcePeriods Resource = "cpu_periods"
)

// Finding is one occurrence of a rule in one service.
type Finding struct {
	Rule    RuleID `json:"rule"`
	Service string `json:"service"`
	// Module is the Go module path that owns Function. It is empty when it
	// could not be determined; the fingerprint then falls back to Service,
	// because every main package is reported as "main" in a profile.
	Module string `json:"module,omitempty"`
	// Function is the normalized, fully qualified name of the function to fix:
	// the first frame outside the standard library. Empty for findings that
	// belong to the whole process, such as gc-pressure.
	Function string `json:"function,omitempty"`
	// File is slash-separated and relative to the module root when the source
	// is known; otherwise it is the path recorded in the profile.
	File string `json:"file,omitempty"`
	// Line is informative only and never part of the fingerprint.
	Line int64 `json:"line,omitempty"`
	// Stack is the normalized stack excerpt, leaf first.
	Stack []string `json:"stack,omitempty"`
	// Fingerprint identifies the same code across services and deploys.
	// Grouping by the same pattern uses Rule alone.
	Fingerprint string   `json:"fingerprint"`
	Resource    Resource `json:"resource"`
	// Share is the fraction of the profile total, from 0 to 1. With
	// ResourcePeriods, it is the fraction of the periods that were throttled.
	Share float64 `json:"share"`
	// Cores is the average number of CPU cores that the waste takes in the whole
	// service: the share of the sampled pod times its CPU use times the ready
	// pods. It assumes that the pods are alike. It is 0 when unknown, and for
	// waste that is not CPU time. It is never part of the fingerprint.
	Cores float64 `json:"cores,omitempty"`
	// Samples is the number of profile samples that support the finding, or of
	// periods with ResourcePeriods.
	Samples int64 `json:"samples"`
}

// Throttling is how much the CPU limit held back one container between two
// readings of its counters.
type Throttling struct {
	Pod       string `json:"pod"`
	Container string `json:"container"`
	// Periods is how many periods of the limit passed with something to run, and
	// Throttled how many of them used up the limit.
	Periods   int64 `json:"periods"`
	Throttled int64 `json:"throttled"`
	// Window is the time between the two readings.
	Window time.Duration `json:"window_ns"`
}
