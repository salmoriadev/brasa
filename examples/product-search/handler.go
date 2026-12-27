package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/salmoriadev/brasa/examples/product-search/catalog"
)

const (
	defaultResults = 20
	maxResults     = 50
)

func newHandler(products *catalog.Catalog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) {
		query, ok := parseQuery(r.URL.Query())
		if !ok {
			http.Error(w, "max_price and limit must be positive integers", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// The status is already sent, so a write error has nowhere to go.
		_ = json.NewEncoder(w).Encode(products.Search(query))
	})
	return mux
}

// parseQuery reports false when a number is malformed or not positive. The
// limit is never above maxResults.
func parseQuery(values url.Values) (catalog.Query, bool) {
	query := catalog.Query{Category: values.Get("category"), Tag: values.Get("tag"), Limit: defaultResults}
	if text := values.Get("max_price"); text != "" {
		price, err := strconv.ParseInt(text, 10, 64)
		if err != nil || price <= 0 {
			return catalog.Query{}, false
		}
		query.MaxPriceCents = price
	}
	if text := values.Get("limit"); text != "" {
		limit, err := strconv.Atoi(text)
		if err != nil || limit <= 0 {
			return catalog.Query{}, false
		}
		query.Limit = min(limit, maxResults)
	}
	return query, true
}
