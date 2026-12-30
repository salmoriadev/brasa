package cloudlab

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/freetier"
	"github.com/aws/aws-sdk-go-v2/service/freetier/types"
)

func TestTarget(t *testing.T) {
	const run = "1234567890abcdef"
	const local = "http://127.0.0.1:1234"
	for _, v := range []Target{{Live: true, Run: run, Account: "123456789012", Region: Region}, {Run: run, Moto: local, Dynamo: local}} {
		if err := v.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []Target{{}, {Run: run, Account: "123456789012", Region: Region}, {Run: run, Live: true, Region: Region}, {Run: run, Moto: local, Dynamo: "http://example.com:80"}} {
		if bad.Validate() == nil {
			t.Fatal("unsafe target")
		}
	}
}

func TestEligibility(t *testing.T) {
	now := time.Now()
	p := freetier.GetAccountPlanStateOutput{AccountId: new("123456789012"), AccountPlanType: "FREE", AccountPlanStatus: "ACTIVE", AccountPlanExpirationDate: new(now.Add(24 * time.Hour)), AccountPlanRemainingCredits: &types.MonetaryAmount{Amount: 1, Unit: "USD"}}
	if !eligible(&p, *p.AccountId, now) {
		t.Fatal("active Free plan refused")
	}
	for _, change := range []func(*freetier.GetAccountPlanStateOutput){
		func(q *freetier.GetAccountPlanStateOutput) { q.AccountId = nil },
		func(q *freetier.GetAccountPlanStateOutput) { q.AccountPlanType = "PAID" },
		func(q *freetier.GetAccountPlanStateOutput) { q.AccountPlanStatus = "EXPIRED" },
		func(q *freetier.GetAccountPlanStateOutput) { q.AccountPlanExpirationDate = &now },
		func(q *freetier.GetAccountPlanStateOutput) { q.AccountPlanRemainingCredits = nil },
		func(q *freetier.GetAccountPlanStateOutput) {
			q.AccountPlanRemainingCredits = &types.MonetaryAmount{Amount: 0.99, Unit: "USD"}
		},
	} {
		q := p
		change(&q)
		if eligible(&q, *p.AccountId, now) {
			t.Fatal("unsafe plan")
		}
	}
}

type fakeHTTP struct{ hosts []string }

func (f *fakeHTTP) Do(r *http.Request) (*http.Response, error) {
	f.hosts = append(f.hosts, r.URL.Host)
	body := "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>"
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}
func TestIdentityFirst(t *testing.T) {
	target := Target{Live: true, Run: "1234567890abcdef", Account: "000000000000", Region: Region}
	client := new(fakeHTTP)
	cfg := aws.Config{Region: Region, HTTPClient: client, Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "fake", SecretAccessKey: "fake", SessionToken: "fake"}, nil
	})}
	if _, err := Verify(t.Context(), cfg, target, true); err == nil || len(client.hosts) != 1 || client.hosts[0] != "sts.us-east-1.amazonaws.com" {
		t.Fatal("account mismatch must stop at STS", client.hosts)
	}
	target.Account = "123456789012"
	if _, err := Verify(t.Context(), cfg, target, true); err != nil || len(client.hosts) != 2 {
		t.Fatal("cleanup needs the account only", client.hosts, err)
	}
	client.hosts = client.hosts[:1]
	if _, err := Verify(t.Context(), cfg, target, false); err == nil || len(client.hosts) != 3 || !strings.HasPrefix(client.hosts[2], "freetier.") {
		t.Fatal("missing plan must stop after STS and Free Tier", client.hosts)
	}
}
