// Package prices smooths the history of a price, so that one strange day does
// not change the chart.
package prices

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
)

// Smooth replaces every price with the median of the days around it.
func Smooth(history []float64, days int) []float64 {
	smooth := make([]float64, len(history))
	for i := range history {
		from, to := max(i-days, 0), min(i+days+1, len(history))
		smooth[i] = median(history[from:to])
	}
	return smooth
}

// median does not change the values it receives.
func median(values []float64) float64 {
	sorted := append([]float64{}, values...)
	slices.Sort(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

// New returns the service with the history of some products.
func New() http.Handler {
	histories := make([][]float64, 10)
	for p := range histories {
		for day := range 365 {
			price := 100 + 10*math.Sin(float64(day+p*30)/20)
			if day%50 == p {
				price *= 3
			}
			histories[p] = append(histories[p], math.Round(price*100)/100)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /prices/{product}", func(w http.ResponseWriter, r *http.Request) {
		product, err := strconv.Atoi(r.PathValue("product"))
		if err != nil || product < 0 || product >= len(histories) {
			http.Error(w, "product not found", http.StatusNotFound)
			return
		}
		// Numbers always become JSON, and the status is already sent.
		_ = json.NewEncoder(w).Encode(Smooth(histories[product], 15))
	})
	return mux
}
