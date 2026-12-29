// Package genes finds where a piece of DNA fits best in a reference.
package genes

import (
	"fmt"
	"net/http"
	"strings"
)

// Match is the best place of a sample.
type Match struct {
	Position   int
	Differ     int
	Complement bool // the sample is from the other strand
}

// Opposite returns the same piece read from the other strand: the pairs of the
// letters, from the end to the start.
func Opposite(sample string) string {
	other := ""
	for _, letter := range sample {
		other = pair(letter) + other
	}
	return other
}

func pair(letter rune) string {
	switch letter {
	case 'A':
		return "T"
	case 'T':
		return "A"
	case 'C':
		return "G"
	case 'G':
		return "C"
	}
	return "N"
}

// Locate compares the sample and its opposite with every place of the reference.
func Locate(reference, sample string) (Match, bool) {
	best, found := Match{}, false
	for i, strand := range [2]string{sample, Opposite(sample)} {
		for position := range max(len(reference)-len(strand)+1, 0) {
			n := differences(reference[position:position+len(strand)], strand)
			if !found || n < best.Differ {
				best, found = Match{Position: position, Differ: n, Complement: i == 1}, true
			}
		}
	}
	return best, found
}

// differences receives two texts of the same size.
func differences(a, b string) int {
	n := 0
	for i := range len(a) {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

// New returns the service with a reference.
func New() http.Handler {
	var letters strings.Builder
	state := uint32(7)
	for range 600 {
		state = state*1664525 + 1013904223
		letters.WriteByte("ACGT"[state>>30])
	}
	reference := letters.String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /locate/{sample}", func(w http.ResponseWriter, r *http.Request) {
		sample := r.PathValue("sample")
		if strings.Trim(sample, "ACGTN") != "" {
			http.Error(w, "invalid sample", http.StatusBadRequest)
			return
		}
		match, ok := Locate(reference, sample)
		if !ok {
			http.Error(w, "the sample is longer than the reference", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, "%d %d %t\n", match.Position, match.Differ, match.Complement)
	})
	return mux
}
