// Package plates tells the country of the license plates seen at a border.
package plates

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync"
)

type format struct {
	country string
	plate   *regexp.Regexp
}

var formats = sync.OnceValue(func() []format {
	var all []format
	for _, f := range [][2]string{
		{"Brazil", `[A-Z]{3}\d[A-Z]\d{2}`},
		{"Argentina", `[A-Z]{2} ?\d{3} ?[A-Z]{2}`},
		{"Uruguay", `[A-Z]{3} ?\d{4}`},
		{"Paraguay", `[A-Z]{4} ?\d{3}`},
		{"Chile", `[B-DF-HJ-LPR-TV-Z]{4}[·-]?\d{2}`},
	} {
		all = append(all, format{country: f[0], plate: regexp.MustCompile("^" + f[1] + "$")})
	}
	return all
})

// Country returns the first country that uses the format of the plate, or an
// empty text.
func Country(plate string) string {
	for _, f := range formats() {
		if f.plate.MatchString(plate) {
			return f.country
		}
	}
	return ""
}

// New returns the service with the plates seen in each lane.
func New() http.Handler {
	lanes := make([][]string, 5)
	for l := range lanes {
		for i := range 80 {
			n := strconv.Itoa(1000 + i*37)
			lanes[l] = append(lanes[l], "ABC"+n[:1]+"D"+n[1:3], "AB "+n[1:]+" CD", "SBC "+n, "ABCD "+n[1:], "BCDF-"+n[2:], "?"+n)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lanes/{lane}", func(w http.ResponseWriter, r *http.Request) {
		lane, err := strconv.Atoi(r.PathValue("lane"))
		if err != nil || lane < 0 || lane >= len(lanes) {
			http.Error(w, "lane not found", http.StatusNotFound)
			return
		}
		count := map[string]int{}
		for _, plate := range lanes[lane] {
			count[Country(plate)]++
		}
		_, _ = fmt.Fprintln(w, count)
	})
	return mux
}
