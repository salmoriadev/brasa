// Package calendars exports events in the format of calendar programs.
package calendars

import (
	"net/http"
	"strconv"
	"time"
)

// Event is an appointment.
type Event struct {
	ID      int
	Title   string
	Start   time.Time
	Minutes int
}

// Export returns an iCalendar document with the events.
func Export(events []Event) []byte {
	document := make([]byte, 0, 64+160*len(events))
	document = append(document, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n"...)
	for _, e := range events {
		document = appendEvent(document, e)
	}
	return append(document, "END:VCALENDAR\r\n"...)
}

func appendEvent(document []byte, e Event) []byte {
	document = append(document, "BEGIN:VEVENT\r\nUID:"...)
	document = strconv.AppendInt(document, int64(e.ID), 10)
	document = append(document, "@calendars.example\r\nDTSTART:"...)
	document = appendTime(document, e.Start)
	document = append(document, "\r\nDTEND:"...)
	document = appendTime(document, e.Start.Add(time.Duration(e.Minutes)*time.Minute))
	document = append(document, "\r\nSUMMARY:"...)
	for i := range len(e.Title) {
		switch c := e.Title[i]; c {
		case '\n':
			document = append(document, `\n`...)
		case ',', ';', '\\':
			document = append(document, '\\', c)
		default:
			document = append(document, c)
		}
	}
	return append(document, "\r\nEND:VEVENT\r\n"...)
}

func appendTime(document []byte, t time.Time) []byte {
	return t.UTC().AppendFormat(document, "20060102T150405Z")
}

// New returns the service with some calendars.
func New() http.Handler {
	first := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	calendars := map[string][]Event{}
	for name, size := range map[string]int{"team": 700, "school": 300, "holidays": 40} {
		for i := range size {
			calendars[name] = append(calendars[name], Event{
				ID: i, Title: "Meeting " + strconv.Itoa(i) + ", room " + strconv.Itoa(i%9),
				Start: first.Add(time.Duration(i) * 5 * time.Hour), Minutes: 30 + i%4*15,
			})
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /calendars/{name}", func(w http.ResponseWriter, r *http.Request) {
		events, ok := calendars[r.PathValue("name")]
		if !ok {
			http.Error(w, "calendar not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write(Export(events))
	})
	return mux
}
