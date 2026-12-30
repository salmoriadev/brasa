package cloudlimit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/middleware"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func request(ctx context.Context, service, operation, body string) *http.Request {
	ctx = middleware.SetServiceID(ctx, service)
	ctx = middleware.SetOperationName(ctx, operation)
	r, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:9999", strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	return r
}

func ok(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func attempt(ctx context.Context, m *Meter, next fake, op string) error {
	resp, err := m.Wrap(next).Do(request(ctx, "S3", op, "abc"))
	if err == nil {
		_ = resp.Body.Close()
	}
	return err
}

func TestSharedServiceLimitAndCleanup(t *testing.T) {
	m := testMeter(t)
	m.limits.Requests["S3"] = 12
	var wg sync.WaitGroup
	var calls atomic.Int64
	next := fake(func(*http.Request) (*http.Response, error) { calls.Add(1); return ok("abcd"), nil })
	for i := range 80 {
		wg.Go(func() {
			err := attempt(t.Context(), m, next, []string{"PutObject", "CreateBucket"}[i%2])
			if err != nil && !strings.Contains(err.Error(), "request limit") {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 12 {
		t.Fatal(calls.Load())
	}
	clean := &Meter{path: m.path, cleanup: true, limits: cloudlab.Budget(true)}
	if err := attempt(t.Context(), clean, next, "DeleteObject"); err != nil {
		t.Fatal(err)
	}
	rows, err := m.Usage()
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, r := range rows {
		if r.SentBytes != 3*r.Attempts || r.ReceivedBytes != 4*r.Attempts || r.RoundTrips != r.Attempts {
			t.Fatal(r)
		}
		if r.Cleanup != (r.Operation == "DeleteObject") {
			t.Fatal(r)
		}
		total += r.Attempts
	}
	if total != 13 {
		t.Fatal(rows)
	}
}

func TestInFlightPayload(t *testing.T) {
	m := testMeter(t)
	m.limits.Bytes = (64 << 10) + 3
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- attempt(t.Context(), m, func(*http.Request) (*http.Response, error) {
			close(entered)
			<-release
			return ok(strings.Repeat("x", 64<<10+1)), nil
		}, "PutObject")
	}()
	<-entered
	err := attempt(t.Context(), m, func(*http.Request) (*http.Response, error) { t.Error("sent over budget"); return ok(""), nil }, "PutObject")
	close(release)
	if err == nil || <-done == nil {
		t.Fatal("expected payload and response limits")
	}
	rows, err := m.Usage()
	if err != nil || len(rows) != 1 || rows[0].SentBytes+rows[0].ReceivedBytes != m.limits.Bytes {
		t.Fatal(rows, err)
	}
}

func TestRefuseBeforeSending(t *testing.T) {
	m := testMeter(t)
	if _, err := Open(cloudlab.Target{}, false); err == nil {
		t.Fatal("invalid target")
	}
	c := m.Wrap(fake(func(*http.Request) (*http.Response, error) { t.Error("unexpected attempt"); return ok(""), nil }))
	ctx := t.Context()
	r := request(ctx, "S3", "PutObject", "x")
	r.ContentLength = -1
	huge := request(ctx, "S3", "PutObject", "x")
	huge.ContentLength = 1<<63 - 1
	for _, req := range []*http.Request{r, huge, request(ctx, "S3", "", ""), request(ctx, "Other", "Read", ""), request(ctx, "DynamoDB", "PutItem", strings.Repeat("x", 8193)), request(ctx, "DynamoDB", "TransactWriteItems", "")} {
		if resp, err := c.Do(req); err == nil {
			_ = resp.Body.Close()
			t.Fatal("expected failure")
		}
	}
	if err := m.withLedger(func(l *ledger) (bool, error) {
		l.Work = time.Now().Add(-time.Hour)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if resp, err := c.Do(request(ctx, "S3", "PutObject", "x")); err == nil {
		_ = resp.Body.Close()
		t.Fatal("expired")
	}
	if err := os.WriteFile(m.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if resp, err := c.Do(request(ctx, "S3", "PutObject", "x")); err == nil {
		_ = resp.Body.Close()
		t.Fatal("corrupt ledger")
	}
}

func TestCostLimit(t *testing.T) {
	m := testMeter(t)
	if err := m.withLedger(func(l *ledger) (bool, error) {
		l.Work = time.Now()
		l.Usage = []cloudlab.Usage{{Service: "DynamoDB", Operation: "Query", Attempts: 28015}}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	err := attempt(t.Context(), m, func(*http.Request) (*http.Response, error) { t.Fatal("sent over credit limit"); return nil, nil }, "GetObject")
	if err == nil || !strings.Contains(err.Error(), "cost limit") {
		t.Fatal(err)
	}
}

func TestProcessCrash(t *testing.T) {
	const key = "BRASA_TEST_LEDGER_DIR"
	if dir := os.Getenv(key); dir != "" {
		m := &Meter{path: filepath.Join(dir, "run"), limits: cloudlab.Budget(false)}
		m.limits.Requests["S3"] = 2
		err := attempt(t.Context(), m, func(*http.Request) (*http.Response, error) {
			os.Exit(12) // killed inside transport, after admission
			return nil, nil
		}, "PutObject")
		if err == nil || !strings.Contains(err.Error(), "request limit") {
			t.Fatal(err)
		}
		return
	}
	m := testMeter(t)
	var cmds []*exec.Cmd
	for range 4 {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessCrash$")
		cmd.Env = append(os.Environ(), key+"="+filepath.Dir(m.path))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	crashed := 0
	for _, cmd := range cmds {
		var exit *exec.ExitError
		if err := cmd.Wait(); errors.As(err, &exit) && exit.ExitCode() == 12 {
			crashed++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := m.Usage()
	if err != nil || crashed != 2 || len(rows) != 1 || rows[0].Attempts != 2 || rows[0].RoundTrips != 0 || rows[0].ReceivedBytes != 2*(64<<10) {
		t.Fatal(crashed, rows, err)
	}
}

func TestCancelBeforeDispatch(t *testing.T) {
	m := testMeter(t)
	u := cloudlab.Usage{Service: "S3", Operation: "GetObject", ReceivedBytes: 4 << 20, SentBytes: 3}
	if _, err := m.reserve(u); err != nil {
		t.Fatal(err)
	}
	if err := m.settle(u, false, 0, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := m.Usage()
	if err != nil || len(rows) != 1 || rows[0].Attempts != 0 || rows[0].SentBytes != 0 || rows[0].ReceivedBytes != 0 || rows[0].RoundTrips != 0 {
		t.Fatal(rows, err)
	}
	if err = m.settle(u, true, 0, time.Second); err == nil {
		t.Fatal("missing reservation")
	}
}

func TestTransportAndLedgerErrors(t *testing.T) {
	m := testMeter(t)
	failure := errors.New("failed in transport")
	err := attempt(t.Context(), m, func(*http.Request) (*http.Response, error) { return nil, failure }, "PutObject")
	rows, readErr := m.Usage()
	if !errors.Is(err, failure) || readErr != nil || len(rows) != 1 || rows[0].Attempts != 1 || rows[0].RoundTrips != 1 || rows[0].ReceivedBytes != 0 {
		t.Fatal(rows, err, readErr)
	}
	err = attempt(t.Context(), m, func(*http.Request) (*http.Response, error) {
		if err := os.WriteFile(m.path, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		return ok(""), nil
	}, "PutObject")
	if err == nil {
		t.Fatal("lost settlement error")
	}
}

// A cleanup that failed must be able to run again the next day. Only its time
// starts again: the requests of the run still add up.
func TestCleanupCanBeRepeatedLater(t *testing.T) {
	path := testMeter(t).path
	next := fake(func(*http.Request) (*http.Response, error) { return ok(""), nil })
	limits := cloudlab.Budget(true)
	limits.Requests["S3"] = 2
	cleanup := func(opened time.Time) error {
		return attempt(t.Context(), &Meter{path: path, cleanup: true, opened: opened, limits: limits}, next, "DeleteObject")
	}
	if err := cleanup(time.Now().Add(-time.Hour)); err == nil || !strings.Contains(err.Error(), "time limit") {
		t.Fatal("a cleanup cannot run forever", err)
	}
	for range 2 {
		if err := cleanup(time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanup(time.Now()); err == nil || !strings.Contains(err.Error(), "request limit") {
		t.Fatal("the requests of all cleanups must add up", err)
	}
}
