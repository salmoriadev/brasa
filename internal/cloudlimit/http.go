package cloudlimit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/middleware"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

type client struct {
	m    *Meter
	next aws.HTTPClient
}

// Wrap sits below SDK retries. The supplied HTTP client must reject redirects.
func (m *Meter) Wrap(next aws.HTTPClient) aws.HTTPClient { return client{m, next} }

func (c client) Do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u := cloudlab.Usage{Service: middleware.GetServiceID(ctx), Operation: middleware.GetOperationName(ctx), Cleanup: c.m.cleanup, SentBytes: req.ContentLength}
	if u.Operation == "" || u.SentBytes < 0 || u.SentBytes > c.m.limits.Bytes || u.SentBytes == 0 && req.Body != nil && req.Body != http.NoBody {
		return nil, errors.New("lab requires SDK metadata and known payload length")
	}
	if u.Service == "DynamoDB" {
		switch u.Operation {
		case "UpdateItem", "PutItem":
			if u.SentBytes > 8<<10 {
				return nil, errors.New("lab DynamoDB write exceeds 8 KiB")
			}
		case "GetItem", "Query", "CreateTable", "DescribeTable", "ListTables", "ListTagsOfResource", "DeleteTable", "TagResource", "UpdateTimeToLive", "DescribeTimeToLive":
		default:
			return nil, errors.New("unsupported lab DynamoDB operation")
		}
	}
	// Reserve space for the response before releasing the lock for network I/O.
	u.ReceivedBytes = 64 << 10
	switch u.Operation {
	case "GetObject", "Query", "ListObjectsV2", "ListObjectVersions", "ReceiveMessage", "DeleteObjects":
		u.ReceivedBytes = 4 << 20
	}
	deadline, err := c.m.reserve(u)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, c.m.settle(u, false, 0, 0))
	}
	start := time.Now()
	resp, err := c.next.Do(req.WithContext(ctx))
	rtt := time.Since(start)
	var n int64
	if err == nil {
		var data []byte
		data, err = io.ReadAll(io.LimitReader(resp.Body, u.ReceivedBytes))
		n = int64(len(data))
		err = errors.Join(err, resp.Body.Close())
		if n == u.ReceivedBytes {
			err = errors.New("lab response reached reserved limit")
		}
		resp.Body = io.NopCloser(bytes.NewReader(data))
	}
	if saveErr := c.m.settle(u, true, n, rtt); saveErr != nil {
		return nil, errors.Join(err, saveErr)
	}
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (m *Meter) settle(u cloudlab.Usage, sent bool, received int64, rtt time.Duration) error {
	return m.withLedger(func(l *ledger) (bool, error) {
		row := l.row(u)
		if row.Attempts <= row.RoundTrips || row.ReceivedBytes < u.ReceivedBytes || row.SentBytes < u.SentBytes {
			return false, errors.New("missing lab reservation")
		}
		row.ReceivedBytes -= u.ReceivedBytes - received
		if sent {
			row.RoundTrips++
			row.RTT += rtt
		} else {
			row.Attempts--
			row.SentBytes -= u.SentBytes
		}
		return true, nil
	})
}
