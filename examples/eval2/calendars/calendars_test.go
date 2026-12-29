package calendars

import (
	"testing"
	"time"
)

func TestExport(t *testing.T) {
	start := time.Date(2026, 3, 1, 23, 30, 0, 0, time.FixedZone("", -3*3600))
	got := string(Export([]Event{{ID: 7, Title: "Lunch, then\ntalk", Start: start, Minutes: 45}}))
	want := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\nUID:7@calendars.example\r\nDTSTART:20260302T023000Z\r\nDTEND:20260302T031500Z\r\n" +
		"SUMMARY:Lunch\\, then\\ntalk\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	if got != want {
		t.Errorf("Export = %q, want %q", got, want)
	}
	if got := string(Export(nil)); got != "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n" {
		t.Errorf("Export of nothing = %q", got)
	}
}

func BenchmarkExport(b *testing.B) {
	events := make([]Event, 200)
	for i := range events {
		events[i] = Event{ID: i, Title: "Meeting", Minutes: 30}
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(Export(events)) == 0 {
			b.Fatal("empty document")
		}
	}
}
