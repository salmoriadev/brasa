package aws

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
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
	run := hex.EncodeToString(id[:])
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(u.HomeDir, ".brasa", "runs", run)
	for _, file := range []string{path, path + ".lock"} {
		if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("test ledger already present or inaccessible")
		}
	}
	t.Cleanup(func() {
		for _, file := range []string{path, path + ".lock"} {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Error(err)
			}
		}
	})
	return cloudlab.Target{Live: true, Run: run, Account: "123456789012", Region: cloudlab.Region}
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
	owner := target.Run
	fake := transportFunc(func(r *http.Request) (*http.Response, error) {
		op := middleware.GetOperationName(r.Context())
		calls = append(calls, op)
		body := ""
		switch op {
		case "GetCallerIdentity":
			body = "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>"
		case "GetAccountPlanState":
			body = `{"accountId":"123456789012","accountPlanExpirationDate":"2099-01-01T00:00:00Z","accountPlanRemainingCredits":{"amount":1,"unit":"USD"},"accountPlanStatus":"ACTIVE","accountPlanType":"FREE"}`
		case "GetBucketTagging":
			body = "<Tagging><TagSet><Tag><Key>brasa-run</Key><Value>" + owner + "</Value></Tag></TagSet></Tagging>"
			if r.Header.Get("x-amz-expected-bucket-owner") != target.Account {
				t.Fatal("missing bucket owner")
			}
		case "GetQueueUrl":
			var q struct{ QueueName string }
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Fatal(err)
			}
			body = `{"QueueUrl":"https://sqs.us-east-1.amazonaws.com/123456789012/` + q.QueueName + `"}`
		case "ListQueueTags":
			body = `{"Tags":{"brasa-run":"` + owner + `"}}`
		case "ListTagsOfResource":
			body = `{"Tags":[{"Key":"brasa-run","Value":"` + owner + `"}]}`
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
	if !slices.Equal(calls, []string{"GetCallerIdentity", "GetAccountPlanState", "GetBucketTagging", "ListTagsOfResource", "GetQueueUrl", "ListQueueTags", "GetQueueUrl", "ListQueueTags"}) {
		t.Fatal(calls)
	}
	rows, err := s.Meter.Usage()
	if err != nil || len(rows) != 6 {
		t.Fatal("missing metered operations", rows, err)
	}
	calls = nil
	owner = "another-run"
	if _, _, _, err = s.Open(t.Context()); err == nil || !slices.Equal(calls, []string{"GetBucketTagging"}) {
		t.Fatal("wrong bucket tag", calls)
	}
	calls = nil
	redirect := transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "sts.us-east-1.amazonaws.com" {
			t.Fatal("followed redirect")
		}
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Request: r, Header: http.Header{"Location": []string{"https://example.invalid/"}}, Body: http.NoBody}, nil
	})
	if _, err = connect(t.Context(), target, false, redirect); err == nil {
		t.Fatal("accepted STS redirect")
	}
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

func TestLabEmulatorsMetered(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "ambient")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=fake/") {
			t.Error("expected emulator identity")
		}
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.GetQueueUrl":
			_, _ = io.WriteString(w, `{"QueueUrl":"http://127.0.0.1:1234/q"}`)
		case "DynamoDB_20120810.DescribeTable":
			_, _ = io.WriteString(w, "{}")
		default:
			if r.Method != "HEAD" {
				t.Error("unexpected resource operation")
			}
		}
	}))
	defer server.Close()
	target := cloudlab.Target{Run: labTarget(t).Run, Moto: server.URL, Dynamo: server.URL}
	s, err := Connect(t.Context(), target, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Meter.Usage()
	if err != nil || len(rows) != 3 {
		t.Fatal("missing emulator operation", rows, err)
	}
}
