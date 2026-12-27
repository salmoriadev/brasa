package rules

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
)

// TestRealProfiles runs a small program and analyzes the profiles it writes.
// It protects the assumptions about how Go names functions and about what it
// hides, such as the runtime frames of a heap profile.
func TestRealProfiles(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs a program")
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "probe")
	for _, args := range [][]string{{"go", "build", "-o", program, "./testdata/probe"}, {program, dir}} {
		if out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	cpu, err := profile.ReadFile(filepath.Join(dir, "cpu.pb.gz"), profile.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	heap, err := profile.ReadFile(filepath.Join(dir, "heap.pb.gz"), profile.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	// The limits are low because this checks recognition, not calibration.
	limits := Thresholds{MinSamples: 5, RegexShare: 0.001, ConcatShare: 0.001, GCShare: 0.0001}
	in := Input{Service: "probe", Module: "example.com/probe", CPU: cpu, Source: os.DirFS("testdata/probe")}

	regex := RegexHot{}.Evaluate(in, limits)
	if len(regex.Findings) != 1 || regex.Findings[0].Function != "main.hot" || regex.Findings[0].File != "main.go" {
		t.Errorf("regex-hot = %+v, want only main.hot", regex)
	}
	if gc := (GCPressure{}).Evaluate(in, limits); gc.Status != StatusFound {
		t.Errorf("gc-pressure = %+v, want found", gc)
	}

	in.CPU, in.Heap = nil, heap
	concat := ConcatLoop{}.Evaluate(in, limits)
	if len(concat.Findings) != 1 || concat.Findings[0].Function != "main.(*report).build" {
		t.Fatalf("concat-loop = %+v, want only main.(*report).build", concat)
	}
	if f := concat.Findings[0]; f.Resource != finding.ResourceAlloc || f.File != "main.go" || f.Line == 0 {
		t.Errorf("unexpected finding: %+v", f)
	}
}
