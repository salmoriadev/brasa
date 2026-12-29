package glossary

import (
	"io"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	g := NewGlossary([]Entry{{"Berth", "Place of a ship"}, {"Bollard", "Post to tie a SHIP"}, {"Quay", "Side of the water"}})
	for _, test := range []struct {
		word  string
		limit int
		found int
		want  string
	}{
		{"Ship", 5, 2, "berth: place of a ship\nbollard: post to tie a ship\n"},
		{"ship", 1, 2, "berth: place of a ship\n"},
		{"quay", 5, 1, "quay: side of the water\n"},
		{"plane", 5, 0, ""},
	} {
		var out strings.Builder
		if n, err := g.Find(&out, test.word, test.limit); err != nil || n != test.found || out.String() != test.want {
			t.Errorf("Find(%q, %d) = %d, %v, %q, want %d, %q", test.word, test.limit, n, err, out.String(), test.found, test.want)
		}
	}
}

func BenchmarkFind(b *testing.B) {
	entries := make([]Entry, 200)
	for i := range entries {
		entries[i] = Entry{"Berth", "Place of a ship"}
	}
	g := NewGlossary(entries)
	b.ReportAllocs()
	for b.Loop() {
		if n, err := g.Find(io.Discard, "ship", 5); n != 200 || err != nil {
			b.Fatal(n, err)
		}
	}
}
