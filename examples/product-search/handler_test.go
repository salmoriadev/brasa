package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/salmoriadev/brasa/examples/product-search/catalog"
)

func TestHandler(t *testing.T) {
	handler := newHandler(seed())
	tests := []struct {
		name, method, path string
		status, results    int
	}{
		{"default limit", http.MethodGet, "/products", http.StatusOK, defaultResults},
		{"limit", http.MethodGet, "/products?limit=3", http.StatusOK, 3},
		{"limit above the maximum", http.MethodGet, "/products?limit=1000", http.StatusOK, maxResults},
		{"filters", http.MethodGet, "/products?category=home&tag=season-0&max_price=600&limit=50", http.StatusOK, 10},
		{"nothing found", http.MethodGet, "/products?category=food", http.StatusOK, 0},
		{"bad limit", http.MethodGet, "/products?limit=x", http.StatusBadRequest, -1},
		{"zero limit", http.MethodGet, "/products?limit=0", http.StatusBadRequest, -1},
		{"bad price", http.MethodGet, "/products?max_price=1.5", http.StatusBadRequest, -1},
		{"zero price", http.MethodGet, "/products?max_price=0", http.StatusBadRequest, -1},
		{"wrong method", http.MethodPost, "/products", http.StatusMethodNotAllowed, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if tt.results < 0 {
				return
			}
			var got []catalog.Product
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got == nil || len(got) != tt.results {
				t.Errorf("got %d products (nil: %t), want %d", len(got), got == nil, tt.results)
			}
		})
	}
}
