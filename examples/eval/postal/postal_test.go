package postal

import (
	"slices"
	"testing"
)

func TestInvalid(t *testing.T) {
	got := Invalid([]string{
		"Rua A, 10, São José/SC, 88100-000",
		"Rua A, São José/SC, 88100-000",
		"Rua A, 10B - fundos, Rio/RJ, 20000000",
		"Rua A, 10, Rio/rj, 20000-000",
		"",
	})
	if want := []int{1, 3, 4}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func BenchmarkInvalid(b *testing.B) {
	addresses := slices.Repeat([]string{"Rua das Palmeiras, 10 - apto 2, São José/SC, 88100-000"}, 50)
	b.ReportAllocs()
	for b.Loop() {
		if len(Invalid(addresses)) != 0 {
			b.Fatal("valid address refused")
		}
	}
}
