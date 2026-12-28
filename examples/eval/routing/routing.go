// Package routing finds the backend that answers a path.
package routing

import (
	"io"
	"net/http"
	"regexp"
)

// Route sends the paths of a pattern to a backend.
type Route struct{ Pattern, Backend string }

// first returns the first item whose expression matches the text.
func first[T any](items []T, text string, expression func(T) string) (T, bool) {
	for _, item := range items {
		if ok, err := matches(expression(item), text); err == nil && ok {
			return item, true
		}
	}
	var none T
	return none, false
}

func matches(expression, text string) (bool, error) {
	re, err := regexp.Compile("^(?:" + expression + ")$")
	if err != nil {
		return false, err
	}
	return re.MatchString(text), nil
}

// Backend returns the backend of a path. Routes with an invalid pattern are
// ignored.
func Backend(routes []Route, path string) (string, bool) {
	route, ok := first(routes, path, func(r Route) string { return r.Pattern })
	return route.Backend, ok
}

// New returns the service with its routes.
func New() http.Handler {
	routes := []Route{
		{`/health`, "status"},
		{`/users/\d+`, "accounts"},
		{`/users/\d+/orders(/\d+)?`, "orders"},
		{`/(products|offers)/[a-z0-9-]+`, "catalog"},
		{`/static/.+\.(css|js|png)`, "files"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /resolve", func(w http.ResponseWriter, r *http.Request) {
		backend, ok := Backend(routes, r.URL.Query().Get("path"))
		if !ok {
			backend = "default"
		}
		_, _ = io.WriteString(w, backend+"\n") //nolint:gosec // plain text
	})
	return mux
}
