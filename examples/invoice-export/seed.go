package main

import (
	"fmt"

	"github.com/salmoriadev/brasa/examples/invoice-export/invoice"
)

// seed returns the invoices the service starts with. They are always the same.
func seed() []invoice.Invoice {
	products := []string{"Cotton shirt, white", "Desk lamp; 40 W", `Monitor 27" with stand`, "Notebook, 200 pages", "Café torrado 500 g"}
	invoices := make([]invoice.Invoice, 0, 500)
	for n := range cap(invoices) {
		inv := invoice.Invoice{Number: fmt.Sprintf("2026-%04d", n+1)}
		for i := range 80 + 15*(n%20) {
			inv.Lines = append(inv.Lines, invoice.Line{
				SKU:         fmt.Sprintf("SKU-%05d", (n*7919+i*37)%100000),
				Description: products[(n+i)%len(products)],
				Quantity:    1 + i%9,
				UnitCents:   int64(499 + i*113%20000),
			})
		}
		invoices = append(invoices, inv)
	}
	return invoices
}
