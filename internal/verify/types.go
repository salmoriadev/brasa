// Package verify decides whether a patch may become a pull request. A patch is
// accepted only when every step passes; any doubt is a rejection.
package verify

import (
	"context"
	"io/fs"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
)

// Author says who wrote a patch.
type Author string

// Patch authors.
const (
	AuthorFixed Author = "fixed"
	AuthorAI    Author = "ai"
)

// Patch is an untrusted proposal to fix one finding.
type Patch struct {
	// Diff is a unified diff with paths relative to the module root and the
	// usual a/ and b/ prefixes.
	Diff    string          `json:"diff"`
	Finding finding.Finding `json:"finding"`
	Author  Author          `json:"author"`
}

// Reason is a fixed code, so that rejections can be counted. Values never
// change meaning once published.
type Reason string

// Reasons, in the order the gate can produce them.
const (
	ReasonAccepted Reason = "accepted"

	ReasonPatchInvalid       Reason = "patch_invalid"
	ReasonForbiddenFile      Reason = "scope_forbidden_file"
	ReasonUnrelatedFile      Reason = "scope_unrelated_file"
	ReasonForbiddenDirective Reason = "scope_forbidden_directive"
	ReasonForbiddenImport    Reason = "scope_forbidden_import"
	ReasonTooLarge           Reason = "scope_too_large"

	ReasonBaselineUnreliable Reason = "baseline_unreliable"
	ReasonBuildFailed        Reason = "build_failed"
	ReasonVetFailed          Reason = "vet_failed"
	ReasonTestsFailed        Reason = "tests_failed"
	// ReasonTestsMissing: a test or benchmark that ran in the original version
	// did not report a result in the patched one, even with exit code 0.
	ReasonTestsMissing Reason = "tests_missing"

	ReasonNoBenchmark   Reason = "no_benchmark"
	ReasonNoisy         Reason = "benchmark_noisy"
	ReasonNoGain        Reason = "no_significant_gain"
	ReasonGainTooSmall  Reason = "gain_below_minimum"
	ReasonSlower        Reason = "slower"
	ReasonWorseTradeOff Reason = "worse_trade_off"

	ReasonTimeout       Reason = "timeout"
	ReasonResourceLimit Reason = "resource_limit"
	// ReasonInternal is a failure of the verifier itself. It is still a
	// rejection.
	ReasonInternal Reason = "internal_error"
)

// StepName names a step of the gate.
type StepName string

// Steps, in execution order. Mutation never rejects a patch for now.
const (
	StepPrepare   StepName = "prepare"
	StepScope     StepName = "scope"
	StepBaseline  StepName = "baseline"
	StepBuild     StepName = "build"
	StepVet       StepName = "vet"
	StepTest      StepName = "test"
	StepBenchmark StepName = "benchmark"
	StepMutation  StepName = "mutation"
)

// Step records one executed step.
type Step struct {
	Name     StepName      `json:"name"`
	Passed   bool          `json:"passed"`
	Reason   Reason        `json:"reason,omitempty"`
	Detail   string        `json:"detail,omitempty"`
	Commands [][]string    `json:"commands,omitempty"`
	Duration time.Duration `json:"duration_ns"`
}

// Environment is what is needed to interpret and repeat a measurement.
type Environment struct {
	Commit    string  `json:"commit"`
	GoVersion string  `json:"go_version"`
	OS        string  `json:"os"`
	Arch      string  `json:"arch"`
	Kernel    string  `json:"kernel,omitempty"`
	CPU       string  `json:"cpu,omitempty"`
	Image     string  `json:"image"`
	Tags      string  `json:"tags,omitempty"`
	CPUSet    string  `json:"cpuset,omitempty"`
	CPUs      float64 `json:"cpus"`
	MemoryMB  int64   `json:"memory_mb"`
}

// TestPackages records the common go test arguments and the rest of ./...
type TestPackages struct {
	Tested        []string `json:"tested"`
	Excluded      []string `json:"excluded"`
	ExcludedCount int      `json:"excluded_count"`
}

// Result is the verdict of the gate.
type Result struct {
	Packages    *TestPackages    `json:"test_packages,omitempty"`
	Accepted    bool             `json:"accepted"`
	Reason      Reason           `json:"reason"`
	Detail      string           `json:"detail,omitempty"`
	Patch       Patch            `json:"patch"`
	Steps       []Step           `json:"steps"`
	Benchmark   *BenchmarkReport `json:"benchmark,omitempty"`
	Mutation    *MutationReport  `json:"mutation,omitempty"`
	Environment Environment      `json:"environment"`
	StartedAt   time.Time        `json:"started_at"`
}

// ScopeDecision is the answer of a ScopeChecker.
type ScopeDecision struct {
	Allowed bool
	// Reason is ReasonAccepted when Allowed.
	Reason Reason
	Detail string
	// Changed maps each changed file to its changed lines in the new version.
	Changed map[string][]int
}

// ScopeChecker judges a patch by its text alone, before anything runs.
type ScopeChecker interface {
	// Check receives the original module root as base.
	Check(patch Patch, base fs.FS) ScopeDecision
}

// Source points to the code to verify.
type Source struct {
	// RepoDir is a local git repository.
	RepoDir string
	// Commit is a full commit hash.
	Commit string
	// ModuleDir is the module root relative to RepoDir, "." for the root.
	ModuleDir string
}

// Workspace is a prepared copy of one version of the code. The original and
// the patched versions never share a workspace.
type Workspace struct {
	ID string
	// Dir is the module root on the host.
	Dir string
	// OutDir is on the host and visible to commands as OutMount.
	OutDir string
	// ModCacheDir holds the downloaded dependencies, read-only in Run.
	ModCacheDir string
	Commit      string
}

// Paths inside the container.
const (
	SourceMount = "/src"
	OutMount    = "/out"
)

// Command is one process to run in isolation, with SourceMount as the working
// directory.
type Command struct {
	Args []string
	// Env has KEY=VALUE entries added to a minimal environment. The host
	// environment is never inherited.
	Env     []string
	Timeout time.Duration
	// WritableOut lets the command write to OutMount. Use it only to compile:
	// commands that execute patched code get it read-only.
	WritableOut bool
}

// Execution is what happened to a Command. A non-zero ExitCode is not a Go
// error: errors mean the sandbox itself failed.
type Execution struct {
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	Duration  time.Duration
	TimedOut  bool
	OOMKilled bool
	// Truncated says the output passed the size limit and was cut.
	Truncated bool
}

// Runner executes commands in isolation: a new container per call, no network,
// no secrets, limited resources.
type Runner interface {
	Run(ctx context.Context, ws Workspace, cmd Command) (Execution, error)
}

// Sandbox prepares workspaces and runs commands in them.
type Sandbox interface {
	Runner
	// Prepare checks out the exact commit and downloads its dependencies. It
	// may use the network and never sees a patch.
	Prepare(ctx context.Context, src Source) (Workspace, error)
	// Derive copies a prepared workspace and applies the patch to the copy. A
	// diff that does not apply returns an error matching ErrPatchInvalid.
	Derive(ctx context.Context, base Workspace, patch Patch) (Workspace, error)
	// Cleanup removes what the sandbox created for ws.
	Cleanup(ws Workspace) error
	Environment(ctx context.Context) (Environment, error)
}

// BenchmarkConfig holds the acceptance limits. They are fixed before measuring.
type BenchmarkConfig struct {
	// Count is the number of samples per version, at least 10.
	Count     int
	BenchTime string
	// Alpha is the significance level; MinGain is a fraction (0.05 is 5%).
	Alpha   float64
	MinGain float64
	// MaxNoise is the largest accepted relative spread of the samples of one
	// version. Above it, the whole measurement is redone once.
	MaxNoise float64
	// ClearGain excuses a benchmark above MaxNoise when all its patched samples
	// are faster than all the original ones, and the gain is at least this many
	// times the larger spread.
	ClearGain float64
	Timeout   time.Duration
}

// DefaultBenchmarkConfig returns the limits of docs/especificacao.md. MaxNoise
// comes from a simulation (docs/decisoes.md), chosen before any real measurement.
// ClearGain was added after the measurement of 2026-12-27 and before the next.
func DefaultBenchmarkConfig() BenchmarkConfig {
	return BenchmarkConfig{
		Count:     10,
		BenchTime: "200ms",
		Alpha:     0.05,
		MinGain:   0.05,
		MaxNoise:  0.05,
		ClearGain: 5,
		Timeout:   10 * time.Minute,
	}
}

// Metric is a benchmark unit as printed by the testing package.
type Metric string

// Metrics the gate compares. Lower is better for all of them.
const (
	MetricTime   Metric = "ns/op"
	MetricBytes  Metric = "B/op"
	MetricAllocs Metric = "allocs/op"
)

// Comparison compares one metric of one benchmark.
type Comparison struct {
	Benchmark string `json:"benchmark"`
	Metric    Metric `json:"metric"`
	// Target says the benchmark covers the function of the finding.
	Target          bool      `json:"target"`
	Base            []float64 `json:"base"`
	Candidate       []float64 `json:"candidate"`
	BaseMedian      float64   `json:"base_median"`
	CandidateMedian float64   `json:"candidate_median"`
	// Delta is (candidate-base)/base: negative is an improvement. It is 0
	// when both medians are 0. When only the base is 0, it is 1 by
	// convention, since a ratio does not exist.
	Delta float64 `json:"delta"`
	// P is the p-value of the Mann-Whitney U test, as in benchstat.
	P           float64 `json:"p"`
	Significant bool    `json:"significant"`
}

// BenchmarkReport is the evidence behind a benchmark decision.
type BenchmarkReport struct {
	// Uncertain lists off-target times that need review, even after acceptance.
	Uncertain []string `json:"uncertain,omitempty"`
	// Reason is ReasonAccepted when the gain is proven.
	Reason      Reason       `json:"reason"`
	Detail      string       `json:"detail,omitempty"`
	Comparisons []Comparison `json:"comparisons"`
	// Discarded is the first measurement, kept when noise forced a second one.
	Discarded *BenchmarkReport `json:"discarded,omitempty"`
}

// BenchmarkRequest describes one comparison.
type BenchmarkRequest struct {
	Base      Workspace
	Candidate Workspace
	// Package is the package directory relative to the module root, such as
	// "./internal/route".
	Package string
	// Function is the normalized function name of the finding.
	Function string
	Config   BenchmarkConfig
}

// BenchmarkComparator finds the existing benchmarks that cover the function,
// runs both versions interleaved and decides. Rejections come in the report;
// errors mean the comparison itself failed.
type BenchmarkComparator interface {
	Compare(ctx context.Context, req BenchmarkRequest) (BenchmarkReport, error)
}

// MutationReport measures how well the tests check the changed lines.
type MutationReport struct {
	// Available is false when no mutation could be generated or run.
	Available bool     `json:"available"`
	Detail    string   `json:"detail,omitempty"`
	Total     int      `json:"total"`
	Killed    int      `json:"killed"`
	Survivors []Mutant `json:"survivors,omitempty"`
}

// Mutant is a change that the tests did not detect.
type Mutant struct {
	File        string `json:"file"`
	Line        int    `json:"line"`
	Description string `json:"description"`
}

// MutationTester mutates only the changed lines of the patched workspace.
type MutationTester interface {
	Test(ctx context.Context, patched Workspace, changed map[string][]int) (MutationReport, error)
}
