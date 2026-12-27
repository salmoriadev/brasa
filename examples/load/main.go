// Command load sends a fixed list of requests to a service, over and over, for
// a given time. It fails if any response is not 2xx, so that a profile is never
// collected from a service that is answering with errors.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type request struct {
	method, path, body string
}

func main() {
	target := flag.String("target", "", "base URL of the service")
	duration := flag.Duration("duration", 10*time.Second, "how long to send requests")
	workers := flag.Int("workers", 8, "requests in flight at the same time")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	requests, err := parse(os.Stdin)
	if err == nil {
		var sent int64
		start := time.Now()
		sent, err = run(ctx, *target, requests, *workers, *duration)
		fmt.Printf("requests=%d per_second=%.0f\n", sent, float64(sent)/time.Since(start).Seconds())
	}
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
}

// parse reads one request per line: method, path and an optional body.
func parse(r io.Reader) ([]request, error) {
	var requests []request
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		method, rest, _ := strings.Cut(line, " ")
		path, body, _ := strings.Cut(rest, " ")
		if !strings.HasPrefix(path, "/") {
			return nil, fmt.Errorf("invalid request line %q", line)
		}
		requests = append(requests, request{method, path, body})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(requests) == 0 {
		return nil, errors.New("no requests to send")
	}
	return requests, nil
}

// run returns how many requests were answered. It stops at the first failure.
func run(ctx context.Context, target string, requests []request, workers int, duration time.Duration) (int64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: workers}, Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()

	deadline := time.Now().Add(duration)
	var next, answered atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for ctx.Err() == nil && time.Now().Before(deadline) {
				req := requests[(next.Add(1)-1)%int64(len(requests))]
				if err := send(ctx, client, target, req); err != nil {
					cancel(err)
					return
				}
				answered.Add(1)
			}
		})
	}
	wg.Wait()
	return answered.Load(), context.Cause(ctx)
}

func send(ctx context.Context, client *http.Client, target string, r request) error {
	req, err := http.NewRequestWithContext(ctx, r.method, target+r.path, strings.NewReader(r.body))
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, res.Body)
	if err := errors.Join(err, res.Body.Close()); err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("%s %s: %s", r.method, r.path, res.Status)
	}
	return nil
}
