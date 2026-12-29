// Package logsearch finds the log lines that match an expression written by the
// user.
package logsearch

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
)

// Result has how many lines match and the first of them.
type Result struct {
	Lines int
	First string
}

// Search returns an error if the expression is not valid.
func Search(lines []string, expression string) (Result, error) {
	re, err := regexp.Compile(expression)
	if err != nil {
		return Result{}, err
	}
	var result Result
	for _, line := range lines {
		if !re.MatchString(line) {
			continue
		}
		if result.Lines == 0 {
			result.First = line
		}
		result.Lines++
	}
	return result, nil
}

// New returns the service with the log of an hour.
func New() http.Handler {
	paths := []string{"/cart", "/login", "/home", "/checkout"}
	var lines []string
	for i := range 3600 {
		status := 200
		if i%23 == 0 {
			status = 503
		}
		lines = append(lines, fmt.Sprintf("10:%02d:%02d GET %s status=%d ms=%d", i/60, i%60, paths[i%4], status, i%700))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		expression := r.URL.Query().Get("q")
		if len(expression) > 200 {
			http.Error(w, "the expression is too long", http.StatusBadRequest)
			return
		}
		result, err := Search(lines, expression)
		if err != nil {
			http.Error(w, "invalid expression", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(strconv.Itoa(result.Lines) + " " + result.First + "\n"))
	})
	return mux
}
