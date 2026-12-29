package subway

import (
	"slices"
	"strconv"
	"testing"
)

func TestTrip(t *testing.T) {
	n := Network{}
	n.Connect("a", "b", "c", "d", "e")
	n.Connect("b", "x", "e")
	n.Connect("y", "z")
	for _, test := range []struct {
		from, to string
		want     []string
	}{
		{"a", "e", []string{"a", "b", "x", "e"}},
		{"e", "c", []string{"e", "d", "c"}},
		{"a", "a", []string{"a"}},
		{"a", "z", nil},
		{"a", "none", nil},
		{"none", "none", nil},
	} {
		if got := n.Trip(test.from, test.to); !slices.Equal(got, test.want) {
			t.Errorf("Trip(%q, %q) = %q, want %q", test.from, test.to, got, test.want)
		}
	}
}

func BenchmarkTrip(b *testing.B) {
	n := Network{}
	for i := range 200 {
		n.Connect(strconv.Itoa(i), strconv.Itoa(i+1))
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(n.Trip("0", "200")) != 201 {
			b.Fatal("wrong trip")
		}
	}
}
