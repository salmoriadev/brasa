package plates

import "testing"

func TestCountry(t *testing.T) {
	for plate, want := range map[string]string{
		"ABC1D23": "Brazil", "AB 123 CD": "Argentina", "AB123CD": "Argentina", "SBC 1234": "Uruguay",
		"ABCD 123": "Paraguay", "BCDF·12": "Chile", "BCDF-12": "Chile", "AEIO-12": "", "abc1d23": "", "ABC1D234": "", "": "",
	} {
		if got := Country(plate); got != want {
			t.Errorf("Country(%q) = %q, want %q", plate, got, want)
		}
	}
}

func BenchmarkCountry(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if Country("BCDF-12") != "Chile" {
			b.Fatal("wrong country")
		}
	}
}
