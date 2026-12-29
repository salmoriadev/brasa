package tracks

import (
	"slices"
	"testing"
)

func TestPath(t *testing.T) {
	track := Track{{0, 0}, {1, 0}, {3, 4}, {3, 5}, {10.26, 5}}
	for distance, want := range map[float64]string{
		0:   "M0.0 0.0 L1.0 0.0 L3.0 4.0 L3.0 5.0 L10.3 5.0",
		2:   "M0.0 0.0 L3.0 4.0 L10.3 5.0",
		100: "M0.0 0.0",
	} {
		if got := Path(track, distance); got != want {
			t.Errorf("Path at %v = %q, want %q", distance, got, want)
		}
	}
	if got := Path(nil, 0); got != "" {
		t.Errorf("Path of nothing = %q", got)
	}
}

func TestApartStops(t *testing.T) {
	var got []Point
	for p := range (Track{{0, 0}, {1, 1}, {2, 2}}).Apart(0) {
		got = append(got, p)
		if len(got) == 2 {
			break
		}
	}
	if !slices.Equal(got, []Point{{0, 0}, {1, 1}}) {
		t.Errorf("got %v", got)
	}
}

func BenchmarkPath(b *testing.B) {
	var track Track
	for i := range 500 {
		track = append(track, Point{float64(i), float64(i % 50)})
	}
	b.ReportAllocs()
	for b.Loop() {
		if Path(track, 1) == "" {
			b.Fatal("empty path")
		}
	}
}
