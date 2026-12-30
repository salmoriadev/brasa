package cloudlimit

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/freetier"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func TestSDKMetadata(t *testing.T) {
	m := testMeter(t)
	const endpoint = "http://127.0.0.1:9999"
	next := fake(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			data, err := io.ReadAll(r.Body)
			if err != nil || int64(len(data)) != r.ContentLength {
				t.Fatalf("request body length %d, declared %d, %v", len(data), r.ContentLength, err)
			}
		}
		body := "{}"
		if strings.Contains(r.UserAgent(), "api/sts") {
			body = "<GetCallerIdentityResponse><GetCallerIdentityResult/></GetCallerIdentityResponse>"
		}
		return &http.Response{StatusCode: 200, Request: r, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	cfg := aws.Config{Region: cloudlab.Region, BaseEndpoint: new(endpoint), Credentials: aws.AnonymousCredentials{}, HTTPClient: m.Wrap(next), Retryer: func() aws.Retryer { return aws.NopRetryer{} }}
	ctx := t.Context()
	if _, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := freetier.NewFromConfig(cfg).GetAccountPlanState(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := dynamodb.NewFromConfig(cfg).ListTables(ctx, nil); err != nil {
		t.Fatal(err)
	}
	s := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	b, k := new("brasa-example"), new("key")
	if _, err := s.PutObject(ctx, &s3.PutObjectInput{Bucket: b, Key: k, Body: strings.NewReader("data")}); err != nil {
		t.Fatal(err)
	}
	out, err := s.GetObject(ctx, &s3.GetObjectInput{Bucket: b, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(out.Body)
	if err != nil || string(data) != "{}" {
		t.Fatal(err)
	}
	_ = out.Body.Close()
	want := []string{"STS.GetCallerIdentity", "FreeTier.GetAccountPlanState", "DynamoDB.ListTables", "S3.PutObject", "S3.GetObject"}
	rows, err := m.Usage()
	if err != nil || len(rows) != len(want) {
		t.Fatal(rows, err)
	}
	for i, r := range rows {
		if r.Service+"."+r.Operation != want[i] || r.Attempts != 1 || r.ReceivedBytes < 2 {
			t.Fatal(r)
		}
	}
}
