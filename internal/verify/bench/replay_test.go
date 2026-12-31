package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

// TestReplay reads saved samples only. It never runs the measured code.
func TestReplay(t *testing.T) {
	dir := os.Getenv("BRASA_REPLAY")
	if dir == "" {
		t.Skip("offline replay")
	}
	files, err := filepath.Glob(filepath.Join(dir, "comparison-*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no comparisons in %q: %v", dir, err)
	}
	cfg := verify.DefaultBenchmarkConfig()
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var saved verify.BenchmarkReport
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		for i, r := range []*verify.BenchmarkReport{saved.Discarded, &saved} {
			if r == nil {
				continue
			}
			var cs []verify.Comparison
			var slow, targets, others int
			for _, c := range r.Comparisons {
				cmp, err := compareMetric(c.Benchmark, c.Metric, c.Target, c.Base, c.Candidate, cfg.Alpha)
				if err != nil {
					t.Fatal(err)
				}
				cs = append(cs, cmp)
				if cmp.Metric == verify.MetricTime {
					if cmp.Target {
						targets++
					} else {
						others++
						if worse(cmp) {
							slow++
						}
					}
				}
			}
			old, _ := decide(cs, cfg.MinGain, offTargetPolicy{})
			result := Judge(cs, cfg)
			fmt.Printf("%s %d targets=%d others=%d old_slower=%d old_without_noise=%s C=%s uncertain=%d\n", filepath.Base(path), i+1, targets, others, slow, old, result.Reason, len(result.Uncertain))
		}
	}
}
