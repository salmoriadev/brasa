package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServe(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
		err := serve(ctx, writer, "127.0.0.1:0", "127.0.0.1:0", handler)
		_ = writer.CloseWithError(io.ErrUnexpectedEOF)
		done <- err
	}()

	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatalf("no address announced: %v (serve: %v)", err, <-done)
	}
	var public, debug string
	if _, err := fmt.Sscanf(line, "listening addr=%s debug=%s", &public, &debug); err != nil {
		t.Fatalf("unexpected announcement %q: %v", line, err)
	}
	if host, _, err := net.SplitHostPort(debug); err != nil || host != "127.0.0.1" {
		t.Errorf("profiling endpoints listen on %q, want 127.0.0.1", debug)
	}

	for url, want := range map[string]int{
		"http://" + public + "/debug/pprof/heap": http.StatusTeapot,
		"http://" + debug + "/debug/pprof/heap":  http.StatusOK,
	} {
		if got := status(t, url); got != want {
			t.Errorf("GET %s = %d, want %d", url, got, want)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v after cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop after cancellation")
	}
}

func status(t *testing.T, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}
