package auditlog

import (
	"slices"
	"testing"
)

func TestLines(t *testing.T) {
	in := []string{
		"user=7 token=abc action=login",
		"PASSWORD=x;y next=1 password=z",
		"mytoken=1 token= done",
		"",
	}
	want := []string{
		"user=7 token=*** action=login",
		"PASSWORD=*** next=1 password=***",
		"mytoken=1 token= done",
		"",
	}
	original := slices.Clone(in)
	if got := NewRedactor("token", "password").Lines(in); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !slices.Equal(in, original) {
		t.Error("the input changed")
	}
}

func BenchmarkLines(b *testing.B) {
	r := NewRedactor("token", "password", "phone")
	lines := slices.Repeat([]string{"level=info user=1 token=abc phone=123 status=ok"}, 10)
	b.ReportAllocs()
	for b.Loop() {
		if len(r.Lines(lines)) != 10 {
			b.Fatal("missing lines")
		}
	}
}
