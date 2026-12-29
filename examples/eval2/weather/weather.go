// Package weather answers questions about the measures of weather stations.
package weather

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// ErrColumn means that the file does not have the column.
var ErrColumn = errors.New("unknown column")

// Highest returns the biggest value of a column and when it was measured. The
// first column of the file has the times.
func Highest(file io.Reader, column string) (when string, value float64, err error) {
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		return "", 0, err
	}
	if len(rows) == 0 {
		return "", 0, ErrColumn
	}
	position := slices.Index(rows[0], column)
	if position < 1 {
		return "", 0, ErrColumn
	}
	for _, row := range rows[1:] {
		measure, err := strconv.ParseFloat(row[position], 64)
		if err != nil {
			return "", 0, err
		}
		if when == "" || measure > value {
			when, value = row[0], measure
		}
	}
	return when, value, nil
}

// New returns the service with the files of some stations.
func New() http.Handler {
	stations := map[string]string{}
	for s, name := range []string{"coast", "valley", "mountain"} {
		var file strings.Builder
		file.WriteString("time,temperature,humidity,pressure,wind,gust,rain,battery\n")
		for i := range 24 * 60 {
			_, _ = fmt.Fprintf(&file, "%02d:%02d,%d.%d,%d,%d,%d,%d,%d,%d\n",
				i/60, i%60, 12+s*3+i/144, i%10, 40+i%50, 990+i%30, i%35, i%60, i%3, 100-i/60)
		}
		stations[name] = file.String()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stations/{station}/highest/{column}", func(w http.ResponseWriter, r *http.Request) {
		file, ok := stations[r.PathValue("station")]
		if !ok {
			http.Error(w, "station not found", http.StatusNotFound)
			return
		}
		when, value, err := Highest(strings.NewReader(file), r.PathValue("column"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, "%s %.1f\n", when, value)
	})
	return mux
}
