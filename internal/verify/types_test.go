package verify

import "testing"

func TestDefaultBenchmarkConfigMatchesSpecification(t *testing.T) {
	c := DefaultBenchmarkConfig()
	if c.Count < 10 {
		t.Errorf("Count = %d, want at least 10", c.Count)
	}
	if c.Alpha != 0.05 {
		t.Errorf("Alpha = %v, want 0.05", c.Alpha)
	}
	if c.MinGain != 0.05 {
		t.Errorf("MinGain = %v, want 0.05", c.MinGain)
	}
}
