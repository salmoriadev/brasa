package prices

import (
	"slices"
	"testing"
)

func TestSmooth(t *testing.T) {
	history := []float64{10, 90, 12, 11, 13}
	for days, want := range map[int][]float64{
		0: {10, 90, 12, 11, 13},
		1: {50, 12, 12, 12, 12},
		9: {12, 12, 12, 12, 12},
	} {
		if got := Smooth(history, days); !slices.Equal(got, want) {
			t.Errorf("%d days: %v, want %v", days, got, want)
		}
	}
	if !slices.Equal(history, []float64{10, 90, 12, 11, 13}) {
		t.Error("the history changed")
	}
	if got := Smooth(nil, 3); len(got) != 0 {
		t.Errorf("no history: %v", got)
	}
}

func BenchmarkSmooth(b *testing.B) {
	history := make([]float64, 365)
	for i := range history {
		history[i] = float64(i * 37 % 100)
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(Smooth(history, 15)) != 365 {
			b.Fatal("missing days")
		}
	}
}
