package masks

import (
	"strconv"
	"testing"
)

func TestCount(t *testing.T) {
	f := &Formats{}
	codes := []string{"AB-12", "ab-1", "A.B", "AxB", "7"}
	for range 2 {
		for mask, want := range map[string]int{"AA-99": 1, "A.A": 1, "9": 1, "AAA": 1, "": 0} {
			if got, err := f.Count(mask, codes); err != nil || got != want {
				t.Errorf("Count(%q) = %d, %v, want %d", mask, got, err, want)
			}
		}
	}
	for i := range 3 * maxFormats {
		if _, err := f.Count("A-"+strconv.Itoa(i), codes); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.known) > maxFormats {
		t.Errorf("%d formats in memory", len(f.known))
	}
}

func BenchmarkCount(b *testing.B) {
	f := &Formats{}
	codes := []string{"BR-1000", "BR-10000", "x1", "x22"}
	b.ReportAllocs()
	for b.Loop() {
		if n, err := f.Count("AA-9999", codes); n != 1 || err != nil {
			b.Fatal(n, err)
		}
	}
}
