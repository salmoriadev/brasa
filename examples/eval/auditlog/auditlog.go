// Package auditlog hides private values in log lines before they are shown.
package auditlog

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Redactor hides the values of some fields.
type Redactor struct{ fields []string }

// NewRedactor hides the values of the fields given, in any letter case.
func NewRedactor(fields ...string) *Redactor { return &Redactor{fields: fields} }

// Lines returns a copy of the lines without the private values.
func (r *Redactor) Lines(lines []string) []string {
	clean := make([]string, 0, len(lines))
	for _, line := range lines {
		clean = append(clean, r.line(line))
	}
	return clean
}

func (r *Redactor) line(line string) string {
	for _, field := range r.fields {
		value := regexp.MustCompile(`(?i)\b(` + regexp.QuoteMeta(field) + `)=\S+`)
		line = value.ReplaceAllString(line, "$1=***")
	}
	return line
}

// New returns the service with some log pages.
func New() http.Handler {
	redactor := NewRedactor("token", "password", "document", "phone")
	pages := make([][]string, 20)
	for p := range pages {
		for i := range 25 {
			n := strconv.Itoa(p*100 + i)
			pages[p] = append(pages[p], "level=info user="+n+" Token=abc"+n+" action=login phone=4899"+n+" status=ok")
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pages/{page}", func(w http.ResponseWriter, r *http.Request) {
		page, err := strconv.Atoi(r.PathValue("page"))
		if err != nil || page < 0 || page >= len(pages) {
			http.Error(w, "page not found", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(strings.Join(redactor.Lines(pages[page]), "\n")))
	})
	return mux
}
