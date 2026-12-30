package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"github.com/salmoriadev/brasa/internal/profile"
)

// FetchLimits bounds what one service can cost. Every field must be positive.
type FetchLimits struct {
	// CPUDuration is how long the CPU profile lasts, in whole seconds.
	CPUDuration time.Duration
	// Grace is the time allowed for a response, besides CPUDuration.
	Grace time.Duration
	// Profile bounds the size of each profile.
	Profile profile.Limits
}

// DefaultFetchLimits are far above the example services, whose profiles have
// less than 50 KB decompressed, and low enough for a small collector.
func DefaultFetchLimits() FetchLimits {
	return FetchLimits{
		CPUDuration: 5 * time.Second,
		Grace:       10 * time.Second,
		Profile:     profile.Limits{FileBytes: 2 << 20, DecodedBytes: 16 << 20, Records: 1 << 18, Frames: 1 << 20},
	}
}

// HTTPFetcher takes profiles from pprof endpoints, which are not trusted.
type HTTPFetcher struct {
	client *http.Client
	limits FetchLimits
	// parsing lets one profile be parsed at a time. A small file can become
	// large in memory, about 20 times its
	// decompressed size, and this keeps the total independent of the concurrency.
	parsing chan struct{}
}

// NewHTTPFetcher returns a fetcher that goes straight to the address of the
// pod: no proxy, no redirect and no connection kept for later.
func NewHTTPFetcher(limits FetchLimits) *HTTPFetcher {
	return &HTTPFetcher{
		limits:  limits,
		parsing: make(chan struct{}, 1),
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:             nil, // not the one in the environment either
				DisableKeepAlives: true,
				// The size limit must see the bytes as they arrive.
				DisableCompression:     true,
				MaxResponseHeaderBytes: 16 << 10,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Fetch takes the CPU profile and then the heap one. Each has its own time
// limit, so a problem in one does not affect the other.
func (f *HTTPFetcher) Fetch(ctx context.Context, t Target) (cpu, heap []byte, err error) {
	base, err := url.Parse(t.BaseURL)
	if err != nil {
		return nil, nil, errors.New("invalid target address")
	}
	if _, err := netip.ParseAddrPort(base.Host); err != nil || base.Scheme != "http" || base.User != nil {
		return nil, nil, errors.New("the target must be an IP address and a port over http")
	}

	cpuURL := base.JoinPath("profile")
	cpuURL.RawQuery = "seconds=" + strconv.Itoa(int(f.limits.CPUDuration/time.Second))
	cpu, cpuErr := f.get(ctx, cpuURL, f.limits.CPUDuration+f.limits.Grace, "cpu")
	if cpuErr != nil {
		cpuErr = fmt.Errorf("cpu profile: %w", cpuErr)
	}
	// Without "gc=1", which would force a garbage collection in the service.
	heap, heapErr := f.get(ctx, base.JoinPath("heap"), f.limits.Grace, "alloc_space")
	if heapErr != nil {
		heapErr = fmt.Errorf("heap profile: %w", heapErr)
	}
	return cpu, heap, errors.Join(cpuErr, heapErr)
}

// get returns the bytes only if they are a readable profile with sampleType.
func (f *HTTPFetcher) get(ctx context.Context, u *url.URL, timeout time.Duration, sampleType string) ([]byte, error) {
	data, err := f.download(ctx, u, timeout)
	if err != nil {
		return nil, err
	}
	select {
	case f.parsing <- struct{}{}:
		defer func() { <-f.parsing }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p, err := profile.Read(bytes.NewReader(data), f.limits.Profile)
	if err != nil {
		return nil, err
	}
	if _, err := profile.SampleIndex(p, sampleType); err != nil {
		return nil, err
	}
	return data, nil
}

func (f *HTTPFetcher) download(ctx context.Context, u *url.URL, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "brasa-collector")
	response, err := f.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		// The body is left out: it is text from the service, and would go to the log.
		return nil, fmt.Errorf("status %d", response.StatusCode)
	}
	limit := f.limits.Profile.FileBytes
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes", profile.ErrTooLarge, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	return data, nil
}
