package rules

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
)

// TestDefaultThresholdsOnCalibrationProfiles checks every collection the limits
// were calculated from: each known defect is reported and nothing else is.
func TestDefaultThresholdsOnCalibrationProfiles(t *testing.T) {
	checkProfiles(t, "2026-12-29-calibration", map[string][]finding.RuleID{
		"address-intake": {finding.RuleRegexHot, finding.RuleGCPressure},
		"invoice-export": {finding.RuleConcatLoop, finding.RuleGCPressure},
		"product-search": {finding.RuleGCPressure},
		"shipping-quote": nil,
	})
}

func TestIndependentStockKeys(t *testing.T) {
	checkProfiles(t, "2026-12-29-stock-total", map[string][]finding.RuleID{"stock-total": nil})
}

func checkProfiles(t *testing.T, directory string, want map[string][]finding.RuleID) {
	t.Helper()
	read := func(t *testing.T, path string) *profile.Profile {
		t.Helper()
		f, err := os.Open(path) //nolint:gosec // a fixed path of the repository
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		p, err := profile.Parse(f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	root := filepath.Join("..", "..")
	for service, rules := range want {
		for _, run := range []string{"run-1", "run-2", "run-3"} {
			t.Run(service+"/"+run, func(t *testing.T) {
				dir := filepath.Join(root, "docs", "results", directory, service, run)
				in := Input{
					Service: service, Module: "github.com/salmoriadev/brasa/examples/" + service,
					CPU: read(t, filepath.Join(dir, "cpu.pb.gz")), Heap: read(t, filepath.Join(dir, "heap.pb.gz")),
					Source: os.DirFS(filepath.Join(root, "examples", service)),
				}
				var got []finding.RuleID
				for _, rule := range All() {
					o := rule.Evaluate(in, DefaultThresholds())
					if o.Status == StatusInsufficientData {
						t.Errorf("%s: insufficient data: %s", o.Rule, o.Detail)
					}
					for _, f := range o.Findings {
						got = append(got, f.Rule)
					}
				}
				if !slices.Equal(got, rules) {
					t.Errorf("got %v, want %v", got, rules)
				}
			})
		}
	}
}
