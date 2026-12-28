// Package nearby finds the closest stores to a place.
package nearby

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
)

// Store is a shop on the map.
type Store struct {
	Name     string
	Lat, Lon float64
}

// Map has every store.
type Map struct{ stores []*Store }

type option struct {
	store *Store
	km    float64
}

// Closest returns the names of the n closest stores, the closest one first.
func (m *Map) Closest(lat, lon float64, n int) []string {
	var options []*option
	for _, s := range m.stores {
		options = append(options, &option{store: s, km: distance(lat, lon, s)})
	}
	slices.SortFunc(options, func(a, b *option) int {
		switch {
		case a.km < b.km:
			return -1
		case a.km > b.km:
			return 1
		}
		return 0
	})
	var names []string
	for _, o := range options[:min(max(n, 0), len(options))] {
		names = append(names, o.store.Name)
	}
	return names
}

// distance is good enough for places in the same region.
func distance(lat, lon float64, s *Store) float64 {
	const kmPerDegree = 111.2
	x := (lon - s.Lon) * math.Cos(lat*math.Pi/180)
	return kmPerDegree * math.Hypot(lat-s.Lat, x)
}

// New returns the service with a map of stores.
func New() http.Handler {
	m := &Map{}
	for i := range 3000 {
		m.stores = append(m.stores, &Store{
			Name: "Store " + strconv.Itoa(i),
			Lat:  -30 + float64(i*37%1000)/100, Lon: -55 + float64(i*91%1000)/100,
		})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /closest", func(w http.ResponseWriter, r *http.Request) {
		lat, latErr := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
		lon, lonErr := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
		if latErr != nil || lonErr != nil {
			http.Error(w, "invalid place", http.StatusBadRequest)
			return
		}
		for _, name := range m.Closest(lat, lon, 5) {
			_, _ = fmt.Fprintln(w, name)
		}
	})
	return mux
}
