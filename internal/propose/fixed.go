package propose

import (
	"context"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope"
)

// Fixed writes the usual fix of a rule from the syntax tree of the source, with
// no AI. It is the baseline the AI is compared with. When the code is not one of
// the forms it knows, it returns ErrUnsupported instead of guessing.
type Fixed struct{}

var _ Proposer = Fixed{}

// Propose implements Proposer.
func (Fixed) Propose(ctx context.Context, req Request) (Proposal, error) {
	if err := ctx.Err(); err != nil {
		return Proposal{}, err
	}
	var fix func(*target, finding.Finding) (content string, imports []string, err error)
	switch req.Finding.Rule {
	case finding.RuleRegexHot:
		fix = fixRegex
	case finding.RuleConcatLoop:
		fix = fixConcat
	default:
		return Proposal{}, unsupported("rule %q", req.Finding.Rule)
	}
	t, err := locate(req)
	if err != nil {
		return Proposal{}, err
	}
	content, imports, err := fix(t, req.Finding)
	if err != nil {
		return Proposal{}, err
	}
	text, err := t.diffTo(content, imports)
	if err != nil {
		return Proposal{}, unsupported("%v", err)
	}
	patch := verify.Patch{Diff: text, Finding: req.Finding, Author: verify.AuthorFixed}
	if d := (scope.Checker{}).Check(patch, req.Source); !d.Allowed {
		return Proposal{}, unsupported("the fix is out of scope, %s: %s", d.Reason, d.Detail)
	}
	return Proposal{Patch: patch}, nil
}
