package main

import (
	"net/http/httptest"
	"testing"
)

func TestStock(t *testing.T) {
	h := newHandler()
	for _, tc := range []struct{ warehouse, want string }{
		{"north", "3584\n"}, {"south", "7168\n"}, {"west", "10752\n"}, {"unknown", "0\n"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", "/stock/"+tc.warehouse, nil))
		if w.Code != 200 || w.Body.String() != tc.want {
			t.Errorf("%s: got %d %q, want 200 %q", tc.warehouse, w.Code, w.Body.String(), tc.want)
		}
	}
}
