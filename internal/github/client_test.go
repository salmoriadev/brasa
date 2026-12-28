package github

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// failures answers the first n requests that match with one failure.
func failures(n int, match string, answer func(w http.ResponseWriter)) func(http.ResponseWriter, *http.Request) bool {
	left := make(chan struct{}, n)
	for range n {
		left <- struct{}{}
	}
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.Method+" "+r.URL.Path, match) {
			return false
		}
		select {
		case <-left:
			answer(w)
			return true
		default:
			return false
		}
	}
}

func TestRetries(t *testing.T) {
	limit := func(status int, headers ...string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			for i := 0; i < len(headers); i += 2 {
				w.Header().Set(headers[i], headers[i+1])
			}
			fail(w, status, "You have exceeded a secondary rate limit")
		}
	}
	tests := map[string]struct {
		answer func(http.ResponseWriter)
		times  int
		want   []time.Duration
	}{
		"server error":    {func(w http.ResponseWriter) { fail(w, 502, "Server Error") }, 3, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}},
		"not JSON":        {func(w http.ResponseWriter) { w.WriteHeader(503); _, _ = w.Write([]byte("<html>")) }, 1, []time.Duration{time.Second}},
		"cut connection":  {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, 1, []time.Duration{time.Second}},
		"retry-after":     {limit(429, "Retry-After", "7"), 1, []time.Duration{7 * time.Second}},
		"forbidden limit": {limit(403, "Retry-After", "0"), 1, []time.Duration{0}},
		"secondary limit": {limit(403), 2, []time.Duration{time.Minute, 2 * time.Minute}},
		"already reset":   {limit(403, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1000"), 1, []time.Duration{time.Second}},
	}
	for name, test := range tests {
		for _, match := range []string{"POST /app/", "GET /repos/acme/shop/git/blobs", "POST /repos/acme/shop/git/trees"} {
			t.Run(name+" "+match, func(t *testing.T) {
				s := newSetup(t)
				s.fake.intercept = failures(test.times, match, test.answer)
				if pr := s.publish(t); !pr.Created {
					t.Errorf("pull request = %+v", pr)
				}
				// net/http itself repeats a GET when a reused connection is cut.
				hidden := name == "cut connection" && strings.HasPrefix(match, "GET") && len(*s.slept) == 0
				if !hidden && fmt.Sprint(*s.slept) != fmt.Sprint(test.want) {
					t.Errorf("waits = %v, want %v", *s.slept, test.want)
				}
			})
		}
	}
}

func TestRetriesEnd(t *testing.T) {
	s := newSetup(t)
	s.fake.intercept = failures(100, "GET /repos", func(w http.ResponseWriter) { fail(w, 500, "Server Error") })
	if _, err := s.client.Publish(t.Context(), s.p); err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Errorf("error = %v", err)
	}
	if n := s.fake.count("GET /repos"); n != maxAttempts {
		t.Errorf("%d attempts", n)
	}
}

func TestLongLimitDoesNotWait(t *testing.T) {
	s := newSetup(t)
	reset := time.Now().Add(40 * time.Minute)
	s.fake.intercept = failures(100, "GET /repos", func(w http.ResponseWriter) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset.Unix()))
		fail(w, 403, "API rate limit exceeded")
	})
	_, err := s.client.Publish(t.Context(), s.p)
	if err == nil || !strings.Contains(err.Error(), "asks to wait until") {
		t.Errorf("error = %v", err)
	}
	if len(*s.slept) != 0 || s.fake.count("GET /repos") != 1 {
		t.Errorf("waits = %v", *s.slept)
	}
}

func TestMissingPermissionIsNotRetried(t *testing.T) {
	s := newSetup(t)
	s.fake.intercept = failures(100, "POST /repos", func(w http.ResponseWriter) {
		w.Header().Set("X-RateLimit-Remaining", "4999")
		fail(w, 403, "Resource not accessible by integration")
	})
	if _, err := s.client.Publish(t.Context(), s.p); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Errorf("error = %v", err)
	}
	if n := s.fake.count("POST /repos"); n != 1 {
		t.Errorf("%d attempts", n)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	s := newSetup(t)
	s.fake.intercept = failures(100, "GET /repos", func(w http.ResponseWriter) {
		w.Header().Set("Location", "/repositories/1/pulls")
		fail(w, 301, "Moved Permanently")
	})
	if _, err := s.client.Publish(t.Context(), s.p); err == nil || !strings.Contains(err.Error(), "renamed") {
		t.Errorf("error = %v", err)
	}
	if n := s.fake.count("GET "); n != 1 {
		t.Errorf("%d requests", n)
	}
}

func TestTokens(t *testing.T) {
	t.Run("reused", func(t *testing.T) {
		s := newSetup(t)
		s.publish(t)
		s.publish(t)
		if len(s.fake.issued) != 1 {
			t.Errorf("%d tokens", len(s.fake.issued))
		}
	})
	t.Run("renewed before it expires", func(t *testing.T) {
		s := newSetup(t)
		s.publish(t)
		s.client.now = func() time.Time { return time.Now().Add(56 * time.Minute) }
		// The server clock did not move, so it refuses this App token. That
		// proves a new one was requested.
		if _, err := s.client.Publish(t.Context(), s.p); !hasStatus(err, http.StatusUnauthorized) {
			t.Errorf("error = %v", err)
		}
		if n := s.fake.count("POST /app/"); n != 2 {
			t.Errorf("%d token requests", n)
		}
	})
	t.Run("refused halfway", func(t *testing.T) {
		s := newSetup(t)
		s.fake.intercept = failures(1, "POST /repos/acme/shop/git/trees", func(w http.ResponseWriter) { fail(w, 401, "Bad credentials") })
		if pr := s.publish(t); !pr.Created || len(s.fake.issued) != 2 {
			t.Errorf("pull request = %+v, %d tokens", pr, len(s.fake.issued))
		}
	})
	t.Run("always refused", func(t *testing.T) {
		s := newSetup(t)
		s.fake.intercept = failures(100, "GET /repos", func(w http.ResponseWriter) { fail(w, 401, "Bad credentials") })
		if _, err := s.client.Publish(t.Context(), s.p); !hasStatus(err, http.StatusUnauthorized) {
			t.Errorf("error = %v", err)
		}
		if n := s.fake.count("GET /repos"); n != 2 {
			t.Errorf("%d attempts", n)
		}
	})
}

type brokenTransport struct{}

func (brokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("proxy refused %v", r.Header)
}

func TestSecretsDoNotLeak(t *testing.T) {
	s := newSetup(t)
	s.publish(t)
	var logs bytes.Buffer
	texts := []string{fmt.Sprintf("%v %+v %#v %s", s.client, s.client, s.client, s.client)}
	slog.New(slog.NewTextHandler(&logs, nil)).Info("x", "client", s.client)
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("x", "client", s.client)
	texts = append(texts, logs.String())

	// A server that repeats what it received, at the edge of the cut.
	echo := func(w http.ResponseWriter, r *http.Request) bool {
		fail(w, 422, strings.Repeat("x", maxMessage-20)+r.Header.Get("Authorization"), r.Header.Get("Authorization"))
		return true
	}
	s.fake.intercept = echo
	other, _ := newClient(t, s.fake)
	for _, c := range []*Client{s.client, other} {
		_, err := c.Publish(t.Context(), s.p)
		if err == nil {
			t.Fatal("no error")
		}
		texts = append(texts, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	s.fake.intercept = nil
	s.client.http.Transport = brokenTransport{}
	_, err := s.client.Publish(t.Context(), s.p)
	texts = append(texts, err.Error())

	secrets := []string{"ghs_secret", "ghs_", "eyJ", testKey().D.String(), testKey().Primes[0].String(), "PRIVATE KEY"}
	for _, text := range texts {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%.20q leaks in %q", secret, text)
			}
		}
	}
}

func TestCanceled(t *testing.T) {
	s := newSetup(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.fake.intercept = failures(100, "GET /repos", func(w http.ResponseWriter) { cancel(); fail(w, 500, "x") })
	if _, err := s.client.Publish(ctx, s.p); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if err := sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("sleep = %v", err)
	}
}

func TestNew(t *testing.T) {
	good := Config{ClientID: "id", InstallationID: 1}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(testKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(good, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})); err != nil {
		t.Errorf("PKCS #8: %v", err)
	}
	with := func(url string) Config { c := good; c.BaseURL = url; return c }
	tests := map[string]struct {
		cfg Config
		key []byte
	}{
		"no client":       {Config{InstallationID: 1}, testPEM()},
		"no installation": {Config{ClientID: "id"}, testPEM()},
		"not PEM":         {good, []byte("hunter2")},
		"broken key":      {good, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("hunter2")})},
		"plain http":      {with("http://api.example.com"), testPEM()},
		"password in URL": {with("https://user:hunter2@example.com"), testPEM()},
		"not a URL":       {with("://hunter2"), testPEM()},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := New(test.cfg, test.key)
			if err == nil || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("error = %v", err)
			}
		})
	}
}
