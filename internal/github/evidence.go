package github

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

var (
	commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	namePattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

// requiredSteps are the steps behind an acceptance, in order. Mutation may come
// after them and proves nothing.
var requiredSteps = []verify.StepName{
	verify.StepPrepare, verify.StepScope, verify.StepBaseline, verify.StepBuild,
	verify.StepVet, verify.StepTest, verify.StepBenchmark,
}

// check validates a publication and returns the files of its patch, with paths
// relative to the module.
func check(p Publication) ([]diff.File, error) {
	for _, name := range []string{p.Owner, p.Repo} {
		if !namePattern.MatchString(name) || name == "." || name == ".." {
			return nil, fmt.Errorf("invalid repository name %.100q", name)
		}
	}
	if !fs.ValidPath(p.Base) || p.Base == "." {
		return nil, fmt.Errorf("invalid base branch %.100q", p.Base)
	}
	if !fs.ValidPath(p.ModuleDir) {
		return nil, fmt.Errorf("invalid module directory %.100q", p.ModuleDir)
	}
	if err := proven(p.Result); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotAccepted, err)
	}
	files, err := diff.Parse(p.Result.Patch.Diff)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotAccepted, err)
	}
	for _, f := range files {
		// The scope check already guarantees this. It is repeated because this
		// process is the one with write access.
		lower := strings.ToLower(f.Path)
		if f.Kind != diff.Modify || !fs.ValidPath(f.Path) || strings.Contains(f.Path, `\`) ||
			path.Ext(f.Path) != ".go" || strings.HasSuffix(lower, "_test.go") {
			return nil, fmt.Errorf("%w: %s of %.200q is not an edit of production code", ErrNotAccepted, f.Kind, f.Path)
		}
	}
	return files, nil
}

// proven checks the evidence behind an acceptance without trusting the verdict.
func proven(r verify.Result) error {
	if !r.Accepted || r.Reason != verify.ReasonAccepted {
		return fmt.Errorf("the verdict is %.100q", r.Reason)
	}
	steps := r.Steps
	if n := len(steps); n > 0 && steps[n-1].Name == verify.StepMutation {
		steps = steps[:n-1]
	}
	if len(steps) != len(requiredSteps) {
		return fmt.Errorf("it has %d steps, an acceptance needs %d", len(steps), len(requiredSteps))
	}
	for i, s := range steps {
		if s.Name != requiredSteps[i] || !s.Passed {
			return fmt.Errorf("step %d must be %s and pass", i+1, requiredSteps[i])
		}
	}
	env := r.Environment
	if !commitPattern.MatchString(env.Commit) {
		return errors.New("the measured commit is not a full hash")
	}
	if env.GoVersion == "" || env.OS == "" || env.Arch == "" || env.Image == "" {
		return errors.New("the environment of the measurement is incomplete")
	}
	f := r.Patch.Finding
	if f.Rule == "" || f.Function == "" || f.Fingerprint != finding.Fingerprint(f) {
		return errors.New("the finding is incomplete or its fingerprint does not match it")
	}
	if a := r.Patch.Author; a != verify.AuthorAI && a != verify.AuthorFixed {
		return errors.New("the author of the patch is unknown")
	}
	if r.Benchmark == nil || r.Benchmark.Reason != verify.ReasonAccepted {
		return errors.New("there is no accepted benchmark")
	}
	return provenGain(r.Benchmark.Comparisons)
}

// provenGain requires the published limits, even if the gate ran with weaker
// ones.
func provenGain(comparisons []verify.Comparison) error {
	limits := verify.DefaultBenchmarkConfig()
	gain := false
	for _, c := range comparisons {
		if err := consistent(c, limits); err != nil {
			return fmt.Errorf("benchmark %.100q, %.20q: %w", c.Benchmark, c.Metric, err)
		}
		if c.Significant && c.Delta > 0 {
			return fmt.Errorf("benchmark %.100q got worse in %.20q", c.Benchmark, c.Metric)
		}
		if c.Target && c.Metric == verify.MetricTime && c.Significant && -c.Delta >= limits.MinGain {
			gain = true
		}
	}
	if !gain {
		return errors.New("no benchmark of the function has a proven gain in time")
	}
	if found := verify.Noisy(comparisons, limits.MaxNoise, limits.ClearGain); len(found) > 0 {
		return fmt.Errorf("too much noise in %.200q", found[0])
	}
	return nil
}

// consistent checks that the summary of a comparison follows from its samples.
// The p-value is not computed again.
func consistent(c verify.Comparison, limits verify.BenchmarkConfig) error {
	if len(c.Base) < limits.Count || len(c.Candidate) < limits.Count {
		return fmt.Errorf("it needs %d samples of each version", limits.Count)
	}
	for _, v := range slices.Concat(c.Base, c.Candidate) {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return errors.New("a sample is not a valid number")
		}
	}
	base, candidate := median(c.Base), median(c.Candidate)
	delta := 0.0
	switch base {
	case candidate:
	case 0:
		delta = 1
	default:
		delta = (candidate - base) / base
	}
	if !near(base, c.BaseMedian) || !near(candidate, c.CandidateMedian) || !near(delta, c.Delta) {
		return errors.New("the summary does not match the samples")
	}
	// Written so that NaN fails.
	if !(c.P >= 0 && c.P <= 1) || c.Significant != (c.P < limits.Alpha) {
		return errors.New("the significance does not match the p-value")
	}
	return nil
}

func median(samples []float64) float64 {
	s := slices.Sorted(slices.Values(samples))
	mid := len(s) / 2
	if len(s)%2 == 1 {
		return s[mid]
	}
	return s[mid-1] + (s[mid]-s[mid-1])/2
}

func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(1, math.Abs(a))
}
