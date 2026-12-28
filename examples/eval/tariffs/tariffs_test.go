package tariffs

import "testing"

func TestTotal(t *testing.T) {
	table := Table{"SC": 1700, "SC/books": 0}
	for region, want := range map[string]struct {
		cents   int
		summary string
	}{
		"SC": {17 + 1, "2 of 3 products taxed"},
		"XX": {0, "0 of 3 products taxed"},
	} {
		cents, summary := table.Total(region, []Line{{"toys", 100}, {"books", 5000}, {"toys", 3}})
		if cents != want.cents || summary != want.summary {
			t.Errorf("%s: %d, %q, want %d, %q", region, cents, summary, want.cents, want.summary)
		}
	}
}

func BenchmarkTotal(b *testing.B) {
	table := Table{"SC": 1700, "SC/food": 700}
	lines := make([]Line, 200)
	for i := range lines {
		lines[i] = Line{Kind: "food", Cents: i}
	}
	b.ReportAllocs()
	for b.Loop() {
		if cents, _ := table.Total("SC", lines); cents == 0 {
			b.Fatal("no taxes")
		}
	}
}
