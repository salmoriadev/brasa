package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
	const incomplete = `{"error":"label does not contain a complete address"}`
	tests := []struct {
		name, method, body string
		status             int
		want               string
	}{
		{
			"results in the order of the labels", http.MethodPost,
			`{"labels":["Rua Um, 1","Rua Um, 1\nCentro - Santos/SP\n11010000","Rua Um, 1\nCentro - Santos/XX\n11010000"]}`,
			http.StatusOK,
			`[` + incomplete + `,{"address":{"street":"Rua Um","number":"1","district":"Centro","city":"Santos","state":"SP",` +
				`"postal_code":"11010-000"}},{"error":"unknown state: XX"}]`,
		},
		{
			"most labels allowed", http.MethodPost, `{"labels":[""` + strings.Repeat(`,""`, maxLabels-1) + `]}`,
			http.StatusOK, `[` + incomplete + strings.Repeat(`,`+incomplete, maxLabels-1) + `]`,
		},
		{"too many labels", http.MethodPost, `{"labels":[""` + strings.Repeat(`,""`, maxLabels) + `]}`, http.StatusUnprocessableEntity, "send from 1 to 100 labels"},
		{"no labels", http.MethodPost, `{}`, http.StatusUnprocessableEntity, "send from 1 to 100 labels"},
		{"not json", http.MethodPost, `Rua Um, 1`, http.StatusBadRequest, "invalid request body"},
		{"too large", http.MethodPost, `{"labels":["` + strings.Repeat("a", maxBody) + `"]}`, http.StatusBadRequest, "invalid request body"},
		{"wrong method", http.MethodGet, "", http.StatusMethodNotAllowed, "Method Not Allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, "/labels", strings.NewReader(tt.body)))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Errorf("body = %s\nwant   %s", got, tt.want)
			}
		})
	}
}
