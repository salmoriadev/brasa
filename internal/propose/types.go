// Package propose writes patches for findings. A proposal is untrusted text: only
// the gate in internal/verify decides whether it is good.
package propose

import (
	"context"
	"errors"
	"io/fs"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

// Errors a Proposer returns, to be matched with errors.Is.
var (
	// ErrUnsupported means the rule or the code has no patch from this proposer.
	ErrUnsupported = errors.New("no patch for this finding")
	// ErrBudget means a limit of Budget does not allow another call.
	ErrBudget = errors.New("the budget does not allow another call")
	// ErrRefused means the provider declined to answer.
	ErrRefused = errors.New("the model refused to answer")
	// ErrInvalidAnswer means the answer is not a usable patch.
	ErrInvalidAnswer = errors.New("the answer is not a usable patch")
	// ErrUnavailable is a provider failure, such as a rate limit or a timeout.
	ErrUnavailable = errors.New("the provider is unavailable")
)

// Request asks for a patch.
type Request struct {
	Finding finding.Finding
	// Source is the root of the module, read-only.
	Source fs.FS
}

// Usage is what a proposal cost. It is filled in even when there is an error
// after a call. It is zero for the fixed proposer.
type Usage struct {
	Provider string `json:"provider,omitempty"`
	// Model is the version that answered, as the provider reports it.
	Model string `json:"model,omitempty"`
	Calls int    `json:"calls"`
	// OutputTokens includes ThinkingTokens.
	InputTokens    int64 `json:"input_tokens"`
	OutputTokens   int64 `json:"output_tokens"`
	ThinkingTokens int64 `json:"thinking_tokens"`
	// CostUSD uses the paid price of the tokens, also when a free tier covers
	// them, so that proposals can be compared.
	CostUSD float64 `json:"cost_usd"`
}

// Proposal is a patch and what it cost.
type Proposal struct {
	Patch verify.Patch `json:"patch"`
	Usage Usage        `json:"usage"`
}

// Budget limits the calls to a paid or rate limited provider. It is checked
// before each call, with the worst case of that call. A zero limit allows nothing.
type Budget struct {
	MaxCalls   int
	MaxCostUSD float64
}

// Proposer writes a patch for one finding. It never decides whether it is good.
type Proposer interface {
	Propose(ctx context.Context, req Request) (Proposal, error)
}
