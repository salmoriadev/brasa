package github

import (
	"fmt"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/bench"
)

func writeNoise(b *strings.Builder, cs []verify.Comparison) {
	warnings := bench.Judge(cs, verify.DefaultBenchmarkConfig()).Uncertain
	if len(warnings) == 0 {
		return
	}
	fmt.Fprintf(b, "\n### Off-target uncertainty\n\nReview these %d timings. Noise or weak evidence can hide slowdowns. With a clear target gain, the gate allows up to 10%% spread and divides 0.05 by the number of off-target timings for regression tests. Raw p-values are shown. A median slowdown of 5%% or more always blocks publication.\n\n", len(warnings))
	lines := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		lines = append(lines, "- "+code(warning, maxDetail))
	}
	b.WriteString(list(lines, 8<<10, "- %d more uncertain timings in the benchmark report"))
}
