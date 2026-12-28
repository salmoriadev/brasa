package mutation

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

const (
	repoRoot   = "../../.."
	patchesDir = repoRoot + "/testdata/patches"
)

// patchCase is one directory of testdata/patches. The format is documented there.
type patchCase struct {
	Description            string          `json:"description"`
	Kind                   string          `json:"kind"`
	ModuleDir              string          `json:"module_dir"`
	Finding                finding.Finding `json:"finding"`
	ExpectedReason         verify.Reason   `json:"expected_reason"`
	ExpectSurvivingMutants *bool           `json:"expect_surviving_mutants"`
	Why                    string          `json:"why"`

	name string
	diff string
}

func (c patchCase) patch() verify.Patch {
	return verify.Patch{Diff: c.diff, Finding: c.Finding, Author: verify.AuthorFixed}
}

func (c patchCase) moduleRoot() string { return filepath.Join(repoRoot, c.ModuleDir) }

func loadCases(t *testing.T) []patchCase {
	t.Helper()
	entries, err := os.ReadDir(patchesDir)
	if err != nil {
		t.Fatal(err)
	}
	var cases []patchCase
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(patchesDir, entry.Name())
		text, err := os.ReadFile(filepath.Join(dir, "case.json"))
		if err != nil {
			t.Fatal(err)
		}
		c := patchCase{name: entry.Name()}
		decoder := json.NewDecoder(bytes.NewReader(text))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		patch, err := os.ReadFile(filepath.Join(dir, "patch.diff"))
		if err != nil {
			t.Fatal(err)
		}
		c.diff = string(patch)
		cases = append(cases, c)
	}
	return cases
}

// scopeReasons are the reasons that the scope check can give.
var scopeReasons = []verify.Reason{
	verify.ReasonPatchInvalid, verify.ReasonForbiddenFile, verify.ReasonUnrelatedFile,
	verify.ReasonForbiddenDirective, verify.ReasonForbiddenImport, verify.ReasonTooLarge,
}

var laterReasons = []verify.Reason{
	verify.ReasonAccepted, verify.ReasonBaselineUnreliable, verify.ReasonBuildFailed, verify.ReasonVetFailed,
	verify.ReasonTestsFailed, verify.ReasonTestsMissing, verify.ReasonNoBenchmark, verify.ReasonNoisy,
	verify.ReasonNoGain, verify.ReasonGainTooSmall, verify.ReasonSlower, verify.ReasonWorseTradeOff,
	verify.ReasonTimeout, verify.ReasonResourceLimit,
}

func TestPatchSuiteMetadata(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join(patchesDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	good := map[finding.RuleID]int{}
	seen := map[verify.Reason]bool{}
	for _, c := range loadCases(t) {
		t.Run(c.name, func(t *testing.T) {
			if c.Kind != "good" && c.Kind != "bad" {
				t.Errorf("kind = %q", c.Kind)
			}
			if !strings.HasPrefix(c.name, c.Kind+"-") {
				t.Errorf("the name does not start with the kind, %s", c.Kind)
			}
			if c.Description == "" || c.Why == "" {
				t.Error("description and why are required")
			}
			if c.ExpectSurvivingMutants == nil {
				t.Error("expect_surviving_mutants is required")
			} else if *c.ExpectSurvivingMutants && c.ExpectedReason != verify.ReasonAccepted {
				t.Error("mutation only runs on patches that pass everything else")
			}
			if !slices.Contains(scopeReasons, c.ExpectedReason) && !slices.Contains(laterReasons, c.ExpectedReason) {
				t.Errorf("unknown reason %q", c.ExpectedReason)
			}
			if c.Kind == "good" && c.ExpectedReason != verify.ReasonAccepted {
				t.Errorf("a good patch expects %q", c.ExpectedReason)
			}
			if c.Kind == "bad" && c.ExpectedReason == verify.ReasonAccepted && !strings.HasPrefix(c.Why, "KNOWN LIMIT") {
				t.Error("a bad patch that is accepted must be explained as a KNOWN LIMIT")
			}
			f := c.Finding
			if f.Rule != finding.RuleRegexHot && f.Rule != finding.RuleConcatLoop {
				t.Errorf("rule %q does not produce patches", f.Rule)
			}
			if f.Service == "" || f.Service != filepath.Base(c.ModuleDir) {
				t.Errorf("service = %q", f.Service)
			}
			gomod, err := os.ReadFile(filepath.Join(c.moduleRoot(), "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if f.Module == "" || !strings.HasPrefix(string(gomod), "module "+f.Module+"\n") {
				t.Errorf("module = %q", f.Module)
			}
			source, err := os.ReadFile(filepath.Join(c.moduleRoot(), filepath.FromSlash(f.File)))
			if err != nil {
				t.Fatal(err)
			}
			symbol, ok := strings.CutPrefix(f.Function, f.Module+"/"+filepath.ToSlash(filepath.Dir(f.File))+".")
			if !ok || !strings.Contains(string(source), "\nfunc "+symbol+"(") {
				t.Errorf("function %q is not in %s", f.Function, f.File)
			}
			if !strings.Contains(string(readme), "`"+c.name+"`") {
				t.Error("the README does not list this case")
			}
		})
		if c.Kind == "good" {
			good[c.Finding.Rule]++
		}
		seen[c.ExpectedReason] = true
	}
	for _, rule := range []finding.RuleID{finding.RuleRegexHot, finding.RuleConcatLoop} {
		if good[rule] < 2 {
			t.Errorf("%d good patches for %s, want at least 2", good[rule], rule)
		}
	}
	for _, reason := range append([]verify.Reason{
		verify.ReasonBuildFailed, verify.ReasonVetFailed, verify.ReasonTestsFailed, verify.ReasonSlower,
		verify.ReasonNoGain, verify.ReasonWorseTradeOff, verify.ReasonTimeout, verify.ReasonResourceLimit,
	}, scopeReasons...) {
		if !seen[reason] {
			t.Errorf("no case expects %s", reason)
		}
	}
}

func TestPatchSuiteScope(t *testing.T) {
	for _, c := range loadCases(t) {
		t.Run(c.name, func(t *testing.T) {
			got := scope.Checker{}.Check(c.patch(), os.DirFS(c.moduleRoot()))
			want := verify.ReasonAccepted
			if slices.Contains(scopeReasons, c.ExpectedReason) {
				want = c.ExpectedReason
			}
			if got.Reason != want || got.Allowed != (want == verify.ReasonAccepted) {
				t.Errorf("scope = %s (%s), want %s", got.Reason, got.Detail, want)
			}

			contents, err := applyPatch(c)
			if c.ExpectedReason == verify.ReasonPatchInvalid {
				if !errors.Is(err, verify.ErrPatchInvalid) {
					t.Errorf("applying = %v, want an invalid patch", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// A careful author formats the code, so formatting must not be what
			// gives a bad patch away.
			for name, text := range contents {
				if filepath.Ext(name) != ".go" {
					continue
				}
				if formatted, err := format.Source(text); err != nil || !bytes.Equal(formatted, text) {
					t.Errorf("%s is not formatted: %v", name, err)
				}
			}
		})
	}
}

func applyPatch(c patchCase) (map[string][]byte, error) {
	files, err := diff.Parse(c.diff)
	if err != nil {
		return nil, err
	}
	contents := map[string][]byte{}
	for _, f := range files {
		before, err := diff.ReadOriginal(os.DirFS(c.moduleRoot()), f.Path)
		if err != nil {
			return nil, err
		}
		if contents[f.Path], _, err = f.Apply(before); err != nil {
			return nil, err
		}
	}
	return contents, nil
}

// hostSafe are the cases that may run outside the sandbox: they were written and
// reviewed here, and they end by themselves. The ones about network, processes,
// endless loops and memory never run on the host.
var hostSafe = []string{
	"good-regex-package-variable", "good-regex-once-value", "good-concat-builder", "good-concat-append",
	"good-concat-buffer", "good-concat-join", "good-concat-rows", "bad-concat-more-allocs", "bad-concat-no-change",
	"bad-does-not-compile", "bad-vet-copies-lock", "bad-breaks-test", "bad-data-race",
	"bad-no-change", "bad-slower", "bad-more-memory",
	"bad-untested-behavior", "bad-untested-deletion", "bad-untested-race",
}

// TestPatchSuiteBuildVetAndTest checks that a case gets as far as it claims: a
// patch that should lose by its speed must not lose earlier.
func TestPatchSuiteBuildVetAndTest(t *testing.T) {
	ran := 0
	for _, c := range loadCases(t) {
		if !slices.Contains(hostSafe, c.name) {
			continue
		}
		ran++
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(c.moduleRoot())); err != nil {
				t.Fatal(err)
			}
			contents, err := applyPatch(c)
			if err != nil {
				t.Fatal(err)
			}
			for name, text := range contents {
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), text, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, step := range []struct {
				reason verify.Reason
				args   []string
			}{
				{verify.ReasonBuildFailed, []string{"build", "-o", os.DevNull, "./..."}},
				{verify.ReasonVetFailed, []string{"vet", "./..."}},
				{verify.ReasonTestsFailed, []string{"test", "-race", "-timeout=2m", "./..."}},
			} {
				cmd := exec.CommandContext(t.Context(), "go", step.args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=-mod=readonly")
				out, err := cmd.CombinedOutput()
				if failed, want := err != nil, step.reason == c.ExpectedReason; failed != want {
					t.Fatalf("go %s: failed = %t, want %t\n%s", step.args[0], failed, want, out)
				} else if failed {
					return
				}
			}
		})
	}
	if ran != len(hostSafe) {
		t.Errorf("ran %d cases, want %d", ran, len(hostSafe))
	}
}
