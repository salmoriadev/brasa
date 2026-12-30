package verify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
)

const (
	testCommit = "0123456789012345678901234567890123456789"
	testDiff   = "the diff"
)

func testSource() Source { return Source{RepoDir: "repo", Commit: testCommit, ModuleDir: "."} }

func testPatch() Patch {
	return Patch{Diff: testDiff, Author: AuthorFixed, Finding: finding.Finding{
		Module: "example.com/m", Function: "example.com/m/p.F", File: "p/p.go",
	}}
}

// events builds the output of "go test -json" from "action name" entries of
// package p. An entry without a name is about the package.
func events(entries ...string) []byte {
	var b strings.Builder
	for _, e := range entries {
		action, name, _ := strings.Cut(e, " ")
		fmt.Fprintf(&b, `{"Action":%q,"Package":"p","Test":%q}`+"\n", action, name)
	}
	return []byte(b.String())
}

var goodRun = events("run TestA", "pass TestA", "run TestB", "run TestB/x", "pass TestB/x", "pass TestB", "run TestS", "skip TestS", "pass")

// fake is a Sandbox, a ScopeChecker, a BenchmarkComparator and a
// MutationTester. Every call is logged as "<what> <version>".
type fake struct {
	t   *testing.T
	log []string
	// on overrides what a call answers.
	on map[string]func() (Execution, error)

	decision  ScopeDecision
	report    BenchmarkReport
	reportErr error
	requests  []BenchmarkRequest
	mutation  func() (MutationReport, error)
	live      map[string]bool
}

func newFake(t *testing.T) *fake {
	return &fake{
		t:        t,
		on:       map[string]func() (Execution, error){},
		decision: ScopeDecision{Allowed: true, Reason: ReasonAccepted, Changed: map[string][]int{"p/p.go": {1}}},
		report: BenchmarkReport{Reason: ReasonAccepted, Detail: "gain", Comparisons: []Comparison{
			{Benchmark: "BenchmarkF", Metric: MetricTime, Target: true, Significant: true, Delta: -0.5},
		}},
		live: map[string]bool{},
	}
}

func (f *fake) pipeline() *Pipeline {
	return &Pipeline{Sandbox: NewRecorder(f), Scope: f, Benchmark: f}
}

func (f *fake) call(what string) (Execution, error) {
	f.log = append(f.log, what)
	if answer := f.on[what]; answer != nil {
		return answer()
	}
	return Execution{}, nil
}

func (f *fake) answer(what string, exec Execution) {
	f.on[what] = func() (Execution, error) { return exec, nil }
}

func (f *fake) fail(what string, err error) {
	f.on[what] = func() (Execution, error) { return Execution{}, err }
}

func (f *fake) workspace(kind string) Workspace {
	id := kind
	for n := 2; f.live[id]; n++ {
		id = fmt.Sprint(kind, n)
	}
	root := f.t.TempDir()
	ws := Workspace{ID: id, Dir: filepath.Join(root, "src"), OutDir: filepath.Join(root, "out"), Commit: testCommit}
	for _, dir := range []string{filepath.Join(ws.Dir, "p"), ws.OutDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws.Dir, "p", "p.go"), []byte("package p\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.live[id] = true
	return ws
}

func (f *fake) Prepare(context.Context, Source) (Workspace, error) {
	if _, err := f.call("prepare"); err != nil {
		return Workspace{}, err
	}
	return f.workspace("original"), nil
}

func (f *fake) Derive(_ context.Context, base Workspace, patch Patch) (Workspace, error) {
	if base.ID != "original" || patch.Diff != testDiff {
		f.t.Errorf("Derive(%s, %q)", base.ID, patch.Diff)
	}
	if _, err := f.call("derive"); err != nil {
		return Workspace{}, err
	}
	return f.workspace("patched"), nil
}

func (f *fake) Cleanup(ws Workspace) error {
	delete(f.live, ws.ID)
	_, err := f.call("cleanup " + ws.ID)
	return err
}

func (f *fake) Environment(context.Context) (Environment, error) {
	_, err := f.call("environment")
	return Environment{GoVersion: "go1.27"}, err
}

func (f *fake) Run(_ context.Context, ws Workspace, cmd Command) (Execution, error) {
	kind := cmd.Args[1]
	executes := cmd.Args[0] == "sh"
	switch {
	case executes:
		kind = "test"
	case kind == "test":
		kind = "compile"
	}
	// Only what executes code of the module may not write, and the other way.
	if cmd.WritableOut == executes {
		f.t.Errorf("%v: WritableOut = %t", cmd.Args, cmd.WritableOut)
	}
	if slices.Contains(cmd.Env, cacheEnv) == executes || slices.Contains(cmd.Env, tmpEnv) == executes || cmd.Timeout <= 0 {
		f.t.Errorf("%v: env %v, timeout %v", cmd.Args, cmd.Env, cmd.Timeout)
	}
	exec, err := f.call(kind + " " + ws.ID)
	if executes && f.on[kind+" "+ws.ID] == nil {
		exec.Stdout = goodRun
	}
	return exec, err
}

func (f *fake) Check(patch Patch, base fs.FS) ScopeDecision {
	_, _ = f.call("scope")
	if _, err := fs.Stat(base, "p/p.go"); err != nil || patch.Diff != testDiff {
		f.t.Errorf("scope got %q and %v", patch.Diff, err)
	}
	return f.decision
}

func (f *fake) Compare(_ context.Context, req BenchmarkRequest) (BenchmarkReport, error) {
	f.requests = append(f.requests, req)
	if _, err := f.call("benchmark"); err != nil {
		return BenchmarkReport{}, err
	}
	return f.report, f.reportErr
}

type fakeMutation struct{ *fake }

func (f fakeMutation) Test(_ context.Context, patched Workspace, changed map[string][]int) (MutationReport, error) {
	_, _ = f.call("mutation")
	if patched.ID != "patched" || len(changed) != 1 {
		f.t.Errorf("mutation got %s and %v", patched.ID, changed)
	}
	return f.mutation()
}

var errBroken = errors.New("sandbox broke")
