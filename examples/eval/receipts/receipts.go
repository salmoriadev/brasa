// Package receipts prints purchases for narrow paper.
package receipts

import (
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Item is one product of a purchase.
type Item struct {
	Name     string
	Quantity int
	Cents    int
}

type paper struct {
	width int
	text  string
}

// row prints the left side, fills the middle and prints the right side.
func (p *paper) row(left, right string) {
	gap := max(p.width-len(left)-len(right), 1)
	p.text += left + strings.Repeat(".", gap) + right + "\n"
}

// Print returns the text of a purchase, with the total in the end.
func Print(items []Item, width int) string {
	p := &paper{width: width}
	total := 0
	for _, item := range items {
		amount := item.Quantity * item.Cents
		total += amount
		p.row(fmt.Sprintf("%dx %s", item.Quantity, item.Name), money(amount))
	}
	p.row("TOTAL", money(total))
	return p.text
}

func money(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

// New returns the service with some purchases.
func New() http.Handler {
	purchases := map[string][]Item{}
	for id, size := range map[string]int{"small": 40, "medium": 150, "large": 400} {
		for i := range size {
			purchases[id] = append(purchases[id], Item{Name: fmt.Sprintf("Product %d", i), Quantity: 1 + i%4, Cents: 250 + i})
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /receipts/{id}", func(w http.ResponseWriter, r *http.Request) {
		items, ok := purchases[r.PathValue("id")]
		if !ok {
			http.Error(w, "receipt not found", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, Print(items, 48))
	})
	return mux
}
