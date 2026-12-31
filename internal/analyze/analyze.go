package analyze

import (
	"context"
	"math"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
)

// Analyzer applies the rules to one collection. The same collection always gives
// the same findings.
type Analyzer struct {
	Rules   []rules.Rule
	Limits  rules.Thresholds
	Sources SourceProvider
}

// Evaluate returns one outcome per rule. Either profile may be nil.
func (a Analyzer) Evaluate(ctx context.Context, m store.Collected, cpu, heap *pprof.Profile) ([]rules.Outcome, error) {
	in := rules.Input{
		Service: m.Service, Module: m.Module, CPU: cpu, Heap: heap, Throttling: m.Throttling,
		Source: a.Sources.Source(m.Module),
	}
	used := podCores(cpu)
	var outcomes []rules.Outcome
	for _, rule := range a.Rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		outcome := rule.Evaluate(in, a.Limits)
		for i := range outcome.Findings {
			f := &outcome.Findings[i]
			f.Cores = 0
			if f.Resource == finding.ResourceCPU {
				f.Cores = f.Share * used * float64(max(m.Replicas, 1))
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// maxPodCores is more than a pod can use. Above it, the duration in the profile
// is taken as wrong, so that one damaged profile does not lead the whole fleet.
const maxPodCores = 4096

// podCores is how many cores the sampled pod used on average, 0 when unknown.
func podCores(cpu *pprof.Profile) float64 {
	if cpu == nil || cpu.DurationNanos <= 0 {
		return 0
	}
	view, err := profile.CPU(cpu)
	if err != nil {
		return 0
	}
	cores := view.Weight / float64(cpu.DurationNanos)
	if math.IsNaN(cores) || cores > maxPodCores {
		return 0
	}
	return cores
}

// FindingsOf joins the findings of every rule.
func FindingsOf(outcomes []rules.Outcome) []finding.Finding {
	var all []finding.Finding
	for _, o := range outcomes {
		all = append(all, o.Findings...)
	}
	return all
}

// Answered lists the rules whose outcome is complete.
func Answered(outcomes []rules.Outcome) []finding.RuleID {
	var answered []finding.RuleID
	for _, o := range outcomes {
		if o.Complete() {
			answered = append(answered, o.Rule)
		}
	}
	return answered
}
