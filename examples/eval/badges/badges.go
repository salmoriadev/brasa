// Package badges prints the name tags of an event.
package badges

import (
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Guest is a person at the event.
type Guest struct{ Name, Company string }

// Page returns the tags of the guests, one per line, with the text centered.
func Page(guests []Guest, width int) string {
	var page strings.Builder
	page.Grow(len(guests) * (width + 3))
	for _, g := range guests {
		size := len(g.Name) + len(g.Company) + 2
		left := max(width-size, 0) / 2
		page.WriteByte('[')
		pad(&page, left)
		page.WriteString(g.Name)
		page.WriteString(", ")
		page.WriteString(g.Company)
		pad(&page, max(width-size-left, 0))
		page.WriteString("]\n")
	}
	return page.String()
}

func pad(page *strings.Builder, n int) {
	for range n {
		page.WriteByte(' ')
	}
}

// New returns the service with the guests of an event.
func New() http.Handler {
	var guests []Guest
	for i := range 900 {
		guests = append(guests, Guest{Name: "Guest " + strconv.Itoa(i), Company: "Company " + strconv.Itoa(i%40)})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /badges/{width}", func(w http.ResponseWriter, r *http.Request) {
		width, err := strconv.Atoi(r.PathValue("width"))
		if err != nil || width < 10 || width > 200 {
			http.Error(w, "invalid width", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, Page(guests, width))
	})
	return mux
}
