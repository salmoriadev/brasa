package bench

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// localRunner executes commands on this machine, without any isolation. It
// exists only to test the comparator with the real go tool on code written in
// this file.
type localRunner struct{ t *testing.T }

func (r localRunner) Run(ctx context.Context, ws verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	ctx, cancel := context.WithTimeout(ctx, cmd.Timeout)
	defer cancel()
	args := slices.Clone(cmd.Args)
	for i, arg := range args {
		if rest, ok := strings.CutPrefix(arg, verify.SourceMount+"/"); ok {
			args[i] = filepath.Join(ws.Dir, rest)
		} else if rest, ok := strings.CutPrefix(arg, verify.OutMount+"/"); ok {
			args[i] = filepath.Join(ws.OutDir, rest)
		}
	}
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Dir = ws.Dir
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	var file *os.File
	if runtime.GOOS == "darwin" {
		// macOS refuses to open /dev/stdout for reading and writing, as the
		// coverage code does, when it is a pipe. Linux accepts it.
		var err error
		if file, err = os.CreateTemp(r.t.TempDir(), "stdout"); err != nil {
			return verify.Execution{}, err
		}
		defer func() { _ = file.Close() }()
		c.Stdout = file
	}
	start := time.Now()
	err := c.Run()
	result := verify.Execution{Duration: time.Since(start), Stderr: stderr.Bytes(), Stdout: stdout.Bytes()}
	if file != nil {
		text, readErr := os.ReadFile(file.Name())
		if readErr != nil {
			return verify.Execution{}, readErr
		}
		result.Stdout = text
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		result.TimedOut = ctx.Err() != nil
		return result, nil
	}
	return result, err
}

const (
	toolSlow = `package match

import "regexp"

type Matcher[T any] struct{ expr string }

var atInit = (&Matcher[int]{"x"}).Match("x")

func (m *Matcher[T]) Match(s string) bool {
	check := func() bool { return regexp.MustCompile(m.expr).MatchString(s) }
	return check()
}

func Unrelated(n int) int { return n + 1 }
`
	toolFast = `package match

import "strings"

type Matcher[T any] struct{ expr string }

var atInit = (&Matcher[int]{"x"}).Match("x")

func (m *Matcher[T]) Match(s string) bool {
	return strings.Contains(s, m.expr)
}

func Unrelated(n int) int { return n + 1 }
`
	// Other prints no time: this machine is busy, and a chance regression in
	// it would make the test fail now and then.
	toolTest = `package match

import (
	"fmt"
	"os"
	"testing"
)

func BenchmarkMatch(b *testing.B) {
	text, err := os.ReadFile("testdata/input.txt")
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"plain", "size 1.5-64", "a/b"} {
		b.Run(name, func(b *testing.B) {
			fmt.Println("output of the benchmark")
			m := &Matcher[string]{"needle"}
			for b.Loop() {
				m.Match(string(text))
			}
		})
	}
}

func BenchmarkOther(b *testing.B) {
	for b.Loop() {
		Unrelated(1)
	}
	b.ReportMetric(0, "ns/op")
}

func BenchmarkSkipped(b *testing.B) { b.Skip("not here") }
`
)

func toolWorkspace(t *testing.T, id, source string) verify.Workspace {
	t.Helper()
	ws := verify.Workspace{ID: id, Dir: t.TempDir(), OutDir: t.TempDir()}
	write(t, filepath.Join(ws.Dir, "go.mod"), "module example.com/mod\n\ngo 1.27\n")
	write(t, filepath.Join(ws.Dir, "match", "match.go"), source)
	write(t, filepath.Join(ws.Dir, "match", "match_test.go"), toolTest)
	write(t, filepath.Join(ws.Dir, "match", "testdata", "input.txt"), "hay hay needle hay")
	return ws
}

func toolRequest(t *testing.T, patched string) verify.BenchmarkRequest {
	t.Helper()
	cfg := verify.DefaultBenchmarkConfig()
	cfg.BenchTime = "200x"
	cfg.Timeout = time.Minute
	// This checks the code, not the machine, which may be busy.
	cfg.MaxNoise = 1000
	return verify.BenchmarkRequest{
		Base:      toolWorkspace(t, "base", toolSlow),
		Candidate: toolWorkspace(t, "patched", patched),
		Package:   "./match",
		Function:  "example.com/mod/match.(*Matcher).Match",
		Config:    cfg,
	}
}

func TestRealGoTool(t *testing.T) {
	report, err := New(localRunner{t}).Compare(t.Context(), toolRequest(t, toolFast))
	if err != nil {
		t.Fatal(err)
	}
	wantReason(t, report, verify.ReasonAccepted)
	targets := map[string]bool{}
	for _, c := range report.Comparisons {
		targets[c.Benchmark] = c.Target
		if len(c.Base) != 10 || len(c.Candidate) != 10 {
			t.Errorf("%s %s: %d and %d samples", c.Benchmark, c.Metric, len(c.Base), len(c.Candidate))
		}
	}
	want := map[string]bool{
		"BenchmarkMatch/plain":       true,
		"BenchmarkMatch/size_1.5-64": true,
		"BenchmarkMatch/a/b":         true,
		"BenchmarkOther":             false,
	}
	if len(targets) != len(want) {
		t.Errorf("benchmarks = %v, want %v", targets, want)
	}
	for name, target := range want {
		if got, ok := targets[name]; !ok || got != target {
			t.Errorf("%s: reported %v, target %v, want target %v", name, ok, got, target)
		}
	}
}

func TestRealGoToolRejections(t *testing.T) {
	tests := []struct {
		name    string
		patched string
		want    verify.Reason
	}{
		{"does not compile", strings.Replace(toolFast, "return n + 1", "return", 1), verify.ReasonBuildFailed},
		{"exits with code 0", strings.NewReplacer(`"strings"`, `("os"; "strings")`, "return strings", "if s != \"x\" { os.Exit(0) }\n\treturn strings").Replace(toolFast), verify.ReasonTestsMissing},
		{"panics", strings.Replace(toolFast, "return strings", "if s != \"x\" { panic(1) }\n\treturn strings", 1), verify.ReasonTestsFailed},
		{"prints a second result", strings.NewReplacer(`"strings"`, `("fmt"; "strings")`, "return strings", `fmt.Println("BenchmarkMatch/plain 1 1 ns/op 0 B/op 0 allocs/op")`+"\n\treturn strings").Replace(toolFast), verify.ReasonTestsMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			report, err := New(localRunner{t}).Compare(t.Context(), toolRequest(t, tt.patched))
			if err != nil {
				t.Fatal(err)
			}
			wantReason(t, report, tt.want)
		})
	}
}
