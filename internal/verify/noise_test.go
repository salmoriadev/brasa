package verify

import (
	"math"
	"testing"
)

func TestSpread(t *testing.T) {
	tests := []struct {
		name    string
		samples []float64
		want    float64
	}{
		{"constant", []float64{5, 5, 5, 5}, 0},
		{"zeros", []float64{0, 0, 0, 0}, 0},
		{"interpolated", []float64{4, 1, 3, 2}, 0.6}, // (3.25-1.75)/2.5
		{"one outlier", []float64{100, 100, 100, 100, 100, 100, 100, 100, 100, 9000}, 0},
		{"zero median", []float64{0, 0, 0, 4, 4}, math.Inf(1)},
	}
	for _, tt := range tests {
		if got := spread(tt.samples); math.Abs(got-tt.want) > 1e-12 && got != tt.want {
			t.Errorf("%s: spread = %v, want %v", tt.name, got, tt.want)
		}
	}
}
