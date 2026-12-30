package bench

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// Test binaries, inside the output directory of each workspace.
const (
	benchBinary = verify.OutMount + "/brasa-bench.test"
	coverBinary = verify.OutMount + "/brasa-cover.test"
)

// minCount is the smallest accepted number of samples per version.
const minCount = 10

// Comparator implements verify.BenchmarkComparator on top of a verify.Runner.
type Comparator struct {
	runner verify.Runner
}

var _ verify.BenchmarkComparator = (*Comparator)(nil)

// New returns a Comparator that executes everything through runner.
func New(runner verify.Runner) *Comparator {
	return &Comparator{runner: runner}
}

// rejection is a decision against the patch, carried as an error until Compare
// turns it into a report.
type rejection struct {
	reason verify.Reason
	detail string
}

func (r *rejection) Error() string { return string(r.reason) + ": " + r.detail }

func reject(reason verify.Reason, format string, args ...any) error {
	return &rejection{reason, fmt.Sprintf(format, args...)}
}

// Compare implements verify.BenchmarkComparator. When it returns an error, the
// report has ReasonInternal and must not be read as a decision on the patch.
func (c *Comparator) Compare(ctx context.Context, req verify.BenchmarkRequest) (verify.BenchmarkReport, error) {
	report, err := c.compare(ctx, req)
	var r *rejection
	switch {
	case errors.As(err, &r):
		report.Reason, report.Detail = r.reason, r.detail
		return report, nil
	case err != nil:
		report.Reason, report.Detail = verify.ReasonInternal, err.Error()
		return report, err
	}
	return report, nil
}

func (c *Comparator) compare(ctx context.Context, req verify.BenchmarkRequest) (verify.BenchmarkReport, error) {
	var none verify.BenchmarkReport
	pkg, err := validate(req)
	if err != nil {
		return none, err
	}
	s := &session{runner: c.runner, req: req, pkg: pkg}
	if err := s.prepare(ctx); err != nil {
		return none, err
	}
	first, err := s.measure(ctx)
	if err != nil {
		return none, err
	}
	report := s.judge(first)
	if report.Reason != verify.ReasonNoisy {
		return report, nil
	}
	// Noise is the only reason to measure again, and only once. The second
	// measurement stands alone: no sample of the first is used.
	discarded := &report
	second, err := s.measure(ctx)
	if err != nil {
		return verify.BenchmarkReport{Discarded: discarded}, err
	}
	report2 := s.judge(second)
	report2.Discarded = discarded
	return report2, nil
}

var iterations = regexp.MustCompile(`^[1-9][0-9]*x$`)

// validate returns the package as a relative path that starts with a dot.
func validate(req verify.BenchmarkRequest) (string, error) {
	cfg := req.Config
	fraction := func(v float64) bool { return v > 0 && v < 1 } // false for NaN
	switch {
	case cfg.Count < minCount:
		return "", fmt.Errorf("invalid benchmark configuration: %d samples, need at least %d", cfg.Count, minCount)
	case !fraction(cfg.Alpha):
		return "", fmt.Errorf("invalid benchmark configuration: alpha %v is not between 0 and 1", cfg.Alpha)
	case !fraction(cfg.MinGain):
		return "", fmt.Errorf("invalid benchmark configuration: minimum gain %v is not between 0 and 1", cfg.MinGain)
	case !(cfg.MaxNoise > 0) || math.IsInf(cfg.MaxNoise, 0):
		return "", fmt.Errorf("invalid benchmark configuration: maximum noise %v is not positive", cfg.MaxNoise)
	case !(cfg.ClearGain >= 1) || math.IsInf(cfg.ClearGain, 0):
		return "", fmt.Errorf("invalid benchmark configuration: clear gain %v is not at least 1", cfg.ClearGain)
	case cfg.Timeout <= 0:
		return "", fmt.Errorf("invalid benchmark configuration: timeout %v is not positive", cfg.Timeout)
	}
	if d, err := time.ParseDuration(cfg.BenchTime); (err != nil || d <= 0) && !iterations.MatchString(cfg.BenchTime) {
		return "", fmt.Errorf("invalid benchmark configuration: benchmark time %q", cfg.BenchTime)
	}
	if req.Function == "" {
		return "", errors.New("invalid benchmark request: no function")
	}
	pkg := path.Clean(req.Package)
	if req.Package == "" || !filepath.IsLocal(pkg) || strings.Contains(pkg, "...") {
		return "", fmt.Errorf("invalid benchmark request: package %q is not a directory of the module", req.Package)
	}
	if pkg != "." {
		pkg = "./" + pkg
	}
	return pkg, nil
}

// session is one comparison in progress.
type session struct {
	runner  verify.Runner
	req     verify.BenchmarkRequest
	pkg     string
	ref     reference
	targets map[string]bool
}

// prepare finds the benchmarks and the targets in the original version, then
// compiles the patched one.
func (s *session) prepare(ctx context.Context) error {
	src, err := readSource(s.req.Base, s.pkg)
	if err != nil {
		return err
	}
	if !src.hasTests {
		return reject(verify.ReasonNoBenchmark, "package %s has no test files", s.pkg)
	}
	if err := s.compileBase(ctx); err != nil {
		return err
	}
	if err := s.discover(ctx); err != nil {
		return err
	}
	if err := s.findTargets(ctx, src); err != nil {
		return err
	}
	exec, err := s.run(ctx, s.req.Candidate, s.compile(benchBinary))
	if err != nil {
		return err
	}
	if reason, detail := failure(exec, verify.ReasonBuildFailed); reason != "" {
		return reject(reason, "compiling the patched version: %s", detail)
	}
	return nil
}

func (s *session) compileBase(ctx context.Context) error {
	for _, cmd := range []verify.Command{
		s.compile(benchBinary),
		s.compile(coverBinary, "-cover", "-covermode=atomic"),
	} {
		exec, err := s.runBase(ctx, "compiling", cmd)
		if err != nil {
			return err
		}
		// Every test file may be excluded by build constraints.
		if strings.Contains(string(exec.Stdout)+string(exec.Stderr), "[no test files]") {
			return reject(verify.ReasonNoBenchmark, "package %s has no test files for this platform", s.pkg)
		}
	}
	return nil
}

// discover lists the benchmarks that report a result in the original version,
// subbenchmarks included, by running each for one iteration.
func (s *session) discover(ctx context.Context) error {
	exec, err := s.runBase(ctx, "listing the benchmarks of", s.binary(coverBinary, ".", "1x"))
	if err != nil {
		return err
	}
	out, err := parseOutput(exec.Stdout)
	if err != nil {
		return reject(verify.ReasonBaselineUnreliable, "listing the benchmarks of the original version: %v", err)
	}
	if len(out.names) == 0 {
		return reject(verify.ReasonNoBenchmark, "package %s has no benchmark", s.pkg)
	}
	suffix, err := out.commonSuffix()
	if err != nil {
		return reject(verify.ReasonBaselineUnreliable, "listing the benchmarks of the original version: %v", err)
	}
	s.ref = reference{suffix: suffix}
	for _, name := range out.names {
		s.ref.names = append(s.ref.names, strings.TrimSuffix(name, suffix))
	}
	return nil
}

// findTargets runs each benchmark alone, for one iteration, to see which ones
// execute the function.
func (s *session) findTargets(ctx context.Context, src source) error {
	idle, err := s.profile(ctx, "^$")
	if err != nil {
		return err
	}
	var importPath string
	for b := range idle {
		importPath = path.Dir(b.file)
		break
	}
	extents := src.find(s.req.Function, importPath)
	if extents == nil {
		return reject(verify.ReasonNoBenchmark, "%s is not declared in package %s", s.req.Function, importPath)
	}
	s.targets = map[string]bool{}
	for _, name := range s.ref.names {
		profile, err := s.profile(ctx, exactly(name))
		if err != nil {
			return err
		}
		if executed(extents, profile, idle) {
			s.targets[name] = true
		}
	}
	if len(s.targets) == 0 {
		return reject(verify.ReasonNoBenchmark, "none of the %d benchmarks of package %s executes %s", len(s.ref.names), s.pkg, s.req.Function)
	}
	return nil
}

// profile returns the coverage of the benchmarks that match pattern. The
// output directory is read-only here and each command has its own container,
// so the profile goes to the standard output, after the results.
func (s *session) profile(ctx context.Context, pattern string) (map[block]uint64, error) {
	cmd := s.binary(coverBinary, pattern, "1x")
	cmd.Args = append(cmd.Args, "-test.coverprofile=/dev/stdout")
	exec, err := s.runBase(ctx, "measuring the coverage of", cmd)
	if err != nil {
		return nil, err
	}
	profile, err := parseProfile(exec.Stdout)
	if err != nil {
		return nil, reject(verify.ReasonBaselineUnreliable, "measuring the coverage of the original version: %v", err)
	}
	return profile, nil
}

// exactly returns the -test.bench pattern that selects one benchmark. The
// testing package matches each part between slashes separately.
func exactly(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	return strings.Join(parts, "/")
}

// measure runs both versions Count times, one process per run. The original
// goes first in even rounds and the patched version in odd ones, so that drift
// of the machine does not favor either.
func (s *session) measure(ctx context.Context) ([]verify.Comparison, error) {
	s.ref.metrics = nil
	var base, candidate []output
	for round := range s.req.Config.Count {
		for turn := range 2 {
			if (round+turn)%2 == 0 {
				out, err := s.sampleBase(ctx)
				if err != nil {
					return nil, err
				}
				base = append(base, out)
			} else {
				out, err := s.sampleCandidate(ctx)
				if err != nil {
					return nil, err
				}
				candidate = append(candidate, out)
			}
		}
	}
	var comparisons []verify.Comparison
	for _, name := range s.ref.names {
		for _, m := range s.ref.metrics[name] {
			cmp, err := compareMetric(name, m, s.targets[name],
				collect(base, name+s.ref.suffix, m), collect(candidate, name+s.ref.suffix, m), s.req.Config.Alpha)
			if err != nil {
				return nil, err
			}
			comparisons = append(comparisons, cmp)
		}
	}
	return comparisons, nil
}

func collect(outputs []output, name string, m verify.Metric) []float64 {
	values := make([]float64, len(outputs))
	for i, out := range outputs {
		values[i] = out.results[name][m]
	}
	return values
}

func (s *session) sampleBase(ctx context.Context) (output, error) {
	exec, err := s.runBase(ctx, "measuring", s.binary(benchBinary, ".", s.req.Config.BenchTime))
	if err != nil {
		return output{}, err
	}
	out, err := parseOutput(exec.Stdout)
	if err == nil {
		err = s.ref.check(out)
	}
	if err != nil {
		return output{}, reject(verify.ReasonBaselineUnreliable, "measuring the original version: %v", err)
	}
	if s.ref.metrics == nil {
		s.ref.learnMetrics(out)
		if !s.targetReportsTime() {
			return output{}, reject(verify.ReasonNoBenchmark, "no benchmark that executes %s reports %s", s.req.Function, verify.MetricTime)
		}
	}
	return out, nil
}

// targetReportsTime is false when every target hides ns/op, which a benchmark
// can do with ReportMetric.
func (s *session) targetReportsTime() bool {
	for name := range s.targets {
		for _, m := range s.ref.metrics[name] {
			if m == verify.MetricTime {
				return true
			}
		}
	}
	return false
}

func (s *session) sampleCandidate(ctx context.Context) (output, error) {
	exec, err := s.run(ctx, s.req.Candidate, s.binary(benchBinary, ".", s.req.Config.BenchTime))
	if err != nil {
		return output{}, err
	}
	if reason, detail := failure(exec, verify.ReasonTestsFailed); reason != "" {
		return output{}, reject(reason, "measuring the patched version: %s", detail)
	}
	if exec.Truncated {
		return output{}, reject(verify.ReasonTestsMissing, "measuring the patched version: output cut at the size limit")
	}
	out, err := parseOutput(exec.Stdout)
	if err == nil {
		err = s.ref.check(out)
	}
	if err != nil {
		return output{}, reject(verify.ReasonTestsMissing, "measuring the patched version: %v", err)
	}
	return out, nil
}

func (s *session) judge(comparisons []verify.Comparison) verify.BenchmarkReport {
	report := verify.BenchmarkReport{Comparisons: comparisons}
	if found := verify.Noisy(comparisons, s.req.Config.MaxNoise, s.req.Config.ClearGain); len(found) > 0 {
		report.Reason = verify.ReasonNoisy
		report.Detail = fmt.Sprintf("spread above %.1f%%: %s", 100*s.req.Config.MaxNoise, strings.Join(found, ", "))
		return report
	}
	report.Reason, report.Detail = decide(comparisons, s.req.Config.MinGain)
	return report
}

// compile returns the command that builds the test binary of the package.
func (s *session) compile(binary string, flags ...string) verify.Command {
	args := append([]string{"go", "test", "-c", "-o", binary}, flags...)
	return verify.Command{
		Args:        append(args, s.pkg),
		Timeout:     s.req.Config.Timeout,
		WritableOut: true,
	}
}

// binary returns the command that runs benchmarks of a compiled test binary
// once. Like "go test", it runs in the directory of the package, where
// benchmarks look for testdata. Command has no field for it, hence env.
func (s *session) binary(binary, pattern, benchTime string) verify.Command {
	return verify.Command{
		Args: []string{
			"env", "-C", path.Join(verify.SourceMount, s.pkg), binary,
			"-test.run=^$",
			"-test.bench=" + pattern,
			"-test.benchtime=" + benchTime,
			"-test.benchmem=true",
			"-test.count=1",
			// Prints each name before the benchmark starts, so that what the
			// benchmark prints does not split its own result line.
			"-test.v=true",
		},
		Timeout: s.req.Config.Timeout,
	}
}

func (s *session) run(ctx context.Context, ws verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	if err := ctx.Err(); err != nil {
		return verify.Execution{}, fmt.Errorf("benchmark comparison interrupted: %w", err)
	}
	exec, err := s.runner.Run(ctx, ws, cmd)
	// An interrupted command can look like a timeout or a crash of the patch.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return verify.Execution{}, fmt.Errorf("benchmark comparison interrupted: %w", ctxErr)
	}
	if err != nil {
		return verify.Execution{}, fmt.Errorf("running %s: %w", strconv.Quote(strings.Join(cmd.Args, " ")), err)
	}
	return exec, nil
}

// runBase runs a command on the original version, where any failure means that
// there is nothing reliable to compare with.
func (s *session) runBase(ctx context.Context, action string, cmd verify.Command) (verify.Execution, error) {
	exec, err := s.run(ctx, s.req.Base, cmd)
	if err != nil {
		return verify.Execution{}, err
	}
	reason, detail := failure(exec, verify.ReasonBaselineUnreliable)
	if reason == "" && exec.Truncated {
		reason, detail = verify.ReasonBaselineUnreliable, "output cut at the size limit"
	}
	if reason != "" {
		return verify.Execution{}, reject(verify.ReasonBaselineUnreliable, "%s the original version: %s", action, detail)
	}
	return exec, nil
}

// failure says why a command failed, with exit as the reason for a non-zero
// exit code. The reason is empty when it did not fail.
func failure(exec verify.Execution, exit verify.Reason) (verify.Reason, string) {
	switch {
	case exec.OOMKilled:
		return verify.ReasonResourceLimit, "out of memory"
	case exec.TimedOut:
		return verify.ReasonTimeout, fmt.Sprintf("timed out after %v", exec.Duration)
	case exec.ExitCode != 0:
		return exit, fmt.Sprintf("exit code %d: %s", exec.ExitCode, tail(exec))
	}
	return "", ""
}

// tail returns the end of what a failed command printed.
func tail(exec verify.Execution) string {
	const limit = 1000
	text := strings.TrimSpace(string(exec.Stderr))
	if text == "" {
		text = strings.TrimSpace(string(exec.Stdout))
	}
	if len(text) > limit {
		text = "..." + text[len(text)-limit:]
	}
	return strings.ToValidUTF8(text, "?")
}
