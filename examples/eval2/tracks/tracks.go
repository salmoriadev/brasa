// Package tracks draws the path of a run as an SVG image.
package tracks

import (
	"io"
	"iter"
	"math"
	"net/http"
	"strconv"
)

// Point is a place on the image, in pixels.
type Point struct{ X, Y float64 }

// Track is the path of a run.
type Track []Point

// Apart returns the points that are at least the given distance from the last
// one returned.
func (t Track) Apart(distance float64) iter.Seq[Point] {
	return func(yield func(Point) bool) {
		var last Point
		for i, p := range t {
			if i > 0 && math.Hypot(p.X-last.X, p.Y-last.Y) < distance {
				continue
			}
			if !yield(p) {
				return
			}
			last = p
		}
	}
}

// Path returns the commands that draw the track, in the format of the "d"
// attribute of SVG.
func Path(t Track, distance float64) string {
	path := ""
	for p := range t.Apart(distance) {
		command := " L"
		if path == "" {
			command = "M"
		}
		path += command + coordinate(p.X) + " " + coordinate(p.Y)
	}
	return path
}

func coordinate(n float64) string { return strconv.FormatFloat(n, 'f', 1, 64) }

// New returns the service with some runs.
func New() http.Handler {
	runs := map[string]Track{}
	for name, laps := range map[string]float64{"park": 3, "lake": 5, "city": 1} {
		for i := range 2500 {
			angle := 2 * math.Pi * laps * float64(i) / 2500
			radius := 200 + 30*math.Sin(angle*7/laps)
			runs[name] = append(runs[name], Point{X: 256 + radius*math.Cos(angle), Y: 256 + radius*math.Sin(angle)})
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runs/{name}", func(w http.ResponseWriter, r *http.Request) {
		run, ok := runs[r.PathValue("name")]
		distance, err := strconv.ParseFloat(r.URL.Query().Get("distance"), 64)
		if !ok || err != nil {
			http.Error(w, "run not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><path fill="none" stroke="red" d="`)
		_, _ = io.WriteString(w, Path(run, distance))
		_, _ = io.WriteString(w, `"/></svg>`)
	})
	return mux
}
