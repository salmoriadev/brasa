package verify

import (
	"fmt"
	"math"
	"slices"
)

// spread is the interquartile range over the median, with quartiles
// interpolated linearly between order statistics. Up to a quarter of the
// samples can be arbitrarily bad on each side without moving it much, so one
// interrupted run does not force a new measurement.
func spread(samples []float64) float64 {
	s := slices.Sorted(slices.Values(samples))
	iqr := quantile(s, 0.75) - quantile(s, 0.25)
	if iqr == 0 {
		return 0
	}
	if mid := quantile(s, 0.5); mid != 0 {
		return iqr / mid
	}
	return math.Inf(1)
}

func quantile(sorted []float64, q float64) float64 {
	pos := q * float64(len(sorted)-1)
	low := int(pos)
	if low+1 >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	return sorted[low] + (pos-float64(low))*(sorted[low+1]-sorted[low])
}

// Noisy lists the benchmarks whose time spreads more than limit in either
// version, except the ones with a clear gain. All benchmarks count, not only the
// targets: noise in another one can hide a regression. Every comparison needs samples.
func Noisy(comparisons []Comparison, limit, clearGain float64) []string {
	var found []string
	for _, c := range comparisons {
		if c.Metric != MetricTime {
			continue
		}
		base, candidate := spread(c.Base), spread(c.Candidate)
		if widest := max(base, candidate); widest > limit && !clearlyFaster(c, clearGain*widest) {
			found = append(found, fmt.Sprintf("%s (original %.1f%%, patched %.1f%%)", c.Benchmark, 100*base, 100*candidate))
		}
	}
	return found
}

// clearlyFaster says that every candidate sample is below every base sample and
// that the median fell by at least gain. With ten samples of two identical
// versions, a separation in this direction has a chance of 1 in 184,756. A gain
// is never above 1, so no spread above 1/ClearGain is excused.
func clearlyFaster(c Comparison, gain float64) bool {
	return slices.Max(c.Candidate) < slices.Min(c.Base) && -c.Delta >= gain
}

// TimeSpread returns the larger relative spread of the two versions.
func TimeSpread(c Comparison) float64 {
	return max(spread(c.Base), spread(c.Candidate))
}

// ClearTimeGain checks separation and size relative to noise. The caller
// still checks coverage, significance and the minimum gain.
func ClearTimeGain(c Comparison, factor float64) bool {
	return clearlyFaster(c, factor*TimeSpread(c))
}
