package badges

import "testing"

func TestPage(t *testing.T) {
	got := Page([]Guest{{"Ana", "ACME"}, {"Bruno", "Long Company"}}, 12)
	if want := "[ Ana, ACME  ]\n[Bruno, Long Company]\n"; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Page(nil, 12); got != "" {
		t.Errorf("no guests: %q", got)
	}
}

func BenchmarkPage(b *testing.B) {
	guests := make([]Guest, 200)
	for i := range guests {
		guests[i] = Guest{"Guest", "Company"}
	}
	b.ReportAllocs()
	for b.Loop() {
		if Page(guests, 60) == "" {
			b.Fatal("empty")
		}
	}
}
