package nearby

import (
	"slices"
	"testing"
)

func TestClosest(t *testing.T) {
	m := &Map{stores: []*Store{{"far", -20, -40}, {"near", -27.5, -48.5}, {"nearer", -27.6, -48.5}}}
	for n, want := range map[int][]string{0: nil, -1: nil, 2: {"nearer", "near"}, 9: {"nearer", "near", "far"}} {
		if got := m.Closest(-27.7, -48.5, n); !slices.Equal(got, want) {
			t.Errorf("Closest %d = %v, want %v", n, got, want)
		}
	}
}

func BenchmarkClosest(b *testing.B) {
	m := &Map{}
	for i := range 1000 {
		m.stores = append(m.stores, &Store{Name: "s", Lat: float64(i * 37 % 100), Lon: float64(i % 90)})
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(m.Closest(10, 10, 5)) != 5 {
			b.Fatal("missing stores")
		}
	}
}
