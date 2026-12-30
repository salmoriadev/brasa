// Package aws connects storage to local emulators or an explicitly verified lab.
package aws

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/dynamo"
)

// Pin the HTTP destination even if an SDK endpoint resolver changes the URL.
// No environment config, credential discovery, DNS, proxy or redirects.
type localClient struct {
	host   string
	client http.Client
}

func (c *localClient) Do(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "http" || r.URL.Host != c.host {
		return nil, errors.New("request outside emulator endpoint")
	}
	return c.client.Do(r) //nolint:gosec // Host pinned above to a validated local literal, redirects disabled.
}

func config(endpoint string) (aws.Config, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || endpoint != "http://"+u.Host {
		return aws.Config{}, errors.New("explicit http://IP:port emulator endpoint required")
	}
	addr, err := netip.ParseAddrPort(u.Host)
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || (!addr.Addr().IsLoopback() && !addr.Addr().IsPrivate()) {
		return aws.Config{}, errors.New("emulator requires a loopback or private IP and port")
	}
	return aws.Config{
		BaseEndpoint: new(endpoint), Region: "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("fake", "fake", ""),
		HTTPClient: &localClient{host: u.Host, client: http.Client{
			Timeout: 30 * time.Second, Transport: &http.Transport{DisableCompression: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}},
	}, nil
}

// OpenFindings initializes the local table. Concurrent workers can start together.
func OpenFindings(ctx context.Context, endpoint string) (*dynamo.Findings, error) {
	cfg, err := config(endpoint)
	if err != nil {
		return nil, err
	}
	const table = "brasa"
	client := dynamodb.NewFromConfig(cfg)
	_, err = client.CreateTable(ctx, dynamo.TableInput(table))
	if err != nil && !errors.As(err, new(*types.ResourceInUseException)) {
		return nil, err
	}
	return dynamo.NewFindings(client, table, time.Now), nil
}

// Open connects both ends of the pipeline to the same Moto resources.
func Open(ctx context.Context, endpoint string) (store.Profiles, store.Queue, error) {
	p, err := OpenProfiles(ctx, endpoint, "brasa-profiles")
	if err != nil {
		return nil, nil, fmt.Errorf("open S3: %w", err)
	}
	q, err := OpenQueue(ctx, endpoint, "brasa", 5)
	if err != nil {
		return nil, nil, fmt.Errorf("open SQS: %w", err)
	}
	return p, q, nil
}
