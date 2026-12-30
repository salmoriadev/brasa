package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/bench"
	"github.com/salmoriadev/brasa/internal/verify/mutation"
	"github.com/salmoriadev/brasa/internal/verify/sandbox"
	"github.com/salmoriadev/brasa/internal/verify/scope"
)

const verifyUsage = `usage: brasa verify -patch FILE -finding FILE -author fixed|ai -workdir DIR [flags]
       brasa verify -aa N -finding FILE -workdir DIR [flags]

Decides whether a patch is a proven improvement. The exit code is 0 only for an
accepted patch, 3 for a rejected one, 1 when the verifier failed and 2 for a
wrong command line.

With -aa, compares the original version with an identical copy N times, to
measure how often the benchmark step is wrong. There is no patch to accept, so
a complete measurement exits with 3.

`

// maxInputBytes limits the patch and finding files.
const maxInputBytes = 1 << 20

type verifyOptions struct {
	source           verify.Source
	patch            verify.Patch
	workDir          string
	cpuSet           string
	memoryMB         int64
	tags             string
	config           verify.PipelineConfig
	aa               int
	format, output   string
	containersPrefix string // empty for the default
}

func runVerify(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return verifyCommand(ctx, args, stdout, stderr, newPipeline)
}

// newPipeline connects the real parts of the gate. All of them must run commands
// through the same recorder.
func newPipeline(o verifyOptions) (*verify.Pipeline, error) {
	docker, err := sandbox.New(sandbox.Config{WorkDir: o.workDir, CPUSet: o.cpuSet, Tags: o.tags, MemoryMB: o.memoryMB, TmpMB: o.memoryMB / 2, NamePrefix: o.containersPrefix})
	if err != nil {
		return nil, err
	}
	recorder := verify.NewRecorder(docker)
	return &verify.Pipeline{
		Sandbox:   recorder,
		Scope:     scope.Checker{},
		Benchmark: bench.New(recorder),
		Mutation:  mutation.New(recorder, mutation.Config{}),
		Config:    o.config,
	}, nil
}

func verifyCommand(ctx context.Context, args []string, stdout, stderr io.Writer, build func(verifyOptions) (*verify.Pipeline, error)) error {
	// main handles Ctrl-C. These would also leave containers behind.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	o, err := parseVerify(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return safeForTerminal(err)
	}
	if o.source.Commit, err = resolveCommit(ctx, o.source, stderr); err != nil {
		return safeForTerminal(err)
	}
	p, err := build(o)
	if err != nil {
		return safeForTerminal(err)
	}
	// Opened before the work, which takes a while, and emptied: an old result
	// must not be taken for the one of this run.
	var file *os.File
	if o.output != "" {
		if file, err = os.Create(o.output); err != nil {
			return safeForTerminal(err)
		}
	}
	start := time.Now()
	p.Progress = func(step verify.StepName) {
		_, _ = fmt.Fprintf(stderr, "%6.1fs  %s\n", time.Since(start).Seconds(), step)
	}

	var result any
	var summary string
	var verdict error
	if o.aa > 0 {
		var res verify.AAResult
		res, err = p.MeasureAA(ctx, o.source, o.patch.Finding, o.aa)
		result, summary = res, summarizeAA(res)
		verdict = fmt.Errorf("%w: an A/A measurement has no patch to accept", errRejected)
	} else {
		var res verify.Result
		res, err = p.Verify(ctx, o.source, o.patch)
		result, summary = res, summarize(res)
		if !res.Accepted {
			verdict = fmt.Errorf("%w: %s", errRejected, res.Reason)
		}
	}
	writeErr := write(o.format, result, summary, stdout, file)
	if err = errors.Join(err, writeErr); err != nil {
		return safeForTerminal(err)
	}
	return verdict
}

func usageError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, args...))
}

func parseVerify(args []string, stdout io.Writer) (verifyOptions, error) {
	o := verifyOptions{config: verify.PipelineConfig{Benchmark: verify.DefaultBenchmarkConfig()}}
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	patchFile := fs.String("patch", "", "unified diff `file`, with paths relative to the module")
	author := fs.String("author", "", "who wrote the patch, `fixed or ai`")
	fs.IntVar(&o.aa, "aa", 0, "compare the original with itself `N` times, without a patch")
	findingFile := gateFlags(fs, &o)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, verifyUsage)
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return o, err
		}
		return o, usageError("%v", err)
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if err := checkGateFlags(fs, o, *findingFile); err != nil {
		return o, err
	}
	switch {
	case given["aa"] && o.aa < 1:
		return o, usageError("-aa must be at least 1")
	case given["aa"] && (given["patch"] || given["author"]):
		return o, usageError("-aa does not take a patch")
	case !given["aa"] && *patchFile == "":
		return o, usageError("-patch is required")
	case !given["aa"] && *author != string(verify.AuthorFixed) && *author != string(verify.AuthorAI):
		return o, usageError("-author must be fixed or ai")
	}

	var err error
	if o.patch.Finding, err = readFinding(*findingFile); err != nil {
		return o, err
	}
	if o.aa == 0 {
		var text []byte
		if text, err = readInput(*patchFile); err != nil {
			return o, err
		}
		o.patch.Diff, o.patch.Author = string(text), verify.Author(*author)
	}
	return o, nil
}

// gateFlags adds the flags of every command that runs the gate. It returns the
// name of the file with the finding.
func gateFlags(fs *flag.FlagSet, o *verifyOptions) *string {
	fs.StringVar(&o.source.RepoDir, "repo", ".", "local git `repository`")
	fs.StringVar(&o.source.Commit, "commit", "HEAD", "`revision` to use; uncommitted changes are never used")
	fs.StringVar(&o.source.ModuleDir, "module", ".", "module `directory`, relative to the root of the repository")
	fs.StringVar(&o.workDir, "workdir", "", "`directory` for temporary files, visible to the Docker daemon at the same path")
	fs.StringVar(&o.cpuSet, "cpuset", "0-1", "`CPUs` of the containers")
	fs.StringVar(&o.tags, "tags", "", "build `tags` of the module, separated by commas")
	fs.Int64Var(&o.memoryMB, "memory", 2048, "memory limit of the containers, in `MB`; half of it can hold temporary files")
	fs.IntVar(&o.config.Benchmark.Count, "count", o.config.Benchmark.Count, "benchmark `samples` of each version, at least 10")
	fs.StringVar(&o.config.Benchmark.BenchTime, "benchtime", o.config.Benchmark.BenchTime, "`time` or iterations (as in 100x) of each sample")
	fs.DurationVar(&o.config.TestTimeout, "test-timeout", 10*time.Minute, "limit for one run of the selected tests")
	fs.StringVar(&o.format, "format", "text", "output format, `text or json`")
	fs.StringVar(&o.output, "output", "", "write the output to this `file`, and the text summary to the standard output")
	return fs.String("finding", "", "JSON `file` with the finding to fix")
}

func checkGateFlags(fs *flag.FlagSet, o verifyOptions, findingFile string) error {
	benchTime, benchTimeErr := time.ParseDuration(o.config.Benchmark.BenchTime)
	switch {
	case fs.NArg() > 0:
		return usageError("unexpected argument %q", fs.Arg(0))
	case findingFile == "":
		return usageError("-finding is required")
	case o.workDir == "":
		return usageError("-workdir is required")
	case o.memoryMB < 1024:
		return usageError("-memory must be at least 1024")
	case o.config.Benchmark.Count < 10:
		return usageError("-count must be at least 10")
	case !strings.HasSuffix(o.config.Benchmark.BenchTime, "x") && (benchTimeErr != nil || benchTime <= 0):
		return usageError("-benchtime %q is not a time", o.config.Benchmark.BenchTime)
	case o.config.TestTimeout <= 0:
		return usageError("-test-timeout must be positive")
	case o.format != "text" && o.format != "json":
		return usageError("-format must be text or json")
	}
	return nil
}

func readFinding(name string) (finding.Finding, error) {
	text, err := readInput(name)
	if err != nil {
		return finding.Finding{}, err
	}
	f, err := decodeFinding(text)
	if err != nil {
		return f, usageError("%s is not a finding: %v", name, err)
	}
	return f, nil
}

func readInput(name string) ([]byte, error) {
	f, err := os.Open(name) //nolint:gosec // the user chose the file
	if err != nil {
		return nil, usageError("%v", err)
	}
	defer func() { _ = f.Close() }()
	text, err := io.ReadAll(io.LimitReader(f, maxInputBytes+1))
	if err != nil {
		return nil, usageError("%v", err)
	}
	if len(text) > maxInputBytes {
		return nil, usageError("%s has more than %d bytes", name, maxInputBytes)
	}
	return text, nil
}

func decodeFinding(text []byte) (finding.Finding, error) {
	var f finding.Finding
	d := json.NewDecoder(bytes.NewReader(text))
	d.DisallowUnknownFields() // a misspelled field would be silently empty
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return f, errors.New("there is something after the finding")
	}
	if f.Rule == "" || f.Function == "" {
		return f, errors.New("it needs a rule and a function")
	}
	return f, nil
}

// resolveCommit returns the full hash of the revision.
func resolveCommit(ctx context.Context, src verify.Source, stderr io.Writer) (string, error) {
	hash, err := git(ctx, src.RepoDir, "rev-parse", "--verify", "--end-of-options", src.Commit+"^{commit}")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(hash)
	switch status, err := git(ctx, src.RepoDir, "status", "--porcelain"); {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		_, _ = fmt.Fprintf(stderr, "note: cannot tell whether there are uncommitted changes: %v\n", safeForTerminal(err))
	case status != "":
		_, _ = fmt.Fprintf(stderr, "note: the working tree has uncommitted changes, which are ignored; verifying commit %s\n", commit)
	}
	return commit, nil
}

func git(ctx context.Context, repo string, args ...string) (string, error) {
	args = append([]string{"-C", repo, "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // arguments are a list, there is no shell
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[4], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// write prints the result to the file, or to stdout when there is none. file is
// always closed.
func write(format string, result any, summary string, stdout io.Writer, file *os.File) error {
	text := []byte(summary)
	if format == "json" {
		var err error
		if text, err = json.MarshalIndent(result, "", "  "); err != nil {
			if file != nil {
				err = errors.Join(err, file.Close())
			}
			return err
		}
		text = append(escapeJSON(text), '\n')
	}
	if file == nil {
		_, err := stdout.Write(text)
		return err
	}
	_, err := file.Write(text)
	_, summaryErr := io.WriteString(stdout, summary)
	return errors.Join(err, file.Close(), summaryErr)
}

// escapeJSON escapes what encoding/json leaves as it is and a terminal could
// obey: DEL, C1 controls and characters that change the direction of the text.
// They can only be inside strings, where the escape means the same.
func escapeJSON(text []byte) []byte {
	var b bytes.Buffer
	for _, r := range string(text) {
		if r == '\n' || unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			_, _ = fmt.Fprintf(&b, `\u%04x`, unit)
		}
	}
	return b.Bytes()
}

// clean makes text from the patch safe for a terminal. Names and messages come
// from code that nobody has read yet.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || unicode.IsPrint(r):
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		default:
			_, _ = fmt.Fprintf(&b, "<%U>", r)
		}
	}
	return b.String()
}

// oneLine also keeps the text from starting a line of its own.
func oneLine(s string) string { return clean(strings.ReplaceAll(s, "\n", " ")) }

// quote marks each line, so that none can pass for a line of the summary.
func quote(s string) string {
	var b strings.Builder
	for line := range strings.Lines(clean(s)) {
		b.WriteString("  | " + strings.TrimSuffix(line, "\n") + "\n")
	}
	return b.String()
}

// safeError prints without control characters and keeps the identity.
type safeError struct{ err error }

func (e safeError) Error() string { return clean(e.err.Error()) }
func (e safeError) Unwrap() error { return e.err }

func safeForTerminal(err error) error { return safeError{err} }

func summarize(res verify.Result) string {
	var b strings.Builder
	verdict := "REJECTED"
	switch {
	case res.Accepted:
		verdict = "ACCEPTED"
	case res.Reason == verify.ReasonInternal:
		verdict = "NOT DECIDED, the verifier failed"
	}
	_, _ = fmt.Fprintf(&b, "%s: %s\n%s\n", verdict, oneLine(string(res.Reason)), quote(res.Detail))
	header(&b, res.Patch.Finding, res.Environment)
	b.WriteString("\n")
	table(&b, func(w io.Writer) {
		for _, s := range res.Steps {
			state := "ok"
			if !s.Passed {
				state = "failed: " + oneLine(string(s.Reason))
			}
			_, _ = fmt.Fprintf(w, "%s\t%.1fs\t%s\n", s.Name, s.Duration.Seconds(), state)
		}
	})
	if p := res.Packages; p != nil {
		b.WriteString("\nRace test selection (including packages without test files)\n")
		write := func(label string, names []string) {
			fmt.Fprintf(&b, "%s (%d)", label, len(names))
			for _, name := range names[:min(len(names), 10)] {
				fmt.Fprintf(&b, " %.200s", oneLine(name))
			}
			if more := len(names) - 10; more > 0 {
				fmt.Fprintf(&b, " and %d more", more)
			}
			b.WriteString("\n")
		}
		write("Tested", p.Tested)
		write("Excluded", p.Excluded)
	}
	if res.Benchmark != nil {
		comparisons(&b, res.Benchmark.Comparisons)
		if res.Benchmark.Discarded != nil {
			b.WriteString("\nThe first measurement was too noisy and was discarded.\n")
		}
	}
	if m := res.Mutation; m != nil {
		if m.Available {
			_, _ = fmt.Fprintf(&b, "\nMutation (changed package only, warning): the tests detected %d of %d changes to the patched lines. %s\n", m.Killed, m.Total, oneLine(m.Detail))
			for _, s := range m.Survivors {
				_, _ = fmt.Fprintf(&b, "  not detected: %s:%d %s\n", oneLine(s.File), s.Line, oneLine(s.Description))
			}
		} else {
			_, _ = fmt.Fprintf(&b, "\nMutation: not available. %s\n", oneLine(m.Detail))
		}
	}
	return b.String()
}

func summarizeAA(res verify.AAResult) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "A/A measurement: the original version against itself, no patch.\n%d of %d runs finished, %d with a false gain.\n\n",
		len(res.Runs), res.Requested, res.FalseGains)
	header(&b, res.Finding, res.Environment)
	b.WriteString("\n")
	table(&b, func(w io.Writer) {
		for i, run := range res.Runs {
			again := ""
			if run.Discarded != nil {
				again = "measured twice"
			}
			_, _ = fmt.Fprintf(w, "run %d\t%.1fs\t%s\t%s\n", i+1, run.Duration.Seconds(), run.Outcome, again)
		}
	})
	return b.String()
}

func header(w io.Writer, f finding.Finding, env verify.Environment) {
	_, _ = fmt.Fprintf(w, "finding  %s in %s\ncommit   %s\n", oneLine(string(f.Rule)), oneLine(f.Function), env.Commit)
	if env.GoVersion != "" {
		_, _ = fmt.Fprintf(w, "machine  %s %s/%s, %s, CPUs %s, %d MB\n",
			oneLine(env.GoVersion), oneLine(env.OS), oneLine(env.Arch), oneLine(env.CPU), oneLine(env.CPUSet), env.MemoryMB)
	}
	if env.Tags != "" {
		_, _ = fmt.Fprintf(w, "tags     %s\n", oneLine(env.Tags))
	}
}

func comparisons(b *strings.Builder, list []verify.Comparison) {
	if len(list) == 0 {
		return
	}
	b.WriteString("\n")
	table(b, func(w io.Writer) {
		_, _ = fmt.Fprintln(w, "benchmark\tmetric\toriginal\tpatched\tdelta\tp")
		for _, c := range list {
			name := oneLine(c.Benchmark)
			if c.Target {
				name += " *"
			}
			delta := "~" // as in benchstat
			if c.Significant {
				delta = fmt.Sprintf("%+.2f%%", 100*c.Delta)
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%.2g\n", name, oneLine(string(c.Metric)), number(c.BaseMedian), number(c.CandidateMedian), delta, c.P)
		}
	})
	b.WriteString("* executes the function of the finding; ~ no significant difference\n")
}

// number avoids the exponent that %g uses for large values.
func number(v float64) string {
	if v >= 1000 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.4g", v)
}

func table(b *strings.Builder, rows func(io.Writer)) {
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	rows(w)
	_ = w.Flush() // a strings.Builder never fails
}
