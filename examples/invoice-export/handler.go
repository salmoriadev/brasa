package main

import (
	"io"
	"net/http"

	"github.com/salmoriadev/brasa/examples/invoice-export/invoice"
)

func newHandler(invoices []invoice.Invoice) http.Handler {
	byNumber := make(map[string]invoice.Invoice, len(invoices))
	for _, inv := range invoices {
		byNumber[inv.Number] = inv
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /invoices/{number}", func(w http.ResponseWriter, r *http.Request) {
		inv, ok := byNumber[r.PathValue("number")]
		if !ok {
			http.Error(w, "invoice not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		// The status is already sent, so a write error has nowhere to go.
		_, _ = io.WriteString(w, invoice.Render(inv))
	})
	return mux
}
