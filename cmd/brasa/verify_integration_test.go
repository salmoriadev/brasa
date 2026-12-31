//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/propose"
	"github.com/salmoriadev/brasa/internal/verify"
)

const labelsSource = `package labels

import (
	"regexp"
	"strings"
)

// Valid says whether a label is a postal code.
func Valid(label string) bool {
	label = strings.TrimSpace(label)
	return regexp.MustCompile("^[0-9]{5}-?[0-9]{3}$").MatchString(label)
}
`

var labelsModule = map[string]string{
	"svc/unrelated/storage_test.go": `package unrelated
import "testing"
func TestStorage(t *testing.T) { t.Fatal("no account") }
`,
	"svc/direct/wrap.go": `package direct
import "example.com/svc/labels"
func Valid(s string) bool { return labels.Valid(s) }
`,
	"svc/indirect/wrap.go": `package indirect
import "example.com/svc/direct"
func Valid(s string) bool { return direct.Valid(s) }
`,
	"svc/indirect/wrap_test.go": `package indirect
import "testing"
func TestIndirect(t *testing.T) { if !Valid("12345-123") { t.Fail() } }
`,
	"svc/external/ext_test.go": `package external_test
import ("testing"; "example.com/svc/labels")
func TestExternal(t *testing.T) { if !labels.Valid("23456-123") { t.Fail() } }
`,
	"svc/direct/broken_test.go": `//go:build broken && race

package direct
import "testing"
func TestBroken(t *testing.T) { t.Fatal("broken baseline") }
`,
	"svc/go.mod":           "module example.com/svc\n\ngo 1.27\n",
	"svc/main.go":          "package main\n\nimport \"example.com/svc/labels\"\n\nfunc main() { println(labels.Valid(\"\")) }\n",
	"svc/labels/labels.go": labelsSource,
	"svc/labels/labels_test.go": `package labels

import "testing"

func TestValid(t *testing.T) {
	for label, want := range map[string]bool{"88010-120": true, " 88010120 ": true, "8801": false} {
		t.Run(label, func(t *testing.T) {
			if got := Valid(label); got != want {
				t.Errorf("Valid(%q) = %t", label, got)
			}
		})
	}
}

func BenchmarkValid(b *testing.B) {
	for b.Loop() {
		Valid("88010-120")
	}
}
`,
}

// cpuSets limits what runs at the same time and keeps the runs apart. The
// machine is shared, so part of its CPUs is left alone.
var cpuSets = make(chan string, 2)

func init() {
	cpuSets <- "0-1"
	cpuSets <- "2-3"
}

type permissive struct{}

func (permissive) Check(verify.Patch, fs.FS) verify.ScopeDecision {
	return verify.ScopeDecision{Allowed: true, Reason: verify.ReasonAccepted, Changed: map[string][]int{"labels/labels.go": {}}}
}

// diffTo returns the diff of labels.go to the version with the replacements.
func diffTo(t *testing.T, replacements ...string) string {
	t.Helper()
	after := strings.NewReplacer(replacements...).Replace(labelsSource)
	if after == labelsSource {
		t.Fatal("nothing changed")
	}
	dir := t.TempDir()
	writeInput(t, filepath.Join(dir, "a/labels/labels.go"), labelsSource)
	writeInput(t, filepath.Join(dir, "b/labels/labels.go"), after)
	cmd := exec.CommandContext(t.Context(), "diff", "-u", "a/labels/labels.go", "b/labels/labels.go")
	cmd.Dir = dir
	out, err := cmd.Output()
	if cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("diff: %v", err)
	}
	return string(out)
}

// verifyForReal runs the command with the real sandbox. The noise limit is off,
// because the machine is busy: these tests are about the wiring, and say nothing
// about the quality of the measurement.
func verifyForReal(ctx context.Context, t *testing.T, change func(*verify.Pipeline), diff string, extra ...string) (stdout string, err error) {
	t.Helper()
	if diff != "" {
		patchFile := filepath.Join(t.TempDir(), "p.diff")
		writeInput(t, patchFile, diff)
		extra = append([]string{"-patch", patchFile, "-author", "fixed"}, extra...)
	}
	return runForReal(ctx, t, verifyCommand, change, extra...)
}

type pipelineBuilder = func(verifyOptions) (*verify.Pipeline, error)

func runForReal(
	ctx context.Context, t *testing.T,
	command func(context.Context, []string, io.Writer, io.Writer, pipelineBuilder) error,
	change func(*verify.Pipeline), extra ...string,
) (stdout string, err error) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	for name, content := range labelsModule {
		writeInput(t, filepath.Join(repo, name), content)
	}
	commitAll(t, repo)
	// Only paths of the repository are sure to be visible to the daemon.
	parent, err := filepath.Abs("../../.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(parent, "issue-7-")
	if err != nil {
		t.Fatal(err)
	}
	prefix := "brasa-issue-7-" + strings.ToLower(filepath.Base(work))
	t.Cleanup(func() {
		// The context of the test is already canceled here.
		out, err := exec.CommandContext(context.WithoutCancel(t.Context()), "docker", "ps", "--all", "--quiet", "--filter", "name="+prefix).Output()
		if err != nil || len(out) != 0 {
			t.Errorf("containers left behind: %s, %v", out, err)
		}
		if err := os.Remove(work); err != nil { // fails when it is not empty
			t.Errorf("files left behind: %v", err)
		}
	})

	findingFile := filepath.Join(t.TempDir(), "f.json")
	writeInput(t, findingFile, `{"rule":"regex-hot","module":"example.com/svc","function":"example.com/svc/labels.Valid","file":"labels/labels.go"}`)
	args := []string{"-repo", repo, "-module", "svc", "-finding", findingFile, "-workdir", work, "-benchtime", "10ms", "-test-timeout", "20s", "-format", "json"}

	cpus := <-cpuSets
	defer func() { cpuSets <- cpus }()
	args = append(args, "-cpuset", cpus)
	var out, progress bytes.Buffer
	start := time.Now()
	err = command(ctx, append(args, extra...), &out, &progress, func(o verifyOptions) (*verify.Pipeline, error) {
		o.containersPrefix = prefix
		o.config.Benchmark.MaxNoise = 100
		p, err := newPipeline(o)
		if err == nil && change != nil {
			change(p)
		}
		return p, err
	})
	t.Logf("took %v\n%s", time.Since(start), progress.String())
	return out.String(), err
}

func TestIntegrationVerify(t *testing.T) {
	const call = `	label = strings.TrimSpace(label)` + "\n"
	tests := []struct {
		name         string
		permissive   bool
		replacements []string
		want         verify.Reason
		detail       string
	}{
		{"good patch", false, []string{
			`regexp.MustCompile("^[0-9]{5}-?[0-9]{3}$").Match`, `postalCode.Match`,
			"// Valid", "var postalCode = regexp.MustCompile(\"^[0-9]{5}-?[0-9]{3}$\")\n\n// Valid",
		}, verify.ReasonAccepted, "BenchmarkValid"},
		{"indirect only", false, []string{"[0-9]{5}", "[2-9][0-9]{4}"}, verify.ReasonTestsFailed, "TestIndirect"},
		{"external test only", false, []string{"[0-9]{5}", "[13-9][0-9]{4}"}, verify.ReasonTestsFailed, "TestExternal"},
		{"breaks a test", false, []string{"[0-9]{5}-?", "[0-9]{5}-"}, verify.ReasonTestsFailed, "TestValid/_88010120_"},
		// From here on the scope check says yes to everything, to prove that the
		// later layers hold without it.
		{"exits before the tests", true, []string{
			`"regexp"`, "\"os\"\n\t\"regexp\"", "// Valid", "func init() { os.Exit(0) }\n\n// Valid",
		}, verify.ReasonTestsMissing, "TestValid"},
		{"infinite loop", true, []string{call, call + "\tfor len(label) >= 0 {\n\t}\n"}, verify.ReasonTimeout, ""},
		{"uses the network", true, []string{
			`"regexp"`, "\"net\"\n\t\"regexp\"",
			// The behavior changes only when there is no network.
			call, call + "\tif _, err := net.Dial(\"tcp\", \"1.1.1.1:443\"); err != nil {\n\t\tpanic(err)\n\t}\n",
		}, verify.ReasonTestsFailed, "network is unreachable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var change func(*verify.Pipeline)
			if tt.permissive {
				change = func(p *verify.Pipeline) { p.Scope = permissive{} }
			}
			out, err := verifyForReal(t.Context(), t, change, diffTo(t, tt.replacements...))
			var res verify.Result
			if jsonErr := json.Unmarshal([]byte(out), &res); jsonErr != nil {
				t.Fatalf("%v, %v: %s", err, jsonErr, out)
			}
			for _, s := range res.Steps {
				t.Logf("%-10s %6.1fs %s", s.Name, s.Duration.Seconds(), s.Reason)
			}
			accepted := tt.want == verify.ReasonAccepted
			if res.Reason != tt.want || res.Accepted != accepted || !strings.Contains(res.Detail, tt.detail) {
				t.Errorf("accepted %t, reason %s: %s", res.Accepted, res.Reason, res.Detail)
			}
			if accepted && (res.Packages == nil || !slices.Equal(res.Packages.Excluded, []string{"example.com/svc/unrelated"}) || len(res.Packages.Tested) != 5) {
				t.Errorf("test packages = %+v", res.Packages)
			}
			if accepted && err != nil || !accepted && !errors.Is(err, errRejected) {
				t.Errorf("error = %v", err)
			}
			if res.Environment.Commit == "" || !strings.HasPrefix(res.Environment.GoVersion, "go1.") {
				t.Errorf("environment = %+v", res.Environment)
			}
		})
	}
}

// The fixed patch is written from the commit and goes through the real gate.
func TestIntegrationPropose(t *testing.T) {
	t.Parallel()
	command := func(ctx context.Context, args []string, stdout, stderr io.Writer, build pipelineBuilder) error {
		return proposeCommand(ctx, args, stdout, stderr, newProposer, build)
	}
	out, err := runForReal(t.Context(), t, command, nil, "-author", "fixed")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var report proposalReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Outcome != "accepted" || report.Usage != (propose.Usage{}) || report.Result == nil || !report.Result.Accepted {
		t.Errorf("report = %s", out)
	}
}

func TestIntegrationVerifyAA(t *testing.T) {
	t.Parallel()
	out, err := verifyForReal(t.Context(), t, nil, "", "-aa", "2")
	if !errors.Is(err, errRejected) {
		t.Fatalf("%v: %s", err, out)
	}
	var res verify.AAResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Runs) != 2 {
		t.Fatalf("%v: %s", err, out)
	}
	for _, run := range res.Runs {
		t.Logf("%s in %v", run.Outcome, run.Duration)
	}
}

type beforeBaseline func()

func (f beforeBaseline) Check(p verify.Patch, base fs.FS) verify.ScopeDecision {
	f()
	return permissive{}.Check(p, base)
}

// The checks for containers and files left behind are in verifyForReal.
func TestIntegrationVerifyInterrupted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupt := func(p *verify.Pipeline) {
		p.Scope = beforeBaseline(func() { time.AfterFunc(2*time.Second, cancel) }) // a container is compiling by then
	}
	out, err := verifyForReal(ctx, t, interrupt, diffTo(t, "[0-9]{5}-?", "[0-9]{5}-"))
	if !errors.Is(err, context.Canceled) || errors.Is(err, errRejected) || !strings.Contains(out, `"accepted": false`) {
		t.Errorf("%v: %s", err, out)
	}
}

func TestIntegrationBrokenDependent(t *testing.T) {
	t.Parallel()
	out, err := verifyForReal(t.Context(), t, nil, diffTo(t, "[0-9]{5}-?", "[0-9]{5}-"), "-tags", "broken")
	var r verify.Result
	if json.Unmarshal([]byte(out), &r) != nil || !errors.Is(err, errRejected) || r.Reason != verify.ReasonBaselineUnreliable || !strings.Contains(r.Detail, "TestBroken") {
		t.Fatalf("%v: %s", err, out)
	}
}
