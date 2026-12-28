// Package stock reports what is about to run out in a warehouse.
package stock

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Item is a product in a warehouse.
type Item struct {
	SKU       string
	Warehouse string
	Quantity  int
	Minimum   int
	Supplier  string
}

// Low returns the items of a warehouse below their minimum, as JSON.
func Low(items []Item, warehouse string) ([]byte, error) {
	rows := []map[string]any{}
	for _, item := range items {
		row := describe(item)
		if row["warehouse"] == warehouse && item.Quantity < item.Minimum {
			rows = append(rows, row)
		}
	}
	return json.Marshal(rows)
}

func describe(item Item) map[string]any {
	return map[string]any{
		"sku":       item.SKU,
		"warehouse": item.Warehouse,
		"quantity":  item.Quantity,
		"missing":   max(item.Minimum-item.Quantity, 0),
		"supplier":  map[string]string{"name": item.Supplier},
	}
}

// New returns the service with some warehouses.
func New() http.Handler {
	warehouses := []string{"north", "south", "east", "west"}
	var items []Item
	for i := range 2000 {
		items = append(items, Item{
			SKU: "SKU-" + strconv.Itoa(i), Warehouse: warehouses[i%4],
			Quantity: i * 7 % 300, Minimum: 20, Supplier: "Supplier " + strconv.Itoa(i%50),
		})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /low/{warehouse}", func(w http.ResponseWriter, r *http.Request) {
		data, err := Low(items, r.PathValue("warehouse"))
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})
	return mux
}
