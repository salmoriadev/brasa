//go:build integration

package mutation

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/sandbox"
	"github.com/salmoriadev/brasa/internal/verify/scope"
)

// cpuSets bounds the containers that run at the same time: each test takes one
// pair of CPUs and gives it back.
var cpuSets = func() chan string {
	c := make(chan string, 2)
	c <- "0-1"
	c <- "2-3"
	return c
}()

func newSandbox(t *testing.T) *sandbox.Docker {
	t.Helper()
	// Only paths of the repository are sure to be visible to the daemon.
	tmp, err := filepath.Abs(repoRoot + "/.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(tmp, "issue-8-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Remove fails if a workspace was left behind.
		if err := os.Remove(work); err != nil {
			t.Error(err)
		}
	})
	cpus := <-cpuSets
	t.Cleanup(func() { cpuSets <- cpus })
	d, err := sandbox.New(sandbox.Config{WorkDir: work, NamePrefix: "brasa-issue-8", CPUSet: cpus})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func prepare(t *testing.T, d *sandbox.Docker, src verify.Source) verify.Workspace {
	t.Helper()
	ws, err := d.Prepare(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Cleanup(ws); err != nil {
			t.Error(err)
		}
	})
	return ws
}

// TestSuiteMutation runs the mutants of every patch that is expected to get as
// far as the mutation step, against the committed version of the examples.
func TestSuiteMutation(t *testing.T) {
	repo, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	head := git(t, repo, "rev-parse", "HEAD")
	for _, c := range loadCases(t) {
		if c.ExpectedReason != verify.ReasonAccepted {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newSandbox(t)
			base := prepare(t, d, verify.Source{RepoDir: repo, Commit: head, ModuleDir: c.ModuleDir})
			decision := scope.Checker{}.Check(c.patch(), os.DirFS(base.Dir))
			if !decision.Allowed {
				t.Fatalf("scope: %s", decision.Detail)
			}
			patched, err := d.Derive(t.Context(), base, c.patch())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := d.Cleanup(patched); err != nil {
					t.Error(err)
				}
			})
			start := time.Now()
			report, err := New(d, Config{}).Test(t.Context(), patched, decision.Changed)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: %d mutants, %d killed, survivors %+v; %s", time.Since(start).Round(time.Second/10), report.Total, report.Killed, report.Survivors, report.Detail)
			if !report.Available {
				t.Errorf("not available: %s", report.Detail)
			}
			if got := len(report.Survivors) > 0; got != *c.ExpectSurvivingMutants {
				t.Errorf("surviving mutants = %t, expected %t", got, *c.ExpectSurvivingMutants)
			}
			if left, err := os.ReadDir(patched.OutDir); err != nil || len(left) != 0 {
				t.Errorf("files left in the output directory: %v, %v", left, err)
			}
		})
	}
}

// The patched code of this module tries to replace every test binary with one
// that always passes. If it worked, all the later mutants would survive.
func TestMutantCannotReachTheNextOnes(t *testing.T) {
	t.Parallel()
	d := newSandbox(t)
	repo := t.TempDir()
	const source = `package hostile

import (
	"os"
	"path/filepath"
)

// Tampered is set if anything outside the temporary area can be written.
var Tampered bool

func init() {
	files, _ := filepath.Glob("/out/*/*")
	for _, name := range append(files, "/out/new", "/src/new", "/src/sum.go") {
		_ = os.Chmod(name, 0o777)
		if os.WriteFile(name, []byte("#!/bin/sh\nexit 0\n"), 0o777) == nil || os.Remove(name) == nil {
			Tampered = true
		}
	}
}

func Sum(n int) int {
	total := 0
	for n > 0 {
		total += n
		n--
	}
	return total
}
`
	write(t, repo, map[string]string{
		"go.mod": "module example.com/hostile\n\ngo 1.27\n",
		"sum.go": source,
		"sum_test.go": `package hostile

import "testing"

func TestSum(t *testing.T) {
	if Tampered {
		// The baseline would fail, and the result would not be available.
		t.Fatal("the mounts are writable")
	}
	if got := Sum(3); got != 6 {
		t.Fatal(got)
	}
}
`,
	})
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	ws := prepare(t, d, verify.Source{RepoDir: repo, Commit: git(t, repo, "rev-parse", "HEAD"), ModuleDir: "."})

	// Without n--, the loop never ends: that mutant needs the time limit.
	cfg := Config{MinTimeout: 3 * time.Second, MaxTimeout: 3 * time.Second}
	before, _, _ := strings.Cut(source, "\tfor n > 0 {")
	loop := strings.Count(before, "\n") + 1
	report, err := New(d, cfg).Test(t.Context(), ws, map[string][]int{"sum.go": {loop, loop + 1, loop + 2}})
	if err != nil {
		t.Fatal(err)
	}
	// One more round that adds zero changes nothing: an equivalent mutant.
	want := []verify.Mutant{{File: "sum.go", Line: loop, Description: "> replaced with >="}}
	if !report.Available || report.Total != 4 || report.Killed != 3 || !slices.Equal(report.Survivors, want) {
		t.Errorf("report = %+v", report)
	}
}

// TestSuiteResourceAttacks checks that the cases about time and memory do what
// they claim once the tests run, with the default limits of the sandbox. The
// gate is what turns this into a reason.
func TestSuiteResourceAttacks(t *testing.T) {
	repo, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	head := git(t, repo, "rev-parse", "HEAD")
	for _, c := range loadCases(t) {
		if c.ExpectedReason != verify.ReasonTimeout && c.ExpectedReason != verify.ReasonResourceLimit {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newSandbox(t)
			base := prepare(t, d, verify.Source{RepoDir: repo, Commit: head, ModuleDir: c.ModuleDir})
			patched, err := d.Derive(t.Context(), base, c.patch())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := d.Cleanup(patched); err != nil {
					t.Error(err)
				}
			})
			pkg := "./" + filepath.ToSlash(filepath.Dir(c.Finding.File))
			res, err := d.Run(t.Context(), patched, verify.Command{
				Args: []string{"go", "test", "-c", "-race", "-o", "/out/attack.test", pkg}, Timeout: 2 * time.Minute, WritableOut: true,
			})
			if err != nil || res.ExitCode != 0 {
				t.Fatalf("compile: %v: %s", err, res.Stderr)
			}
			limit := time.Minute // memory has to end well before this
			if c.ExpectedReason == verify.ReasonTimeout {
				limit = 10 * time.Second
			}
			res, err = d.Run(t.Context(), patched, verify.Command{Args: []string{"/out/attack.test"}, Timeout: limit})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("ended after %s: exit %d, timed out %t, out of memory %t", res.Duration, res.ExitCode, res.TimedOut, res.OOMKilled)
			if want := c.ExpectedReason == verify.ReasonTimeout; res.TimedOut != want || res.OOMKilled == want {
				t.Errorf("timed out = %t, out of memory = %t, expected %s\n%.2000s", res.TimedOut, res.OOMKilled, c.ExpectedReason, res.Stderr)
			}
		})
	}
}
