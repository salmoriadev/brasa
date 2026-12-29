package vitals

import (
	"encoding/json"
	"testing"
)

func TestReading(t *testing.T) {
	for text, want := range map[string]Reading{
		"120/80@08:30": {120, 80, 510}, "99/60@00:00": {99, 60, 0}, "150/101@23:59": {150, 101, 1439},
	} {
		var got Reading
		if err := got.UnmarshalText([]byte(text)); err != nil || got != want {
			t.Errorf("UnmarshalText(%q) = %v, %v, want %v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "120/80", "120/80@24:00", "120/80@08:60", "1200/80@08:30", "120/80@08:30 "} {
		if err := new(Reading).UnmarshalText([]byte(text)); err == nil {
			t.Errorf("UnmarshalText(%q) accepted it", text)
		}
	}
}

func TestSummarize(t *testing.T) {
	var report Report
	if err := json.Unmarshal([]byte(`{"patient":"p","readings":["120/80@08:00","140/70@12:00","130/90@20:00"]}`), &report); err != nil {
		t.Fatal(err)
	}
	if got, want := Summarize(report), (Summary{130, 80, 2}); got != want {
		t.Errorf("Summarize = %v, want %v", got, want)
	}
	if got := Summarize(Report{}); got != (Summary{}) {
		t.Errorf("Summarize of nothing = %v", got)
	}
}

func BenchmarkReport(b *testing.B) {
	data := []byte(`{"patient":"p","readings":["120/80@08:00","140/70@12:00","130/90@20:00"]}`)
	b.ReportAllocs()
	for b.Loop() {
		var report Report
		if err := json.Unmarshal(data, &report); err != nil {
			b.Fatal(err)
		}
	}
}
