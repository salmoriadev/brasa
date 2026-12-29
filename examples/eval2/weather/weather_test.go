package weather

import (
	"errors"
	"strings"
	"testing"
)

const file = "time,wind,rain\n10:00,3.5,-2\n10:01,7,-1\n10:02,7,-4\n"

func TestHighest(t *testing.T) {
	for column, want := range map[string]struct {
		when  string
		value float64
	}{"wind": {"10:01", 7}, "rain": {"10:01", -1}} {
		when, value, err := Highest(strings.NewReader(file), column)
		if err != nil || when != want.when || value != want.value {
			t.Errorf("Highest(%q) = %q, %v, %v, want %v", column, when, value, err, want)
		}
	}
	for text, column := range map[string]string{file: "snow", file + "\n": "time", "": "wind"} {
		if _, _, err := Highest(strings.NewReader(text), column); !errors.Is(err, ErrColumn) {
			t.Errorf("Highest of %q: error = %v, want ErrColumn", column, err)
		}
	}
	for _, text := range []string{"time,wind\n10:00,x\n", "time,wind\n10:00\n"} {
		if _, _, err := Highest(strings.NewReader(text), "wind"); err == nil {
			t.Errorf("Highest accepted %q", text)
		}
	}
}

func BenchmarkHighest(b *testing.B) {
	text := "time,wind,rain\n" + strings.Repeat("10:00,3.5,0\n", 300)
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := Highest(strings.NewReader(text), "wind"); err != nil {
			b.Fatal(err)
		}
	}
}
