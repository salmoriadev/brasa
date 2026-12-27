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
		{
			"valid", http.MethodPost,
			`{"postal_code":"01310-200","items":[{"sku":"ANVIL","quantity":1,"grams":40000,"length_cm":40,"width_cm":20,"height_cm":20}]}`,
			http.StatusOK, `[{"carrier":"Road Freight","price_cents":8820,"days":10,"contents":"1x ANVIL"}]`,
		},
		{"bad postal code", http.MethodPost, `{"postal_code":"1"}`, http.StatusUnprocessableEntity, "invalid postal code"},
		{"not json", http.MethodPost, `parcel`, http.StatusBadRequest, "invalid request body"},
		{"too large", http.MethodPost, `{"postal_code":"` + strings.Repeat("1", maxBody) + `"}`, http.StatusBadRequest, "invalid request body"},
		{"wrong method", http.MethodGet, "", http.StatusMethodNotAllowed, "Method Not Allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, "/quotes", strings.NewReader(tt.body)))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Errorf("body = %s\nwant   %s", got, tt.want)
			}
		})
	}
}
