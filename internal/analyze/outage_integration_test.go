//go:build integration

package analyze

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/aws"
)

const outageAttempts = 5

// impatient does not wait the minutes that the worker gives to a storage that
// failed. The number of attempts stays the same.
type impatient struct {
	store.Queue
	// last counts the deliveries that were the last attempt.
	last *atomic.Int32
}

func (q impatient) Receive(ctx context.Context, visibility time.Duration) (store.Delivery, error) {
	d, err := q.Queue.Receive(ctx, visibility)
	if err == nil && d.Attempt == outageAttempts {
		q.last.Add(1)
	}
	return d, err
}

func (q impatient) Extend(ctx context.Context, receipt string, d time.Duration) error {
	return q.Queue.Extend(ctx, receipt, min(d, 2*time.Second))
}

// The storage of the profiles goes down until every message is given up. Then it
// comes back, the messages are sent again, and one of them twice, as when the
// command is killed between sending and deleting.
func TestDeadLettersOfAnOutageAreRecovered(t *testing.T) {
	moto, db := os.Getenv("BRASA_MOTO_ENDPOINT"), os.Getenv("BRASA_DYNAMODB_ENDPOINT")
	if moto == "" || db == "" {
		t.Skip("BRASA_MOTO_ENDPOINT and BRASA_DYNAMODB_ENDPOINT must point to disposable emulators")
	}
	target, err := url.Parse(moto)
	if err != nil {
		t.Fatal(err)
	}
	var down atomic.Bool
	forward := httputil.NewSingleHostReverseProxy(target) //nolint:staticcheck // no header of the client matters here
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			panic(http.ErrAbortHandler) // cuts the connection
		}
		forward.ServeHTTP(w, r)
	}))
	defer proxy.Close()

	name := "brasa-" + strings.ToLower(rand.Text())
	profiles, err := aws.OpenProfiles(t.Context(), proxy.URL, name)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := aws.OpenQueue(t.Context(), moto, name, outageAttempts)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := aws.OpenFindings(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{profiles: profiles, findings: findings}
	const services = 12 // more than one batch of SQS
	var messages []store.Collected
	for i := range services {
		m := e.message(t, fmt.Sprintf("%s-%d", name, i), fmt.Sprintf("%s-%d", name, i), collected)
		messages = append(messages, m)
		if err := queue.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	recorded := func() (places int) {
		for _, m := range messages {
			records, err := findings.ByService(t.Context(), m.Service)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range records {
				if n := len(slices.DeleteFunc(slices.Clone(r.Occurrences), func(o store.Occurrence) bool { return o.Finding.Service != m.Service })); n != 1 {
					t.Errorf("%s has %d occurrences of one finding", m.Service, n)
				}
				places++
			}
		}
		return places
	}
	var last atomic.Int32
	work := func(done func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		s := Storage{Profiles: profiles, Queue: impatient{queue, &last}, Findings: findings}
		w := NewWorker(s, (*LocalSources)(nil), services, 10*time.Second, slog.New(slog.DiscardHandler))
		stopped := make(chan struct{})
		go func() { defer close(stopped); w.Run(ctx) }()
		for !done() {
			if ctx.Err() != nil {
				t.Error("not done in time")
				break
			}
			sleep(ctx, 500*time.Millisecond)
		}
		cancel()
		<-stopped
	}

	down.Store(true)
	var since time.Time
	work(func() bool {
		if since.IsZero() && last.Load() == services {
			since = time.Now()
		}
		// SQS only moves a message when someone asks for another one.
		return !since.IsZero() && time.Since(since) > 5*time.Second
	})
	if dead, err := queue.DeadLetters(t.Context(), 10); err != nil || len(dead) == 0 {
		t.Fatalf("%d dead letters, error %v", len(dead), err)
	}
	if n := recorded(); n != 0 {
		t.Fatalf("%d findings recorded without profiles", n)
	}
	down.Store(false)

	n, err := queue.Resend(t.Context(), 100)
	if err != nil || n != services {
		t.Fatalf("%d messages sent again, want %d, error %v", n, services, err)
	}
	if err := queue.Send(t.Context(), messages[0]); err != nil {
		t.Fatal(err)
	}
	const perService = 2 // see message
	work(func() bool { return recorded() == services*perService })
	// The repeated message may still be there: it must change nothing either.
	before := recorded()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	NewWorker(Storage{Profiles: profiles, Queue: queue, Findings: findings}, (*LocalSources)(nil), 1, 10*time.Second, slog.New(slog.DiscardHandler)).Run(ctx)
	if after := recorded(); before != services*perService || after != before {
		t.Errorf("%d findings, and %d after the repeated message, want %d", before, after, services*perService)
	}
	if n, err := queue.Resend(t.Context(), 100); err != nil || n != 0 {
		t.Errorf("%d messages were given up again, error %v", n, err)
	}
}
