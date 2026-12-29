package aws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
