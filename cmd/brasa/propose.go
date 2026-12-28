package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/propose"
	"github.com/salmoriadev/brasa/internal/verify"
)

const proposeUsage = `usage: brasa propose -author fixed|ai -finding FILE -workdir DIR [flags]

Writes a patch for a finding and sends it through the same gate as "brasa
verify". The exit code is 0 only for an accepted patch, 3 when there is no
accepted patch, 1 for a failure and 2 for a wrong command line. Nothing is
published: "brasa publish" does that, from the JSON output of this command.

With -author ai, the function to fix goes to the Gemini API. On the free tier,
Google may use it to improve products and people may read it: never send private
code. The key comes from GEMINI_API_KEY.

`

// geminiKeyVariable has the key of the Gemini API.
const geminiKeyVariable = "GEMINI_API_KEY"

type proposeOptions struct {
	verifyOptions
	author verify.Author
	gemini propose.GeminiConfig // without the key
}

// proposalReport is the JSON output. It exists also without a patch, so that
// failed proposals and their cost can be counted.
type proposalReport struct {
	Author  verify.Author   `json:"author"`
	Finding finding.Finding `json:"finding"`
	Commit  string          `json:"commit"`
	// Outcome is the reason of the gate, or why there is nothing to verify.
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
	// ProposalDuration is the time spent writing the patch.
	ProposalDuration time.Duration `json:"proposal_duration_ns"`
	Usage            propose.Usage `json:"usage"`
	// Result is missing when no patch was written.
	Result *verify.Result `json:"result,omitempty"`
}

// noPatch names the ways a proposer can fail.
var noPatch = []struct {
	err     error
	outcome string
	// answered says that the proposer worked and has no patch, which is a result
	// and not a failure.
	answered bool
}{
	{propose.ErrUnsupported, "proposal_unsupported", true},
	{propose.ErrRefused, "proposal_refused", true},
	{propose.ErrInvalidAnswer, "proposal_invalid_answer", true},
	{propose.ErrBudget, "proposal_budget", false},
	{propose.ErrUnavailable, "proposal_unavailable", false},
}

func runPropose(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return proposeCommand(ctx, args, stdout, stderr, newProposer, newPipeline)
}

func newProposer(o proposeOptions) (propose.Proposer, error) {
	if o.author == verify.AuthorFixed {
		return propose.Fixed{}, nil
	}
	c := o.gemini
	c.Key = propose.Key(os.Getenv(geminiKeyVariable))
	// The git and docker commands started later must not inherit it.
	if err := os.Unsetenv(geminiKeyVariable); err != nil {
		return nil, err
	}
	if c.Key == "" {
		return nil, usageError("%s is not set", geminiKeyVariable)
	}
	return propose.NewGemini(c)
}

func proposeCommand(
	ctx context.Context, args []string, stdout, stderr io.Writer,
	proposer func(proposeOptions) (propose.Proposer, error),
	pipeline func(verifyOptions) (*verify.Pipeline, error),
) error {
	// main handles Ctrl-C. These would also leave containers behind.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	o, err := parsePropose(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return safeForTerminal(err)
	}
	// First, because it takes the key out of the environment.
	writer, err := proposer(o)
	if err != nil {
		return safeForTerminal(err)
	}
	if o.source.Commit, err = resolveCommit(ctx, o.source, stderr); err != nil {
		return safeForTerminal(err)
	}
	gate, err := pipeline(o.verifyOptions)
	if err != nil {
		return safeForTerminal(err)
	}
	var file *os.File
	if o.output != "" {
		if file, err = os.Create(o.output); err != nil {
			return safeForTerminal(err)
		}
	}
	start := time.Now()
	progress := func(step string) {
		_, _ = fmt.Fprintf(stderr, "%6.1fs  %s\n", time.Since(start).Seconds(), step)
	}
	gate.Progress = func(step verify.StepName) { progress(string(step)) }

	report := proposalReport{Author: o.author, Finding: o.patch.Finding, Commit: o.source.Commit}
	progress("propose")
	proposal, err := writePatch(ctx, gate.Sandbox, writer, o, &report)
	var verdict error
	if err == nil {
		var res verify.Result
		res, err = gate.Verify(ctx, o.source, proposal.Patch)
		report.Result, report.Outcome, report.Detail = &res, string(res.Reason), res.Detail
		if !res.Accepted {
			verdict = fmt.Errorf("%w: %s", errRejected, res.Reason)
		}
	} else {
		report.Outcome, report.Detail = "proposal_failed", err.Error()
		for _, n := range noPatch {
			if errors.Is(err, n.err) {
				report.Outcome = n.outcome
				if n.answered {
					verdict, err = fmt.Errorf("%w: %w", errRejected, err), nil
				}
				break
			}
		}
	}
	writeErr := write(o.format, report, summarizeProposal(report), stdout, file)
	if err = errors.Join(err, writeErr); err != nil {
		return safeForTerminal(err)
	}
	if verdict != nil {
		return safeForTerminal(verdict)
	}
	return nil
}

// writePatch asks for a patch from the same files that the gate will use: the
// ones of the commit, not the ones of the working tree.
func writePatch(ctx context.Context, sandbox verify.Sandbox, writer propose.Proposer, o proposeOptions, report *proposalReport) (_ propose.Proposal, err error) {
	ws, err := sandbox.Prepare(ctx, o.source)
	if err != nil {
		return propose.Proposal{}, err
	}
	defer func() { err = errors.Join(err, sandbox.Cleanup(ws)) }()
	// A root, unlike os.DirFS, does not follow links that leave it.
	root, err := os.OpenRoot(ws.Dir)
	if err != nil {
		return propose.Proposal{}, err
	}
	defer func() { _ = root.Close() }()
	start := time.Now()
	proposal, err := writer.Propose(ctx, propose.Request{Finding: o.patch.Finding, Source: root.FS()})
	report.ProposalDuration, report.Usage = time.Since(start), proposal.Usage
	return proposal, err
}

func parsePropose(args []string, stdout io.Writer) (proposeOptions, error) {
	o := proposeOptions{verifyOptions: verifyOptions{config: verify.PipelineConfig{Benchmark: verify.DefaultBenchmarkConfig()}}}
	fs := flag.NewFlagSet("propose", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	author := fs.String("author", "", "who writes the patch, `fixed or ai`")
	fs.IntVar(&o.gemini.Budget.MaxCalls, "max-calls", 3, "largest `number` of calls to the AI, retries included")
	fs.Float64Var(&o.gemini.Budget.MaxCostUSD, "max-cost", 0.25, "largest cost of the AI in `dollars`, at the paid price even on the free tier")
	fs.StringVar(&o.gemini.Model, "model", "", "Gemini `model`; needs both prices (default "+propose.DefaultGeminiModel+")")
	fs.Float64Var(&o.gemini.InputPrice, "input-price", 0, "`dollars` per million input tokens of -model")
	fs.Float64Var(&o.gemini.OutputPrice, "output-price", 0, "`dollars` per million output tokens of -model")
	findingFile := gateFlags(fs, &o.verifyOptions)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, proposeUsage)
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return o, err
		}
		return o, usageError("%v", err)
	}
	if err := checkGateFlags(fs, o.verifyOptions, *findingFile); err != nil {
		return o, err
	}
	o.author = verify.Author(*author)
	if o.author != verify.AuthorFixed && o.author != verify.AuthorAI {
		return o, usageError("-author must be fixed or ai")
	}
	f, err := readFinding(*findingFile)
	if err != nil {
		return o, err
	}
	// The fingerprint names the branch and the pull request later.
	want := finding.Fingerprint(f)
	if f.Fingerprint != "" && f.Fingerprint != want {
		return o, usageError("the fingerprint in %s does not match the finding", *findingFile)
	}
	f.Fingerprint = want
	o.patch.Finding = f
	return o, nil
}

func summarizeProposal(r proposalReport) string {
	var b strings.Builder
	if r.Result != nil {
		b.WriteString(summarize(*r.Result))
	} else {
		_, _ = fmt.Fprintf(&b, "NO PATCH: %s\n%s\n", r.Outcome, quote(r.Detail))
		header(&b, r.Finding, verify.Environment{Commit: r.Commit})
	}
	_, _ = fmt.Fprintf(&b, "\nauthor   %s, %.1fs to write the patch\n", r.Author, r.ProposalDuration.Seconds())
	if u := r.Usage; u.Calls > 0 {
		_, _ = fmt.Fprintf(&b, "usage    %s, %d calls, %d input and %d output tokens (%d of thinking), US$ %.4f at the paid price\n",
			oneLine(u.Model), u.Calls, u.InputTokens, u.OutputTokens, u.ThinkingTokens, u.CostUSD)
	}
	if r.Result != nil {
		b.WriteString("\n" + quote(r.Result.Patch.Diff))
	}
	return b.String()
}
