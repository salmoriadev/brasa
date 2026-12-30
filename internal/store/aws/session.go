package aws

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/middleware"
	sdkconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/cloudlimit"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/dynamo"
)

// Session binds all clients to one verified target and one shared budget.
type Session struct {
	S3     *s3.Client
	SQS    *sqs.Client
	Dynamo *dynamodb.Client
	Meter  *cloudlimit.Meter
	target cloudlab.Target
}

type noNetwork struct{}

func (noNetwork) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("network credential discovery disabled")
}

func credentialsFromEnv(ctx context.Context) (aws.CredentialsProvider, error) {
	// Require the first provider of the default chain. No profiles, external
	// commands, or network discovery may run before GetCallerIdentity.
	invalid := errors.New("export temporary AWS session credentials before starting the lab")
	env, err := sdkconfig.NewEnvConfig()
	if err != nil || !env.Credentials.HasKeys() || env.Credentials.SessionToken == "" || !strings.HasPrefix(env.Credentials.AccessKeyID, "ASIA") {
		return nil, invalid
	}
	cfg, err := sdkconfig.LoadDefaultConfig(ctx, sdkconfig.WithRegion(cloudlab.Region),
		sdkconfig.WithSharedConfigFiles([]string{}), sdkconfig.WithSharedCredentialsFiles([]string{}),
		sdkconfig.WithHTTPClient(noNetwork{}))
	if err != nil {
		return nil, invalid
	}
	c, err := cfg.Credentials.Retrieve(ctx)
	if err != nil || c.AccessKeyID != env.Credentials.AccessKeyID || c.SessionToken != env.Credentials.SessionToken || c.SecretAccessKey != env.Credentials.SecretAccessKey {
		return nil, invalid
	}
	return aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) { return c, nil }), nil
}

type pinned struct{ client *http.Client }

func (p pinned) Do(r *http.Request) (*http.Response, error) {
	service := middleware.GetServiceID(r.Context())
	host := map[string]string{
		"STS":      "sts.us-east-1.amazonaws.com",
		"FreeTier": "freetier.us-east-1.api.aws",
		"S3":       "s3.us-east-1.amazonaws.com",
		"SQS":      "sqs.us-east-1.amazonaws.com",
		"DynamoDB": "dynamodb.us-east-1.amazonaws.com",
	}[service]
	if host == "" || r.URL.Scheme != "https" || r.URL.Host != host || r.URL.User != nil || r.Host != "" && r.Host != host {
		return nil, errors.New("request outside regional lab endpoint")
	}
	return p.client.Do(r) //nolint:gosec // Exact regional host and scheme above. No redirects or proxy.
}

// Connect verifies identity and eligibility before exposing live clients.
func Connect(ctx context.Context, t cloudlab.Target, cleanup bool) (*Session, error) {
	return connect(ctx, t, cleanup, &http.Transport{DisableCompression: true})
}

func connect(ctx context.Context, t cloudlab.Target, cleanup bool, transport http.RoundTripper) (*Session, error) {
	meter, err := cloudlimit.Open(t, cleanup)
	if err != nil {
		return nil, err
	}
	var cfg, db aws.Config
	if t.Live {
		provider, err := credentialsFromEnv(ctx)
		if err != nil {
			return nil, err
		}
		client := pinned{&http.Client{Timeout: 30 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		cfg, err = cloudlab.Verify(ctx, aws.Config{Region: t.Region, Credentials: provider, HTTPClient: meter.Wrap(client)}, t)
		if err != nil {
			return nil, err
		}
		db = cfg
	} else {
		cfg, err = config(t.Moto)
		if err != nil {
			return nil, err
		}
		db, err = config(t.Dynamo)
		if err != nil {
			return nil, err
		}
		cfg.HTTPClient = meter.Wrap(cfg.HTTPClient)
		db.HTTPClient = meter.Wrap(db.HTTPClient)
	}
	return &Session{target: t, Meter: meter, S3: s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }), SQS: sqs.NewFromConfig(cfg, func(o *sqs.Options) { o.RetryMaxAttempts = 1 }), Dynamo: dynamodb.NewFromConfig(db)}, nil
}

// Open looks up existing resources only. Provisioning belongs to awslab.
func (s *Session) Open(ctx context.Context) (store.Profiles, store.Queue, store.Findings, error) {
	name := s.target.Name()
	head := &s3.HeadBucketInput{Bucket: &name}
	if s.target.Live {
		head.ExpectedBucketOwner = &s.target.Account
	}
	if _, err := s.S3.HeadBucket(ctx, head); err != nil {
		return nil, nil, nil, err
	}
	if _, err := s.Dynamo.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: &name}); err != nil {
		return nil, nil, nil, err
	}
	main, err := s.queueURL(ctx, name)
	if err != nil {
		return nil, nil, nil, err
	}
	dead, err := s.queueURL(ctx, name+"-dlq")
	if err != nil {
		return nil, nil, nil, err
	}
	q := &queue{client: s.SQS, url: main, dead: dead, expires: make(map[string]time.Time)}
	return &profiles{s.S3, name}, q, dynamo.NewFindings(s.Dynamo, name, time.Now), nil
}

func (s *Session) queueURL(ctx context.Context, name string) (*string, error) {
	out, err := s.SQS.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: &name})
	if err != nil {
		return nil, err
	}
	if aws.ToString(out.QueueUrl) == "" {
		return nil, errors.New("missing queue URL")
	}
	return out.QueueUrl, nil
}
