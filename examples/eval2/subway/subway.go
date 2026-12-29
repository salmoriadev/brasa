// Package subway finds the trip with the fewest stops between two stations.
package subway

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Network has the neighbors of each station.
type Network map[string][]string

// Connect adds the stations of a line, in order, in both directions.
func (n Network) Connect(stations ...string) {
	for i := 1; i < len(stations); i++ {
		a, b := stations[i-1], stations[i]
		n[a] = append(n[a], b)
		n[b] = append(n[b], a)
	}
}

// Trip returns the stations from one place to another, both included, or nil if
// there is no way.
func (n Network) Trip(from, to string) []string {
	if _, ok := n[from]; !ok {
		return nil
	}
	seen := map[string]bool{from: true}
	trips := [][]string{{from}}
	for len(trips) > 0 {
		trip := trips[0]
		trips = trips[1:]
		last := trip[len(trip)-1]
		if last == to {
			return trip
		}
		for _, next := range n[last] {
			if !seen[next] {
				seen[next] = true
				trips = append(trips, append(slices.Clone(trip), next))
			}
		}
	}
	return nil
}

// New returns the service with a city of crossing lines.
func New() http.Handler {
	const lines, stops = 12, 48
	network := Network{}
	name := func(line, stop int) string { return "L" + strconv.Itoa(line) + "-" + strconv.Itoa(stop) }
	for line := range lines {
		var stations []string
		for stop := range stops {
			stations = append(stations, name(line, stop))
		}
		network.Connect(stations...)
		if line > 0 {
			for stop := line % 5; stop < stops; stop += 6 {
				network.Connect(name(line-1, stop), name(line, stop))
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /trips/{from}/{to}", func(w http.ResponseWriter, r *http.Request) {
		trip := network.Trip(r.PathValue("from"), r.PathValue("to"))
		if trip == nil {
			http.Error(w, "trip not found", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, strings.Join(trip, " > ")+"\n") //nolint:gosec // only the stations above
	})
	return mux
}
