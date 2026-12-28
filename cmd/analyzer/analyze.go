package main

import (
	"context"
	"math"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
)

// analyzer applies the rules to one collection. The same collection always gives
// the same findings.
type analyzer struct {
	rules   []rules.Rule
	limits  rules.Thresholds
	sources sourceProvider
}

// evaluate returns one outcome per rule. Either profile may be nil.
func (a analyzer) evaluate(ctx context.Context, m store.Collected, cpu, heap *pprof.Profile) ([]rules.Outcome, error) {
	in := rules.Input{
		Service: m.Service, Module: m.Module, CPU: cpu, Heap: heap, Throttling: m.Throttling,
		Source: a.sources.Source(m.Module),
	}
	used := podCores(cpu)
	var outcomes []rules.Outcome
	for _, rule := range a.rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		outcome := rule.Evaluate(in, a.limits)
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

func findingsOf(outcomes []rules.Outcome) []finding.Finding {
	var all []finding.Finding
	for _, o := range outcomes {
		all = append(all, o.Findings...)
	}
	return all
}
