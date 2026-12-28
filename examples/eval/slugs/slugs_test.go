package slugs

import (
	"strings"
	"testing"
)

func TestSlug(t *testing.T) {
	for title, want := range map[string]string{
		"Promoção de Verão!":  "promocao-de-verao-",
		"  10 -- ideias (já)": "10-ideias-ja-",
		"":                    "-",
		"!!!":                 "-",
	} {
		got := Slug(title)
		if len(got) != len(want)+8 || !strings.HasPrefix(got, want) {
			t.Errorf("Slug(%q) = %q, want %q and a code", title, got, want)
		}
	}
	if Slug("a b") == Slug("a-b") {
		t.Error("the code must depend on the title")
	}
}

func BenchmarkSlug(b *testing.B) {
	title := strings.Repeat("Dez ideias para a decoração da casa ", 4)
	b.ReportAllocs()
	for b.Loop() {
		if Slug(title) == "" {
			b.Fatal("empty")
		}
	}
}
