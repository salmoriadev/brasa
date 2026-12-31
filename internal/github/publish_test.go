package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

func testPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey())})
}

const (
	original = "package invoice\n\nfunc Render() string {\n\treturn \"slow\"\n}\n"
	patched  = "package invoice\n\nfunc Render() string {\n\treturn \"fast\"\n}\n"
	testDiff = "--- a/invoice/invoice.go\n+++ b/invoice/invoice.go\n@@ -3,3 +3,3 @@\n func Render() string {\n-\treturn \"slow\"\n+\treturn \"fast\"\n }\n"
	fileName = "services/export/invoice/invoice.go"
)

// accepted returns a result measured by the real gate, with the fingerprint that
// its sample does not have.
func accepted(t *testing.T) verify.Result {
	t.Helper()
	content, err := os.ReadFile("testdata/accepted.json")
	if err != nil {
		t.Fatal(err)
	}
	var r verify.Result
	if err := json.Unmarshal(content, &r); err != nil {
		t.Fatal(err)
	}
	// The recorded fixture predates package selection.
	r.Packages = &verify.TestPackages{Tested: []string{r.Patch.Finding.Module + "/invoice"}, Excluded: []string{}}
	r.Patch.Finding.Fingerprint = finding.Fingerprint(r.Patch.Finding)
	return r
}

type setup struct {
	fake   *fakeGitHub
	client *Client
	p      Publication
	branch string
	slept  *[]time.Duration
}

func newSetup(t *testing.T) setup {
	t.Helper()
	fake := newFake(t, &testKey().PublicKey)
	commit := fake.push("main", map[string]string{fileName: original, "README.md": "hello", "services/export/go.mod": "module x\n"})
	r := accepted(t)
	r.Patch.Diff = testDiff
	r.Environment.Commit = commit
	s := setup{
		fake: fake,
		p: Publication{
			Owner: "acme", Repo: "shop", Base: "main", ModuleDir: "services/export",
			Services: []string{"invoice-export", "billing"}, Result: r,
		},
		branch: "brasa/" + r.Patch.Finding.Fingerprint,
	}
	s.client, s.slept = newClient(t, fake)
	return s
}

func newClient(t *testing.T, fake *fakeGitHub) (*Client, *[]time.Duration) {
	t.Helper()
	c, err := New(Config{BaseURL: fake.server.URL, ClientID: "client-id", InstallationID: 42}, testPEM())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	slept := &[]time.Duration{}
	c.sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		*slept = append(*slept, d)
		return ctx.Err()
	}
	return c, slept
}

func (s setup) publish(t *testing.T) PullRequest {
	t.Helper()
	pr, err := s.client.Publish(t.Context(), s.p)
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestPublish(t *testing.T) {
	s := newSetup(t)
	// The base moved on, without touching the patched file.
	s.fake.push("main", map[string]string{"README.md": "news"})
	pr := s.publish(t)
	if !pr.Created || pr.Number != 1 || pr.URL != "https://github.example/acme/shop/pull/1" {
		t.Fatalf("pull request = %+v", pr)
	}
	files := s.fake.read(s.branch)
	if files[fileName] != patched || files["README.md"] != "hello" || len(files) != 3 {
		t.Errorf("files of the branch = %q", files)
	}
	tip := s.fake.commits[s.fake.refs[s.branch]]
	if !slices.Equal(tip.Parents, []string{s.p.Result.Environment.Commit}) {
		t.Errorf("parents = %q, want only the measured commit", tip.Parents)
	}
	got := s.fake.pulls[0]
	if got.Base != "main" || got.Head != s.branch {
		t.Errorf("pull request from %s to %s", got.Head, got.Base)
	}
	if got.Title != "perf: remove string concatenation in a loop in invoice.Render" {
		t.Errorf("title = %q", got.Title)
	}
}

func TestPublishKeepsFileMode(t *testing.T) {
	s := newSetup(t)
	s.fake.mu.Lock()
	files := s.fake.flat(s.fake.commits[s.fake.refs["main"]].Tree)
	files[fileName] = fakeFile{"100755", files[fileName].SHA}
	commit := s.fake.commit(fakeCommit{Tree: s.fake.tree(files)})
	s.fake.refs["main"] = commit
	s.fake.mu.Unlock()
	s.p.Result.Environment.Commit = commit
	s.publish(t)
	if mode := s.fake.flat(s.fake.commits[s.fake.refs[s.branch]].Tree)[fileName].Mode; mode != "100755" {
		t.Errorf("mode = %s", mode)
	}
}

func TestPublishTwice(t *testing.T) {
	s := newSetup(t)
	first := s.publish(t)
	for _, state := range []string{"open", "closed"} {
		s.fake.pulls[0].State = state
		again := s.publish(t)
		if again.Created || again.Number != first.Number || again.URL != first.URL {
			t.Errorf("%s: second publication = %+v", state, again)
		}
	}
	if len(s.fake.pulls) != 1 {
		t.Errorf("%d pull requests", len(s.fake.pulls))
	}
}

func TestPublishFindsMarkerOfRenamedBranch(t *testing.T) {
	s := newSetup(t)
	s.publish(t)
	s.fake.pulls[0].Head = "renamed"
	for i := range 150 { // the pull request is on the second page
		s.fake.pulls = append(s.fake.pulls, fakePull{Number: i + 2, State: "open", Head: fmt.Sprint("b", i), In: "acme/shop"})
	}
	if pr := s.publish(t); pr.Created || pr.Number != 1 {
		t.Errorf("pull request = %+v", pr)
	}
}

func TestStrangersCannotBlockPublication(t *testing.T) {
	s := newSetup(t)
	mark := marker(s.p.Result.Patch.Finding.Fingerprint)
	s.fake.pulls = []fakePull{
		{Number: 1, State: "open", Head: s.branch, Body: mark, In: "mallory/shop"},
		{Number: 2, State: "open", Head: s.branch, Body: mark, In: "acme/other"},
		{Number: 3, State: "open", Head: "deps", Body: "Changelog: " + mark, In: "acme/shop"},
	}
	if pr := s.publish(t); !pr.Created || pr.Number != 4 {
		t.Errorf("pull request = %+v", pr)
	}
}

func TestPublishConcurrently(t *testing.T) {
	s := newSetup(t)
	const n = 8
	var wg sync.WaitGroup
	results := make([]PullRequest, n)
	errs := make([]error, n)
	for i := range n {
		// Separate clients, as in separate processes.
		client, _ := newClient(t, s.fake)
		wg.Go(func() { results[i], errs[i] = client.Publish(t.Context(), s.p) })
	}
	wg.Wait()
	created := 0
	for i := range n {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if results[i].Number != 1 {
			t.Errorf("number = %d", results[i].Number)
		}
		if results[i].Created {
			created++
		}
	}
	if created != 1 || len(s.fake.pulls) != 1 {
		t.Errorf("%d created, %d pull requests", created, len(s.fake.pulls))
	}
}

// Every write may take effect without its answer arriving.
func TestLostAnswers(t *testing.T) {
	for _, path := range []string{"/git/blobs", "/git/trees", "/git/commits", "/git/refs", "/pulls"} {
		t.Run(path, func(t *testing.T) {
			s := newSetup(t)
			var once sync.Once
			s.fake.lose = func(r *http.Request) (lost bool) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, path) {
					once.Do(func() { lost = true })
				}
				return lost
			}
			if pr := s.publish(t); pr.Number != 1 || len(s.fake.pulls) != 1 {
				t.Errorf("pull request = %+v of %d", pr, len(s.fake.pulls))
			}
			if s.fake.read(s.branch)[fileName] != patched {
				t.Error("the branch does not have the patch")
			}
		})
	}
}

func TestCrashBetweenBranchAndPullRequest(t *testing.T) {
	s := newSetup(t)
	s.fake.intercept = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls") {
			fail(w, 403, "Resource not accessible by integration")
			return true
		}
		return false
	}
	if _, err := s.client.Publish(t.Context(), s.p); err == nil {
		t.Fatal("the publication should have failed")
	}
	tip := s.fake.refs[s.branch]
	if tip == "" {
		t.Fatal("the branch was not created")
	}
	s.fake.intercept = nil

	other := s.p
	other.Result.Patch.Diff = strings.ReplaceAll(testDiff, "fast", "faster")
	if _, err := s.client.Publish(t.Context(), other); !errors.Is(err, ErrBranchTaken) {
		t.Errorf("another patch: error = %v, want ErrBranchTaken", err)
	}
	if pr := s.publish(t); !pr.Created {
		t.Errorf("pull request = %+v", pr)
	}
	if s.fake.refs[s.branch] != tip {
		t.Error("the branch was moved")
	}
}

func TestStale(t *testing.T) {
	tests := map[string]func(*fakeGitHub){
		"changed": func(f *fakeGitHub) { f.push("main", map[string]string{fileName: original + "// new\n"}) },
		"deleted": func(f *fakeGitHub) { f.push("main", map[string]string{fileName: ""}) },
		"replaced by a directory": func(f *fakeGitHub) {
			f.push("main", map[string]string{fileName: "", fileName + "/x": "y"})
		},
		"history rewritten": func(f *fakeGitHub) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.refs["main"] = f.commit(fakeCommit{Tree: f.commits[f.refs["main"]].Tree})
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t)
			change(s.fake)
			if _, err := s.client.Publish(t.Context(), s.p); !errors.Is(err, ErrStale) {
				t.Errorf("error = %v, want ErrStale", err)
			}
			if n := s.fake.count("POST /repos"); n != 0 {
				t.Errorf("%d writes", n)
			}
		})
	}
}

func TestNotAccepted(t *testing.T) {
	tests := map[string]func(*verify.Result){
		"rejected":     func(r *verify.Result) { r.Accepted = false },
		"other reason": func(r *verify.Result) { r.Reason = verify.ReasonNoisy },
		"only the boolean": func(r *verify.Result) {
			*r = verify.Result{Accepted: true, Reason: verify.ReasonAccepted, Patch: r.Patch}
		},
		"no steps":           func(r *verify.Result) { r.Steps = nil },
		"failed step":        func(r *verify.Result) { r.Steps[5].Passed = false },
		"steps out of order": func(r *verify.Result) { r.Steps[0], r.Steps[1] = r.Steps[1], r.Steps[0] },
		"no benchmark":       func(r *verify.Result) { r.Benchmark = nil },
		"benchmark rejected": func(r *verify.Result) { r.Benchmark.Reason = verify.ReasonNoGain },
		"no comparisons":     func(r *verify.Result) { r.Benchmark.Comparisons = nil },
		"no target":          func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.Target = false }) },
		"few samples":        func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.Base = c.Base[:9] }) },
		"invented delta":     func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.Delta -= 0.01 }) },
		"NaN delta":          func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.Delta = math.NaN() }) },
		"NaN sample":         func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.Base[0] = math.NaN() }) },
		"NaN p-value":        func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.P = math.NaN() }) },
		"not significant":    func(r *verify.Result) { each(r, func(c *verify.Comparison) { c.P = 0.2 }) },
		"small gain":         func(r *verify.Result) { each(r, func(c *verify.Comparison) { scale(c, 0.97) }) },
		"noisy, from a gate with a weaker limit": func(r *verify.Result) {
			each(r, func(c *verify.Comparison) { spreadOut(c); scale(c, 0.5) })
		},
		"noise in another benchmark": func(r *verify.Result) {
			c := r.Benchmark.Comparisons[0]
			c.Benchmark, c.Metric, c.Target = "BenchmarkOther", verify.MetricTime, false
			spreadOut(&c)
			scale(&c, 1)
			c.P, c.Significant = 1, false
			r.Benchmark.Comparisons = append(r.Benchmark.Comparisons, c)
		},
		"another metric worse": func(r *verify.Result) {
			c := r.Benchmark.Comparisons[0]
			c.Metric = verify.MetricAllocs
			scale(&c, 1.5)
			r.Benchmark.Comparisons = append(r.Benchmark.Comparisons, c)
		},
		"short commit":        func(r *verify.Result) { r.Environment.Commit = "abc1234" },
		"no environment":      func(r *verify.Result) { r.Environment.GoVersion = "" },
		"no fingerprint":      func(r *verify.Result) { r.Patch.Finding.Fingerprint = "" },
		"another fingerprint": func(r *verify.Result) { r.Patch.Finding.Fingerprint = strings.Repeat("a", 64) },
		"unknown author":      func(r *verify.Result) { r.Patch.Author = "someone" },
		"broken diff":         func(r *verify.Result) { r.Patch.Diff = "nonsense" },
		"outside the module": func(r *verify.Result) {
			r.Patch.Diff = strings.ReplaceAll(testDiff, "invoice/invoice.go", "../../main.go")
		},
		"test file":      func(r *verify.Result) { r.Patch.Diff = strings.ReplaceAll(testDiff, "invoice.go", "invoice_test.go") },
		"workflow":       func(r *verify.Result) { r.Patch.Diff = strings.ReplaceAll(testDiff, "invoice.go", "ci.yml") },
		"missing file":   func(r *verify.Result) { r.Patch.Diff = strings.ReplaceAll(testDiff, "invoice.go", "other.go") },
		"does not apply": func(r *verify.Result) { r.Patch.Diff = strings.ReplaceAll(testDiff, "slow", "slower") },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t)
			change(&s.p.Result)
			if _, err := s.client.Publish(t.Context(), s.p); !errors.Is(err, ErrNotAccepted) {
				t.Errorf("error = %v, want ErrNotAccepted", err)
			}
			if n := s.fake.count("POST /repos"); n != 0 {
				t.Errorf("%d writes", n)
			}
		})
	}
}

func each(r *verify.Result, change func(*verify.Comparison)) {
	for i := range r.Benchmark.Comparisons {
		change(&r.Benchmark.Comparisons[i])
	}
}

// spreadOut gives the base samples a spread of about half of their median.
func spreadOut(c *verify.Comparison) {
	c.Base = nil
	for i := range 10 {
		c.Base = append(c.Base, float64(50+10*i))
	}
	c.BaseMedian = median(c.Base)
}

// scale makes the candidate a multiple of the base, with a consistent summary.
func scale(c *verify.Comparison, by float64) {
	c.Candidate = slices.Clone(c.Base)
	for i := range c.Candidate {
		c.Candidate[i] *= by
	}
	c.CandidateMedian = median(c.Candidate)
	c.Delta = (c.CandidateMedian - c.BaseMedian) / c.BaseMedian
	c.P, c.Significant = 0.001, true
}

func TestInvalidDestination(t *testing.T) {
	tests := map[string]func(*Publication){
		"owner":  func(p *Publication) { p.Owner = "a/b" },
		"repo":   func(p *Publication) { p.Repo = ".." },
		"base":   func(p *Publication) { p.Base = "../../pulls" },
		"module": func(p *Publication) { p.ModuleDir = "../x" },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t)
			change(&s.p)
			if _, err := s.client.Publish(t.Context(), s.p); err == nil {
				t.Error("no error")
			}
			if len(s.fake.calls) != 0 {
				t.Errorf("calls = %q", s.fake.calls)
			}
		})
	}
}
