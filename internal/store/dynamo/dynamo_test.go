package dynamo

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/storetest"
	"github.com/salmoriadev/brasa/internal/verify"
)

const table = "brasa-test"

// localClient talks only to a server on this machine, with made up credentials.
// It reads no AWS file, and the environment is replaced for the test.
func localClient(t *testing.T, endpoint string, options ...func(*dynamodb.Options)) *dynamodb.Client {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if host := u.Hostname(); host != "localhost" && host != "127.0.0.1" && host != "::1" {
		t.Fatalf("%s is not a local address", endpoint)
	}
	// DynamoDB Local accepts only letters and digits here.
	t.Setenv("AWS_ACCESS_KEY_ID", "fake")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fake")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithSharedConfigFiles([]string{}),
		config.WithSharedCredentialsFiles([]string{}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return dynamodb.NewFromConfig(cfg, options...)
}

func once(o *dynamodb.Options) { o.RetryMaxAttempts = 1 }

func start() time.Time { return storetest.Start }

func TestContractOnFake(t *testing.T) {
	storetest.TestFindings(t, func(t *testing.T, now func() time.Time) store.Findings {
		return NewFindings(localClient(t, newFake(t).URL), table, now)
	})
}

// A crash after any request must be repaired by the redelivered message.
func TestRecordAfterCrash(t *testing.T) {
	ctx := context.Background()
	c := storetest.Collection("c1", "checkout", storetest.Start)
	findings := []finding.Finding{storetest.Finding("aa", "checkout"), storetest.Finding("bb", "checkout")}
	for survived := 0; ; survived++ {
		if survived > 50 {
			t.Fatal("Record never finished")
		}
		fake := newFake(t)
		s := NewFindings(localClient(t, fake.URL, once), table, start)
		requests := 0
		fake.intercept = func(_ string, done bool) *response {
			if done {
				return nil
			}
			if requests++; requests > survived {
				return &response{http.StatusInternalServerError, map[string]any{"__type": "InternalServerError"}}
			}
			return nil
		}
		_, err := s.Record(ctx, c, findings)
		fake.intercept = nil
		if err == nil {
			if survived < 5 {
				t.Fatalf("finished with %d requests: the test does not cover the steps", survived)
			}
			return
		}
		// What is visible in the middle is never a finding without a service.
		for _, f := range findings {
			r, err := s.Get(ctx, f.Fingerprint)
			if !errors.Is(err, store.ErrNotFound) && (err != nil || len(r.Occurrences) != 1) {
				t.Fatalf("after %d requests: got %+v and error %v", survived, r, err)
			}
		}
		if ok, err := s.Record(ctx, c, findings); err != nil || !ok {
			t.Fatalf("after %d requests: the repetition gave %t and error %v", survived, ok, err)
		}
		if ok, err := s.Record(ctx, c, findings); err != nil || ok {
			t.Fatalf("after %d requests: the third call gave %t and error %v", survived, ok, err)
		}
		records, err := s.ByService(ctx, "checkout")
		if err != nil || len(records) != 2 {
			t.Fatalf("after %d requests: got %d findings and error %v", survived, len(records), err)
		}
	}
}

// The write worked but its answer was lost, so the SDK sends it again. The
// caller must see the success, not a conflict with itself.
func TestLostAnswer(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	s := NewFindings(localClient(t, fake.URL), table, start)
	lose := func(operation string) {
		lost := false
		fake.intercept = func(op string, done bool) *response {
			if op != operation || !done || lost {
				return nil
			}
			lost = true
			return &response{http.StatusInternalServerError, map[string]any{"__type": "InternalServerError"}}
		}
	}
	// With no findings, the only PutItem is the one that marks the collection.
	lose("PutItem")
	if ok, err := s.Record(ctx, storetest.Collection("c1", "checkout", start()), nil); err != nil || !ok {
		t.Fatalf("Record gave %t and error %v", ok, err)
	}
	lose("UpdateItem")
	if ok, err := s.Record(ctx, storetest.Collection("c2", "checkout", start()),
		[]finding.Finding{storetest.Finding("aa", "checkout")}); err != nil || !ok {
		t.Fatalf("Record gave %t and error %v", ok, err)
	}
	lose("UpdateItem")
	l, err := s.Acquire(ctx, "aa", "w1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	lose("UpdateItem")
	if l, err = s.Renew(ctx, l, time.Minute); err != nil {
		t.Fatal(err)
	}
	lose("TransactWriteItems")
	if _, err = s.Move(ctx, l, store.StateRejected, &store.Attempt{ID: "a1", At: start()}); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, "aa"); err != nil || r.State != store.StateRejected || len(r.Attempts) != 1 {
		t.Fatalf("got %+v and error %v", r, err)
	}
}

func TestErrors(t *testing.T) {
	reasons := func(codes ...string) *response {
		var list []map[string]any
		for _, code := range codes {
			list = append(list, map[string]any{"Code": code})
		}
		return cancellation(list)
	}
	for name, test := range map[string]struct {
		answer *response
		// times is how often the answer is given before the server recovers.
		times int
		// calls is how many requests are expected.
		calls int
		works bool
	}{
		"another transaction, then free": {reasons("TransactionConflict", "None"), 2, 3, true},
		"no capacity, then free":         {reasons("None", "ThrottlingError"), 1, 2, true},
		"always another transaction":     {reasons("TransactionConflict", "None"), 100, maxTries, false},
		"invalid":                        {reasons("ValidationError", "None"), 100, 1, false},
		"invalid and busy":               {reasons("ValidationError", "TransactionConflict"), 100, 1, false},
		"no table":                       {failure("ResourceNotFoundException", "no table"), 100, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			fake := newFake(t)
			s := NewFindings(localClient(t, fake.URL), table, start)
			if _, err := s.Record(ctx, storetest.Collection("c1", "checkout", start()),
				[]finding.Finding{storetest.Finding("aa", "checkout")}); err != nil {
				t.Fatal(err)
			}
			l, err := s.Acquire(ctx, "aa", "w1", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			fake.intercept = func(_ string, done bool) *response {
				if done {
					return nil
				}
				if calls++; calls <= test.times {
					return test.answer
				}
				return nil
			}
			_, err = s.Move(ctx, l, store.StateFailed, &store.Attempt{ID: "a1", At: start()})
			if (err == nil) != test.works {
				t.Errorf("got error %v, want success %t", err, test.works)
			}
			// A failure of the service is not a decision about the work.
			for _, e := range []error{store.ErrConflict, store.ErrLeaseLost, store.ErrNotFound} {
				if errors.Is(err, e) {
					t.Errorf("%v was taken as %v", err, e)
				}
			}
			if calls != test.calls {
				t.Errorf("%d requests, want %d", calls, test.calls)
			}
		})
	}
}

func TestWriteConflictIsRetried(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	s := NewFindings(localClient(t, fake.URL, once), table, start)
	if _, err := s.Record(ctx, storetest.Collection("c1", "checkout", start()),
		[]finding.Finding{storetest.Finding("aa", "checkout")}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	fake.intercept = func(_ string, done bool) *response {
		if done {
			return nil
		}
		if calls++; calls == 1 {
			return failure("TransactionConflictException", "in progress")
		}
		return nil
	}
	if _, err := s.Acquire(ctx, "aa", "w1", time.Minute); err != nil || calls != 2 {
		t.Fatalf("got error %v after %d requests", err, calls)
	}
}

// The layout is shared with Terraform and with data already stored.
func TestLayout(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	s := NewFindings(localClient(t, fake.URL), table, start)
	f := storetest.Finding("aa", "checkout")
	if _, err := s.Record(ctx, storetest.Collection("c1", "checkout", start()), []finding.Finding{f}); err != nil {
		t.Fatal(err)
	}
	l, err := s.Acquire(ctx, "aa", "w1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	attempt := &store.Attempt{ID: "a1", Author: verify.AuthorAI, At: start()}
	if _, err = s.Move(ctx, l, store.StateVerifying, attempt); err != nil {
		t.Fatal(err)
	}
	const at = "1767323045678901234"
	shard := stateKey("", shardOf("aa"))[len("STATE##"):]
	want := map[[2]string]row{
		{"FINDING#aa", "META"}: {
			"PK": {"S": "FINDING#aa"}, "SK": {"S": "META"},
			"Index1PK": {"S": "STATE#verifying#" + shard}, "Index1SK": {"S": "aa"},
			"finding_rule": {"S": "regex-hot"}, "finding_state": {"S": "verifying"},
			"lease_owner": {"S": "w1"}, "lease_token": {"S": l.Token}, "lease_expires": {"N": "1767323105678901234"},
		},
		{"FINDING#aa", "SERVICE#checkout"}: {
			"PK": {"S": "FINDING#aa"}, "SK": {"S": "SERVICE#checkout"},
			"Index1PK": {"S": "SERVICE#checkout"}, "Index1SK": {"S": "aa"},
			"first_seen": {"N": at}, "last_seen": {"N": at},
			"finding_json": {"S": `{"rule":"regex-hot","service":"checkout","module":"example.com/shared",` +
				`"function":"example.com/shared.Parse","file":"parse.go","line":12,` +
				`"stack":["regexp.Compile","example.com/shared.Parse"],"fingerprint":"aa",` +
				`"resource":"cpu","share":0.25,"samples":100}`},
		},
		{"FINDING#aa", "ATTEMPT#a1"}: {
			"PK": {"S": "FINDING#aa"}, "SK": {"S": "ATTEMPT#a1"},
			"attempt_json": {"S": `{"id":"a1","author":"ai","at":"2026-01-02T03:04:05.678901234Z"}`},
		},
		{"COLLECTION#c1", "META"}: {
			"PK": {"S": "COLLECTION#c1"}, "SK": {"S": "META"},
			"writer": fake.rows[[2]string{"COLLECTION#c1", "META"}]["writer"], "expires_at": {"N": "1769915045"},
		},
	}
	if !reflect.DeepEqual(fake.rows, want) {
		t.Errorf("got  %v\nwant %v", fake.rows, want)
	}
}

// Seeing a known finding again must not write to the item that the whole fleet
// shares, and reads that decide something must be consistent.
func TestRequests(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	s := NewFindings(localClient(t, fake.URL), table, start)
	for _, service := range []string{"checkout", "billing"} {
		fake.calls = nil
		if _, err := s.Record(ctx, storetest.Collection("c-"+service, service, start()),
			[]finding.Finding{storetest.Finding("aa", service)}); err != nil {
			t.Fatal(err)
		}
	}
	var ops []string
	for _, c := range fake.calls {
		ops = append(ops, c.op)
		if c.body["TableName"] != table {
			t.Errorf("%s on table %v", c.op, c.body["TableName"])
		}
		if c.op == "GetItem" && c.body["ConsistentRead"] != true {
			t.Error("GetItem is not consistent")
		}
	}
	// Collection, occurrence, finding, and the collection again.
	if got := strings.Join(ops, " "); got != "GetItem UpdateItem GetItem PutItem" {
		t.Errorf("the second service made the requests %s", got)
	}
	fake.calls = nil
	if _, err := s.Get(ctx, "aa"); err != nil {
		t.Fatal(err)
	}
	for _, c := range fake.calls {
		if c.op != "Query" || c.body["ConsistentRead"] != true {
			t.Errorf("Get used %s with %v", c.op, c.body)
		}
	}
}

// An index that is behind shows findings in a state that they already left.
func TestStaleIndex(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	s := NewFindings(localClient(t, fake.URL), table, start)
	names := []string{"aa", "bb", "cc", "dd"}
	var findings []finding.Finding
	for _, name := range names {
		findings = append(findings, storetest.Finding(name, "checkout"))
	}
	if _, err := s.Record(ctx, storetest.Collection("c1", "checkout", start()), findings); err != nil {
		t.Fatal(err)
	}
	for _, name := range names[:2] {
		if _, err := s.Acquire(ctx, name, "w1", time.Minute); err != nil {
			t.Fatal(err)
		}
		fake.rows[[2]string{"FINDING#" + name, "META"}][attrIndexPK] = value{"S": stateKey(store.StateOpen, shardOf(name))}
	}
	records, err := s.ByState(ctx, store.StateOpen, 2)
	if err != nil || len(records) != 2 || records[0].Fingerprint != "cc" || records[1].Fingerprint != "dd" {
		t.Fatalf("got %+v and error %v, want cc and dd", records, err)
	}
}

func TestCanceledWhileRetrying(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	busy := failure("TransactionConflictException", "in progress")
	fake := newFake(t)
	fake.intercept = func(string, bool) *response {
		cancel()
		return busy
	}
	s := NewFindings(localClient(t, fake.URL, once), table, start)
	if _, err := s.Acquire(ctx, "aa", "w1", time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want the cancellation", err)
	}
}
