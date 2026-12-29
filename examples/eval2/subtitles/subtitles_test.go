package subtitles

import (
	"errors"
	"testing"
	"time"
)

const document = "1\n00:00:01,000 --> 00:00:02,500\nHello\n\n2\n00:59:59,900 --> 01:00:01,000\nBye\n"

func TestShift(t *testing.T) {
	want := "1\n00:00:01,250 --> 00:00:02,750\nHello\n\n2\n01:00:00,150 --> 01:00:01,250\nBye\n"
	if got, err := Shift(document, 250*time.Millisecond); err != nil || got != want {
		t.Errorf("Shift = %q, %v, want %q", got, err, want)
	}
	if got, err := Shift(document, 0); err != nil || got != document {
		t.Errorf("Shift by nothing = %q, %v", got, err)
	}
}

func TestShiftErrors(t *testing.T) {
	for _, text := range []string{
		"00:00:00,500 --> 00:00:02,000\n",
		"00:00:05,000 --> 00:00:04,000\n",
		"00:61:00,000 --> 00:62:00,000\n",
		"0:00:05,000 --> 00:00:06,000\n",
	} {
		if got, err := Shift(text, -time.Second); !errors.Is(err, ErrCue) {
			t.Errorf("Shift(%q) = %q, %v, want ErrCue", text, got, err)
		}
	}
}

func BenchmarkShift(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Shift(document, time.Second); err != nil {
			b.Fatal(err)
		}
	}
}
