package main

import (
	"encoding/json"
	"net/http"

	"github.com/salmoriadev/brasa/examples/quote-limited/packing"
)

const maxBody = 4 << 10

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /splits", split)
	return mux
}

func split(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Grams []int `json:"grams"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	options, err := packing.Split(body.Grams)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// The status is already sent, so a write error has nowhere to go.
	_ = json.NewEncoder(w).Encode(options)
}
