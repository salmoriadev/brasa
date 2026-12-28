package bench

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

// The rates below come from synthetic samples with a fixed seed. They check
// the decision rule and say nothing about a real machine, whose noise is not
// independent. The A/A test of docs/avaliacao.md measures that.

const simulatedTrials = 1000

// noisyRuns draws two measurements of ten runs. The noise is log-normal with
// the given deviation, and one run in twenty is slowed down by up to 30%, as
// when another process gets the CPU.
func noisyRuns(rng *rand.Rand, center, deviation float64) []float64 {
	v := make([]float64, 20)
	for i := range v {
		v[i] = center * math.Exp(deviation*rng.NormFloat64())
		if rng.IntN(20) == 0 {
			v[i] *= 1 + 0.3*rng.Float64()
		}
	}
	return v
}

// simulate returns how often each reason came out when the patched version of
// the target takes factor times as long. Other benchmarks do not change.
func simulate(t *testing.T, seed uint64, benchmarks int, factor, deviation, maxNoise float64) map[verify.Reason]int {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 5))
	req := newRequest(t)
	req.Config.MaxNoise = maxNoise
	reasons := map[verify.Reason]int{}
	for range simulatedTrials {
		f := &fakeRunner{base: map[string]series{}, patched: map[string]series{}}
		for i := range benchmarks {
			name := "Benchmark" + string(rune('A'+i))
			change := 1.0
			if i == 0 {
				f.targets, change = []string{name}, factor
			}
			f.names = append(f.names, name)
			f.base[name] = series{ns: noisyRuns(rng, 1000, deviation)}
			f.patched[name] = series{ns: noisyRuns(rng, 1000*change, deviation)}
		}
		reasons[compare(t, f, req).Reason]++
	}
	return reasons
}

func rate(n int) float64 { return 100 * float64(n) / simulatedTrials }

func TestSimulatedFalseAcceptance(t *testing.T) {
	for _, tt := range []struct {
		benchmarks          int
		deviation, maxNoise float64
	}{
		{1, 0.01, 0.10},
		{5, 0.01, 0.10},
		{1, 0.03, 0.10},
		{5, 0.03, 0.10},
		{1, 0.06, 0.10},
		{5, 0.06, 0.10},
		{1, 0.06, 0.05}, // the default limit, from here on
		{5, 0.06, 0.05},
		{1, 0.10, 0.05},
		{5, 0.10, 0.05},
		{1, 0.20, 0.05},
	} {
		t.Run(fmt.Sprintf("%d benchmarks, noise %v, limit %v", tt.benchmarks, tt.deviation, tt.maxNoise), func(t *testing.T) {
			t.Parallel()
			reasons := simulate(t, 1, tt.benchmarks, 1, tt.deviation, tt.maxNoise)
			got := rate(reasons[verify.ReasonAccepted])
			t.Logf("simulated A/A: %.1f%% falsely accepted in %d trials %v", got, simulatedTrials, reasons)
			// Half of alpha is on the side of a gain, before the minimum gain.
			if limit := 2.5; got > limit {
				t.Errorf("%.1f%% falsely accepted, want at most %.1f%%", got, limit)
			}
		})
	}
}

func TestSimulatedDetection(t *testing.T) {
	for _, tt := range []struct {
		factor              float64
		benchmarks          int
		deviation, maxNoise float64
		atLeast             float64
	}{
		{0.90, 1, 0.01, 0.10, 95},
		{0.80, 1, 0.03, 0.10, 95},
		{0.80, 5, 0.03, 0.10, 80},
		{0.90, 1, 0.03, 0.10, 0}, // reported only: near the limits of the rule
		{0.80, 1, 0.06, 0.10, 0},
		{0.80, 1, 0.03, 0.05, 0},
		{0.20, 1, 0.06, 0.05, 95}, // a clear gain in a noisy benchmark
		{0.04, 1, 0.10, 0.05, 80},
		{0.50, 1, 0.10, 0.05, 0},
	} {
		t.Run(fmt.Sprintf("time x%v, %d benchmarks, noise %v, limit %v", tt.factor, tt.benchmarks, tt.deviation, tt.maxNoise), func(t *testing.T) {
			t.Parallel()
			reasons := simulate(t, 2, tt.benchmarks, tt.factor, tt.deviation, tt.maxNoise)
			got := rate(reasons[verify.ReasonAccepted])
			t.Logf("simulated gain: %.1f%% accepted in %d trials %v", got, simulatedTrials, reasons)
			if got < tt.atLeast {
				t.Errorf("%.1f%% accepted, want at least %.1f%%", got, tt.atLeast)
			}
		})
	}
}
