// Package masks counts the codes that follow a format chosen by the customer.
package masks

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const maxFormats = 100

// Formats understands masks where 9 is a digit, A is a letter and the rest is
// literal. It can be used by many goroutines.
type Formats struct {
	mu    sync.Mutex
	known map[string]*regexp.Regexp
}

func (f *Formats) expression(mask string) (*regexp.Regexp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if re := f.known[mask]; re != nil {
		return re, nil
	}
	pattern := strings.NewReplacer("9", `\d`, "A", "[A-Za-z]").Replace(regexp.QuoteMeta(mask))
	re, err := regexp.Compile("^" + pattern + "$")
	if err != nil {
		return nil, err
	}
	if f.known == nil || len(f.known) >= maxFormats {
		f.known = map[string]*regexp.Regexp{}
	}
	f.known[mask] = re
	return re, nil
}

// Count returns how many codes follow the mask.
func (f *Formats) Count(mask string, codes []string) (int, error) {
	n := 0
	for _, code := range codes {
		re, err := f.expression(mask)
		if err != nil {
			return 0, err
		}
		if re.MatchString(code) {
			n++
		}
	}
	return n, nil
}

// New returns the service with some codes.
func New() http.Handler {
	formats := &Formats{}
	var codes []string
	for i := range 500 {
		codes = append(codes, "BR-"+strconv.Itoa(1000+i*17), "x"+strconv.Itoa(i))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /count", func(w http.ResponseWriter, r *http.Request) {
		n, err := formats.Count(r.URL.Query().Get("mask"), codes)
		if err != nil {
			http.Error(w, "invalid mask", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintln(w, n) //nolint:gosec // plain text
	})
	return mux
}
