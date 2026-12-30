package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

const id = "1234567890abcdef"
const account = "000000000000"

// Exercise real SDK serialization, service errors, and waiters. This HTTP
// client never opens a socket, including when simulating live mode.
type fixture struct {
	t                          *testing.T
	state                      map[string]bool
	calls, fail                int
	after, foreign, batchError bool
	deletes                    int
	deleting                   int // probes that still see a deleted table
	output                     bytes.Buffer
}

func newLab(t *testing.T) (lab, *fixture) {
	f := &fixture{t: t, state: map[string]bool{}}
	target := cloudlab.Target{Run: id, Live: true, Account: account, Region: cloudlab.Region}
	cfg := aws.Config{Region: target.Region, HTTPClient: f, RetryMaxAttempts: 1, Credentials: credentials.NewStaticCredentialsProvider("fake", "fake", "")}
	return lab{target, s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }), sqs.NewFromConfig(cfg), dynamodb.NewFromConfig(cfg), &f.output}, f
}

func (f *fixture) Do(r *http.Request) (*http.Response, error) {
	f.calls++
	failure := errors.New("injected transport failure")
	if f.calls == f.fail && !f.after {
		return nil, failure
	}
	op := middleware.GetOperationName(r.Context())
	body := ""
	if r.Body != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		body = string(b)
	}
	code, data := f.reply(op, body)
	if f.calls == f.fail {
		return nil, failure
	}
	return &http.Response{Request: r, Header: http.Header{}, StatusCode: code, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func (f *fixture) reply(op, body string) (int, string) {
	owner := id
	if f.foreign {
		owner = "unrelated"
	}
	name := "brasa-" + id
	queue := name
	if strings.Contains(body, name+"-dlq") && !strings.Contains(body, "RedrivePolicy") {
		queue += "-dlq"
	}
	url := "https://sqs.us-east-1.amazonaws.com/" + account + "/" + queue
	if strings.HasPrefix(op, "Delete") {
		f.deletes++
	}
	if op == "CreateBucket" || op == "CreateQueue" || op == "CreateTable" {
		if !strings.Contains(body, cloudlab.Tag) || !strings.Contains(body, id) {
			f.t.Fatalf("%s missing owner", op)
		}
	}
	switch op {
	case "GetBucketTagging":
		if !f.state["bucket"] {
			return 404, "<Error><Code>NoSuchBucket</Code></Error>"
		}
		return 200, "<Tagging><TagSet><Tag><Key>brasa-run</Key><Value>" + owner + "</Value></Tag></TagSet></Tagging>"
	case "CreateBucket":
		f.state["bucket"] = true
	case "PutPublicAccessBlock":
		if strings.Count(body, ">true<") != 4 {
			f.t.Fatal("public access guards missing")
		}
	case "PutBucketLifecycleConfiguration":
		if !strings.Contains(body, "<Days>1</Days>") {
			f.t.Fatal("missing expiry")
		}
	case "ListObjectsV2":
		if f.state["object"] {
			return 200, "<ListBucketResult><Contents><Key>profile</Key></Contents></ListBucketResult>"
		}
		return 200, "<ListBucketResult/>"
	case "DeleteObjects":
		if f.batchError {
			return 200, "<DeleteResult><Error><Key>profile</Key><Code>AccessDenied</Code></Error></DeleteResult>"
		}
		delete(f.state, "object")
		return 200, "<DeleteResult/>"
	case "DeleteBucket":
		delete(f.state, "bucket")
	case "CreateQueue":
		if !strings.Contains(body, "MessageRetentionPeriod") || queue == name && !strings.Contains(body, "RedrivePolicy") {
			f.t.Fatal("queue attributes missing")
		}
		f.state[queue] = true
		return 200, `{"QueueUrl":"` + url + `"}`
	case "GetQueueUrl":
		if !f.state[queue] {
			return 400, `{"__type":"QueueDoesNotExist"}`
		}
		return 200, `{"QueueUrl":"` + url + `"}`
	case "ListQueueTags":
		return 200, `{"Tags":{"brasa-run":"` + owner + `"}}`
	case "GetQueueAttributes":
		return 200, `{"Attributes":{"QueueArn":"arn:aws:sqs:us-east-1:` + account + `:` + queue + `"}}`
	case "DeleteQueue":
		delete(f.state, queue)
	case "CreateTable":
		if strings.Count(body, "MaxReadRequestUnits") != 2 || strings.Count(body, "MaxWriteRequestUnits") != 2 || !strings.Contains(body, "PAY_PER_REQUEST") || strings.Contains(body, "LocalSecondaryIndexes") {
			f.t.Fatal("wrong table configuration")
		}
		f.state["table"] = true
	case "DescribeTable":
		if !f.state["table"] && f.deleting > 0 {
			f.deleting--
			return 200, `{"Table":{"TableStatus":"DELETING","TableName":"` + name + `","TableArn":"arn:aws:dynamodb:us-east-1:` + account + `:table/` + name + `"}}`
		}
		if !f.state["table"] {
			return 400, `{"__type":"ResourceNotFoundException"}`
		}
		return 200, `{"Table":{"TableStatus":"ACTIVE","TableName":"` + name + `","TableArn":"arn:aws:dynamodb:us-east-1:` + account + `:table/` + name + `"}}`
	case "ListTagsOfResource":
		if !f.state["table"] {
			return 400, `{"__type":"ResourceNotFoundException"}`
		}
		return 200, `{"Tags":[{"Key":"brasa-run","Value":"` + owner + `"}]}`
	case "DeleteTable":
		delete(f.state, "table")
	default:
		f.t.Fatalf("unexpected operation %s", op)
	}
	if strings.Contains(op, "Bucket") || op == "PutPublicAccessBlock" {
		return 200, ""
	}
	return 200, "{}"
}

func TestInterrupted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		l, f := newLab(t)
		if err := l.create(ctx); err != nil {
			t.Fatalf("create: %v at %d, %s", err, f.calls, &f.output)
		}
		creates := f.calls
		f.calls = 0
		f.state["object"] = true
		if err := l.destroy(ctx); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(f.output.String(), "no resources remain") || strings.Count(f.output.String(), " absent") != 4 {
			t.Fatal(&f.output)
		}
		for phase, count := range map[string]int{"create": creates, "destroy": f.calls} {
			for i := 1; i <= count; i++ {
				for _, after := range []bool{false, true} {
					l, f := newLab(t)
					if phase == "destroy" {
						if err := l.create(ctx); err != nil {
							t.Fatal(err)
						}
						f.state["object"] = true
					}
					f.calls, f.fail, f.after = 0, i, after
					if phase == "create" {
						if err := l.create(ctx); err == nil {
							t.Fatalf("ignored failure %d after=%v", i, after)
						}
					} else if err := l.destroy(ctx); err == nil && len(f.state) > 0 {
						t.Fatalf("false success at %d", i)
					}
					f.fail = 0
					for range 2 {
						if err := l.destroy(ctx); err != nil || len(f.state) != 0 {
							t.Fatalf("%s call %d after=%v: %v %v", phase, i, after, err, f.state)
						}
					}
				}
			}
		}
	})
}

// On AWS, a table being deleted is still described, but its tags are gone.
func TestWaitForDeletingTable(t *testing.T) {
	for _, c := range []struct {
		probes int
		gone   bool
	}{{3, true}, {1000, false}} {
		synctest.Test(t, func(t *testing.T) {
			l, f := newLab(t)
			if err := l.create(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.deleting = c.probes
			if err := l.destroy(t.Context()); (err == nil) != c.gone {
				t.Fatalf("%d probes: %v\n%s", c.probes, err, &f.output)
			}
			if f.deletes != 4 {
				t.Fatalf("%d deletes", f.deletes)
			}
		})
	}
}

func TestRefuseForeignAndPartialBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, f := newLab(t)
		ctx := t.Context()
		if err := l.create(ctx); err != nil {
			t.Fatal(err)
		}
		if err := l.create(ctx); err == nil {
			t.Fatal("adopted existing resources")
		}
		f.foreign = true
		if err := l.destroy(ctx); err == nil || f.deletes != 0 {
			t.Fatal("accepted foreign resources")
		}
		f.foreign = false
		f.state["object"] = true
		f.batchError = true
		if err := l.destroy(ctx); err == nil || !f.state["bucket"] || len(f.state) != 2 {
			t.Fatal("partial delete", f.state)
		}
		f.batchError = false
		if err := l.destroy(ctx); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCLI(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"check", "-run", id}, {"list", "-account", account, "-region", "us-east-1", "-run", id}, {"destroy", "-aws", "-run", id, "-account", account, "-region", "us-east-1", "-moto-endpoint", "http://127.0.0.1:80"}} {
		if run(t.Context(), args, io.Discard) == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	file := filepath.Join(t.TempDir(), "usage.json")
	if err := save(file, id, []cloudlab.Usage{{Service: "S3", Operation: "GetObject", Attempts: 1}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(b, []byte(fmt.Sprintf(`"run":"%s","cost_usd":0.01`, id))) || save(file, id, nil) == nil {
		t.Fatal("usage file", string(b), err)
	}
}

func TestLocalMarker(t *testing.T) {
	l, f := newLab(t)
	l.Target = cloudlab.Target{Run: id, Moto: "http://127.0.0.1:5000", Dynamo: "http://127.0.0.1:8000"}
	in := l.tableInput()
	desc := &types.TableDescription{TableName: in.TableName}
	if l.tableOwner(t.Context(), desc) == nil {
		t.Fatal("untagged local table")
	}
	desc.LocalSecondaryIndexes = []types.LocalSecondaryIndexDescription{{IndexName: in.LocalSecondaryIndexes[0].IndexName}}
	if l.tableOwner(t.Context(), desc) != nil {
		t.Fatal("missing local marker")
	}
	l.Live = true
	l.Account = account
	l.Region = cloudlab.Region
	desc.TableArn = new("arn:aws:dynamodb:us-east-1:" + account + ":table/" + l.Name())
	f.foreign = true
	if l.tableOwner(t.Context(), desc) == nil {
		t.Fatal("accepted local marker on AWS")
	}
}
