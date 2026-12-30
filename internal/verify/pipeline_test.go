package verify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
)

// fullLog is every call of an accepted patch.
var fullLog = []string{
	"environment", "prepare", "scope", "derive",
	"compile original", "list original", "list patched", "test original",
	"build patched", "vet patched",
	"compile patched", "test patched",
	"benchmark",
	"cleanup original", "cleanup patched",
}

func checkLog(t *testing.T, f *fake, last string) {
	t.Helper()
	want := slices.Clone(fullLog)
	if last != "" {
		want = want[:slices.Index(want, last)+1]
		for _, ws := range []string{"original", "patched"} {
			created := map[string]string{"original": "prepare", "patched": "derive"}[ws]
			if slices.Contains(want, created) && last != created {
				want = append(want, "cleanup "+ws)
			}
		}
	}
	// Commands that repeat on the original version are checked on their own.
	got := slices.DeleteFunc(slices.Clone(f.log), func(c string) bool { return c == "build original" || c == "vet original" })
	if !slices.Equal(got, want) {
		t.Errorf("calls:\n%q\nwant:\n%q", got, want)
	}
	if len(f.live) != 0 {
		t.Errorf("not cleaned: %v", f.live)
	}
}

func stepNames(res Result) []StepName {
	var names []StepName
	for _, s := range res.Steps {
		names = append(names, s.Name)
	}
	return names
}

func TestVerifyAccepts(t *testing.T) {
	f := newFake(t)
	p := f.pipeline()
	var progress []StepName
	p.Progress = func(s StepName) { progress = append(progress, s) }
	res, err := p.Verify(t.Context(), testSource(), testPatch())
	if err != nil || !res.Accepted || res.Reason != ReasonAccepted || res.Detail != "gain" {
		t.Fatalf("got %+v, %v", res, err)
	}
	checkLog(t, f, "")
	if got := stepNames(res); !slices.Equal(got, required) || !slices.Equal(progress, required) {
		t.Errorf("steps = %v, progress = %v", got, progress)
	}
	for _, s := range res.Steps {
		if !s.Passed || s.Reason != "" || s.Duration <= 0 {
			t.Errorf("step %+v", s)
		}
	}
	if got := res.Steps[3].Commands; len(got) != 1 || got[0][1] != "build" {
		t.Errorf("commands of build = %v", got)
	}
	if got := res.Steps[5].Commands; len(got) != 2 {
		t.Errorf("commands of test = %v", got)
	}
	if res.Environment.Commit != testCommit || res.Environment.GoVersion != "go1.27" || res.StartedAt.IsZero() {
		t.Errorf("environment = %+v, started at %v", res.Environment, res.StartedAt)
	}
	if res.Mutation == nil || res.Mutation.Available {
		t.Errorf("mutation = %+v", res.Mutation)
	}
	if r := f.requests[0]; r.Package != "./p" || r.Function != "example.com/m/p.F" || r.Base.ID != "original" || r.Candidate.ID != "patched" {
		t.Errorf("request = %+v", r)
	}
}

func TestVerifyRejects(t *testing.T) {
	exit1 := Execution{ExitCode: 1, Stderr: []byte("broken")}
	tests := []struct {
		name   string
		change func(*fake)
		last   string // last call before cleanup
		step   StepName
		want   Reason
	}{
		{"scope", func(f *fake) { f.decision = ScopeDecision{Reason: ReasonForbiddenImport} }, "scope", StepScope, ReasonForbiddenImport},
		{"does not apply", func(f *fake) { f.fail("derive", ErrPatchInvalid) }, "derive", StepScope, ReasonPatchInvalid},

		{"original does not compile", func(f *fake) { f.answer("compile original", exit1) }, "compile original", StepBaseline, ReasonBaselineUnreliable},
		{"original fails", func(f *fake) {
			f.answer("test original", Execution{ExitCode: 1, Stdout: events("run TestA", "fail TestA", "fail")})
		}, "test original", StepBaseline, ReasonBaselineUnreliable},
		{"original has no test", func(f *fake) { f.answer("test original", Execution{Stdout: events("skip")}) }, "test original", StepBaseline, ReasonBaselineUnreliable},
		{"original only skips", func(f *fake) { f.answer("test original", Execution{Stdout: events("run T", "skip T", "pass")}) }, "test original", StepBaseline, ReasonBaselineUnreliable},
		{"original hangs", func(f *fake) { f.answer("test original", Execution{TimedOut: true}) }, "test original", StepBaseline, ReasonBaselineUnreliable},
		{"original truncated", func(f *fake) { f.answer("test original", Execution{Stdout: goodRun, Truncated: true}) }, "test original", StepBaseline, ReasonBaselineUnreliable},

		{"build", func(f *fake) { f.answer("build patched", exit1) }, "build patched", StepBuild, ReasonBuildFailed},
		{"build hangs", func(f *fake) { f.answer("build patched", Execution{TimedOut: true, ExitCode: 137}) }, "build patched", StepBuild, ReasonTimeout},
		{"original does not build either", func(f *fake) { f.answer("build patched", exit1); f.answer("build original", exit1) }, "build patched", StepBuild, ReasonBaselineUnreliable},
		{"vet", func(f *fake) { f.answer("vet patched", exit1) }, "vet patched", StepVet, ReasonVetFailed},
		{"original does not pass vet either", func(f *fake) { f.answer("vet patched", exit1); f.answer("vet original", exit1) }, "vet patched", StepVet, ReasonBaselineUnreliable},

		{"test fails", func(f *fake) {
			f.answer("test patched", Execution{ExitCode: 1, Stdout: events("run TestA", "fail TestA", "fail")})
		}, "test patched", StepTest, ReasonTestsFailed},
		{"test fails with exit code 0", func(f *fake) {
			f.answer("test patched", Execution{Stdout: append(events("run TestNew", "fail TestNew"), goodRun...)})
		}, "test patched", StepTest, ReasonTestsFailed},
		{"crash", func(f *fake) { f.answer("test patched", Execution{ExitCode: 2, Stdout: goodRun}) }, "test patched", StepTest, ReasonTestsFailed},
		{"infinite loop", func(f *fake) { f.answer("test patched", Execution{TimedOut: true, ExitCode: 137}) }, "test patched", StepTest, ReasonTimeout},
		{"memory", func(f *fake) { f.answer("test patched", Execution{OOMKilled: true, ExitCode: 137}) }, "test patched", StepTest, ReasonResourceLimit},
		{"memory with exit code 0", func(f *fake) { f.answer("test patched", Execution{OOMKilled: true, Stdout: goodRun}) }, "test patched", StepTest, ReasonResourceLimit},
		{"exit 0 before the tests", func(f *fake) { f.answer("test patched", Execution{Stdout: events("pass")}) }, "test patched", StepTest, ReasonTestsMissing},
		{"no output", func(f *fake) { f.answer("test patched", Execution{}) }, "test patched", StepTest, ReasonTestsMissing},
		{"test missing", func(f *fake) { f.answer("test patched", Execution{Stdout: events("run TestA", "pass TestA", "pass")}) }, "test patched", StepTest, ReasonTestsMissing},
		{"test without an end", func(f *fake) {
			f.answer("test patched", Execution{Stdout: slices.Concat(events("run TestA", "run TestB", "run TestB/x", "pass TestB/x", "pass TestB", "pass"))})
		}, "test patched", StepTest, ReasonTestsMissing},
		{"test now skipped", func(f *fake) {
			f.answer("test patched", Execution{Stdout: events("run TestA", "skip TestA", "run TestB", "run TestB/x", "pass TestB/x", "pass TestB", "pass")})
		}, "test patched", StepTest, ReasonTestsMissing},
		{"output cut", func(f *fake) { f.answer("test patched", Execution{Stdout: goodRun, Truncated: true}) }, "test patched", StepTest, ReasonTestsMissing},

		{"no benchmark", func(f *fake) { f.report = BenchmarkReport{Reason: ReasonNoBenchmark} }, "benchmark", StepBenchmark, ReasonNoBenchmark},
		{"noise", func(f *fake) { f.report.Reason = ReasonNoisy }, "benchmark", StepBenchmark, ReasonNoisy},
		{"no gain", func(f *fake) { f.report.Reason = ReasonNoGain }, "benchmark", StepBenchmark, ReasonNoGain},
		{"small gain", func(f *fake) { f.report.Reason = ReasonGainTooSmall }, "benchmark", StepBenchmark, ReasonGainTooSmall},
		{"slower", func(f *fake) { f.report.Reason = ReasonSlower }, "benchmark", StepBenchmark, ReasonSlower},
		{"trade off", func(f *fake) { f.report.Reason = ReasonWorseTradeOff }, "benchmark", StepBenchmark, ReasonWorseTradeOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			tt.change(f)
			p := f.pipeline()
			p.Mutation = fakeMutation{f} // must not be called
			res, err := p.Verify(t.Context(), testSource(), testPatch())
			if err != nil {
				t.Fatalf("a rejection is not an error: %v", err)
			}
			last := res.Steps[len(res.Steps)-1]
			if res.Accepted || res.Reason != tt.want || last.Name != tt.step || last.Passed || last.Reason != tt.want {
				t.Errorf("accepted %t, reason %s, last step %+v", res.Accepted, res.Reason, last)
			}
			for _, s := range res.Steps[:len(res.Steps)-1] {
				if !s.Passed {
					t.Errorf("step %s did not pass and the gate went on", s.Name)
				}
			}
			checkLog(t, f, tt.last)
		})
	}
}

func TestVerifyFailures(t *testing.T) {
	inconsistent := ScopeDecision{Allowed: true, Reason: ReasonTooLarge}
	tests := []struct {
		name   string
		change func(*fake, *Pipeline)
		steps  int
	}{
		{"environment", func(f *fake, _ *Pipeline) { f.fail("environment", errBroken) }, 1},
		{"prepare", func(f *fake, _ *Pipeline) { f.fail("prepare", errBroken) }, 1},
		{"scope says yes and no", func(f *fake, _ *Pipeline) { f.decision = inconsistent }, 2},
		{"empty scope decision", func(f *fake, _ *Pipeline) { f.decision = ScopeDecision{} }, 2},
		{"derive", func(f *fake, _ *Pipeline) { f.fail("derive", errBroken) }, 2},
		{"baseline", func(f *fake, _ *Pipeline) { f.fail("test original", errBroken) }, 3},
		{"build", func(f *fake, _ *Pipeline) { f.fail("build patched", errBroken) }, 4},
		{"vet", func(f *fake, _ *Pipeline) { f.fail("vet patched", errBroken) }, 5},
		{"test", func(f *fake, _ *Pipeline) { f.fail("test patched", errBroken) }, 6},
		{"benchmark", func(f *fake, _ *Pipeline) { f.fail("benchmark", errBroken) }, 7},
		{"error with an accepted report", func(f *fake, _ *Pipeline) { f.reportErr = errBroken }, 7},
		{"empty report", func(f *fake, _ *Pipeline) { f.report = BenchmarkReport{} }, 7},
		{"accepted without evidence", func(f *fake, _ *Pipeline) { f.report.Comparisons = nil }, 7},
		{"accepted without a gain", func(f *fake, _ *Pipeline) { f.report.Comparisons[0].Delta = 0.1 }, 7},
		{"cleanup", func(f *fake, _ *Pipeline) { f.fail("cleanup original", errBroken) }, 7},
		{"panic in a step", func(f *fake, _ *Pipeline) { f.on["vet patched"] = func() (Execution, error) { panic("boom") } }, 5},
		{"panic in cleanup", func(f *fake, _ *Pipeline) { f.on["cleanup original"] = func() (Execution, error) { panic("boom") } }, 7},
		{"panic in progress", func(_ *fake, p *Pipeline) {
			p.Progress = func(s StepName) {
				if s == StepBuild {
					panic("boom")
				}
			}
		}, 3},
		{"no scope checker", func(_ *fake, p *Pipeline) { p.Scope = nil }, 0},
		{"no comparator", func(_ *fake, p *Pipeline) { p.Benchmark = nil }, 0},
		{"no sandbox", func(_ *fake, p *Pipeline) { p.Sandbox = nil }, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			p := f.pipeline()
			tt.change(f, p)
			res, err := p.Verify(t.Context(), testSource(), testPatch())
			if err == nil || res.Accepted || res.Reason != ReasonInternal || res.Detail == "" {
				t.Errorf("accepted %t, reason %s, detail %q, error %v", res.Accepted, res.Reason, res.Detail, err)
			}
			if res.Benchmark != nil && f.reportErr != nil && res.Benchmark.Reason != ReasonInternal {
				t.Errorf("the report still says %s", res.Benchmark.Reason)
			}
			if len(res.Steps) != tt.steps {
				t.Errorf("steps = %v, want %d", stepNames(res), tt.steps)
			}
			if len(f.live) != 0 {
				t.Errorf("not cleaned: %v", f.live)
			}
		})
	}
}

// TestProven removes one step at a time, as a bug in the gate would.
func TestProven(t *testing.T) {
	good := func() Result {
		res := Result{Benchmark: &newFake(t).report}
		for _, name := range required {
			res.Steps = append(res.Steps, Step{Name: name, Passed: true})
		}
		return res
	}
	if err := proven(good()); err != nil {
		t.Fatal(err)
	}
	if proven(Result{}) == nil {
		t.Error("an empty result is an acceptance")
	}
	for i, name := range required {
		missing, failed := good(), good()
		missing.Steps = slices.Delete(missing.Steps, i, i+1)
		failed.Steps[i].Passed = false
		if proven(missing) == nil || proven(failed) == nil {
			t.Errorf("accepted without %s", name)
		}
	}
	none := good()
	none.Benchmark = nil
	if proven(none) == nil {
		t.Error("accepted without a report")
	}
}

func TestRejectionSurvivesFailedCleanup(t *testing.T) {
	f := newFake(t)
	f.report.Reason = ReasonNoGain
	f.fail("cleanup original", errBroken)
	res, err := f.pipeline().Verify(t.Context(), testSource(), testPatch())
	if !errors.Is(err, errBroken) || res.Accepted || res.Reason != ReasonNoGain {
		t.Errorf("got %s, %v", res.Reason, err)
	}
	if len(f.live) != 0 {
		t.Errorf("a failed cleanup stopped the next one: %v", f.live)
	}
}

func TestCancellation(t *testing.T) {
	for _, call := range []string{"environment", "prepare", "scope", "derive", "test original", "build patched", "test patched", "benchmark"} {
		t.Run(call, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := newFake(t)
			// The call looks successful, or like a failure of the patch.
			f.on[call] = func() (Execution, error) { cancel(); return Execution{ExitCode: 1}, nil }
			res, err := f.pipeline().Verify(ctx, testSource(), testPatch())
			if !errors.Is(err, context.Canceled) || res.Accepted || res.Reason != ReasonInternal {
				t.Errorf("reason %s, error %v", res.Reason, err)
			}
			if len(f.live) != 0 || strings.HasPrefix(f.log[len(f.log)-1], "test") {
				t.Errorf("not cleaned: %v, calls %v", f.live, f.log)
			}
		})
	}
}

func TestMutationNeverChangesTheVerdict(t *testing.T) {
	for name, test := range map[string]func() (MutationReport, error){
		"survivors": func() (MutationReport, error) { return MutationReport{Available: true, Total: 3}, nil },
		"error":     func() (MutationReport, error) { return MutationReport{Available: true}, errBroken },
		"rejection": func() (MutationReport, error) { return MutationReport{}, reject(ReasonTestsFailed, "no") },
		"panic":     func() (MutationReport, error) { panic("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.mutation = test
			p := f.pipeline()
			p.Mutation = fakeMutation{f}
			res, err := p.Verify(t.Context(), testSource(), testPatch())
			if err != nil || !res.Accepted || res.Reason != ReasonAccepted {
				t.Fatalf("reason %s, error %v", res.Reason, err)
			}
			ok := name == "survivors"
			if last := res.Steps[len(res.Steps)-1]; last.Name != StepMutation || last.Passed != ok || res.Mutation.Available != ok {
				t.Errorf("step %+v, report %+v", last, res.Mutation)
			}
			if len(f.live) != 0 {
				t.Errorf("not cleaned: %v", f.live)
			}
		})
	}
}

func TestPanicBeforeMutationStillCleansUp(t *testing.T) {
	f := newFake(t)
	p := f.pipeline()
	p.Mutation = fakeMutation{f}
	p.Progress = func(s StepName) {
		if s == StepMutation {
			panic("boom")
		}
	}
	res, err := p.Verify(t.Context(), testSource(), testPatch())
	if err != nil || !res.Accepted || res.Mutation == nil || res.Mutation.Available || len(f.live) != 0 {
		t.Errorf("reason %s, error %v, mutation %+v, not cleaned %v", res.Reason, err, res.Mutation, f.live)
	}
}

func TestSubtestsWithChangingNames(t *testing.T) {
	run := func(names ...string) Execution {
		entries := []string{"run T"}
		for _, n := range names {
			entries = append(entries, "run T/"+n, "pass T/"+n)
		}
		return Execution{Stdout: events(append(entries, "pass T", "pass")...)}
	}
	skipped := Execution{Stdout: events("run T", "run T/fixed", "skip T/fixed", "pass T", "pass")}
	tests := []struct {
		name                   string
		first, patched, second Execution
		want                   Reason
	}{
		{"random names", run("fixed", "r1"), run("fixed", "r2"), run("fixed", "r3"), ReasonAccepted},
		{"stable name is missing", run("fixed", "r1"), run("r2", "r4"), run("fixed", "r3"), ReasonTestsMissing},
		{"fewer subtests", run("r1", "r2"), run("r3"), run("r4", "r5"), ReasonTestsMissing},
		{"no subtests", run("r1"), run(), run("r2"), ReasonTestsMissing},
		{"skipped in the second run is not a new name", run("fixed"), run(), skipped, ReasonTestsMissing},
		{"original varies in number", run("r1", "r2", "r3"), run("r4", "r5"), run("r6", "r7"), ReasonAccepted},
		{"second run fails", run("r1"), run("r2"), Execution{ExitCode: 1, Stdout: events("run T", "fail T")}, ReasonBaselineUnreliable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.answer("test patched", tt.patched)
			originals := []Execution{tt.first, tt.second}
			f.on["test original"] = func() (Execution, error) {
				exec := originals[0]
				originals = originals[1:]
				return exec, nil
			}
			res, err := f.pipeline().Verify(t.Context(), testSource(), testPatch())
			if err != nil || res.Reason != tt.want {
				t.Errorf("reason %s (%s), error %v, want %s", res.Reason, res.Detail, err, tt.want)
			}
		})
	}
}

func TestBuildCacheGoesOnlyToThePatchedVersion(t *testing.T) {
	f := newFake(t)
	f.on["benchmark"] = func() (Execution, error) {
		req := f.requests[0]
		if got, err := os.ReadFile(filepath.Join(req.Candidate.OutDir, cacheName, "ab", "entry")); err != nil || string(got) != "built" {
			t.Errorf("patched cache: %q, %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(req.Base.OutDir, cacheName, "patched")); err == nil {
			t.Error("the original version got something from the patched one")
		}
		return Execution{}, nil
	}
	s := &cachingSandbox{fake: f}
	p := f.pipeline()
	p.Sandbox = NewRecorder(s)
	if res, err := p.Verify(t.Context(), testSource(), testPatch()); err != nil || !res.Accepted {
		t.Fatalf("%s %v", res.Reason, err)
	}
}

// cachingSandbox writes to the cache when something compiles.
type cachingSandbox struct{ *fake }

func (s *cachingSandbox) Run(ctx context.Context, ws Workspace, cmd Command) (Execution, error) {
	if cmd.WritableOut {
		name := filepath.Join(ws.OutDir, cacheName, "ab", "entry")
		if ws.ID == "patched" {
			name = filepath.Join(ws.OutDir, cacheName, "patched")
		}
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return Execution{}, err
		}
		if err := os.WriteFile(name, []byte("built"), 0o644); err != nil {
			return Execution{}, err
		}
	}
	return s.fake.Run(ctx, ws, cmd)
}

func TestTimeouts(t *testing.T) {
	f := newFake(t)
	seen := map[bool]time.Duration{}
	p := f.pipeline()
	p.Sandbox = NewRecorder(timeoutSandbox{f, seen})
	p.Config = PipelineConfig{BuildTimeout: time.Second, TestTimeout: time.Minute}
	if _, err := p.Verify(t.Context(), testSource(), testPatch()); err != nil {
		t.Fatal(err)
	}
	if seen[true] != time.Second || seen[false] != time.Minute {
		t.Errorf("timeouts of compilation and tests: %v", seen)
	}
}

type timeoutSandbox struct {
	*fake
	seen map[bool]time.Duration
}

func (s timeoutSandbox) Run(ctx context.Context, ws Workspace, cmd Command) (Execution, error) {
	s.seen[cmd.WritableOut] = cmd.Timeout
	return s.fake.Run(ctx, ws, cmd)
}

func TestPackageDir(t *testing.T) {
	module := fstest.MapFS{"main.go": {}, "a/b/x.go": {}}
	const m = "example.com/m"
	tests := []struct{ name, module, function, file, want string }{
		{"function", m, m + "/a/b.F", "", "./a/b"},
		{"method", m, m + "/a/b.(*T).M", "a/b/x.go", "./a/b"},
		{"generic", m, m + "/a/b.F[other.com/z.T]", "", "./a/b"},
		{"module root", m, m + ".F", "", "."},
		{"escaped dot", m, m + "/yaml%2ev3.F", "", "./yaml.v3"},
		{"main", m, "main.handler", "main.go", "."},
		{"main, trimpath", m, "main.handler", m + "@v1.0.0/a/b/x.go", "./a/b"},
		{"unknown module", "", "main.handler", "a/b/x.go", "./a/b"},
		{"main without file", m, "main.handler", "", ""},
		{"file does not exist", m, "main.handler", "gone.go", ""},
		{"file outside", m, "main.handler", "../main.go", ""},
		{"they disagree", m, m + "/a.F", "a/b/x.go", ""},
		{"other module", m, "example.com/other/a.F", "", ""},
		{"no function", m, "", "main.go", ""},
	}
	for _, tt := range tests {
		got, err := packageDir(finding.Finding{Module: tt.module, Function: tt.function, File: tt.file}, module)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s: %q, %v, want %q", tt.name, got, err, tt.want)
		}
	}
}

func TestMeasureAA(t *testing.T) {
	f := newFake(t)
	accepted := f.report
	reports := []BenchmarkReport{{Reason: ReasonNoGain}, accepted, {Reason: ReasonNoisy, Discarded: &BenchmarkReport{Reason: ReasonNoisy}}}
	f.on["benchmark"] = func() (Execution, error) { f.report, reports = reports[0], reports[1:]; return Execution{}, nil }
	res, err := f.pipeline().MeasureAA(t.Context(), testSource(), testPatch().Finding, 3)
	if err != nil || len(res.Runs) != 3 || res.FalseGains != 1 || res.Runs[1].Outcome != OutcomeFalseGain || res.Runs[2].Discarded == nil {
		t.Fatalf("got %+v, %v", res, err)
	}
	want := []string{"environment", "prepare", "prepare", "benchmark", "benchmark", "benchmark", "cleanup original", "cleanup original2"}
	if !slices.Equal(f.log, want) {
		t.Errorf("calls = %q", f.log)
	}
	if r := f.requests[0]; r.Base.Dir == r.Candidate.Dir || r.Package != "./p" {
		t.Errorf("request = %+v", r)
	}

	// Whoever reads it as the result of a patch must not see an acceptance.
	text, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var asResult Result
	if err := json.Unmarshal(text, &asResult); err != nil {
		t.Fatal(err)
	}
	if asResult.Accepted || asResult.Reason != "" || strings.Contains(string(text), "accepted") {
		t.Errorf("looks like an acceptance: %s", text)
	}
}

func TestMeasureAAFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*fake)
		n      int
	}{
		"nothing measured": {func(f *fake) { f.report = BenchmarkReport{Reason: ReasonNoBenchmark} }, 2},
		"comparator":       {func(f *fake) { f.reportErr = errBroken }, 2},
		"second copy":      {func(f *fake) { f.on["prepare"] = failAfter(1) }, 2},
		"cleanup":          {func(f *fake) { f.fail("cleanup original", errBroken) }, 2},
		"panic":            {func(f *fake) { f.on["benchmark"] = func() (Execution, error) { panic("boom") } }, 2},
		"no runs":          {func(*fake) {}, 0},
	} {
		f := newFake(t)
		tt.change(f)
		if res, err := f.pipeline().MeasureAA(t.Context(), testSource(), testPatch().Finding, tt.n); err == nil {
			t.Errorf("%s: no error, %+v", name, res)
		}
		if len(f.live) != 0 {
			t.Errorf("%s: not cleaned: %v", name, f.live)
		}
	}
}

func failAfter(n int) func() (Execution, error) {
	return func() (Execution, error) {
		if n--; n < 0 {
			return Execution{}, errBroken
		}
		return Execution{}, nil
	}
}
