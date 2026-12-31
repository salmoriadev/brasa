package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The limits of the chart must hold for the default concurrency. The program is
// built without the race detector, which needs several times more memory.
func TestTheCollectorStaysBelowTheLimitOfTheChart(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	binary := filepath.Join(t.TempDir(), "memory")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil { //nolint:gosec // fixed command
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, refused := range []string{"-refused=false", "-refused=true"} {
		t.Run(refused, func(t *testing.T) {
			out, err := exec.CommandContext(t.Context(), binary, refused).CombinedOutput() //nolint:gosec // built above
			t.Log(strings.TrimSpace(string(out)))
			if err != nil {
				t.Error(err)
			}
		})
	}
}

func TestRunRefusesBadFlags(t *testing.T) {
	for _, flag := range []string{"-concurrency=0", "-services=-1", "-limit=0", "extra", "-unknown"} {
		if err := run(t.Context(), []string{flag}, t.Output()); err == nil {
			t.Errorf("%s was accepted", flag)
		}
	}
}
