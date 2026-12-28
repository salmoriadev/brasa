package rules

import (
	"fmt"

	"github.com/salmoriadev/brasa/internal/finding"
)

// CPUThrottled reports a service that its CPU limit pauses too often. The time
// it waits is not in a CPU profile, which only has the time it runs. The fix can
// be the limit, the number of threads or the code, so it never leads to a patch.
type CPUThrottled struct{}

// ID implements Rule.
func (CPUThrottled) ID() finding.RuleID { return finding.RuleCPUThrottled }

// Evaluate implements Rule.
//
// The finding belongs to the process, like the one of GCPressure, so it has no
// function and no module, and the fingerprint uses the service.
func (r CPUThrottled) Evaluate(in Input, limits Thresholds) Outcome {
	t := in.Throttling
	switch {
	case t == nil:
		return insufficient(r.ID(), "CPU limit: not measured, or there is none")
	case t.Throttled < 0 || t.Periods < t.Throttled:
		return insufficient(r.ID(), "CPU limit: impossible measurement, %d of %d periods", t.Throttled, t.Periods)
	case t.Periods == 0 || t.Periods < limits.MinPeriods:
		return insufficient(r.ID(), "CPU limit: too few periods: %d, need %d", t.Periods, limits.MinPeriods)
	}
	share := float64(t.Throttled) / float64(t.Periods)
	detail := fmt.Sprintf("the CPU limit held back container %s of pod %s in %.1f%% of %d periods", t.Container, t.Pod, 100*share, t.Periods)
	if t.Throttled == 0 || share < limits.ThrottledShare {
		return Outcome{Rule: r.ID(), Status: StatusClean, Detail: detail}
	}
	f := finding.Finding{
		Rule:     r.ID(),
		Service:  in.Service,
		Resource: finding.ResourcePeriods,
		Share:    share,
		Samples:  t.Periods,
	}
	f.Fingerprint = finding.Fingerprint(f)
	return Outcome{Rule: r.ID(), Status: StatusFound, Detail: detail, Findings: []finding.Finding{f}}
}
