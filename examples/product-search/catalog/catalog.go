// Package catalog keeps the products on sale and answers queries over them.
package catalog

import (
	"cmp"
	"slices"
)

// Attribute is a detail shown to the buyer, such as the color.
type Attribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Product is one item on sale.
type Product struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Category   string      `json:"category"`
	PriceCents int64       `json:"price_cents"`
	Stock      int         `json:"stock"`
	Tags       []string    `json:"tags"`
	Attributes []Attribute `json:"attributes"`
}

func (p Product) clone() Product {
	p.Tags = slices.Clone(p.Tags)
	p.Attributes = slices.Clone(p.Attributes)
	return p
}

// Query selects products. Zero fields do not filter.
type Query struct {
	Category string
	Tag      string
	// MaxPriceCents is inclusive.
	MaxPriceCents int64
	// Limit is the largest number of results.
	Limit int
}

func (q Query) accepts(p Product) bool {
	return p.Stock > 0 &&
		(q.Category == "" || p.Category == q.Category) &&
		(q.MaxPriceCents == 0 || p.PriceCents <= q.MaxPriceCents) &&
		(q.Tag == "" || slices.Contains(p.Tags, q.Tag))
}

// Catalog is safe for concurrent use: nothing changes it after New.
type Catalog struct {
	products []Product
}

// New returns a catalog with its own copy of products.
func New(products []Product) *Catalog {
	own := make([]Product, len(products))
	for i, product := range products {
		own[i] = product.clone()
	}
	return &Catalog{products: own}
}

// Search returns the products in stock that q accepts, cheapest first and by ID
// when prices are equal. The caller owns the result and may change it without
// affecting the catalog.
func (c *Catalog) Search(q Query) []Product {
	matches := []Product{}
	for _, product := range c.products {
		candidate := product.clone()
		if q.accepts(candidate) {
			matches = append(matches, candidate)
		}
	}
	slices.SortFunc(matches, func(a, b Product) int {
		return cmp.Or(cmp.Compare(a.PriceCents, b.PriceCents), cmp.Compare(a.ID, b.ID))
	})
	if q.Limit > 0 && len(matches) > q.Limit {
		matches = matches[:q.Limit]
	}
	return matches
}
