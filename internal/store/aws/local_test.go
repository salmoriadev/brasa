package aws

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

func TestRejectEndpoints(t *testing.T) {
	for _, endpoint := range []string{"", "http://", "http://s3.amazonaws.com:80", "https://127.0.0.1:80", "http://1.1.1.1:5000", "http://127.0.0.1", "http://127.0.0.1:0", "http://169.254.169.254:80", "http://user@127.0.0.1:5000", "http://127.0.0.1:5000/path"} {
		if _, err := config(endpoint); err == nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
}

func TestNoDefaultEndpoint(t *testing.T) {
	if _, err := OpenProfiles(t.Context(), "", "brasa"); err == nil {
		t.Error("S3 accepted no endpoint")
	}
	if _, err := OpenQueue(t.Context(), "", "brasa", 5); err == nil {
		t.Error("SQS accepted no endpoint")
	}
	if _, err := OpenFindings(t.Context(), ""); err == nil {
		t.Error("DynamoDB accepted no endpoint")
	}
}

func TestEmulatorIgnoresEnvironment(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "ambient")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient")
	t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=fake/") {
			t.Error("expected fake credentials")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	if _, err := OpenProfiles(t.Context(), server.URL, "brasa"); err != nil {
		t.Fatal(err)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSlowReceiveRenewsBeforeDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg, err := config("http://127.0.0.1:1234")
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		cfg.HTTPClient.(*localClient).client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			body := "{}"
			switch r.Header.Get("X-Amz-Target") {
			case "AmazonSQS.ReceiveMessage":
				var in sqs.ReceiveMessageInput
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.WaitTimeSeconds != 20 {
					t.Fatal("missing long poll", err)
				}
				time.Sleep(18 * time.Second)
				body = `{"Messages":[{"Body":"{}","Attributes":{"ApproximateReceiveCount":"1"},"ReceiptHandle":"r"}]}`
			case "AmazonSQS.ChangeMessageVisibility":
				time.Sleep(time.Second)
			default:
				t.Fatal("unexpected request")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		q := queue{client: sqs.NewFromConfig(cfg), url: new("http://127.0.0.1:1234/q"), expires: map[string]time.Time{}}
		d, err := q.Receive(t.Context(), 5*time.Second)
		if err != nil || calls != 2 || time.Until(q.expires[d.Receipt]) != 4*time.Second {
			t.Fatal("wrong deadline after renewal", err)
		}
	})
}
