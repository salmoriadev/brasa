// Package vitals summarizes the blood pressure readings sent by home monitors.
package vitals

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
)

// ErrReading means that a reading is not like 120/80@08:30.
var ErrReading = errors.New("invalid reading")

// Reading is one measure and the minute of the day when it was taken.
type Reading struct{ Systolic, Diastolic, Minute int }

// UnmarshalText reads the format of the monitors.
func (r *Reading) UnmarshalText(text []byte) error {
	reading := regexp.MustCompile(`^(\d{2,3})/(\d{2,3})@([01]\d|2[0-3]):([0-5]\d)$`)
	parts := reading.FindSubmatch(text)
	if parts == nil {
		return ErrReading
	}
	var numbers [4]int
	for i, part := range parts[1:] {
		n, err := strconv.Atoi(string(part))
		if err != nil {
			return err
		}
		numbers[i] = n
	}
	*r = Reading{Systolic: numbers[0], Diastolic: numbers[1], Minute: numbers[2]*60 + numbers[3]}
	return nil
}

// Report is what a monitor sends once a day.
type Report struct {
	Patient  string    `json:"patient"`
	Readings []Reading `json:"readings"`
}

// Summary has the averages of a report and how many readings were high.
type Summary struct{ Systolic, Diastolic, High int }

// Summarize returns the zero value for a report without readings.
func Summarize(report Report) Summary {
	var s Summary
	for _, r := range report.Readings {
		s.Systolic += r.Systolic
		s.Diastolic += r.Diastolic
		if r.Systolic >= 140 || r.Diastolic >= 90 {
			s.High++
		}
	}
	if n := len(report.Readings); n > 0 {
		s.Systolic /= n
		s.Diastolic /= n
	}
	return s
}

// New returns the service.
func New() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reports", func(w http.ResponseWriter, r *http.Request) {
		var report Report
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&report); err != nil {
			http.Error(w, "invalid report", http.StatusBadRequest)
			return
		}
		s := Summarize(report)
		_, _ = fmt.Fprintf(w, "%d/%d high=%d\n", s.Systolic, s.Diastolic, s.High)
	})
	return mux
}
