package mutation

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// Config has the limits. Zero values mean the defaults.
type Config struct {
	// MaxMutants is how many mutants are compiled. Default 40.
	MaxMutants int
	// TotalTimeout bounds everything, except the time to start and remove
	// containers. At most half of it goes to compiling. Default 5 minutes.
	TotalTimeout time.Duration
	// MinTimeout and MaxTimeout bound the time of one mutant, which is five
	// times what the tests take without mutation. A mutant that passes it is
	// killed. Defaults 10 seconds and 1 minute.
	MinTimeout time.Duration
	MaxTimeout time.Duration
}

// slowdown is how much slower than the original a mutant may be.
const slowdown = 5

// Tester implements verify.MutationTester on top of a verify.Runner.
type Tester struct {
	runner verify.Runner
	cfg    Config
}

var _ verify.MutationTester = (*Tester)(nil)

// New returns a Tester that executes everything through runner.
func New(runner verify.Runner, cfg Config) *Tester {
	if cfg.MaxMutants <= 0 {
		cfg.MaxMutants = 40
	}
	if cfg.TotalTimeout <= 0 {
		cfg.TotalTimeout = 5 * time.Minute
	}
	if cfg.MinTimeout <= 0 {
		cfg.MinTimeout = 10 * time.Second
	}
	if cfg.MaxTimeout <= 0 {
		cfg.MaxTimeout = time.Minute
	}
	cfg.MaxTimeout = max(cfg.MinTimeout, cfg.MaxTimeout)
	return &Tester{runner: runner, cfg: cfg}
}

// unavailable is a reason not to have a result that is not a failure of the
// tester itself.
type unavailable string

func (u unavailable) Error() string { return string(u) }

// Test implements verify.MutationTester. An error means that the sandbox or the
// tester failed, or that ctx ended. The report is then not available either.
func (t *Tester) Test(ctx context.Context, patched verify.Workspace, changed map[string][]int) (verify.MutationReport, error) {
	report, err := t.test(ctx, patched, changed)
	if err == nil {
		return report, nil
	}
	report = verify.MutationReport{Detail: err.Error()}
	var u unavailable
	if errors.As(err, &u) {
		return report, nil
	}
	return report, fmt.Errorf("mutation: %w", err)
}

func (t *Tester) test(ctx context.Context, ws verify.Workspace, changed map[string][]int) (_ verify.MutationReport, err error) {
	var none verify.MutationReport
	deadline := time.Now().Add(t.cfg.TotalTimeout)
	all, err := generate(ws, changed)
	if err != nil {
		return none, err
	}
	if len(all) == 0 {
		return none, unavailable("there is nothing to mutate in the changed lines")
	}
	b := &build{runner: t.runner, ws: ws, mutants: pick(all, t.cfg.MaxMutants)}
	for _, m := range b.mutants {
		if dir := path.Dir(m.File); !slices.Contains(b.packages, dir) {
			b.packages = append(b.packages, dir)
		}
	}
	defer func() { err = errors.Join(err, b.remove()) }()
	if err := b.write(); err != nil {
		return none, err
	}
	if err := b.compile(ctx, t.cfg.TotalTimeout/2); err != nil {
		return none, err
	}

	timeout := map[string]time.Duration{}
	for i, pkg := range b.packages {
		took, err := t.baseline(ctx, b, i, pkg, deadline)
		if err != nil {
			return none, err
		}
		timeout[pkg] = min(max(slowdown*took, t.cfg.MinTimeout), t.cfg.MaxTimeout)
	}

	report := verify.MutationReport{Available: true}
	invalid, late := 0, 0
	for i, m := range b.mutants {
		index, pkg := len(b.packages)+i, path.Dir(m.File)
		switch b.state[index] {
		case failed:
			invalid++
			continue
		case unknown:
			late++
			continue
		}
		// Without time for the whole limit, a mutant could look killed only
		// because the budget ended.
		if time.Until(deadline) < timeout[pkg] {
			late++
			continue
		}
		exec, err := b.run(ctx, index, pkg, timeout[pkg])
		if err != nil {
			return none, err
		}
		report.Total++
		if passed(exec) {
			report.Survivors = append(report.Survivors, m.Mutant)
		} else {
			report.Killed++
		}
	}

	var notes []string
	if n := len(all) - len(b.mutants); n > 0 {
		notes = append(notes, fmt.Sprintf("%d of %d mutants left out by the limit of %d", n, len(all), t.cfg.MaxMutants))
	}
	if invalid > 0 {
		notes = append(notes, fmt.Sprintf("%d mutants did not compile and are not counted", invalid))
	}
	if late > 0 {
		notes = append(notes, fmt.Sprintf("%d mutants did not run within the total time of %s", late, t.cfg.TotalTimeout))
	}
	report.Detail = strings.Join(notes, "; ")
	if report.Total == 0 {
		return none, unavailable("no mutant could run: " + report.Detail)
	}
	return report, nil
}

// baseline runs the tests without mutation, until deadline at most, and returns
// how long they took.
func (t *Tester) baseline(ctx context.Context, b *build, index int, pkg string, deadline time.Time) (time.Duration, error) {
	switch b.state[index] {
	case failed:
		return 0, unavailable(fmt.Sprintf("package %s has no tests or does not compile without mutation", pkg))
	case unknown:
		return 0, unavailable(fmt.Sprintf("compiling package %s took more than %s", pkg, t.cfg.TotalTimeout/2))
	}
	late := unavailable(fmt.Sprintf("the tests of package %s without mutation did not end within the total time of %s", pkg, t.cfg.TotalTimeout))
	left := time.Until(deadline)
	if left <= 0 {
		return 0, late
	}
	exec, err := b.run(ctx, index, pkg, min(left, t.cfg.MaxTimeout))
	if err != nil {
		return 0, err
	}
	if exec.TimedOut && left < t.cfg.MaxTimeout {
		return 0, late
	}
	if !passed(exec) {
		return 0, unavailable(fmt.Sprintf("the tests of package %s fail without mutation (exit %d, timed out %t, out of memory %t)",
			pkg, exec.ExitCode, exec.TimedOut, exec.OOMKilled))
	}
	if strings.Contains(string(exec.Stderr), "testing: warning: no tests to run") {
		return 0, unavailable(fmt.Sprintf("package %s has no tests", pkg))
	}
	return exec.Duration, nil
}

func passed(exec verify.Execution) bool {
	return exec.ExitCode == 0 && !exec.TimedOut && !exec.OOMKilled
}

// generate returns every mutant of the changed files, ordered by file and
// position. Reads never leave the workspace.
func generate(ws verify.Workspace, changed map[string][]int) (_ []mutant, err error) {
	root, err := os.OpenRoot(ws.Dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	var all []mutant
	for _, name := range slices.Sorted(maps.Keys(changed)) {
		if path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if !fs.ValidPath(name) {
			return nil, fmt.Errorf("invalid path %q", name)
		}
		src, err := root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		mutants, err := mutate(name, src, changed[name])
		if err != nil {
			return nil, unavailable(fmt.Sprintf("%s does not parse", name))
		}
		all = append(all, mutants...)
	}
	return all, nil
}

// state says what happened to one test binary.
type state int

const (
	unknown state = iota // the time ended first
	compiled
	failed
)

// build is one set of test binaries: first the packages without mutation, then
// the mutants.
type build struct {
	runner   verify.Runner
	ws       verify.Workspace
	packages []string // directories relative to the module
	mutants  []mutant
	state    []state

	name string // of the directory with the inputs, inside the output directory
}

// The user of the container has to read these files, and may not be the one that
// runs brasa.
const (
	dirMode  = 0o755
	fileMode = 0o644
)

// The binaries have their own directory, created inside the container, so that
// its user can write to it.
const binaries = "-bin"

// write puts the mutated files and the overlays in the output directory.
func (b *build) write() (err error) {
	root, err := os.OpenRoot(b.ws.OutDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	// A new name, because the directory is shared with the rest of the gate.
	b.name = "brasa-mutation-" + strings.ToLower(rand.Text())
	if err := root.Mkdir(b.name, dirMode); err != nil {
		return err
	}
	overlay := func(index int, replace map[string]string) error {
		text, err := json.Marshal(map[string]map[string]string{"Replace": replace})
		if err != nil {
			return err
		}
		return root.WriteFile(path.Join(b.name, strconv.Itoa(index)+".json"), text, fileMode)
	}
	for i := range b.packages {
		if err := overlay(i, map[string]string{}); err != nil {
			return err
		}
	}
	for i, m := range b.mutants {
		index := len(b.packages) + i
		file := path.Join(b.name, strconv.Itoa(index)+".go")
		if err := root.WriteFile(file, m.content, fileMode); err != nil {
			return err
		}
		if err := overlay(index, map[string]string{path.Join(verify.SourceMount, m.File): path.Join(verify.OutMount, file)}); err != nil {
			return err
		}
	}
	return nil
}

func (b *build) remove() (err error) {
	if b.name == "" {
		return nil
	}
	root, err := os.OpenRoot(b.ws.OutDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return errors.Join(root.RemoveAll(b.name), root.RemoveAll(b.name+binaries))
}

// compileScript receives the input directory and one package per binary. Only
// the script writes to the standard output: messages of the compiler can quote
// the patch.
const compileScript = `in=$1; shift
mkdir "$in` + binaries + `" || exit 1
i=0
for pkg do
	bin="$in` + binaries + `/$i.test"
	if go test -c -overlay "$in/$i.json" -o "$bin" "$pkg" >&2 && [ -f "$bin" ]; then
		echo "$i compiled"
	else
		echo "$i failed"
	fi
	i=$((i+1))
done`

// compile builds every binary in one command and records the state of each.
func (b *build) compile(ctx context.Context, timeout time.Duration) error {
	args := []string{"sh", "-c", compileScript, "sh", path.Join(verify.OutMount, b.name)}
	for _, pkg := range b.packages {
		args = append(args, "./"+pkg)
	}
	for _, m := range b.mutants {
		args = append(args, "./"+path.Dir(m.File))
	}
	b.state = make([]state, len(b.packages)+len(b.mutants))
	exec, err := b.exec(ctx, verify.Command{Args: args, Timeout: timeout, WritableOut: true})
	if err != nil {
		return err
	}
	switch {
	case exec.OOMKilled:
		// A compiler killed by the limit looks like a mutant that does not
		// compile, so no answer can be trusted.
		return unavailable("compiling the mutants used too much memory")
	case exec.ExitCode != 0 && !exec.TimedOut:
		return fmt.Errorf("the compilation script failed with exit code %d", exec.ExitCode)
	}
	for line := range strings.Lines(string(exec.Stdout)) {
		number, answer, _ := strings.Cut(strings.TrimSpace(line), " ")
		index, err := strconv.Atoi(number)
		if err != nil || index < 0 || index >= len(b.state) {
			return fmt.Errorf("unexpected output of the compilation script: %.100q", line)
		}
		switch answer {
		case "compiled":
			b.state[index] = compiled
		case "failed":
			b.state[index] = failed
		}
	}
	return nil
}

// runScript starts a test binary in the directory of its package, as go test
// does.
const runScript = `cd "$1" && exec "$2" -test.paniconexit0 -test.failfast`

func (b *build) run(ctx context.Context, index int, pkg string, timeout time.Duration) (verify.Execution, error) {
	binary := path.Join(verify.OutMount, b.name+binaries, strconv.Itoa(index)+".test")
	return b.exec(ctx, verify.Command{
		Args:    []string{"sh", "-c", runScript, "sh", "./" + pkg, binary},
		Timeout: timeout,
	})
}

func (b *build) exec(ctx context.Context, cmd verify.Command) (verify.Execution, error) {
	if err := ctx.Err(); err != nil {
		return verify.Execution{}, err
	}
	return b.runner.Run(ctx, b.ws, cmd)
}
