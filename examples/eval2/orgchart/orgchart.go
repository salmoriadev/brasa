// Package orgchart prints who reports to whom in a company.
package orgchart

import (
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Person is someone in the company, with the people who report to them.
type Person struct {
	Name, Role string
	Reports    []*Person
}

// Outline returns one line per person, with two more spaces at each level.
func (p *Person) Outline(level int) string {
	text := strings.Repeat("  ", level) + p.Name + ", " + p.Role + "\n"
	for _, report := range p.Reports {
		text += report.Outline(level + 1)
	}
	return text
}

// find returns the person with the name, or nil.
func (p *Person) find(name string) *Person {
	if p.Name == name {
		return p
	}
	for _, report := range p.Reports {
		if found := report.find(name); found != nil {
			return found
		}
	}
	return nil
}

func hire(name string, team int, role string, below ...string) *Person {
	p := &Person{Name: name, Role: role}
	if len(below) > 0 {
		for i := range team {
			p.Reports = append(p.Reports, hire(name+"."+strconv.Itoa(i+1), team, below[0], below[1:]...))
		}
	}
	return p
}

// New returns the service with a company.
func New() http.Handler {
	company := hire("P1", 9, "president", "director", "manager", "analyst")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /people/{name}/outline", func(w http.ResponseWriter, r *http.Request) {
		person := company.find(r.PathValue("name"))
		if person == nil {
			http.Error(w, "person not found", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, person.Outline(0)) //nolint:gosec // plain text
	})
	return mux
}
