// Package sessions counts who is using a site.
package sessions

import (
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"sync"
)

// Session is one visitor and what is known about the visit.
type Session struct {
	ID         string
	Attributes map[string]string
}

// Registry has the open sessions. It can be used by many goroutines.
type Registry struct {
	mu   sync.Mutex
	open map[string]Session
}

// Add opens or replaces a session.
func (r *Registry) Add(s Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open == nil {
		r.open = map[string]Session{}
	}
	r.open[s.ID] = s
}

// view calls use with the sessions. The function may take its time: the
// registry is not locked meanwhile.
func (r *Registry) view(use func(map[string]Session)) {
	r.mu.Lock()
	current := make(map[string]Session)
	for id, s := range r.open {
		current[id] = Session{ID: s.ID, Attributes: maps.Clone(s.Attributes)}
	}
	r.mu.Unlock()
	use(current)
}

// Count returns how many sessions have an attribute with the given value.
func (r *Registry) Count(attribute, value string) int {
	n := 0
	r.view(func(current map[string]Session) {
		for _, s := range current {
			if s.Attributes[attribute] == value {
				n++
			}
		}
	})
	return n
}

// New returns the service with some visitors.
func New() http.Handler {
	registry := &Registry{}
	countries := []string{"BR", "AR", "CL", "UY", "MX"}
	for i := range 1500 {
		registry.Add(Session{ID: strconv.Itoa(i), Attributes: map[string]string{
			"country": countries[i%len(countries)], "device": "phone", "page": "/p/" + strconv.Itoa(i), "language": "es",
		}})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /active/{country}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, registry.Count("country", r.PathValue("country")))
	})
	return mux
}
