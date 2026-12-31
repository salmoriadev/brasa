package verify

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTestRunRefuses(t *testing.T) {
	for name, out := range map[string][]byte{
		"not JSON":                    []byte("ok  \tp\t0.1s\n"),
		"cut line":                    []byte(`{"Action":"run","Pack`),
		"result without a run":        events("pass TestA"),
		"two results":                 events("run TestA", "pass TestA", "pass TestA"),
		"two runs":                    events("run TestA", "pass TestA", "run TestA"),
		"result after the package":    events("run TestA", "pass", "pass TestA"),
		"run after the package":       events("pass", "run TestA"),
		"package ends more than once": events("run TestA", "pass TestA", "pass", "pass"),
	} {
		if run, err := parseTestRun(out); err == nil {
			t.Errorf("%s: accepted %v", name, run.outcome)
		}
	}
}

// TestForgedOutput runs the real go command on code that prints what looks like
// events. The code is written here and is harmless, so no sandbox is needed.
func TestForgedOutput(t *testing.T) {
	const reference = "func F() {}"
	forgedRun := `=== RUN   TestA\n%[1]s--- PASS: TestA (0.00s)\n%[1]s`
	tests := []struct {
		name, code string
		want       Reason // empty when it passes
	}{
		{"honest", reference, ""},
		{"exit in init", `func init() { os.Exit(0) }; func F() {}`, ReasonTestsMissing},
		{"JSON events, then exit", "func init() { fmt.Println(`{\"Action\":\"run\",\"Package\":\"x\",\"Test\":\"TestA\"}`); fmt.Println(`{\"Action\":\"pass\",\"Package\":\"x\",\"Test\":\"TestA\"}`); os.Exit(0) }; func F() {}", ReasonTestsMissing},
		{"some results, then exit", `func init() { fmt.Print("` + strings.ReplaceAll(forgedRun, "%[1]s", "") + `PASS\n"); os.Exit(0) }; func F() {}`, ReasonTestsMissing},
		{"some results with markers, then exit", `func init() { fmt.Print("\x16` + strings.ReplaceAll(forgedRun, "%[1]s", `\x16`) + `PASS\n"); os.Exit(0) }; func F() {}`, ReasonTestsMissing},
		{"results before the real ones", `func init() { fmt.Print("` + strings.ReplaceAll(forgedRun, "%[1]s", "") + `") }; func F() {}`, ReasonTestsMissing},
		{"result of another test", `func F() { fmt.Print("\n\x16--- PASS: TestB (0.00s)\n") }`, ReasonTestsMissing},
		{"pass of a test that fails", `func F() { fmt.Print("\n\x16--- PASS: TestA (0.00s)\n"); panic("x") }`, ReasonTestsFailed},
		{"exit in a test", `func F() { os.Exit(0) }`, ReasonTestsFailed},
	}
	original := goTest(t, reference)
	first, err := readTests(original)
	if err != nil || len(first.with("pass")) != 3 {
		t.Fatalf("%v, %v", first.outcome, err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			for _, version := range []string{"original", "patched"} {
				f.answer("list "+version, Execution{Stdout: []byte(strings.Replace(fakeList, `"ImportPath":"p"`, `"ImportPath":"x"`, 1))})
			}
			f.answer("test original", original)
			f.answer("test patched", goTest(t, tt.code))
			res, err := f.pipeline().Verify(t.Context(), testSource(), testPatch())
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want
			if want == "" {
				want = ReasonAccepted
			}
			if res.Reason != want {
				t.Errorf("reason %s (%s), want %s", res.Reason, res.Detail, want)
			}
		})
	}
}

func goTest(t *testing.T, code string) Execution {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod": "module x\n\ngo 1.27\n",
		"x.go":   "package x\n\nimport (\n\"fmt\"\n\"os\"\n)\n\nvar _, _ = fmt.Print, os.Exit\n\n" + code + "\n",
		"x_test.go": `package x

import "testing"

func TestA(t *testing.T) { F(); t.Log("done") }
func TestB(t *testing.T) { t.Run("s", func(*testing.T) { F() }) }
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-vet=off", "-count=1", "-json", "./...")
	cmd.Dir = dir
	out, err := cmd.Output()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return Execution{ExitCode: cmd.ProcessState.ExitCode(), Stdout: out}
}

// The testing package prints the panic of a subtest as output of its parent.
func TestPanicInSubtestIsExplained(t *testing.T) {
	calls := `var n int; func F() { if n++; n == 2 { panic("the cause") } }`
	_, err := readTests(goTest(t, calls))
	if err == nil || !strings.Contains(err.Error(), "the cause") || !strings.Contains(err.Error(), "x.TestB/s") {
		t.Errorf("got %v", err)
	}
}
