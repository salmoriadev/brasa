package bench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

const (
	fakeFunction = "example.com/mod/pkg.(*T).Do"
	fakeSource   = `package pkg

type T struct{}

func (t *T) Do() int {
	return 1
}

func Other() int {
	return 2
}
`
	// Blocks of Do and Other in fakeSource.
	doBlock    = "example.com/mod/pkg/pkg.go:5.22,7.2 1 %d\n"
	otherBlock = "example.com/mod/pkg/pkg.go:9.18,11.2 1 %d\n"
)

// series has the values of one benchmark, one per run: ns/op, B/op, allocs/op.
type series struct{ ns, bytes, allocs []float64 }

// fakeRunner answers the commands of a comparison without executing anything.
type fakeRunner struct {
	names   []string // benchmarks of the original version
	targets []string // the ones that execute fakeFunction
	procs   string   // GOMAXPROCS suffix
	base    map[string]series
	patched map[string]series
	idle    int // executions of the function without benchmarks
	// override may replace an answer. run counts the measured runs of that
	// version, from 0, and is -1 for other commands.
	override func(version string, cmd verify.Command, run int, exec *verify.Execution) error

	calls    []string // "base compile", "patched run" and so on
	commands []verify.Command
	runs     map[string]int
}

func (f *fakeRunner) Run(_ context.Context, ws verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	if f.runs == nil {
		f.runs = map[string]int{}
	}
	kind, run := "", -1
	var exec verify.Execution
	switch {
	case cmd.Args[0] == "go":
		kind = "compile"
	case slices.Contains(cmd.Args, benchBinary):
		kind, run = "run", f.runs[ws.ID]
		f.runs[ws.ID]++
		values := f.base
		if ws.ID == "patched" {
			values = f.patched
		}
		exec.Stdout = []byte(f.render(values, run))
	case slices.Contains(cmd.Args, "-test.bench=."):
		kind = "list"
		exec.Stdout = []byte(f.render(nil, 0))
	default:
		kind = "cover"
		count := f.idle
		for _, name := range f.targets {
			if slices.Contains(cmd.Args, "-test.bench="+exactly(name)) {
				count++
			}
		}
		exec.Stdout = fmt.Appendf(nil, "PASS\ncoverage: 50.0%% of statements\nmode: atomic\n"+doBlock+otherBlock, count, 1)
	}
	f.calls = append(f.calls, ws.ID+" "+kind)
	f.commands = append(f.commands, cmd)
	if f.override != nil {
		if err := f.override(ws.ID, cmd, run, &exec); err != nil {
			return verify.Execution{}, err
		}
	}
	return exec, nil
}

// render prints one run as the testing package does with -test.v.
func (f *fakeRunner) render(values map[string]series, run int) string {
	var b strings.Builder
	b.WriteString("goos: linux\ngoarch: arm64\npkg: example.com/mod/pkg\n")
	for _, name := range f.names {
		at := func(v []float64) float64 {
			if len(v) == 0 {
				return 0
			}
			return v[run%len(v)]
		}
		s := values[name]
		ns := at(s.ns)
		if values == nil {
			ns = 1
		}
		fmt.Fprintf(&b, "%s\n%s%s \t%8d\t%10v ns/op\t%8v B/op\t%8v allocs/op\n", name, name, f.procs, 100, ns, at(s.bytes), at(s.allocs))
	}
	b.WriteString("PASS\n")
	return b.String()
}

func newRequest(t *testing.T) verify.BenchmarkRequest {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pkg", "pkg.go"), fakeSource)
	write(t, filepath.Join(dir, "pkg", "pkg_test.go"), "package pkg\n")
	cfg := verify.DefaultBenchmarkConfig()
	cfg.Timeout = time.Minute
	return verify.BenchmarkRequest{
		Base:      verify.Workspace{ID: "base", Dir: dir},
		Candidate: verify.Workspace{ID: "patched", Dir: dir},
		Package:   "./pkg",
		Function:  fakeFunction,
		Config:    cfg,
	}
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// around returns ten different values within 1.8% of center.
func around(center float64) []float64 {
	v := make([]float64, 10)
	for i := range v {
		v[i] = center * (1 + 0.002*float64((i*7)%10))
	}
	return v
}

func constant(v float64) []float64 { return []float64{v} }

// oneTarget is a package with a single benchmark, which executes the function.
func oneTarget(base, patched series) *fakeRunner {
	return &fakeRunner{
		names:   []string{"BenchmarkDo"},
		targets: []string{"BenchmarkDo"},
		procs:   "-8",
		base:    map[string]series{"BenchmarkDo": base},
		patched: map[string]series{"BenchmarkDo": patched},
	}
}

func compare(t *testing.T, f *fakeRunner, req verify.BenchmarkRequest) verify.BenchmarkReport {
	t.Helper()
	report, err := New(f).Compare(t.Context(), req)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	return report
}

func wantReason(t *testing.T, got verify.BenchmarkReport, want verify.Reason) {
	t.Helper()
	if got.Reason != want {
		t.Fatalf("reason = %s (%s), want %s", got.Reason, got.Detail, want)
	}
}
