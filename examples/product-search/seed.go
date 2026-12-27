package main

import (
	"fmt"

	"github.com/salmoriadev/brasa/examples/product-search/catalog"
)

// seed returns the products the service starts with. They are always the same.
func seed() *catalog.Catalog {
	categories := []string{"home", "sport", "toys", "garden", "books", "music", "pets", "office"}
	colors := []string{"blue", "red", "green", "black", "white"}
	products := make([]catalog.Product, 50000)
	for i := range products {
		category := categories[i%len(categories)]
		products[i] = catalog.Product{
			ID:         fmt.Sprintf("p%05d", i*7919%100000),
			Name:       fmt.Sprintf("Item %d for %s", i, category),
			Category:   category,
			PriceCents: int64(500 + i*7577%50000),
			Stock:      i % 10,
			Tags:       []string{"new", fmt.Sprintf("brand-%d", i%40), fmt.Sprintf("season-%d", i%4)},
			Attributes: []catalog.Attribute{
				{Name: "color", Value: colors[i%len(colors)]},
				{Name: "size", Value: "M"},
				{Name: "origin", Value: "BR"},
				{Name: "material", Value: "cotton"},
			},
		}
	}
	return catalog.New(products)
}
