package main

import (
	"encoding/json"
	"net/http"

	"github.com/salmoriadev/brasa/examples/shipping-quote/shipping"
)

const maxBody = 64 << 10

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /quotes", quote)
	return mux
}

func quote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PostalCode string          `json:"postal_code"`
		Items      []shipping.Item `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	options, err := shipping.Quote(body.PostalCode, body.Items)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// The status is already sent, so a write error has nowhere to go.
	_ = json.NewEncoder(w).Encode(options)
}
