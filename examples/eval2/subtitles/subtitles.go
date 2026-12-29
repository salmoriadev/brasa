// Package subtitles moves the subtitles of a video in time.
package subtitles

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrCue means that the times of a subtitle cannot be used.
var ErrCue = errors.New("invalid subtitle time")

type shifter struct {
	times *regexp.Regexp
	by    time.Duration
}

func newShifter(by time.Duration) *shifter {
	const clock = `(\d{2}):([0-5]\d):([0-5]\d),(\d{3})`
	return &shifter{times: regexp.MustCompile(`^` + clock + ` --> ` + clock + `$`), by: by}
}

// line returns a line with its times moved. A line without times is returned as
// it is.
func (s *shifter) line(line string) (string, error) {
	if !strings.Contains(line, " --> ") {
		return line, nil
	}
	parts := s.times.FindStringSubmatch(line)
	if parts == nil {
		return "", ErrCue
	}
	from, to := duration(parts[1:5])+s.by, duration(parts[5:9])+s.by
	if from < 0 || to < from {
		return "", ErrCue
	}
	return clock(from) + " --> " + clock(to), nil
}

func duration(parts []string) time.Duration {
	units := [4]time.Duration{time.Hour, time.Minute, time.Second, time.Millisecond}
	var d time.Duration
	for i, part := range parts {
		n, _ := strconv.Atoi(part) // only digits get here
		d += time.Duration(n) * units[i]
	}
	return d
}

func clock(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// Shift moves every subtitle of an SRT document.
func Shift(document string, by time.Duration) (string, error) {
	s := newShifter(by)
	var moved strings.Builder
	moved.Grow(len(document))
	for line := range strings.Lines(document) {
		text, err := s.line(strings.TrimRight(line, "\r\n"))
		if err != nil {
			return "", err
		}
		moved.WriteString(text)
		moved.WriteByte('\n')
	}
	return moved.String(), nil
}

// New returns the service with the parts of a video. A player asks for one part
// at a time.
func New() http.Handler {
	parts := make([]string, 12)
	for p := range parts {
		var part strings.Builder
		for i := range 25 {
			start := time.Duration(p*25+i) * 4 * time.Second
			_, _ = fmt.Fprintf(&part, "%d\n%s --> %s\nThis is what they say in line %d,\nand it goes on.\n\n",
				i+1, clock(start), clock(start+3500*time.Millisecond), i)
		}
		parts[p] = part.String()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /parts/{part}", func(w http.ResponseWriter, r *http.Request) {
		part, err := strconv.Atoi(r.PathValue("part"))
		if err != nil || part < 0 || part >= len(parts) {
			http.Error(w, "part not found", http.StatusNotFound)
			return
		}
		by, err := time.ParseDuration(r.URL.Query().Get("shift"))
		if err != nil {
			http.Error(w, "invalid shift", http.StatusBadRequest)
			return
		}
		moved, err := Shift(parts[part], by)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, moved)
	})
	return mux
}
