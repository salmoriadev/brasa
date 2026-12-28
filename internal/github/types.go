// Package github publishes accepted patches as pull requests. It runs in a
// process that never executes patched code, and it never merges anything.
package github

import (
	"context"
	"errors"

	"github.com/salmoriadev/brasa/internal/verify"
)

// Errors a Publisher returns, to be matched with errors.Is.
var (
	// ErrNotAccepted means the result does not prove an accepted patch.
	ErrNotAccepted = errors.New("the gate did not accept the patch")
	// ErrStale means a file of the patch changed since the measured commit.
	ErrStale = errors.New("the base branch changed the patched files")
)

// Publication is everything a pull request shows. All text in it is untrusted.
type Publication struct {
	// Owner and Repo name the repository.
	Owner string
	Repo  string
	// Base is the branch that receives the pull request.
	Base string
	// ModuleDir is the module root relative to the repository, "." for the root.
	// Paths of the diff are relative to it.
	ModuleDir string
	// Services are the ones affected by the finding.
	Services []string
	// Result has the patch, the evidence and the measured commit.
	Result verify.Result
}

// PullRequest is a published pull request.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	// Created is false when one with the same fingerprint already existed.
	Created bool `json:"created"`
}

// Publisher opens at most one pull request per fingerprint and repository.
type Publisher interface {
	Publish(ctx context.Context, p Publication) (PullRequest, error)
}
