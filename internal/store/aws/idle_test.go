//go:build integration

package aws

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type counter struct {
	*localClient
	requests int
}

func (c *counter) Do(r *http.Request) (*http.Response, error) {
	c.requests++
	return c.localClient.Do(r)
}

func TestIdleMinute(t *testing.T) {
	if os.Getenv("BRASA_MEASURE_IDLE") != "1" {
		t.Skip("set BRASA_MEASURE_IDLE=1 to measure idle polling")
	}
	q, err := OpenQueue(t.Context(), endpoint(t), "idle-"+rand.Text(), 2)
	if err != nil {
		t.Fatal(err)
	}
	client := q.(*queue)
	opts := client.client.Options()
	counts := &counter{localClient: opts.HTTPClient.(*localClient)}
	opts.HTTPClient = counts
	client.client = sqs.New(opts)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if _, err = q.Receive(ctx, 30*time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	t.Logf("%d ReceiveMessage attempts in one minute", counts.requests)
}
