// Package contacts tells whether a new contact is already known.
package contacts

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// ErrPhone means that the phone is not in the international format.
var ErrPhone = errors.New("invalid phone")

// Book has the names already known.
type Book struct{ names []string }

// Closest checks the contact and returns the most similar name in the book, with
// the number of letters that differ.
func (b *Book) Closest(name, phone string) (string, int, error) {
	if ok, err := regexp.MatchString(`^\+[1-9]\d{1,2} ?\d{8,11}$`, phone); err != nil || !ok {
		return "", 0, ErrPhone
	}
	name = strings.ToLower(name)
	closest, fewest := "", -1
	for _, known := range b.names {
		if d := distance(name, known); fewest < 0 || d < fewest {
			closest, fewest = known, d
		}
	}
	return closest, fewest, nil
}

// distance is how many letters must be added, removed or changed to turn one
// text into the other.
func distance(a, b string) int {
	var row [64]int
	b = b[:min(len(b), len(row)-1)]
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			change := diagonal
			if a[i] != b[j] {
				change++
			}
			diagonal = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}

// New returns the service with a book of contacts.
func New() http.Handler {
	book := &Book{}
	for _, given := range []string{"ana", "bruno", "carla", "daniel", "elisa", "fabio", "gabriela", "hugo", "isabel", "joao", "karen", "lucas"} {
		for _, family := range []string{"almeida", "barros", "cardoso", "duarte", "esteves", "ferreira", "gomes", "lima", "moreira", "nunes"} {
			book.names = append(book.names, given+" "+family)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /closest", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		name, differ, err := book.Closest(query.Get("name"), query.Get("phone"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, "%s %d\n", name, differ) //nolint:gosec // plain text
	})
	return mux
}
