package verify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
)

// OutcomeFalseGain is the outcome of an A/A run in which the benchmark step
// would have accepted a version that is identical to the original one.
const OutcomeFalseGain = "false_gain"

// AAResult is the outcome of comparing the original version with an identical
// copy. It says how often the benchmark step is wrong and nothing about any
// patch: it has no field of Result that says "accepted", nor that word.
type AAResult struct {
	Mode      string          `json:"mode"` // always "aa"
	Finding   finding.Finding `json:"finding"`
	Requested int             `json:"requested"`
	// Runs has only the finished ones.
	Runs        []AARun     `json:"runs"`
	FalseGains  int         `json:"false_gains"`
	Environment Environment `json:"environment"`
	StartedAt   time.Time   `json:"started_at"`
}

// AARun is one comparison.
type AARun struct {
	Uncertain []string `json:"uncertain,omitempty"`
	// Outcome is OutcomeFalseGain or the Reason of the refusal.
	Outcome     string        `json:"outcome"`
	Detail      string        `json:"detail,omitempty"`
	Comparisons []Comparison  `json:"comparisons,omitempty"`
	Discarded   *AARun        `json:"discarded,omitempty"`
	Duration    time.Duration `json:"duration_ns,omitempty"`
}

func newAARun(report BenchmarkReport) AARun {
	run := AARun{Uncertain: report.Uncertain, Outcome: string(report.Reason), Detail: report.Detail, Comparisons: report.Comparisons}
	if report.Reason == ReasonAccepted {
		run.Outcome = OutcomeFalseGain
	}
	if report.Discarded != nil {
		discarded := newAARun(*report.Discarded)
		run.Discarded = &discarded
	}
	return run
}

// MeasureAA prepares the original version twice and compares the two copies n
// times, through the benchmark step of Verify. On error, the result has the runs
// finished until then.
func (p *Pipeline) MeasureAA(ctx context.Context, src Source, f finding.Finding, n int) (AAResult, error) {
	res := AAResult{Mode: "aa", Finding: f, Requested: n, StartedAt: time.Now().UTC()}
	var w workspaces
	err := guard(func() error { return p.measureAA(ctx, &w, src, &res) })
	return res, errors.Join(err, w.cleanup())
}

func (p *Pipeline) measureAA(ctx context.Context, w *workspaces, src Source, res *AAResult) error {
	if err := p.validate(); err != nil {
		return err
	}
	if res.Requested < 1 {
		return fmt.Errorf("%d A/A runs requested", res.Requested)
	}
	p.progress(StepPrepare)
	env, err := p.Sandbox.Environment(ctx)
	if err != nil {
		return err
	}
	env.Commit = src.Commit
	res.Environment = env
	var copies [2]Workspace
	for i := range copies {
		if copies[i], err = w.prepare(ctx, p.Sandbox, src); err != nil {
			return err
		}
	}
	for range res.Requested {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("interrupted: %w", err)
		}
		p.progress(StepBenchmark)
		start := time.Now()
		report, err := p.compare(ctx, copies[0], copies[1], res.Finding)
		if err != nil {
			return err
		}
		switch report.Reason {
		case ReasonAccepted, ReasonNoisy, ReasonNoGain, ReasonGainTooSmall, ReasonSlower, ReasonWorseTradeOff:
		default:
			// Nothing was measured, so it cannot count as a correct answer.
			return fmt.Errorf("the A/A run did not measure: %s: %s", report.Reason, report.Detail)
		}
		run := newAARun(report)
		run.Duration = time.Since(start)
		res.Runs = append(res.Runs, run)
		if run.Outcome == OutcomeFalseGain {
			res.FalseGains++
		}
	}
	return nil
}
