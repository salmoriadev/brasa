package bench

import (
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

func TestOffTargetPolicy(t *testing.T) {
	cfg := verify.DefaultBenchmarkConfig()
	target := verify.Comparison{Benchmark: "target", Metric: verify.MetricTime, Target: true, Base: constant(100), Candidate: constant(80), Delta: -.20, Significant: true, P: .001}
	other := verify.Comparison{Benchmark: "other", Metric: verify.MetricTime, Base: constant(100), Candidate: constant(101), Delta: .01, Significant: true, P: .03}
	third := verify.Comparison{Benchmark: "third", Metric: verify.MetricTime, Base: constant(100), Candidate: constant(100), P: 1}
	check := func(name string, want verify.Reason, cs ...verify.Comparison) {
		t.Helper()
		got := Judge(cs, cfg)
		if got.Reason != want {
			t.Errorf("%s: %s, want %s (%s)", name, got.Reason, want, got.Detail)
		}
		if want == verify.ReasonAccepted && len(got.Uncertain) != 2 {
			t.Errorf("%s: missing warnings %v", name, got.Uncertain)
		}
	}
	check("one test", verify.ReasonWorseTradeOff, target, other)
	check("two tests", verify.ReasonAccepted, target, other, third)
	other.P = .024
	check("below adjusted alpha", verify.ReasonWorseTradeOff, target, other, third)
	other.P = .03
	weak := target
	weak.Candidate = []float64{80, 80, 80, 80, 80, 80, 80, 80, 80, 100}
	check("overlap", verify.ReasonWorseTradeOff, weak, other, third)
	memory := other
	memory.Metric = verify.MetricBytes
	check("memory", verify.ReasonWorseTradeOff, target, memory, other, third)
	other.Candidate = []float64{96, 96, 96, 96, 100, 100, 104, 104, 104, 104}
	other.Delta, other.P, other.Significant = 0, 1, false
	check("moderate spread", verify.ReasonAccepted, target, other, third)
	check("no clear gain", verify.ReasonNoisy, weak, other, third)
	other.Candidate = []float64{94, 94, 94, 94, 100, 100, 106, 106, 106, 106}
	check("excess spread", verify.ReasonNoisy, target, other, third)
	other.Candidate, other.Delta = constant(105), .05
	check("median veto", verify.ReasonWorseTradeOff, target, other, third)
}
