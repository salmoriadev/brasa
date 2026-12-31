package bench

import (
	"fmt"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify"
)

// The zero value reproduces the original rule for the paired simulation.
type offTargetPolicy struct {
	alpha, maxLoss float64
}

func (p offTargetPolicy) blocks(c verify.Comparison) bool {
	if c.Target || c.Metric != verify.MetricTime {
		return worse(c)
	}
	if p.maxLoss > 0 && c.Delta >= p.maxLoss {
		return true
	}
	return worse(c) && (p.alpha == 0 || c.P < p.alpha)
}

// Judge applies the same rules at measurement and publication. It expects
// validated comparisons with raw p-values and unadjusted significance flags.
func Judge(cs []verify.Comparison, cfg verify.BenchmarkConfig) verify.BenchmarkReport {
	var clearTarget bool
	var others int
	for _, c := range cs {
		if c.Metric != verify.MetricTime {
			continue
		}
		if !c.Target {
			others++
			continue
		}
		if better(c) && -c.Delta >= cfg.MinGain && verify.ClearTimeGain(c, cfg.ClearGain) {
			clearTarget = true
		}
	}
	policy := offTargetPolicy{maxLoss: cfg.MinGain, alpha: cfg.Alpha}
	limit := cfg.MaxNoise
	if clearTarget && others > 0 {
		policy.alpha /= float64(others)
		limit *= 2
	}
	report := verify.BenchmarkReport{Comparisons: cs}
	var noisy []string
	for i, c := range cs {
		if c.Metric != verify.MetricTime {
			continue
		}
		threshold := cfg.MaxNoise
		if !c.Target {
			threshold = limit
			spread := verify.TimeSpread(c)
			if spread > cfg.MaxNoise || !better(c) || c.P >= policy.alpha {
				report.Uncertain = append(report.Uncertain, fmt.Sprintf("%s, spread %.2f%%", describe(c), 100*spread))
			}
		}
		noisy = append(noisy, verify.Noisy(cs[i:i+1], threshold, cfg.ClearGain)...)
	}
	if len(noisy) > 0 {
		report.Reason = verify.ReasonNoisy
		report.Detail = fmt.Sprintf("spread above limit (targets %.1f%%, others %.1f%%): %s", 100*cfg.MaxNoise, 100*limit, strings.Join(noisy, ", "))
	} else {
		report.Reason, report.Detail = decide(cs, cfg.MinGain, policy)
	}
	return report
}
