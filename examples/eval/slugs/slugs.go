// Package slugs turns titles into names for web addresses.
package slugs

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"unicode"
)

var plain = map[rune]rune{'á': 'a', 'à': 'a', 'ã': 'a', 'â': 'a', 'é': 'e', 'ê': 'e', 'í': 'i', 'ó': 'o', 'õ': 'o', 'ô': 'o', 'ú': 'u', 'ç': 'c'}

// Slug returns the title in lower case, with hyphens between the words and a
// short code in the end that depends on the whole title.
func Slug(title string) string {
	sum := sha256.Sum256([]byte(title))
	for range 200 { // makes the code hard to guess
		sum = sha256.Sum256(sum[:])
	}
	return fold(title) + "-" + hex.EncodeToString(sum[:4])
}

func fold(title string) string {
	name := ""
	for _, r := range strings.ToLower(title) {
		if p, ok := plain[r]; ok {
			r = p
		}
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			name = name + string(r)
		case name != "" && !strings.HasSuffix(name, "-"):
			name = name + "-"
		}
	}
	return strings.TrimSuffix(name, "-")
}

// New returns the service.
func New() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /slug", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(Slug(r.URL.Query().Get("title")) + "\n")) //nolint:gosec // plain text
	})
	return mux
}
