package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/salmoriadev/brasa/examples/invoice-export/invoice"
)

func TestHandler(t *testing.T) {
	handler := newHandler([]invoice.Invoice{
		{Number: "7", Lines: []invoice.Line{{SKU: "A", Description: "Mug", Quantity: 2, UnitCents: 150}}},
		{Number: "8"},
	})
	tests := []struct {
		name, method, path string
		status             int
		contentType, want  string
	}{
		{
			"found", http.MethodGet, "/invoices/7", http.StatusOK, "text/csv; charset=utf-8",
			"sku;description;quantity;unit;amount\nA;Mug;2;1.50;3.00\ntotal;;;;3.00\n",
		},
		{"missing", http.MethodGet, "/invoices/9", http.StatusNotFound, "text/plain; charset=utf-8", "invoice not found\n"},
		{"wrong method", http.MethodDelete, "/invoices/7", http.StatusMethodNotAllowed, "text/plain; charset=utf-8", "Method Not Allowed\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))
			if rec.Code != tt.status || rec.Header().Get("Content-Type") != tt.contentType {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Header().Get("Content-Type"), tt.status, tt.contentType)
			}
			if got := rec.Body.String(); got != tt.want {
				t.Errorf("body = %q\nwant   %q", got, tt.want)
			}
		})
	}
}

func TestSeedHasUniqueNumbers(t *testing.T) {
	seen := map[string]bool{}
	for _, inv := range seed() {
		if seen[inv.Number] || len(inv.Lines) == 0 {
			t.Errorf("invoice %q is repeated or empty", inv.Number)
		}
		seen[inv.Number] = true
	}
	if !seen["2026-0001"] || !seen["2026-0500"] {
		t.Errorf("unexpected seed: %v", seen)
	}
}
