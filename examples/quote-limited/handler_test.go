package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
	tests := []struct {
		name, method, body string
		status             int
		want               string
	}{
		{"valid", http.MethodPost, `{"grams":[50000]}`, http.StatusOK, `[{"carrier":"Road Freight","price_cents":7700,"boxes":[[0]]}]`},
		{"no items", http.MethodPost, `{}`, http.StatusUnprocessableEntity, "invalid order: it must have from 1 to 14 items"},
		{"not json", http.MethodPost, `order`, http.StatusBadRequest, "invalid request body"},
		{"too large", http.MethodPost, `{"grams":[` + strings.Repeat("1,", maxBody) + `1]}`, http.StatusBadRequest, "invalid request body"},
		{"wrong method", http.MethodGet, "", http.StatusMethodNotAllowed, "Method Not Allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, "/splits", strings.NewReader(tt.body)))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Errorf("body = %s\nwant   %s", got, tt.want)
			}
		})
	}
}
