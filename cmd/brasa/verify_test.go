package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	"github.com/salmoriadev/brasa/internal/verify"
)

const evil = "x\x1b[2J\u009b31m\x7f\u202e\nACCEPTED: accepted\r"

// fakeGate is every part of a pipeline. Its zero value rejects at the scope.
type fakeGate struct {
	verify.Sandbox
	dir    string
	scope  verify.ScopeDecision
	report verify.BenchmarkReport
	err    error
	// during, when set, runs while the environment is read.
	during func(context.Context)
}

func (g *fakeGate) build(verifyOptions) (*verify.Pipeline, error) {
	return &verify.Pipeline{Sandbox: verify.NewRecorder(g), Scope: g, Benchmark: g}, nil
}

func (g *fakeGate) workspace(id string, commit string) (verify.Workspace, error) {
	ws := verify.Workspace{ID: id, Dir: filepath.Join(g.dir, id), OutDir: filepath.Join(g.dir, id, "out"), Commit: commit}
	return ws, errors.Join(os.MkdirAll(ws.OutDir, 0o755), os.WriteFile(filepath.Join(ws.Dir, "main.go"), nil, 0o644))
}

func (g *fakeGate) Environment(ctx context.Context) (verify.Environment, error) {
	if g.during != nil {
		g.during(ctx)
	}
	return verify.Environment{GoVersion: "go1.27", OS: "linux"}, g.err
}

func (g *fakeGate) Prepare(_ context.Context, src verify.Source) (verify.Workspace, error) {
	return g.workspace("original", src.Commit)
}

func (g *fakeGate) Derive(_ context.Context, ws verify.Workspace, _ verify.Patch) (verify.Workspace, error) {
	return g.workspace("patched", ws.Commit)
}

func (g *fakeGate) Cleanup(verify.Workspace) error { return nil }

func (g *fakeGate) Run(_ context.Context, _ verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	if cmd.Args[1] == "list" {
		return verify.Execution{Stdout: []byte(`{"ImportPath":"p","Dir":"/src","Match":["./..."]}`)}, nil
	}
	return verify.Execution{Stdout: []byte(`{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p"}` + "\n")}, nil
}

func (g *fakeGate) Check(verify.Patch, fs.FS) verify.ScopeDecision { return g.scope }

func (g *fakeGate) Compare(context.Context, verify.BenchmarkRequest) (verify.BenchmarkReport, error) {
	return g.report, nil
}

func acceptingGate(t *testing.T) *fakeGate {
	return &fakeGate{
		dir:   t.TempDir(),
		scope: verify.ScopeDecision{Allowed: true, Reason: verify.ReasonAccepted},
		report: verify.BenchmarkReport{Reason: verify.ReasonAccepted, Detail: "gain", Comparisons: []verify.Comparison{
			{Benchmark: "BenchmarkF", Metric: verify.MetricTime, Target: true, BaseMedian: 37940, CandidateMedian: 18970, Delta: -0.5, P: 0.001, Significant: true},
			{Benchmark: "BenchmarkF", Metric: verify.MetricAllocs, Target: true, BaseMedian: 3, CandidateMedian: 3, P: 1},
		}},
	}
}

type input struct{ repo, commit, patch, finding, work string }

// newInput creates a repository with one commit and the files of the flags.
func newInput(t *testing.T) input {
	t.Helper()
	dir := t.TempDir()
	in := input{
		repo: filepath.Join(dir, "repo"), work: filepath.Join(dir, "work"),
		patch: filepath.Join(dir, "p.diff"), finding: filepath.Join(dir, "f.json"),
	}
	writeInput(t, filepath.Join(in.repo, "go.mod"), "module x\n")
	writeInput(t, in.patch, "a diff "+evil)
	writeInput(t, in.finding, `{"rule":"regex-hot","module":"x","function":"main.f","file":"main.go"}`)
	in.commit = commitAll(t, in.repo)
	return in
}

func writeInput(t testing.TB, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t testing.TB, repo string) string {
	t.Helper()
	var out []byte
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "x"},
		{"rev-parse", "HEAD"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		var err error
		if out, err = cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return strings.TrimSpace(string(out))
}

func (in input) args(extra ...string) []string {
	return append([]string{"-repo", in.repo, "-patch", in.patch, "-finding", in.finding, "-author", "ai", "-workdir", in.work}, extra...)
}

func (in input) aa(extra ...string) []string {
	return append([]string{"-repo", in.repo, "-finding", in.finding, "-workdir", in.work}, extra...)
}

func checkTerminal(t *testing.T, what, text string) {
	t.Helper()
	for _, r := range text {
		if r != '\n' && !unicode.IsPrint(r) {
			t.Errorf("%s has %U: %q", what, r, text)
			return
		}
	}
	if what == "summary" && strings.Contains(text, "\nACCEPTED") {
		t.Errorf("text from the patch looks like a verdict: %s", text)
	}
}

func TestVerifyCommand(t *testing.T) {
	in := newInput(t)
	rejecting := acceptingGate(t)
	rejecting.scope = verify.ScopeDecision{Reason: verify.ReasonForbiddenImport, Detail: evil}
	broken := acceptingGate(t)
	broken.err = errors.New("daemon says " + evil)
	noisyName := acceptingGate(t)
	noisyName.report.Reason = verify.ReasonNoGain
	noisyName.report.Comparisons[0].Benchmark = evil

	tests := []struct {
		name  string
		gate  *fakeGate
		want  error // nil only for an accepted patch
		text  string
		other bool // any other error is expected
	}{
		{"accepted", acceptingGate(t), nil, "ACCEPTED: accepted", false},
		{"rejected", rejecting, errRejected, "REJECTED: scope_forbidden_import", false},
		{"benchmark name", noisyName, errRejected, "REJECTED: no_significant_gain", false},
		{"verifier failure", broken, nil, "NOT DECIDED", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := verifyCommand(t.Context(), in.args(), &stdout, &stderr, tt.gate.build)
			if tt.other {
				if err == nil || errors.Is(err, errRejected) || errors.Is(err, errUsage) {
					t.Errorf("error = %v", err)
				}
			} else if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if !strings.HasPrefix(stdout.String(), tt.text) {
				t.Errorf("summary:\n%s", stdout.String())
			}
			checkTerminal(t, "summary", stdout.String())
			checkTerminal(t, "progress", stderr.String())
			if err != nil {
				checkTerminal(t, "error", err.Error())
			}

			stdout.Reset()
			_ = verifyCommand(t.Context(), in.args("-format", "json"), &stdout, &stderr, tt.gate.build)
			checkTerminal(t, "json", stdout.String())
			var res verify.Result
			if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
			if res.Accepted != (tt.name == "accepted") || res.Environment.Commit != in.commit && !tt.other {
				t.Errorf("result = %+v", res)
			}
			if res.Patch.Diff != "a diff "+evil || res.Patch.Author != verify.AuthorAI {
				t.Errorf("the patch changed: %+v", res.Patch)
			}
		})
	}
}

func TestVerifySummaryHasTheTable(t *testing.T) {
	in := newInput(t)
	var stdout, stderr bytes.Buffer
	if err := verifyCommand(t.Context(), in.args(), &stdout, &stderr, acceptingGate(t).build); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"BenchmarkF *  ns/op", "37940", "-50.00%", "allocs/op", "~", in.commit, "Mutation: not available"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("no %q in:\n%s", want, stdout.String())
		}
	}
}

func TestVerifyOutputFile(t *testing.T) {
	in := newInput(t)
	name := filepath.Join(t.TempDir(), "result.json")
	var stdout, stderr bytes.Buffer
	args := in.args("-format", "json", "-output", name)
	if err := verifyCommand(t.Context(), args, &stdout, &stderr, acceptingGate(t).build); err != nil {
		t.Fatal(err)
	}
	var res verify.Result
	text, err := os.ReadFile(name)
	if err != nil || json.Unmarshal(text, &res) != nil || !res.Accepted {
		t.Errorf("%v: %s", err, text)
	}
	if !strings.HasPrefix(stdout.String(), "ACCEPTED") {
		t.Errorf("no summary on the standard output: %q", stdout.String())
	}
	// A run that dies in the middle must not leave the old acceptance there.
	var during []byte
	gate := acceptingGate(t)
	build := func(o verifyOptions) (*verify.Pipeline, error) {
		p, err := gate.build(o)
		p.Scope = checkFunc(func() { during, _ = os.ReadFile(name) })
		return p, err
	}
	_ = verifyCommand(t.Context(), args, &stdout, &stderr, build)
	if len(during) != 0 {
		t.Errorf("the old result was still there: %s", during)
	}
	args = in.args("-output", filepath.Join(name, "not-a-directory"))
	if err := verifyCommand(t.Context(), args, &stdout, &stderr, acceptingGate(t).build); err == nil {
		t.Error("accepted without writing the result")
	}
}

type checkFunc func()

func (f checkFunc) Check(verify.Patch, fs.FS) verify.ScopeDecision {
	f()
	return verify.ScopeDecision{Reason: verify.ReasonTooLarge}
}

func TestVerifyCommit(t *testing.T) {
	in := newInput(t)
	verifying := func(extra ...string) string {
		var stdout, stderr bytes.Buffer
		if err := verifyCommand(t.Context(), in.args(extra...), &stdout, &stderr, acceptingGate(t).build); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stdout.String(), in.commit) {
			t.Errorf("another commit: %s", stdout.String())
		}
		return stderr.String()
	}
	if got := verifying(); strings.Contains(got, "uncommitted") {
		t.Errorf("clean tree: %s", got)
	}
	writeInput(t, filepath.Join(in.repo, "new.go"), "package x\n")
	if got := verifying("-commit", in.commit[:10]); !strings.Contains(got, "uncommitted changes, which are ignored") {
		t.Errorf("dirty tree: %s", got)
	}
	var stdout, stderr bytes.Buffer
	for _, commit := range []string{"nope", "--all", ""} {
		if err := verifyCommand(t.Context(), in.args("-commit="+commit), &stdout, &stderr, acceptingGate(t).build); err == nil || errors.Is(err, errRejected) {
			t.Errorf("commit %q: %v", commit, err)
		}
	}
}

func TestVerifyAA(t *testing.T) {
	in := newInput(t)
	var stdout, stderr bytes.Buffer
	// The gate finds a gain in every run, the worst case.
	err := verifyCommand(t.Context(), in.aa("-aa", "2", "-format", "json"), &stdout, &stderr, acceptingGate(t).build)
	if !errors.Is(err, errRejected) {
		t.Errorf("error = %v, want a non-zero exit code", err)
	}
	var res verify.AAResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil || len(res.Runs) != 2 || res.FalseGains != 2 {
		t.Errorf("%v: %s", err, stdout.String())
	}
	if strings.Contains(stdout.String(), "accepted") {
		t.Errorf("looks like an acceptance: %s", stdout.String())
	}
	stdout.Reset()
	_ = verifyCommand(t.Context(), in.aa("-aa", "2"), &stdout, &stderr, acceptingGate(t).build)
	if !strings.Contains(stdout.String(), "2 of 2 runs finished, 2 with a false gain") || strings.Contains(strings.ToLower(stdout.String()), "accepted") {
		t.Errorf("summary: %s", stdout.String())
	}
}

func TestVerifyStopsOnSIGTERM(t *testing.T) {
	in := newInput(t)
	gate := acceptingGate(t)
	gate.during = func(ctx context.Context) {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Error("the signal did not stop the work")
		}
	}
	var stdout, stderr bytes.Buffer
	err := verifyCommand(t.Context(), in.args(), &stdout, &stderr, gate.build)
	if !errors.Is(err, context.Canceled) || errors.Is(err, errRejected) {
		t.Errorf("error = %v", err)
	}
}

func TestVerifyUsage(t *testing.T) {
	in := newInput(t)
	big := filepath.Join(t.TempDir(), "big")
	writeInput(t, big, strings.Repeat("x", maxInputBytes+1))
	bad := func(content string) string {
		name := filepath.Join(t.TempDir(), "f.json")
		writeInput(t, name, content)
		return name
	}
	for name, args := range map[string][]string{
		"nothing":           {},
		"unknown flag":      in.args("-nope"),
		"argument":          in.args("extra"),
		"no patch":          in.aa(),
		"no author":         in.aa("-patch", in.patch),
		"wrong author":      in.args("-author", "me"),
		"no workdir":        {"-repo", in.repo, "-patch", in.patch, "-finding", in.finding, "-author", "ai"},
		"missing patch":     in.args("-patch", in.patch+"x"),
		"big patch":         in.args("-patch", big),
		"finding not JSON":  in.args("-finding", in.patch),
		"list of findings":  in.args("-finding", bad(`[]`)),
		"two findings":      in.args("-finding", bad(`{"rule":"r","function":"f"}{}`)),
		"misspelled field":  in.args("-finding", bad(`{"rule":"r","function":"f","fil":"x"}`)),
		"empty finding":     in.args("-finding", bad(`{}`)),
		"few samples":       in.args("-count", "9"),
		"little memory":     in.args("-memory", "1023"),
		"wrong benchtime":   in.args("-benchtime", "fast"),
		"wrong timeout":     in.args("-test-timeout", "0s"),
		"wrong format":      in.args("-format", "xml"),
		"aa of nothing":     in.aa("-aa", "0"),
		"aa with a patch":   in.args("-aa", "2"),
		"aa with an author": in.aa("-aa", "2", "-author", "ai"),
	} {
		var stdout, stderr bytes.Buffer
		build := func(verifyOptions) (*verify.Pipeline, error) {
			t.Errorf("%s: went on", name)
			return nil, errors.New("stop")
		}
		if err := verifyCommand(t.Context(), args, &stdout, &stderr, build); !errors.Is(err, errUsage) {
			t.Errorf("%s: %v, want a usage error", name, err)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: wrote %q", name, stdout.String())
		}
	}
}

func TestVerifyExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"verify"}, &stdout, &stderr); code != exitUsage {
		t.Errorf("no flags: exit code %d", code)
	}
	if code := run(t.Context(), []string{"verify", "-h"}, &stdout, &stderr); code != exitOK || !strings.Contains(stdout.String(), "-test-timeout") {
		t.Errorf("help: exit code %d, %s", code, stdout.String())
	}
	in := newInput(t)
	args := append([]string{"verify"}, in.args("-cpuset", "all")...)
	if code := run(t.Context(), args, &stdout, &stderr); code != exitError {
		t.Errorf("sandbox that cannot start: exit code %d", code)
	}
}

func TestPackageReport(t *testing.T) {
	pkgs := &verify.TestPackages{Tested: []string{"svc/labels"}, Excluded: []string{"svc/storage"}, ExcludedCount: 1}
	text := summarize(verify.Result{Packages: pkgs})
	for _, want := range []string{"Tested (1)", "svc/labels", "Excluded (1)", "svc/storage"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in %s", want, text)
		}
	}
}
