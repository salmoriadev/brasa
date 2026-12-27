package rules

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
)

// GCPressure reports a process that spends too much CPU collecting garbage. It
// says nothing about where the garbage comes from, so it never leads to a patch.
type GCPressure struct{}

// ID implements Rule.
func (GCPressure) ID() finding.RuleID { return finding.RuleGCPressure }

// Evaluate implements Rule.
//
// The finding belongs to the process, so it has no function and no module. The
// fingerprint then uses the service: two programs of the same module are two
// different problems.
func (r GCPressure) Evaluate(in Input, limits Thresholds) Outcome {
	v, err := load(in.CPU, profile.CPU, limits)
	if err != nil {
		return insufficient(r.ID(), "CPU profile: %v", err)
	}
	const gc = "gc"
	share := v.Group(func(s profile.Sample) string {
		if slices.ContainsFunc(s.Stack, collectsGarbage) {
			return gc
		}
		return ""
	})[gc]
	detail := fmt.Sprintf("garbage collector used %.1f%% of the sampled CPU", 100*share.Fraction)
	if share.Count == 0 || share.Fraction < limits.GCShare {
		return Outcome{Rule: r.ID(), Status: StatusClean, Detail: detail}
	}
	f := finding.Finding{
		Rule:     r.ID(),
		Service:  in.Service,
		Resource: finding.ResourceCPU,
		Share:    share.Fraction,
		Samples:  int64(math.Round(share.Count)),
	}
	f.Fingerprint = finding.Fingerprint(f)
	return Outcome{Rule: r.ID(), Status: StatusFound, Detail: detail, Findings: []finding.Finding{f}}
}

// collectsGarbage recognizes the entry points of the collector. Whatever they
// call is on the same stack, so the many scanning functions, which change with
// each version of Go, do not need to be listed.
//
// The scavenger is left out: it returns memory to the operating system.
func collectsGarbage(f profile.Frame) bool {
	if f.Package != "runtime" {
		return false
	}
	switch f.Symbol {
	case
		// Marking, in the background and by goroutines that allocate.
		"gcBgMarkWorker", "gcMarkDone", "gcMarkTermination", "gcStart",
		// Write barrier, which only works while marking.
		"gcWriteBarrier", "wbBufFlush", "wbBufFlush1",
		// Sweeping, in the background and by goroutines that allocate.
		"bgsweep", "sweepone", "deductSweepCredit", "(*sweepLocked).sweep":
		return true
	}
	return strings.HasPrefix(f.Symbol, "gcAssistAlloc") || strings.HasPrefix(f.Symbol, "gcDrain")
}
