package timetable

import (
	"maps"
	"testing"
)

func TestBoards(t *testing.T) {
	departures := []Departure{{59, "A", "Beach", 7}, {60, "B", "Airport", 10}, {61, "A", "Market", 8}, {1439, "B", "Beach", 7}}
	for from, want := range map[int]map[string]string{
		0:    {"A": "00:59 7 Beach\n01:01 8 Market\n", "B": "01:00 10 Airport\n23:59 7 Beach\n"},
		61:   {"A": "01:01 8 Market\n", "B": "23:59 7 Beach\n"},
		1440: {},
	} {
		if got := Boards(departures, from); !maps.Equal(got, want) {
			t.Errorf("Boards from %d = %q, want %q", from, got, want)
		}
	}
}

func BenchmarkBoards(b *testing.B) {
	var departures []Departure
	for i := range 500 {
		departures = append(departures, Departure{i, string(rune('A' + i%4)), "Beach", i % 9})
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(Boards(departures, 0)) != 4 {
			b.Fatal("wrong number of boards")
		}
	}
}
