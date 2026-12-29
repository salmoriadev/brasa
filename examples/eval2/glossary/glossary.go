// Package glossary finds the terms of a dictionary by the words that explain
// them.
package glossary

import (
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Entry is a term and what it means.
type Entry struct{ Term, Meaning string }

// Glossary has the entries as text, one per line and in lower case.
type Glossary struct{ text string }

// NewGlossary prepares the entries for the searches.
func NewGlossary(entries []Entry) *Glossary {
	g := &Glossary{}
	for _, e := range entries {
		g.text += strings.ToLower(e.Term) + ": " + strings.ToLower(e.Meaning) + "\n"
	}
	return g
}

// Find writes up to limit lines that have the word, and returns how many lines
// have it.
func (g *Glossary) Find(w io.Writer, word string, limit int) (int, error) {
	word = strings.ToLower(word)
	found := 0
	for line := range strings.Lines(g.text) {
		if !strings.Contains(line, word) {
			continue
		}
		found++
		if found <= limit {
			if _, err := io.WriteString(w, line); err != nil {
				return found, err
			}
		}
	}
	return found, nil
}

// New returns the service with the terms of a harbor.
func New() http.Handler {
	subjects := []string{"cargo", "crane", "pilot", "tide", "anchor", "customs"}
	var entries []Entry
	for i := range 400 {
		entries = append(entries, Entry{
			Term:    "Term " + strconv.Itoa(i),
			Meaning: "What people in a harbor say about the " + subjects[i%6] + " when there is a problem with the " + subjects[i/6%6],
		})
	}
	g := NewGlossary(entries)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /terms", func(w http.ResponseWriter, r *http.Request) {
		if n, err := g.Find(w, r.URL.Query().Get("word"), 10); err == nil {
			_, _ = io.WriteString(w, strconv.Itoa(n)+" terms\n")
		}
	})
	return mux
}
