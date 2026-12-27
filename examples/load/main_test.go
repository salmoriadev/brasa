package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	got, err := parse(strings.NewReader("GET /a?b=c\n\n  POST /d {\"text\": \"two words\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []request{{"GET", "/a?b=c", ""}, {"POST", "/d", `{"text": "two words"}`}}
	if !slices.Equal(got, want) {
		t.Errorf("parse = %q, want %q", got, want)
	}
	for _, input := range []string{"", "\n", "GET", "GET a"} {
		if got, err := parse(strings.NewReader(input)); err == nil {
			t.Errorf("parse(%q) = %q, want an error", input, got)
		}
	}
}

func TestRunSendsEveryRequest(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		seen[r.Method+" "+r.URL.Path+" "+string(body)] = true
	}))
	defer server.Close()

	sent, err := run(t.Context(), server.URL, []request{{"GET", "/a", ""}, {"POST", "/b", "x"}}, 2, 200*time.Millisecond)
	if err != nil || sent < 2 {
		t.Errorf("run = %d, %v", sent, err)
	}
	if len(seen) != 2 || !seen["GET /a "] || !seen["POST /b x"] {
		t.Errorf("server saw %v", seen)
	}
}

func TestRunStopsOnFailure(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	start := time.Now()
	if _, err := run(t.Context(), server.URL, []request{{"GET", "/a", ""}}, 2, time.Minute); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("run error = %v, want the 404", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("run took %s to stop", elapsed)
	}
}

func TestRunStopsWhenCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := run(ctx, server.URL, []request{{"GET", "/a", ""}}, 2, time.Minute); err == nil {
		t.Error("run returned no error after being canceled")
	}
}
