// Package cloudlab defines the shared contract of one bounded storage experiment.
package cloudlab

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/freetier"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// The lab supports one pricing region, one ownership tag and a fixed credit ceiling.
const (
	Region = "us-east-1"
	Tag    = "brasa-run"
	MaxUSD = 1
)

// Target never infers live access from credentials or missing endpoints.
type Target struct {
	Live                 bool
	Account, Region, Run string
	Moto, Dynamo         string
}

var accountID = regexp.MustCompile("^[0-9]{12}$")
var runID = regexp.MustCompile("^[a-f0-9]{16}$")

// Validate requires the complete target, including a unique run in both modes.
func (t Target) Validate() error {
	if !runID.MatchString(t.Run) {
		return errors.New("run must be 16 lowercase hex digits")
	}
	if t.Live {
		if !accountID.MatchString(t.Account) || t.Region != Region || t.Moto != "" || t.Dynamo != "" {
			return errors.New("live lab needs an explicit 12-digit account, us-east-1 and no endpoints")
		}
	} else if t.Account != "" || t.Region != "" || !Local(t.Moto) || !Local(t.Dynamo) {
		return errors.New("local lab needs explicit Moto and DynamoDB Local endpoints only")
	}
	return nil
}

// Local accepts only private or loopback literal addresses with an HTTP port.
func Local(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || endpoint != "http://"+u.Host {
		return false
	}
	a, err := netip.ParseAddrPort(u.Host)
	return err == nil && a.Port() != 0 && a.Addr().Zone() == "" && (a.Addr().IsLoopback() || a.Addr().IsPrivate())
}

// Name is shared by the bucket, source queue and table. The DLQ adds "-dlq".
func (t Target) Name() string { return "brasa-" + t.Run }

// Limits bound aggregate attempts per SDK service, combined HTTP payload
// bytes and elapsed time. Cleanup has a separate allowance, and its time counts
// for each command, so that a failed cleanup can be repeated later.
type Limits struct {
	Requests map[string]int64
	Bytes    int64
	Duration time.Duration
}

// Budget returns policy ceilings, not measured usage.
func Budget(cleanup bool) Limits {
	if cleanup {
		return Limits{map[string]int64{"STS": 32, "FreeTier": 32, "S3": 2000, "SQS": 500, "DynamoDB": 500}, 64 << 20, 30 * time.Minute}
	}
	return Limits{map[string]int64{"STS": 32, "FreeTier": 32, "S3": 25000, "SQS": 30000, "DynamoDB": 70000}, 1 << 30, 45 * time.Minute}
}

// Usage is one service/operation in one budget. RTT is separate from workload latency.
type Usage struct {
	Service, Operation                 string
	Cleanup                            bool
	Attempts, SentBytes, ReceivedBytes int64
	RoundTrips                         int64
	RTT                                time.Duration
}

// Verify checks the account first. The caller supplies a pinned, metered
// client with temporary credentials. No resource operation may precede this.
//
// Cleanup skips the plan. If the plan ended or the credits ran out, removing what
// the run left behind matters even more.
func Verify(ctx context.Context, cfg aws.Config, t Target, cleanup bool) (aws.Config, error) {
	if !t.Live || t.Validate() != nil || cfg.Region != t.Region || cfg.HTTPClient == nil || cfg.Credentials == nil {
		return aws.Config{}, errors.New("invalid live lab configuration")
	}
	c, err := cfg.Credentials.Retrieve(ctx)
	if err != nil || !c.HasKeys() || c.SessionToken == "" || c.Expired() {
		return aws.Config{}, errors.New("temporary AWS credentials required")
	}
	// Freeze the identity across the checks and subsequent operations.
	cfg.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) { return c, nil })
	id, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, nil)
	if err != nil || aws.ToString(id.Account) != t.Account {
		return aws.Config{}, errors.New("STS account not confirmed")
	}
	if cleanup {
		return cfg, nil
	}
	p, err := freetier.NewFromConfig(cfg).GetAccountPlanState(ctx, nil)
	if err != nil || !eligible(p, t.Account, time.Now()) {
		return aws.Config{}, errors.New("check Free plan status, expiration and remaining USD credits in the Billing console")
	}
	return cfg, nil
}

func eligible(p *freetier.GetAccountPlanStateOutput, account string, now time.Time) bool {
	return p != nil && aws.ToString(p.AccountId) == account && p.AccountPlanType == "FREE" && p.AccountPlanStatus == "ACTIVE" &&
		p.AccountPlanExpirationDate != nil && p.AccountPlanExpirationDate.After(now.Add(Budget(false).Duration+Budget(true).Duration)) &&
		p.AccountPlanRemainingCredits != nil && p.AccountPlanRemainingCredits.Unit == "USD" && p.AccountPlanRemainingCredits.Amount >= MaxUSD
}
