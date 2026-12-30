package verify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
)

// maxDetail limits the text kept from the output of a command.
const maxDetail = 2000

// PipelineConfig holds the limits of a Pipeline. Zero timeouts mean the defaults.
type PipelineConfig struct {
	Benchmark BenchmarkConfig
	// BuildTimeout bounds each compilation and vet. Default 10 minutes.
	BuildTimeout time.Duration
	// TestTimeout bounds one execution of all the tests. Default 10 minutes.
	TestTimeout time.Duration
}

// Pipeline is the gate. It runs the steps in order and stops at the first one
// that fails:
//
//  1. prepare: check out the original version and download its dependencies.
//  2. scope: judge the text of the patch, then apply it to a copy. Nothing
//     patched is compiled or executed before this passes.
//  3. baseline: the tests of the original version. The ones that pass are the
//     reference for step 6.
//  4. build and 5. vet: the whole patched module.
//  6. test: the same tests in the patched version. Each test of the reference
//     must appear and pass, whatever the exit code.
//  7. benchmark: the BenchmarkComparator proves the gain.
//  8. mutation: optional, after the verdict, which it cannot change.
//
// When a subtest of the reference does not appear, the original tests run once
// more. A name that differs between two runs of the original version, such as
// one with a random number, is not required; the number of subtests still is.
//
// Compilation and execution are separate commands. Only the first can write to
// the output directory, where the build cache is, and it never executes code of
// the module.
type Pipeline struct {
	Sandbox   *Recorder
	Scope     ScopeChecker
	Benchmark BenchmarkComparator
	// Mutation may be nil.
	Mutation MutationTester
	Config   PipelineConfig
	// Progress, when set, is called at the start of each step.
	Progress func(StepName)
}

// required are the steps behind an acceptance, in order.
var required = []StepName{
	StepPrepare, StepScope, StepBaseline, StepBuild, StepVet, StepTest, StepBenchmark,
}

// rejection is a decision against the patch, carried as an error. Any other
// error is a failure of the verifier.
type rejection struct {
	reason Reason
	detail string
}

func (r *rejection) Error() string { return string(r.reason) + ": " + r.detail }

func reject(reason Reason, format string, args ...any) error {
	return &rejection{reason, clip(fmt.Sprintf(format, args...))}
}

// Verify decides about one patch. A rejection is not an error: an error means
// that the verifier failed, and then the result is never an acceptance.
func (p *Pipeline) Verify(ctx context.Context, src Source, patch Patch) (Result, error) {
	g := &gate{Pipeline: p, result: Result{
		Reason:    ReasonInternal,
		Detail:    "the gate did not finish",
		Patch:     patch,
		StartedAt: time.Now().UTC(),
	}}
	err := guard(func() error { return g.run(ctx, src) })
	if err == nil {
		// Independent of the flow above: it looks only at the evidence.
		err = proven(g.result)
	}
	if err == nil {
		if mutationErr := guard(func() error { g.mutate(ctx); return nil }); mutationErr != nil {
			g.result.Mutation = &MutationReport{Detail: clip(mutationErr.Error())}
		}
	}
	cleanupErr := g.workspaces.cleanup()

	res := &g.result
	var r *rejection
	switch {
	case errors.As(err, &r):
		res.Reason, res.Detail = r.reason, r.detail
		return *res, cleanupErr
	case err != nil || cleanupErr != nil:
		err = errors.Join(err, cleanupErr)
		res.Reason, res.Detail = ReasonInternal, clip(err.Error())
		return *res, err
	}
	res.Accepted, res.Reason, res.Detail = true, ReasonAccepted, res.Benchmark.Detail
	return *res, nil
}

// proven checks that a result has all the evidence of an acceptance.
func proven(res Result) error {
	if len(res.Steps) != len(required) {
		return fmt.Errorf("%d steps were recorded, an acceptance needs %d", len(res.Steps), len(required))
	}
	for i, step := range res.Steps {
		if step.Name != required[i] || !step.Passed {
			return fmt.Errorf("step %d is %s (passed: %t), an acceptance needs %s", i+1, step.Name, step.Passed, required[i])
		}
	}
	if res.Benchmark == nil || res.Benchmark.Reason != ReasonAccepted {
		return errors.New("there is no accepted benchmark report")
	}
	for _, c := range res.Benchmark.Comparisons {
		if c.Target && c.Metric == MetricTime && c.Significant && c.Delta < 0 {
			return nil
		}
	}
	return errors.New("the accepted benchmark report has no significant gain")
}

// guard turns a panic into an error, so that cleanup always happens.
func guard(f func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	return f()
}

// workspaces are the ones to clean up.
type workspaces struct {
	sandbox Sandbox
	list    []Workspace
}

func (w *workspaces) prepare(ctx context.Context, sandbox Sandbox, src Source) (Workspace, error) {
	w.sandbox = sandbox
	ws, err := sandbox.Prepare(ctx, src)
	if err != nil {
		return ws, err
	}
	w.list = append(w.list, ws)
	if ws.Commit != src.Commit {
		return ws, fmt.Errorf("commit %q was prepared instead of %q", ws.Commit, src.Commit)
	}
	return ws, nil
}

func (w *workspaces) cleanup() error {
	var errs []error
	for _, ws := range w.list {
		if err := guard(func() error { return w.sandbox.Cleanup(ws) }); err != nil {
			errs = append(errs, fmt.Errorf("cleanup: %w", err))
		}
	}
	return errors.Join(errs...)
}

// gate is one verification in progress.
type gate struct {
	*Pipeline
	workspaces workspaces
	result     Result

	base, patched Workspace
	changed       map[string][]int
	reference     testRun
}

func (p *Pipeline) validate() error {
	if p.Sandbox == nil || p.Sandbox.Sandbox == nil || p.Scope == nil || p.Benchmark == nil {
		return errors.New("the pipeline needs a sandbox, a scope checker and a benchmark comparator")
	}
	return nil
}

func (p *Pipeline) progress(name StepName) {
	if p.Progress != nil {
		p.Progress(name)
	}
}

func (g *gate) run(ctx context.Context, src Source) error {
	if err := g.validate(); err != nil {
		return err
	}
	for _, s := range []struct {
		name StepName
		run  func(context.Context) (string, error)
	}{
		{StepPrepare, func(ctx context.Context) (string, error) { return "", g.prepare(ctx, src) }},
		{StepScope, g.scope},
		{StepBaseline, g.baseline},
		{StepBuild, g.build},
		{StepVet, g.vet},
		{StepTest, g.test},
		{StepBenchmark, g.benchmark},
	} {
		if err := g.step(ctx, s.name, s.run); err != nil {
			return err
		}
	}
	return nil
}

// step runs and records one step. The record is made even if run panics.
func (g *gate) step(ctx context.Context, name StepName, run func(context.Context) (string, error)) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s: interrupted: %w", name, err)
	}
	g.progress(name)
	g.Sandbox.take()
	start := time.Now()
	step := Step{Name: name}
	err := guard(func() (err error) {
		step.Detail, err = run(ctx)
		return err
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		// An interrupted command can look like a failure of the patch.
		err = fmt.Errorf("interrupted: %w", ctxErr)
	}
	step.Duration = time.Since(start)
	step.Commands = g.Sandbox.take()
	var r *rejection
	switch {
	case err == nil:
		step.Passed = true
	case errors.As(err, &r):
		step.Reason, step.Detail = r.reason, r.detail
	default:
		err = fmt.Errorf("%s: %w", name, err)
		step.Reason, step.Detail = ReasonInternal, clip(err.Error())
	}
	g.result.Steps = append(g.result.Steps, step)
	return err
}

func (g *gate) prepare(ctx context.Context, src Source) error {
	env, err := g.Sandbox.Environment(ctx)
	if err != nil {
		return err
	}
	env.Commit = src.Commit
	g.result.Environment = env
	g.base, err = g.workspaces.prepare(ctx, g.Sandbox, src)
	return err
}

func (g *gate) scope(ctx context.Context) (string, error) {
	d := g.Scope.Check(g.result.Patch, os.DirFS(g.base.Dir))
	if d.Allowed != (d.Reason == ReasonAccepted) || d.Reason == "" || d.Reason == ReasonInternal {
		return "", fmt.Errorf("inconsistent scope decision: allowed %t, reason %q", d.Allowed, d.Reason)
	}
	if !d.Allowed {
		return "", reject(d.Reason, "%s", d.Detail)
	}
	g.changed = d.Changed
	patched, err := g.Sandbox.Derive(ctx, g.base, g.result.Patch)
	if errors.Is(err, ErrPatchInvalid) {
		return "", reject(ReasonPatchInvalid, "%v", err)
	}
	if err != nil {
		return "", err
	}
	if patched.ID == g.base.ID || patched.Dir == g.base.Dir || patched.OutDir == g.base.OutDir {
		return "", errors.New("the patched version shares the workspace of the original one")
	}
	g.workspaces.list = append(g.workspaces.list, patched)
	g.patched = patched
	return d.Detail, nil
}

func (g *gate) baseline(ctx context.Context) (string, error) {
	cmd := Command{Args: compileTests, Timeout: orDefault(g.Config.BuildTimeout), WritableOut: true}
	if err := compiled(ctx, g.Sandbox, g.base, cmd, ReasonBuildFailed); err != nil {
		return "", baseline(err)
	}
	if err := g.selectTests(ctx); err != nil {
		return "", err
	}
	run, err := g.originalTests(ctx)
	if err != nil {
		return "", err
	}
	passed := len(run.with("pass"))
	if passed == 0 {
		return "", reject(ReasonBaselineUnreliable, "no test passed in the original version")
	}
	g.reference = run
	return fmt.Sprintf("%d tests and subtests passed", passed), nil
}

func (g *gate) build(ctx context.Context) (string, error) {
	// Without -o, a module with a single command would be written to the source
	// directory, which is read-only.
	return "", g.checkBoth(ctx, ReasonBuildFailed, "go", "build", "-o", "/dev/null", "./...")
}

func (g *gate) vet(ctx context.Context) (string, error) {
	return "", g.checkBoth(ctx, ReasonVetFailed, "go", "vet", "./...")
}

// checkBoth checks the whole module even when the patch fixes a baseline failure.
func (g *gate) checkBoth(ctx context.Context, failed Reason, args ...string) error {
	cmd := Command{Args: args, Timeout: orDefault(g.Config.BuildTimeout), WritableOut: true}
	err := compiled(ctx, g.Sandbox, g.patched, cmd, failed)
	var r *rejection
	if err != nil && (!errors.As(err, &r) || r.reason != failed) {
		return err
	}
	if original := compiled(ctx, g.Sandbox, g.base, cmd, failed); original != nil {
		return baseline(original)
	}
	return err
}

func compiled(ctx context.Context, runner Runner, ws Workspace, cmd Command, failed Reason) error {
	exec, err := runner.Run(ctx, ws, cmd)
	if err != nil {
		return err
	}
	if err := limits(exec); err != nil {
		return err
	}
	if exec.ExitCode != 0 {
		return reject(failed, "exit code %d: %s", exec.ExitCode, tail(exec))
	}
	return nil
}

// compileTests fills the build cache with everything that runTests needs. The
// go command refuses to write several test binaries with the same name, hence
// /dev/null. Vet has its own step.
var compileTests = []string{"go", "test", "-race", "-vet=off", "-c", "-o", "/dev/null", "./..."}

// runTests starts from the build cache, which it cannot change: patched code runs
// in this container. The go command needs to write to its cache, so it gets a
// tree of links to the entries, in the temporary area that ends with the
// container. Without the links it would only be slower, so their errors do not
// matter.
//
// The tests have no timeout of their own, so that an infinite loop is stopped by
// the sandbox and reported as such.
var runTests = []string{"sh", "-c", "cp -rs " + OutMount + "/" + cacheName + " /tmp/" + cacheName + " 2>/dev/null; " +
	"exec go test -race -vet=off -count=1 -timeout=0 -json \"$@\"", "sh"}

func (g *gate) execTests(ctx context.Context, ws Workspace) (Execution, error) {
	return g.Sandbox.Run(ctx, ws, Command{
		Args:    append(runTests, g.result.Packages.Tested...),
		Env:     []string{"GOCACHE=/tmp/" + cacheName},
		Timeout: orDefault(g.Config.TestTimeout),
	})
}

func (g *gate) originalTests(ctx context.Context) (testRun, error) {
	exec, err := g.execTests(ctx, g.base)
	if err != nil {
		return testRun{}, err
	}
	run, err := readTests(exec, g.result.Packages.Tested...)
	return run, baseline(err)
}

func (g *gate) test(ctx context.Context) (string, error) {
	cmd := Command{Args: compileTests, Timeout: orDefault(g.Config.BuildTimeout), WritableOut: true}
	if err := compiled(ctx, g.Sandbox, g.patched, cmd, ReasonBuildFailed); err != nil {
		return "", err
	}
	exec, err := g.execTests(ctx, g.patched)
	if err != nil {
		return "", err
	}
	run, err := readTests(exec, g.result.Packages.Tested...)
	if err != nil {
		return "", err
	}
	firm, subtests := absent(g.reference, run)
	if len(firm) > 0 {
		return "", reject(ReasonTestsMissing, "tests of the original version without a pass: %s", list(firm))
	}
	detail := fmt.Sprintf("all %d tests and subtests of the original version passed", len(g.reference.with("pass")))
	if len(subtests) == 0 {
		return detail, nil
	}
	second, err := g.originalTests(ctx)
	if err != nil {
		return "", err
	}
	if err := excuse(subtests, g.reference, second, run); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s, except %d subtests whose names change on every run: %s", detail, len(subtests), list(subtests)), nil
}

func (g *gate) benchmark(ctx context.Context) (string, error) {
	report, err := g.compare(ctx, g.base, g.patched, g.result.Patch.Finding)
	g.result.Benchmark = &report
	if err != nil {
		return "", err
	}
	if report.Reason != ReasonAccepted {
		return "", reject(report.Reason, "%s", report.Detail)
	}
	return report.Detail, nil
}

// compare is the benchmark step, shared by Verify and MeasureAA.
func (p *Pipeline) compare(ctx context.Context, base, candidate Workspace, f finding.Finding) (BenchmarkReport, error) {
	pkg, err := packageDir(f, os.DirFS(base.Dir))
	if err != nil {
		return BenchmarkReport{Reason: ReasonNoBenchmark, Detail: err.Error()}, nil
	}
	report, err := p.Benchmark.Compare(ctx, BenchmarkRequest{
		Base:      base,
		Candidate: candidate,
		Package:   pkg,
		Function:  f.Function,
		Config:    p.Config.Benchmark,
	})
	if err == nil && (report.Reason == "" || report.Reason == ReasonInternal) {
		err = fmt.Errorf("the comparator gave no decision: reason %q, %s", report.Reason, report.Detail)
	}
	if err != nil {
		report.Reason = ReasonInternal
	}
	return report, err
}

// mutate runs after the verdict. Whatever happens here is only reported.
func (g *gate) mutate(ctx context.Context) {
	if g.Mutation == nil {
		g.result.Mutation = &MutationReport{Detail: "there is no mutation tester"}
		return
	}
	var report MutationReport
	err := g.step(ctx, StepMutation, func(ctx context.Context) (_ string, err error) {
		report, err = g.Mutation.Test(ctx, g.patched, g.changed)
		return report.Detail, err
	})
	if err != nil {
		report.Available = false
		report.Detail = clip(err.Error())
	}
	g.result.Mutation = &report
}

// packageDir returns the directory of the package of a finding, relative to the
// module root. Profiles call every main package "main", so its directory comes
// from the file. Like the scope check, it does not guess.
func packageDir(f finding.Finding, module fs.FS) (string, error) {
	if f.Function == "" {
		return "", errors.New("the finding has no function")
	}
	fromFunction, okFunction := dirOfFunction(f)
	fromFile, okFile := dirOfFile(f, module)
	switch {
	case okFunction && okFile && fromFunction != fromFile:
		return "", fmt.Errorf("the function and the file of the finding are in different packages, %s and %s", fromFunction, fromFile)
	case okFunction:
		return relative(fromFunction), nil
	case okFile:
		return relative(fromFile), nil
	}
	return "", errors.New("the package of the finding is unknown")
}

func relative(dir string) string {
	if dir == "." {
		return dir
	}
	return "./" + dir
}

func dirOfFunction(f finding.Finding) (string, bool) {
	name, _, _ := strings.Cut(f.Function, "[") // type arguments may have slashes
	slash := strings.LastIndex(name, "/") + 1
	last, _, ok := strings.Cut(name[slash:], ".")
	if !ok || f.Module == "" {
		return "", false
	}
	// The linker escapes dots in the last element of the import path.
	pkg := name[:slash] + strings.ReplaceAll(last, "%2e", ".")
	if pkg == f.Module {
		return ".", true
	}
	dir, ok := strings.CutPrefix(pkg, f.Module+"/")
	return dir, ok && fs.ValidPath(dir)
}

func dirOfFile(f finding.Finding, module fs.FS) (string, bool) {
	name := f.File
	// Binaries built with -trimpath record the import path instead.
	if rest, ok := strings.CutPrefix(name, f.Module); ok && f.Module != "" {
		if strings.HasPrefix(rest, "@") {
			_, rest, _ = strings.Cut(rest, "/")
		}
		name = strings.TrimPrefix(rest, "/")
	}
	if !fs.ValidPath(name) {
		return "", false
	}
	if info, err := fs.Stat(module, name); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return path.Dir(name), true
}

func orDefault(d time.Duration) time.Duration {
	if d <= 0 {
		return 10 * time.Minute
	}
	return d
}

// tail returns the end of what a failed command printed.
func tail(exec Execution) string {
	text := strings.TrimSpace(string(exec.Stderr))
	if text == "" {
		text = strings.TrimSpace(string(exec.Stdout))
	}
	return clipStart(text)
}

// clip keeps the start of a detail. It has room for a list and a tail.
func clip(s string) string {
	const limit = 2 * maxDetail
	if len(s) > limit {
		s = s[:limit] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

// clipStart keeps the end of what a command printed.
func clipStart(s string) string {
	if len(s) > maxDetail {
		s = "..." + s[len(s)-maxDetail:]
	}
	return strings.ToValidUTF8(s, "?")
}
