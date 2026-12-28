package bench

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"golang.org/x/perf/benchmath"

	"github.com/salmoriadev/brasa/internal/verify"
)

// compareMetric compares the samples of one metric of one benchmark. Base and
// Candidate keep the order of measurement.
func compareMetric(name string, m verify.Metric, target bool, base, candidate []float64, alpha float64) (verify.Comparison, error) {
	thresholds := &benchmath.Thresholds{CompareAlpha: alpha}
	// NewSample sorts its argument in place.
	b := benchmath.NewSample(slices.Clone(base), thresholds)
	c := benchmath.NewSample(slices.Clone(candidate), thresholds)
	test := benchmath.AssumeNothing.Compare(b, c)
	// When every value is equal the test does not exist: benchmath warns and
	// answers P = 1, which is right here. No other warning is expected with a
	// valid configuration, so it means the test cannot be trusted.
	if len(test.Warnings) > 0 && !allEqual(base, candidate) {
		return verify.Comparison{}, fmt.Errorf("comparing %s of %s: %w", m, name, test.Warnings[0])
	}
	cmp := verify.Comparison{
		Benchmark:       name,
		Metric:          m,
		Target:          target,
		Base:            base,
		Candidate:       candidate,
		BaseMedian:      median(b),
		CandidateMedian: median(c),
		P:               test.P,
		Significant:     test.P < alpha,
	}
	cmp.Delta = delta(cmp.BaseMedian, cmp.CandidateMedian)
	return cmp, nil
}

// median returns the summary benchstat prints; the confidence level only
// affects the interval, which is not used.
func median(s *benchmath.Sample) float64 {
	return benchmath.AssumeNothing.Summary(s, 0.95).Center
}

func allEqual(samples ...[]float64) bool {
	for _, s := range samples {
		for _, v := range s {
			if v != samples[0][0] {
				return false
			}
		}
	}
	return true
}

func delta(base, candidate float64) float64 {
	switch base {
	case candidate:
		return 0
	case 0:
		return 1
	default:
		return (candidate - base) / base
	}
}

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

// noisy lists the benchmarks whose time spreads more than limit in either
// version, except the ones with a clear gain. All benchmarks count, not only the
// targets: noise in another one can hide a regression.
func noisy(comparisons []verify.Comparison, limit, clearGain float64) []string {
	var found []string
	for _, c := range comparisons {
		if c.Metric != verify.MetricTime {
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
func clearlyFaster(c verify.Comparison, gain float64) bool {
	return slices.Max(c.Candidate) < slices.Min(c.Base) && -c.Delta >= gain
}

// worse says a metric got significantly worse. The test only says that the
// samples differ. The direction comes from comparing every pair, as the U
// statistic does, because medians can be equal while one side has more large
// values. When the pairs and the medians disagree, the answer is worse.
func worse(c verify.Comparison) bool {
	return c.Significant && (direction(c.Base, c.Candidate) > 0 || c.Delta > 0)
}

// better is the strict opposite of worse: significant, with fewer large values
// and a lower median.
func better(c verify.Comparison) bool {
	return c.Significant && direction(c.Base, c.Candidate) < 0 && c.Delta < 0
}

// direction is positive when candidate values tend to be larger than base ones.
func direction(base, candidate []float64) int {
	d := 0
	for _, b := range base {
		for _, c := range candidate {
			switch {
			case c > b:
				d++
			case c < b:
				d--
			}
		}
	}
	return d
}

// decide applies the acceptance rules to a measurement that is not noisy. See
// the package documentation for the precedence.
func decide(comparisons []verify.Comparison, minGain float64) (verify.Reason, string) {
	var slower, regressions, gains, small []string
	for _, c := range comparisons {
		time := c.Metric == verify.MetricTime
		switch {
		case worse(c):
			regressions = append(regressions, describe(c))
			if time && c.Target {
				slower = append(slower, describe(c))
			}
		case time && c.Target && better(c) && -c.Delta >= minGain:
			gains = append(gains, describe(c))
		case time && c.Target && better(c):
			small = append(small, describe(c))
		}
	}
	// Every regression is reported, whatever the reason turns out to be.
	also := ""
	if len(regressions) > 0 {
		also = "; worse: " + strings.Join(regressions, ", ")
	}
	switch {
	case len(slower) > 0:
		return verify.ReasonSlower, "a benchmark that covers the function got slower" + also
	case len(gains) == 0 && len(small) > 0:
		return verify.ReasonGainTooSmall, fmt.Sprintf("gain below %.1f%%: %s%s", 100*minGain, strings.Join(small, ", "), also)
	case len(gains) == 0:
		return verify.ReasonNoGain, "no significant gain in time in a benchmark that covers the function" + also
	case len(regressions) > 0:
		return verify.ReasonWorseTradeOff, "gain: " + strings.Join(gains, ", ") + also
	default:
		return verify.ReasonAccepted, "gain: " + strings.Join(gains, ", ")
	}
}

func describe(c verify.Comparison) string {
	return fmt.Sprintf("%s %s %+.2f%% (p=%.3g)", c.Benchmark, c.Metric, 100*c.Delta, c.P)
}
