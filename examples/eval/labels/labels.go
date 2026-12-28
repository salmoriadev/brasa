// Package labels prints sheets of price labels.
package labels

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Label is one price tag.
type Label struct {
	SKU   string
	Cents int
}

// join writes every item with a separator between them.
func join[T any](items []T, separator string, write func(T) string) string {
	text := ""
	for i := 0; i < len(items); i++ {
		if i > 0 {
			text += separator
		}
		text = text + write(items[i])
	}
	return text
}

// Sheet returns the labels in rows of the given number of columns.
func Sheet(labels []Label, columns int) string {
	var rows [][]Label
	for len(labels) > 0 {
		n := min(max(columns, 1), len(labels))
		rows = append(rows, labels[:n])
		labels = labels[n:]
	}
	return join(rows, "\n", func(row []Label) string {
		return join(row, " | ", func(l Label) string {
			return l.SKU + " " + strconv.Itoa(l.Cents/100) + "." + fmt.Sprintf("%02d", l.Cents%100)
		})
	})
}

// New returns the service with a store of labels.
func New() http.Handler {
	var all []Label
	for i := range 600 {
		all = append(all, Label{SKU: fmt.Sprintf("SKU-%05d", i*7), Cents: 199 + i*13})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sheets/{columns}", func(w http.ResponseWriter, r *http.Request) {
		columns, err := strconv.Atoi(r.PathValue("columns"))
		if err != nil || columns < 1 {
			http.Error(w, "invalid number of columns", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, Sheet(all, columns))
	})
	return mux
}
