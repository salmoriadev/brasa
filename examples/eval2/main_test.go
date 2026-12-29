package main

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every service answers its own load, and every directory with a load is a
// service.
func TestLoads(t *testing.T) {
	loads, err := filepath.Glob("*/testdata/requests.txt")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, load := range loads {
		name := filepath.Dir(filepath.Dir(load))
		found = append(found, name)
		create := services[name]
		if create == nil {
			t.Errorf("%s is not registered", name)
			continue
		}
		handler := create()
		data, err := os.ReadFile(load)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			method, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
			path, body, _ := strings.Cut(rest, " ")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body)))
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Errorf("%s: %s = %d with %d bytes", name, line, rec.Code, rec.Body.Len())
			}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: GET / = %d", name, rec.Code)
		}
	}
	if want := slices.Sorted(maps.Keys(services)); !slices.Equal(found, want) {
		t.Errorf("loads of %v\nservices %v", found, want)
	}
}
