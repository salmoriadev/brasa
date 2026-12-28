package collect

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/profile/profiletest"
)

func encode(t *testing.T, p *pprof.Profile) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := p.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func cpuProfile(t *testing.T) []byte {
	return encode(t, profiletest.CPU(profiletest.S(10, "main.work")))
}

func heapProfile(t *testing.T) []byte {
	return encode(t, profiletest.Heap(profiletest.Sample{Count: 1, Bytes: 64, Stack: []string{"main.work"}}))
}

func answer(data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }
}

// service serves a pprof endpoint and returns its target.
func service(t *testing.T, cpu, heap http.HandlerFunc) Target {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/profile", cpu)
	mux.HandleFunc("GET /debug/pprof/heap", heap)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return Target{Service: "shop/cart", BaseURL: server.URL + "/debug/pprof"}
}

func testLimits() FetchLimits {
	limits := DefaultFetchLimits()
	limits.CPUDuration = time.Second
	limits.Grace = 10 * time.Second
	return limits
}

func TestFetchTakesBothProfiles(t *testing.T) {
	t.Parallel()
	cpu, heap := cpuProfile(t), heapProfile(t)
	target := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "seconds=1" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		_, _ = w.Write(cpu)
	}, answer(heap))
	gotCPU, gotHeap, err := NewHTTPFetcher(testLimits()).Fetch(t.Context(), target)
	if err != nil || !bytes.Equal(gotCPU, cpu) || !bytes.Equal(gotHeap, heap) {
		t.Errorf("cpu %d bytes, heap %d bytes, error %v", len(gotCPU), len(gotHeap), err)
	}
}

func TestFetchRefusesABadProfileAndKeepsTheOther(t *testing.T) {
	t.Parallel()
	bomb := func(w http.ResponseWriter, _ *http.Request) {
		gz := gzip.NewWriter(w)
		_, _ = io.CopyN(gz, zeros{}, DefaultFetchLimits().Profile.DecodedBytes+1)
		_ = gz.Close()
	}
	endless := func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 32<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}
	cases := map[string]struct {
		cpu  http.HandlerFunc
		want error // nil accepts any error
	}{
		"endless":       {endless, profile.ErrTooLarge},
		"bomb":          {bomb, profile.ErrTooLarge},
		"not a profile": {answer([]byte("<html>sign in</html>")), profile.ErrMalformed},
		"empty":         {answer(nil), profile.ErrMalformed},
		"wrong kind":    {answer(heapProfile(t)), profile.ErrNoSampleType},
		"status":        {func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "secret detail", 500) }, nil},
		"cut short": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("short"))
		}, io.ErrUnexpectedEOF},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			heap := heapProfile(t)
			cpu, gotHeap, err := NewHTTPFetcher(testLimits()).Fetch(t.Context(), service(t, c.cpu, answer(heap)))
			if cpu != nil || err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Errorf("cpu %d bytes, error %v", len(cpu), err)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error repeats the response: %v", err)
			}
			if !bytes.Equal(gotHeap, heap) {
				t.Error("the heap profile was lost")
			}
		})
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestFetchCutsSlowProfiles(t *testing.T) {
	t.Parallel()
	silent := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	drip := func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			_, _ = w.Write([]byte{0})
			_ = http.NewResponseController(w).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}
	for name, slow := range map[string]http.HandlerFunc{"silent": silent, "drip": drip} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			limits := testLimits()
			limits.Grace = 300 * time.Millisecond
			cpu := cpuProfile(t)
			start := time.Now()
			got, heap, err := NewHTTPFetcher(limits).Fetch(t.Context(), service(t, answer(cpu), slow))
			if !errors.Is(err, context.DeadlineExceeded) || heap != nil || !bytes.Equal(got, cpu) {
				t.Errorf("cpu %d bytes, heap %d bytes, error %v", len(got), len(heap), err)
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %s", took)
			}
		})
	}
}

func TestFetchStopsWithTheContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	target := service(t, func(_ http.ResponseWriter, r *http.Request) { cancel(); <-r.Context().Done() }, answer(nil))
	start := time.Now()
	if _, _, err := NewHTTPFetcher(testLimits()).Fetch(ctx, target); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestFetchDoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer other.Close()
	redirect := func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) }
	cpu, heap, err := NewHTTPFetcher(testLimits()).Fetch(t.Context(), service(t, redirect, redirect))
	if err == nil || cpu != nil || heap != nil || reached.Load() {
		t.Errorf("reached %t, error %v", reached.Load(), err)
	}
}

func TestFetchUsesNoProxy(t *testing.T) {
	if NewHTTPFetcher(testLimits()).client.Transport.(*http.Transport).Proxy != nil {
		t.Error("a proxy could be used")
	}
}

func TestFetchOnlyAcceptsAddressesOfPods(t *testing.T) {
	for _, base := range []string{
		"http://evil.example:80/debug/pprof", "https://10.0.0.1:6060/debug/pprof", "http://10.0.0.1/debug/pprof",
		"http://user@10.0.0.1:6060/debug/pprof", "file:///etc/passwd", "::",
	} {
		if _, _, err := NewHTTPFetcher(testLimits()).Fetch(t.Context(), Target{BaseURL: base}); err == nil {
			t.Errorf("%s was accepted", base)
		}
	}
}
