package aws

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws/middleware"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func labTarget(t *testing.T) cloudlab.Target {
	t.Helper()
	var id [8]byte
	rand.Read(id[:])
	return cloudlab.Target{Live: true, Run: hex.EncodeToString(id[:]), Account: "123456789012", Region: cloudlab.Region}
}

func TestConnectGuards(t *testing.T) {
	target := labTarget(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "ASIA"+"fixture")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fake")
	t.Setenv("AWS_SESSION_TOKEN", "fake")
	t.Setenv("AWS_ENDPOINT_URL", "https://example.invalid")
	t.Setenv("AWS_REGION", "us-west-2")
	t.Setenv("AWS_PROFILE", "")
	var calls []string
	fake := transportFunc(func(r *http.Request) (*http.Response, error) {
		op := middleware.GetOperationName(r.Context())
		calls = append(calls, op)
		body := ""
		switch op {
		case "GetCallerIdentity":
			body = "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>"
		case "GetAccountPlanState":
			body = `{"accountId":"123456789012","accountPlanExpirationDate":"2099-01-01T00:00:00Z","accountPlanRemainingCredits":{"amount":1,"unit":"USD"},"accountPlanStatus":"ACTIVE","accountPlanType":"FREE"}`
		case "HeadBucket":
			if r.Header.Get("x-amz-expected-bucket-owner") != target.Account {
				t.Fatal("missing bucket owner")
			}
		case "GetQueueUrl":
			body = `{"QueueUrl":"https://sqs.us-east-1.amazonaws.com/123456789012/q"}`
		case "DescribeTable":
			body = "{}"
		default:
			t.Fatal("unexpected operation", op)
		}
		return &http.Response{Request: r, Header: http.Header{}, StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s, err := connect(t.Context(), target, false, fake)
	if err != nil {
		t.Fatal(err, calls)
	}
	if _, _, _, err = s.Open(t.Context()); err != nil {
		t.Fatal(err, calls)
	}
	if !slices.Equal(calls, []string{"GetCallerIdentity", "GetAccountPlanState", "HeadBucket", "DescribeTable", "GetQueueUrl", "GetQueueUrl"}) {
		t.Fatal(calls)
	}
	rows, err := s.Meter.Usage()
	if err != nil || len(rows) != 5 {
		t.Fatal("missing metered operations", rows, err)
	}
	calls = nil
	target.Account = "000000000000"
	if _, err = connect(t.Context(), target, false, fake); err == nil || !slices.Equal(calls, []string{"GetCallerIdentity"}) {
		t.Fatal("account mismatch", calls)
	}
	calls = nil
	target.Moto = "http://127.0.0.1:1234"
	if _, err = connect(t.Context(), target, false, fake); err == nil || len(calls) != 0 {
		t.Fatal("mixed target", calls)
	}
	target.Moto = ""
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIA"+"fixture")
	if _, err = connect(t.Context(), target, false, fake); err == nil || len(calls) != 0 {
		t.Fatal("permanent key with token", calls)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "ASIA"+"fixture")
	t.Setenv("AWS_SESSION_TOKEN", "")
	if _, err = connect(t.Context(), target, false, fake); err == nil || len(calls) != 0 {
		t.Fatal("missing session token", calls)
	}
}
