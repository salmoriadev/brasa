package main

import (
	"encoding/json"
	"net/http"

	"github.com/salmoriadev/brasa/examples/address-intake/address"
)

const (
	maxBody   = 64 << 10
	maxLabels = 100
)

// result has either an address or the reason why the label was refused.
type result struct {
	Address *address.Address `json:"address,omitempty"`
	Error   string           `json:"error,omitempty"`
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /labels", parseLabels)
	return mux
}

// parseLabels answers with one result per label, in the same order.
func parseLabels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Labels []string `json:"labels"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if len(body.Labels) == 0 || len(body.Labels) > maxLabels {
		http.Error(w, "send from 1 to 100 labels", http.StatusUnprocessableEntity)
		return
	}
	results := make([]result, len(body.Labels))
	for i, label := range body.Labels {
		parsed, err := address.Parse(label)
		if err != nil {
			results[i].Error = err.Error()
			continue
		}
		results[i].Address = &parsed
	}
	w.Header().Set("Content-Type", "application/json")
	// The status is already sent, so a write error has nowhere to go.
	_ = json.NewEncoder(w).Encode(results)
}
