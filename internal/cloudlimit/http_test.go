package cloudlimit

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

type fake func(*http.Request) (*http.Response, error)

func (f fake) Do(r *http.Request) (*http.Response, error) { return f(r) }

func testMeter(t *testing.T) *Meter {
	return &Meter{path: filepath.Join(t.TempDir(), "run"), limits: cloudlab.Budget(false)}
}

func TestSDKRetry(t *testing.T) {
	m := testMeter(t)
	var calls int64
	var sent int64
	next := fake(func(r *http.Request) (*http.Response, error) {
		calls++
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		sent += int64(len(data))
		code := http.StatusOK
		if calls == 1 {
			code = http.StatusInternalServerError
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	s := sqs.New(sqs.Options{Region: cloudlab.Region, BaseEndpoint: new("http://127.0.0.1:9999"), Credentials: aws.AnonymousCredentials{}, HTTPClient: m.Wrap(next), Retryer: retry.AddWithMaxBackoffDelay(retry.NewStandard(), time.Millisecond)})
	if _, err := s.ListQueues(t.Context(), &sqs.ListQueuesInput{}); err != nil {
		t.Fatal(err)
	}
	rows, err := m.Usage()
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if r.Service != "SQS" || r.Operation != "ListQueues" || r.Attempts != 2 || r.RoundTrips != 2 || r.RTT <= 0 || r.SentBytes != sent || r.ReceivedBytes != 4 {
		t.Fatal(r)
	}
}
