package main

import (
	"fmt"
	"net/http"
	"strconv"
)

type inventory struct {
	skus  []string
	units map[string]int
}

func (inv inventory) total(warehouse string) int {
	sum := 0
	for _, sku := range inv.skus {
		key := warehouse + ":" + sku
		sum += inv.units[key]
	}
	return sum
}

func newHandler() http.Handler {
	inv := inventory{units: make(map[string]int)}
	for i := range 1024 {
		sku := strconv.Itoa(i)
		inv.skus = append(inv.skus, sku)
		for j, warehouse := range []string{"north", "south", "west"} {
			inv.units[warehouse+":"+sku] = (j + 1) * (i % 8)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stock/{warehouse}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, inv.total(r.PathValue("warehouse")))
	})
	return mux
}
