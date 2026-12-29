// Package wildfire simulates how a fire spreads in a forest.
package wildfire

import (
	"fmt"
	"net/http"
	"strconv"
)

// What a place of the forest can be.
const (
	Empty byte = iota
	Tree
	Fire
	Ash
)

// Forest is a square of places, one row after the other.
type Forest struct {
	Side   int
	Places []byte
}

// Burn returns the forest after some steps. In each one, the trees next to the
// fire burn and the fire becomes ash. The forest received does not change.
func Burn(forest Forest, steps int) Forest {
	now := append([]byte(nil), forest.Places...)
	next := make([]byte, len(now))
	for range steps {
		for i, place := range now {
			switch {
			case place == Fire:
				place = Ash
			case place == Tree && nextToFire(now, forest.Side, i):
				place = Fire
			}
			next[i] = place
		}
		now, next = next, now
	}
	return Forest{Side: forest.Side, Places: now}
}

func nextToFire(places []byte, side, i int) bool {
	column := i % side
	return column > 0 && places[i-1] == Fire ||
		column < side-1 && places[i+1] == Fire ||
		i >= side && places[i-side] == Fire ||
		i+side < len(places) && places[i+side] == Fire
}

// Count returns how many places are of a kind.
func (f Forest) Count(kind byte) int {
	n := 0
	for _, place := range f.Places {
		if place == kind {
			n++
		}
	}
	return n
}

// New returns the service with a forest that has a fire in the middle.
func New() http.Handler {
	const side = 128
	forest := Forest{Side: side, Places: make([]byte, side*side)}
	for i := range forest.Places {
		if i*i%11 != 5 {
			forest.Places[i] = Tree
		}
	}
	forest.Places[side*side/2+side/2] = Fire
	mux := http.NewServeMux()
	mux.HandleFunc("GET /forecast/{steps}", func(w http.ResponseWriter, r *http.Request) {
		steps, err := strconv.Atoi(r.PathValue("steps"))
		if err != nil || steps < 0 || steps > 500 {
			http.Error(w, "invalid number of steps", http.StatusBadRequest)
			return
		}
		after := Burn(forest, steps)
		_, _ = fmt.Fprintf(w, "trees=%d fire=%d ash=%d\n", after.Count(Tree), after.Count(Fire), after.Count(Ash))
	})
	return mux
}
