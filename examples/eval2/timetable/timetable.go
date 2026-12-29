// Package timetable prints the departures of a bus terminal.
package timetable

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Departure is a bus that leaves the terminal.
type Departure struct {
	Minute      int // of the day
	Platform    string
	Destination string
	Line        int
}

// Boards returns the text of the board of each platform. The departures must be
// in order.
func Boards(departures []Departure, from int) map[string]string {
	boards := map[string]string{}
	for _, d := range departures {
		if d.Minute < from {
			continue
		}
		boards[d.Platform] += hour(d.Minute) + " " + strconv.Itoa(d.Line) + " " + d.Destination + "\n"
	}
	return boards
}

func hour(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// New returns the service with the departures of a day.
func New() http.Handler {
	destinations := []string{"Airport", "Beach", "University", "Old Town", "Hospital", "Market", "North Hills"}
	var departures []Departure
	for i := range 1440 {
		departures = append(departures, Departure{
			Minute: i, Platform: string(rune('A' + i*7%5)), Destination: destinations[i%len(destinations)], Line: 100 + i%37,
		})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boards", func(w http.ResponseWriter, r *http.Request) {
		from, err := strconv.Atoi(r.URL.Query().Get("from"))
		if err != nil || from < 0 {
			http.Error(w, "invalid minute", http.StatusBadRequest)
			return
		}
		boards := Boards(departures, from)
		var page strings.Builder
		for _, platform := range slices.Sorted(maps.Keys(boards)) {
			page.WriteString("Platform " + platform + "\n")
			page.WriteString(boards[platform])
		}
		_, _ = io.WriteString(w, page.String())
	})
	return mux
}
