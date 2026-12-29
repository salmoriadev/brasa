package genes

import (
	"strings"
	"testing"
)

func TestOpposite(t *testing.T) {
	for sample, want := range map[string]string{"": "", "A": "T", "AACG": "CGTT", "GNT": "ANC"} {
		if got := Opposite(sample); got != want {
			t.Errorf("Opposite(%q) = %q, want %q", sample, got, want)
		}
	}
}

func TestLocate(t *testing.T) {
	const reference = "TTTTACGGATTTT"
	for sample, want := range map[string]Match{
		"ACGGA":         {4, 0, false},
		"ACGCA":         {4, 1, false},
		"TCCGT":         {4, 0, true},
		"TTTTACGGATTTT": {0, 0, false},
	} {
		if got, ok := Locate(reference, sample); !ok || got != want {
			t.Errorf("Locate(%q) = %v, %t, want %v", sample, got, ok, want)
		}
	}
	if got, ok := Locate("ACG", "ACGT"); ok {
		t.Errorf("a sample longer than the reference was found at %v", got)
	}
}

func BenchmarkLocate(b *testing.B) {
	reference, sample := strings.Repeat("ACGGTCA", 60), strings.Repeat("GGTCA", 30)
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := Locate(reference, sample); !ok {
			b.Fatal("not found")
		}
	}
}
