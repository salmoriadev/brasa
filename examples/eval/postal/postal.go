// Package postal checks lists of addresses before they are printed.
package postal

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
)

var addressPattern = regexp.MustCompile(`^[\pL .'-]+, \d+[A-Za-z]?( - [^,]+)?, [\pL .'-]+/[A-Z]{2}, \d{5}-?\d{3}$`)

// Invalid returns the positions of the addresses that cannot be printed.
func Invalid(addresses []string) []int {
	var positions []int
	for i, address := range addresses {
		if !addressPattern.MatchString(address) {
			positions = append(positions, i)
		}
	}
	return positions
}

// New returns the service with some lists.
func New() http.Handler {
	lists := make([][]string, 8)
	for l := range lists {
		for i := range 150 {
			address := "Rua das Palmeiras, " + strconv.Itoa(i+1) + " - apto " + strconv.Itoa(l) + ", São José/SC, 88100-" + fmt.Sprintf("%03d", i)
			if i%60 == l {
				address += "?"
			}
			lists[l] = append(lists[l], address)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lists/{list}/invalid", func(w http.ResponseWriter, r *http.Request) {
		list, err := strconv.Atoi(r.PathValue("list"))
		if err != nil || list < 0 || list >= len(lists) {
			http.Error(w, "list not found", http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintln(w, Invalid(lists[list]))
	})
	return mux
}
