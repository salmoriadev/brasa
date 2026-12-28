// Package tariffs adds up the taxes of an order.
package tariffs

import (
	"fmt"
	"net/http"
	"strconv"
)

// Line is one product of an order.
type Line struct {
	Kind  string
	Cents int
}

// Table has the rate of each region and kind of product, in hundredths of 1%.
type Table map[string]int

// Total returns the taxes of an order and a summary for the customer. A kind
// without a rate pays the one of its region.
func (t Table) Total(region string, lines []Line) (cents int, summary string) {
	taxed := 0
	for _, line := range lines {
		rate, ok := t[region+"/"+line.Kind]
		if !ok {
			rate = t[region]
		}
		if rate > 0 {
			taxed++
		}
		cents += (line.Cents*rate + 5000) / 10000
	}
	summary = strconv.Itoa(taxed) + " of " + strconv.Itoa(len(lines))
	summary += " products taxed"
	return cents, summary
}

// New returns the service with the rates and some orders.
func New() http.Handler {
	table := Table{"SC": 1700, "SC/books": 0, "SC/food": 700, "SP": 1800, "SP/books": 0, "SP/food": 1200}
	kinds := []string{"books", "food", "toys", "tools"}
	orders := make([][]Line, 6)
	for o := range orders {
		for i := range 400 + 100*o {
			orders[o] = append(orders[o], Line{Kind: kinds[(i+o)%len(kinds)], Cents: 100 + i*3})
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /taxes/{region}/{order}", func(w http.ResponseWriter, r *http.Request) {
		order, err := strconv.Atoi(r.PathValue("order"))
		if err != nil || order < 0 || order >= len(orders) {
			http.Error(w, "order not found", http.StatusNotFound)
			return
		}
		cents, summary := table.Total(r.PathValue("region"), orders[order])
		_, _ = fmt.Fprintf(w, "%d %s\n", cents, summary)
	})
	return mux
}
