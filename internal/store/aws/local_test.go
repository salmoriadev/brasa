package aws

import (
	"testing"
)

func TestRejectEndpoints(t *testing.T) {
	for _, endpoint := range []string{"", "http://", "http://s3.amazonaws.com:80", "https://127.0.0.1:80", "http://1.1.1.1:5000", "http://127.0.0.1", "http://127.0.0.1:0", "http://169.254.169.254:80", "http://user@127.0.0.1:5000", "http://127.0.0.1:5000/path"} {
		if _, err := config(endpoint); err == nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
}
