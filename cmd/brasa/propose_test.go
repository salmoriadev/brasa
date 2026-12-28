package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/github"
	"github.com/salmoriadev/brasa/internal/propose"
	"github.com/salmoriadev/brasa/internal/verify"
)

type fakeProposer struct {
	err  error
	seen propose.Request
	file error
}

func (p *fakeProposer) build(proposeOptions) (propose.Proposer, error) { return p, nil }

func (p *fakeProposer) Propose(_ context.Context, req propose.Request) (propose.Proposal, error) {
	p.seen = req
	_, p.file = fs.Stat(req.Source, "main.go")
	proposal := propose.Proposal{Usage: propose.Usage{Provider: "gemini", Model: "m", Calls: 1, InputTokens: 7, CostUSD: 0.01}}
	if p.err != nil {
		return proposal, p.err
	}
	proposal.Patch = verify.Patch{Diff: "a diff " + evil, Finding: req.Finding, Author: verify.AuthorAI}
	return proposal, nil
}

func (in input) proposeArgs(extra ...string) []string {
	return append([]string{"-repo", in.repo, "-finding", in.finding, "-author", "ai", "-workdir", in.work}, extra...)
}

func TestProposeCommand(t *testing.T) {
	in := newInput(t)
	rejecting := acceptingGate(t)
	rejecting.scope = verify.ScopeDecision{Reason: verify.ReasonForbiddenImport, Detail: evil}
	broken := acceptingGate(t)
	broken.err = errors.New("daemon says " + evil)
	wrap := func(err error) error { return fmt.Errorf("%w: %s", err, evil) }

	tests := []struct {
		name     string
		proposer error
		gate     *fakeGate
		code     int
		outcome  string
		text     string
	}{
		{"accepted", nil, acceptingGate(t), exitOK, "accepted", "ACCEPTED: accepted"},
		{"rejected", nil, rejecting, exitRejected, "scope_forbidden_import", "REJECTED: scope_forbidden_import"},
		{"gate failure", nil, broken, exitError, "internal_error", "NOT DECIDED"},
		{"unsupported", wrap(propose.ErrUnsupported), acceptingGate(t), exitRejected, "proposal_unsupported", "NO PATCH"},
		{"refused", wrap(propose.ErrRefused), acceptingGate(t), exitRejected, "proposal_refused", "NO PATCH"},
		{"invalid", wrap(propose.ErrInvalidAnswer), acceptingGate(t), exitRejected, "proposal_invalid_answer", "NO PATCH"},
		{"budget", wrap(propose.ErrBudget), acceptingGate(t), exitError, "proposal_budget", "NO PATCH"},
		{"unavailable", wrap(propose.ErrUnavailable), acceptingGate(t), exitError, "proposal_unavailable", "NO PATCH"},
		{"other failure", errors.New(evil), acceptingGate(t), exitError, "proposal_failed", "NO PATCH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "report.json")
			var stdout, stderr bytes.Buffer
			proposer := &fakeProposer{err: tt.proposer}
			err := proposeCommand(t.Context(), in.proposeArgs("-format", "json", "-output", output), &stdout, &stderr, proposer.build, tt.gate.build)
			code := exitError
			switch {
			case err == nil:
				code = exitOK
			case errors.Is(err, errRejected):
				code = exitRejected
			}
			if code != tt.code {
				t.Errorf("error = %v, want code %d", err, tt.code)
			}
			if err != nil {
				checkTerminal(t, "error", err.Error())
			}
			if !strings.HasPrefix(stdout.String(), tt.text) || !strings.Contains(stdout.String(), "US$ 0.0100") {
				t.Errorf("summary:\n%s", stdout.String())
			}
			if tt.code != exitOK {
				checkTerminal(t, "summary", stdout.String())
			}
			text, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			checkTerminal(t, "json", string(text))
			var report proposalReport
			if err := json.Unmarshal(text, &report); err != nil {
				t.Fatal(err)
			}
			if report.Outcome != tt.outcome || report.Usage.InputTokens != 7 || report.Commit != in.commit {
				t.Errorf("report = %+v", report)
			}
			if (report.Result != nil) != (tt.proposer == nil) {
				t.Errorf("result = %+v", report.Result)
			}
			f := proposer.seen.Finding
			if f.Fingerprint == "" || f.Fingerprint != finding.Fingerprint(f) || proposer.file != nil {
				t.Errorf("the proposer got %+v, file: %v", f, proposer.file)
			}
		})
	}
}

func TestProposeRefusesBadCommandLines(t *testing.T) {
	in := newInput(t)
	forged := filepath.Join(t.TempDir(), "forged.json")
	writeInput(t, forged, `{"rule":"regex-hot","module":"x","function":"main.f","fingerprint":"abc"}`)
	for _, args := range [][]string{
		{},
		in.proposeArgs("-author", "me"),
		in.proposeArgs("-count", "3"),
		in.proposeArgs("-finding", forged),
		in.proposeArgs("extra"),
	} {
		var stdout, stderr bytes.Buffer
		err := proposeCommand(t.Context(), args, &stdout, &stderr, (&fakeProposer{}).build, acceptingGate(t).build)
		if !errors.Is(err, errUsage) {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestNewProposerTakesTheKeyOutOfTheEnvironment(t *testing.T) {
	const key = "test-key-value"
	t.Setenv(geminiKeyVariable, key)
	o := proposeOptions{author: verify.AuthorAI}
	p, err := newProposer(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := os.LookupEnv(geminiKeyVariable); found {
		t.Error("child processes would inherit the key")
	}
	if text := fmt.Sprintf("%v %+v %#v", p, p, p); strings.Contains(text, key) {
		t.Errorf("the key is printed: %s", text)
	}
	if _, err := newProposer(o); !errors.Is(err, errUsage) {
		t.Errorf("without a key: %v", err)
	}
}

type fakePublisher struct {
	got github.Publication
	err error
}

func (p *fakePublisher) Publish(_ context.Context, publication github.Publication) (github.PullRequest, error) {
	p.got = publication
	return github.PullRequest{Number: 3, URL: "https://example.com/3" + evil, Created: true}, p.err
}

func TestPublishCommand(t *testing.T) {
	accepted := verify.Result{Accepted: true, Reason: verify.ReasonAccepted, Patch: verify.Patch{Diff: "d", Finding: finding.Finding{Service: "svc"}}}
	rejected := verify.Result{Reason: verify.ReasonNoGain}
	failure := errors.New("status 500 " + evil)
	tests := []struct {
		name    string
		content any
		err     error
		want    error
		built   bool
	}{
		{"verify output", accepted, nil, nil, true},
		{"propose output", proposalReport{Outcome: "accepted", Result: &accepted}, nil, nil, true},
		{"rejected", rejected, nil, errRejected, false},
		{"rejected inside", proposalReport{Outcome: "no_significant_gain", Result: &rejected}, nil, errRejected, false},
		{"no patch", proposalReport{Outcome: "proposal_refused"}, nil, errUsage, false},
		{"something else", map[string]any{"accepted": true}, nil, errUsage, false},
		{"publisher failure", accepted, failure, failure, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, err := json.Marshal(tt.content)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(t.TempDir(), "result.json")
			writeInput(t, name, string(text))
			publisher, built := &fakePublisher{err: tt.err}, false
			var stdout bytes.Buffer
			err = publishCommand(t.Context(), []string{"-result", name, "-repository", "o/r", "-module", "svc"}, &stdout,
				func() (github.Publisher, error) { built = true; return publisher, nil })
			if !errors.Is(err, tt.want) || (err == nil) != (tt.want == nil) || built != tt.built {
				t.Errorf("error = %v, built = %t", err, built)
			}
			if err != nil {
				checkTerminal(t, "error", err.Error())
				return
			}
			checkTerminal(t, "output", stdout.String())
			p := publisher.got
			if p.Owner != "o" || p.Repo != "r" || p.Base != "main" || p.ModuleDir != "svc" || len(p.Services) != 1 || p.Services[0] != "svc" || !p.Result.Accepted {
				t.Errorf("publication = %+v", p)
			}
		})
	}
}

func TestPublishNeedsCredentials(t *testing.T) {
	for _, name := range []string{"BRASA_GITHUB_CLIENT_ID", "BRASA_GITHUB_INSTALLATION_ID", "BRASA_GITHUB_KEY_FILE"} {
		t.Setenv(name, "")
	}
	if _, err := newPublisher(); !errors.Is(err, errUsage) {
		t.Errorf("error = %v", err)
	}
}
