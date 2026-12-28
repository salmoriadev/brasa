// Package search ranks documents by how many words of a question they have.
package search

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type hit struct{ document, words int }

// Index has the documents, in lower case.
type Index struct {
	documents []string
	hits      sync.Pool
}

// NewIndex prepares the documents.
func NewIndex(documents []string) *Index {
	x := &Index{}
	for _, d := range documents {
		x.documents = append(x.documents, strings.ToLower(d))
	}
	x.hits.New = func() any {
		hits := make([]hit, 0, len(documents))
		return &hits
	}
	return x
}

// Find appends to found the positions of the best n documents.
func (x *Index) Find(question string, n int, found []int) []int {
	buffer := x.hits.Get().(*[]hit)
	defer x.hits.Put(buffer)
	hits := (*buffer)[:0]
	question = strings.ToLower(question)
	for i, d := range x.documents {
		words := 0
		for word := range strings.FieldsSeq(question) {
			if strings.Contains(d, word) {
				words++
			}
		}
		if words > 0 {
			hits = append(hits, hit{i, words})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.words != b.words {
			return b.words - a.words
		}
		return a.document - b.document
	})
	for _, h := range hits[:min(max(n, 0), len(hits))] {
		found = append(found, h.document)
	}
	*buffer = hits
	return found
}

// New returns the service with some documents.
func New() http.Handler {
	topics := []string{"delivery", "refund", "payment", "account", "warranty", "invoice"}
	var documents []string
	for i := range 1200 {
		documents = append(documents, "Article "+strconv.Itoa(i)+" about "+topics[i%6]+" and "+topics[(i/6)%6]+strings.Repeat(" with more details", 6))
	}
	index := NewIndex(documents)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		var space [10]int
		var line [16]byte
		for _, d := range index.Find(r.URL.Query().Get("q"), len(space), space[:0]) {
			_, _ = w.Write(append(strconv.AppendInt(line[:0], int64(d), 10), '\n'))
		}
	})
	return mux
}
