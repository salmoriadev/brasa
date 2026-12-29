// Package customs checks the declarations of parcels that cross a border.
package customs

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// rule returns what is wrong with a value, or an empty text.
type rule interface{ check(value string) string }

type required struct{}

func (required) check(value string) string {
	if value == "" {
		return "is missing"
	}
	return ""
}

type longest int

func (l longest) check(value string) string {
	if utf8.RuneCountInString(value) > int(l) {
		return "is longer than " + strconv.Itoa(int(l))
	}
	return ""
}

type shape string

func (s shape) check(value string) string {
	if value != "" && !regexp.MustCompile(string(s)).MatchString(value) {
		return "has an unknown format"
	}
	return ""
}

type field struct {
	name  string
	rules []rule
}

var form = []field{
	{"sender", []rule{required{}, longest(40)}},
	{"receiver", []rule{required{}, longest(40)}},
	{"tax_id", []rule{required{}, shape(`^([A-Z]{2})?\d{8,14}$`)}},
	{"goods_code", []rule{required{}, shape(`^\d{4}\.\d{2}(\.\d{2})?$`)}},
	{"origin", []rule{required{}, shape(`^[A-Z]{2}$`)}},
	{"value", []rule{required{}, longest(16), shape(`^(USD|EUR|BRL) \d+\.\d{2}$`)}},
	{"notes", []rule{longest(200)}},
}

// Declaration has the value of each field.
type Declaration map[string]string

// Problems returns the first problem of each field, in the order of the form.
func Problems(d Declaration) []string {
	var problems []string
	for _, f := range form {
		for _, r := range f.rules {
			if problem := r.check(d[f.name]); problem != "" {
				problems = append(problems, f.name+" "+problem)
				break
			}
		}
	}
	return problems
}

// New returns the service with the declarations of some shipments.
func New() http.Handler {
	shipments := make([][]Declaration, 6)
	for s := range shipments {
		for i := range 12 {
			d := Declaration{
				"sender": "Sender " + strconv.Itoa(i), "receiver": "Receiver " + strconv.Itoa(s),
				"tax_id": "BR" + strconv.Itoa(10000000+i*977), "goods_code": "8471.30." + strconv.Itoa(10+i),
				"origin": "BR", "value": "USD " + strconv.Itoa(20+i*s) + ".90",
			}
			if i%5 == s%5 {
				d["goods_code"] = "8471-30"
			}
			shipments[s] = append(shipments[s], d)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /shipments/{shipment}/problems", func(w http.ResponseWriter, r *http.Request) {
		shipment, err := strconv.Atoi(r.PathValue("shipment"))
		if err != nil || shipment < 0 || shipment >= len(shipments) {
			http.Error(w, "shipment not found", http.StatusNotFound)
			return
		}
		for i, d := range shipments[shipment] {
			_, _ = fmt.Fprintln(w, i, Problems(d))
		}
	})
	return mux
}
