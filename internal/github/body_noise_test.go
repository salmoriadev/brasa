package github

import (
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

func TestPublishOffTarget(t *testing.T) {
	p := newSetup(t).p
	report := p.Result.Benchmark
	c := verify.Comparison{Metric: verify.MetricTime, Benchmark: "Other<unsafe>", Base: []float64{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}, BaseMedian: 100}
	scale(&c, 1.01)
	c.P = .03
	report.Comparisons = append(report.Comparisons, c)
	if provenGain(report.Comparisons) == nil {
		t.Fatal("single slowdown accepted")
	}
	if provenGain(append(report.Comparisons, c)) == nil {
		t.Fatal("duplicate timing diluted regression test")
	}
	c.Benchmark = "Second"
	scale(&c, 1)
	c.P, c.Significant = 1, false
	report.Comparisons = append(report.Comparisons, c)
	if err := provenGain(report.Comparisons); err != nil {
		t.Fatal(err)
	}
	text, err := body(p)
	if err != nil || !strings.Contains(text, "Off-target uncertainty") || strings.Contains(text, "<unsafe>") || strings.Count(text, "Other") < 2 {
		t.Fatalf("missing or unsafe warning: %v %s", err, text)
	}
	scale(&c, 1.05)
	c.P, c.Significant = 1, false
	report.Comparisons = append(report.Comparisons[:len(report.Comparisons)-1], c)
	if provenGain(report.Comparisons) == nil {
		t.Fatal("large slowdown accepted")
	}
}
