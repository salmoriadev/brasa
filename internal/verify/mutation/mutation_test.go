package mutation

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// source has three mutants, one statement removed per line. The scripted tests
// only need to know how many there are.
const source = `package p

func Add(a, b int) int {
	a += b
	b++
	a -= 1
	return a
}
`

var sourceLines = map[string][]int{"p/p.go": {4, 5, 6}}

func workspace(t *testing.T, files map[string]string) verify.Workspace {
	t.Helper()
	// The go command compares real paths in an overlay.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := verify.Workspace{ID: "patched", Dir: filepath.Join(root, "src"), OutDir: filepath.Join(root, "out")}
	for _, dir := range []string{ws.Dir, ws.OutDir} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, ws.Dir, files)
	t.Cleanup(func() {
		if left, err := os.ReadDir(ws.OutDir); err != nil || len(left) != 0 {
			t.Errorf("files left in the output directory: %v, %v", left, err)
		}
	})
	return ws
}

// scripted answers without executing anything. Binary 0 is the one without
// mutation.
type scripted struct {
	t       *testing.T
	compile func(count int) (verify.Execution, error)
	run     func(index int) (verify.Execution, error)

	commands []verify.Command
	ran      []int
}

func (s *scripted) Run(_ context.Context, _ verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	s.commands = append(s.commands, cmd)
	if cmd.WritableOut {
		if len(s.commands) != 1 {
			s.t.Error("only the first command may write")
		}
		count := len(cmd.Args) - 5
		if s.compile != nil {
			return s.compile(count)
		}
		return compiledAll(count), nil
	}
	index, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(cmd.Args[len(cmd.Args)-1]), ".test"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.ran = append(s.ran, index)
	if s.run != nil {
		return s.run(index)
	}
	return verify.Execution{}, nil
}

func compiledAll(count int) verify.Execution {
	var out strings.Builder
	for i := range count {
		out.WriteString(strconv.Itoa(i) + " compiled\n")
	}
	return verify.Execution{Stdout: []byte(out.String())}
}

func TestHowAMutantIsKilled(t *testing.T) {
	answers := map[int]verify.Execution{
		1: {ExitCode: 137, TimedOut: true},
		2: {ExitCode: 137, OOMKilled: true},
		3: {ExitCode: 1},
	}
	runner := &scripted{t: t, run: func(i int) (verify.Execution, error) { return answers[i], nil }}
	report, err := New(runner, Config{}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": source}), sourceLines)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Available || report.Total != 3 || report.Killed != 3 || report.Survivors != nil || report.Detail != "" {
		t.Errorf("report = %+v", report)
	}
}

func TestSurvivorsAreInOrder(t *testing.T) {
	runner := &scripted{t: t}
	report, err := New(runner, Config{}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": source, "a/a.go": strings.Replace(source, "package p", "package a", 1)}),
		map[string][]int{"p/p.go": {5, 4}, "a/a.go": {6}})
	if err != nil {
		t.Fatal(err)
	}
	want := []verify.Mutant{
		{File: "a/a.go", Line: 6, Description: "statement removed"},
		{File: "p/p.go", Line: 4, Description: "statement removed"},
		{File: "p/p.go", Line: 5, Description: "statement removed"},
	}
	if !slices.Equal(report.Survivors, want) || report.Total != 3 || report.Killed != 0 {
		t.Errorf("report = %+v", report)
	}
	// Both packages run without mutation before any mutant.
	if !slices.Equal(runner.ran, []int{0, 1, 2, 3, 4}) {
		t.Errorf("ran %v", runner.ran)
	}
}

func TestNotAvailable(t *testing.T) {
	outOfMemory := func(int) (verify.Execution, error) { return verify.Execution{ExitCode: 137, OOMKilled: true}, nil }
	answer := func(e verify.Execution) func(int) (verify.Execution, error) {
		return func(int) (verify.Execution, error) { return e, nil }
	}
	stdout := func(s string) func(int) (verify.Execution, error) {
		return answer(verify.Execution{Stdout: []byte(s)})
	}
	tests := []struct {
		name    string
		source  string
		changed map[string][]int
		runner  scripted
		want    string
	}{
		{"nothing changed", source, nil, scripted{}, "nothing to mutate"},
		{"nothing to mutate", source, map[string][]int{"p/p.go": {1, 2, 3}}, scripted{}, "nothing to mutate"},
		{"does not parse", "package", sourceLines, scripted{}, "does not parse"},
		{"no memory to compile", source, sourceLines, scripted{compile: outOfMemory}, "too much memory"},
		{"original does not compile", source, sourceLines, scripted{compile: stdout("0 failed\n1 failed\n")}, "does not compile without mutation"},
		{"compiling takes too long", source, sourceLines, scripted{compile: answer(verify.Execution{TimedOut: true, ExitCode: 137})}, "took more than"},
		{"tests already fail", source, sourceLines, scripted{run: answer(verify.Execution{ExitCode: 1})}, "fail without mutation (exit 1"},
		{"tests already hang", source, sourceLines, scripted{run: answer(verify.Execution{TimedOut: true})}, "timed out true"},
		{"only benchmarks", source, sourceLines, scripted{run: answer(verify.Execution{Stderr: []byte("testing: warning: no tests to run\n")})}, "has no tests"},
		{"no mutant compiles", source, sourceLines, scripted{compile: stdout("0 compiled\n1 failed\n2 failed\n3 failed\n")}, "3 mutants did not compile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.runner.t = t
			report, err := New(&tt.runner, Config{}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": tt.source}), tt.changed)
			if err != nil {
				t.Fatal(err)
			}
			if report.Available || report.Total != 0 || !strings.Contains(report.Detail, tt.want) {
				t.Errorf("report = %+v, want %q", report, tt.want)
			}
		})
	}
}

func TestMutantsThatDoNotCompileAreNotCounted(t *testing.T) {
	runner := &scripted{t: t, compile: func(int) (verify.Execution, error) {
		return verify.Execution{Stdout: []byte("0 compiled\n1 failed\n2 compiled\n3 failed\n")}, nil
	}, run: func(i int) (verify.Execution, error) { return verify.Execution{ExitCode: min(i, 1)}, nil }}
	report, err := New(runner, Config{}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": source}), sourceLines)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 1 || report.Killed != 1 || !strings.Contains(report.Detail, "2 mutants did not compile") {
		t.Errorf("report = %+v", report)
	}
	if !slices.Equal(runner.ran, []int{0, 2}) {
		t.Errorf("ran %v", runner.ran)
	}
}

func TestLimitOfMutants(t *testing.T) {
	report, err := New(&scripted{t: t}, Config{MaxMutants: 2}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": source}), sourceLines)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 2 || !strings.Contains(report.Detail, "1 of 3 mutants left out by the limit of 2") {
		t.Errorf("report = %+v", report)
	}
}

func TestLimitsOfTime(t *testing.T) {
	ws := workspace(t, map[string]string{"p/p.go": source})
	synctest.Test(t, func(t *testing.T) {
		runner := &scripted{t: t, run: func(i int) (verify.Execution, error) {
			took := 2 * time.Second
			if i > 0 {
				took = 10 * time.Second
			}
			time.Sleep(took)
			return verify.Execution{Duration: took}, nil
		}}
		// 2 s of baseline and 10 s of the first mutant leave 13 s: enough for the
		// limit of 10 s of the second one, but not of the third.
		cfg := Config{TotalTimeout: 25 * time.Second, MinTimeout: time.Second, MaxTimeout: 30 * time.Second}
		report, err := New(runner, cfg).Test(t.Context(), ws, sourceLines)
		if err != nil {
			t.Fatal(err)
		}
		if report.Total != 2 || !strings.Contains(report.Detail, "1 mutants did not run within the total time of 25s") {
			t.Errorf("report = %+v", report)
		}
		var limits []time.Duration
		for _, cmd := range runner.commands {
			limits = append(limits, cmd.Timeout)
		}
		if want := []time.Duration{12500 * time.Millisecond, 25 * time.Second, 10 * time.Second, 10 * time.Second}; !slices.Equal(limits, want) {
			t.Errorf("limits = %v, want %v", limits, want)
		}
	})
}

func TestBaselineStaysInTheTotalTime(t *testing.T) {
	ws := workspace(t, map[string]string{"p/p.go": source})
	synctest.Test(t, func(t *testing.T) {
		runner := &scripted{t: t}
		runner.run = func(int) (verify.Execution, error) {
			limit := runner.commands[len(runner.commands)-1].Timeout
			time.Sleep(min(limit, 30*time.Second))
			return verify.Execution{Duration: limit, TimedOut: limit < 30*time.Second}, nil
		}
		start := time.Now()
		report, err := New(runner, Config{TotalTimeout: 5 * time.Second}).Test(t.Context(), ws, sourceLines)
		if err != nil {
			t.Fatal(err)
		}
		if report.Available || !strings.Contains(report.Detail, "total time of 5s") {
			t.Errorf("report = %+v", report)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("took %s", took)
		}
	})
}

func TestMutantsWithoutTimeToCompile(t *testing.T) {
	runner := &scripted{t: t, compile: func(int) (verify.Execution, error) {
		return verify.Execution{TimedOut: true, ExitCode: 137, Stdout: []byte("0 compiled\n1 compiled\n")}, nil
	}}
	report, err := New(runner, Config{}).Test(t.Context(), workspace(t, map[string]string{"p/p.go": source}), sourceLines)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Available || report.Total != 1 || !strings.Contains(report.Detail, "2 mutants did not run") {
		t.Errorf("report = %+v", report)
	}
}

func TestErrors(t *testing.T) {
	broken := errors.New("docker is gone")
	ctx, cancel := context.WithCancel(t.Context())
	tests := []struct {
		name    string
		ctx     context.Context
		changed map[string][]int
		runner  scripted
		want    error // nil for any
	}{
		{"compiling fails", t.Context(), sourceLines, scripted{compile: func(int) (verify.Execution, error) { return verify.Execution{}, broken }}, broken},
		{"running fails", t.Context(), sourceLines, scripted{run: func(i int) (verify.Execution, error) {
			if i == 2 {
				return verify.Execution{}, broken
			}
			return verify.Execution{}, nil
		}}, broken},
		{"canceled between mutants", ctx, sourceLines, scripted{run: func(i int) (verify.Execution, error) {
			if i == 1 {
				cancel()
			}
			return verify.Execution{}, nil
		}}, context.Canceled},
		{"script fails", t.Context(), sourceLines, scripted{compile: func(int) (verify.Execution, error) { return verify.Execution{ExitCode: 1}, nil }}, nil},
		{"unexpected output", t.Context(), sourceLines, scripted{compile: func(int) (verify.Execution, error) {
			return verify.Execution{Stdout: []byte("99 compiled\n")}, nil
		}}, nil},
		{"missing file", t.Context(), map[string][]int{"p/other.go": {1}}, scripted{}, os.ErrNotExist},
		{"outside the workspace", t.Context(), map[string][]int{"../p.go": {1}}, scripted{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.runner.t = t
			report, err := New(&tt.runner, Config{}).Test(tt.ctx, workspace(t, map[string]string{"p/p.go": source}), tt.changed)
			if err == nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if report.Available || report.Total != 0 || report.Detail == "" {
				t.Errorf("report = %+v", report)
			}
			if tt.name == "canceled between mutants" && !slices.Equal(tt.runner.ran, []int{0, 1}) {
				t.Errorf("ran %v after the cancellation", tt.runner.ran)
			}
		})
	}
}

// host runs the commands without a container. Only for the fixtures of this
// file, whose mutants always end.
type host struct{ t *testing.T }

func (h host) Run(ctx context.Context, ws verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	local := strings.NewReplacer(verify.SourceMount+"/", ws.Dir+"/", verify.OutMount+"/", ws.OutDir+"/")
	if cmd.WritableOut {
		overlays, err := filepath.Glob(filepath.Join(ws.OutDir, "*", "*.json"))
		if err != nil {
			return verify.Execution{}, err
		}
		for _, name := range overlays {
			text, err := os.ReadFile(name)
			if err != nil {
				return verify.Execution{}, err
			}
			if err := os.WriteFile(name, []byte(local.Replace(string(text))), 0o600); err != nil {
				return verify.Execution{}, err
			}
		}
	}
	args := slices.Clone(cmd.Args)
	last := len(args) - 1
	if cmd.WritableOut {
		last = 4
	}
	args[last] = local.Replace(args[last])
	ctx, cancel := context.WithTimeout(ctx, cmd.Timeout)
	defer cancel()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Dir = ws.Dir
	c.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	start := time.Now()
	err := c.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return verify.Execution{}, err
	}
	h.t.Logf("exit %d: %s%s", c.ProcessState.ExitCode(), &stdout, &stderr)
	return verify.Execution{ExitCode: c.ProcessState.ExitCode(), Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Duration: time.Since(start)}, nil
}

var discount = map[string]string{
	"go.mod": "module example.com/shop\n\ngo 1.27\n",
	"price/price.go": `package price

import "strings"

// Label writes a price, with a mark when it has a discount.
func Label(cents int, member bool) string {
	var out strings.Builder
	if cents > 1000 && member {
		cents = cents - 100
		out.WriteString("*")
	}
	out.WriteString(strings.Repeat("i", cents/100))
	return out.String()
}
`,
	"price/testdata/limit": "1000",
}

const strongTest = `package price

import (
	"os"
	"testing"
)

func TestLabel(t *testing.T) {
	// Tests may read files, so they have to run in the directory of the package.
	if _, err := os.ReadFile("testdata/limit"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		cents  int
		member bool
		want   string
	}{
		{1000, true, "iiiiiiiiii"}, {1100, true, "*iiiiiiiiii"}, {1100, false, "iiiiiiiiiii"}, {200, false, "ii"},
	} {
		if got := Label(tt.cents, tt.member); got != tt.want {
			t.Errorf("Label(%d, %t) = %q, want %q", tt.cents, tt.member, got, tt.want)
		}
	}
}
`

const weakTest = `package price

import "testing"

func TestLabel(t *testing.T) {
	if got := Label(200, false); got != "ii" {
		t.Errorf("got %q", got)
	}
}
`

func TestStrongAndWeakTests(t *testing.T) {
	changed := map[string][]int{"price/price.go": {8, 9, 10, 12}}
	for _, tt := range []struct {
		name, test string
		survivors  []string
	}{
		{"strong", strongTest, nil},
		{"weak", weakTest, []string{
			"8: condition is always false", "8: > replaced with >=", "8: && replaced with ||",
			"9: statement removed", "9: - replaced with +", "10: statement removed", "10: string literal emptied",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ws := workspace(t, discount)
			write(t, ws.Dir, map[string]string{"price/price_test.go": tt.test})
			report, err := New(host{t}, Config{}).Test(t.Context(), ws, changed)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, m := range report.Survivors {
				got = append(got, strconv.Itoa(m.Line)+": "+m.Description)
			}
			slices.Sort(got)
			slices.Sort(tt.survivors)
			if !slices.Equal(got, tt.survivors) {
				t.Errorf("survivors = %q\nwant        %q", got, tt.survivors)
			}
			if !report.Available || report.Total != 11 || report.Killed != 11-len(tt.survivors) || report.Detail != "" {
				t.Errorf("report = %+v", report)
			}
		})
	}
}

func TestRealCompilerRefusesAMutant(t *testing.T) {
	ws := workspace(t, map[string]string{
		"go.mod":    "module example.com/names\n\ngo 1.27\n",
		"names.go":  "package names\n\nfunc Full(a, b string) string {\n\treturn a + b\n}\n\nfunc Same(a, b string) bool {\n\treturn a == b\n}\n",
		"n_test.go": "package names\n\nimport \"testing\"\n\nfunc TestFull(t *testing.T) {\n\tif Full(\"a\", \"b\") != \"ab\" {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	report, err := New(host{t}, Config{}).Test(t.Context(), ws, map[string][]int{"names.go": {4, 8}})
	if err != nil {
		t.Fatal(err)
	}
	// Text cannot be subtracted: the mutant of line 4 is neither killed nor total.
	if report.Total != 1 || report.Killed != 0 || len(report.Survivors) != 1 || report.Survivors[0].Line != 8 ||
		!strings.Contains(report.Detail, "1 mutants did not compile") {
		t.Errorf("report = %+v", report)
	}
}

func TestPackageWithoutTests(t *testing.T) {
	report, err := New(host{t}, Config{}).Test(t.Context(), workspace(t, discount), map[string][]int{"price/price.go": {8}})
	if err != nil || report.Available || !strings.Contains(report.Detail, "has no tests") {
		t.Errorf("report = %+v, %v", report, err)
	}
}
