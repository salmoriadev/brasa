package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/github"
	"github.com/salmoriadev/brasa/internal/verify"
)

const publishUsage = `usage: brasa publish -result FILE -repository OWNER/NAME [flags]

Opens a pull request for an accepted patch, or shows the one that the finding
already has. FILE is the JSON output of "brasa propose" or "brasa verify". It
never merges, and it is a separate command so that the process with access to
GitHub never works with a patch that is still being tested.

It needs a GitHub App: BRASA_GITHUB_CLIENT_ID, BRASA_GITHUB_INSTALLATION_ID and
BRASA_GITHUB_KEY_FILE, the path of the private key.

`

func runPublish(ctx context.Context, args []string, stdout, _ io.Writer) error {
	return publishCommand(ctx, args, stdout, newPublisher)
}

func newPublisher() (github.Publisher, error) {
	id, err := strconv.ParseInt(os.Getenv("BRASA_GITHUB_INSTALLATION_ID"), 10, 64)
	if err != nil {
		return nil, usageError("BRASA_GITHUB_INSTALLATION_ID must be a number")
	}
	name := os.Getenv("BRASA_GITHUB_KEY_FILE")
	if name == "" {
		return nil, usageError("BRASA_GITHUB_KEY_FILE is not set")
	}
	key, err := readInput(name)
	if err != nil {
		return nil, err
	}
	return github.New(github.Config{ClientID: os.Getenv("BRASA_GITHUB_CLIENT_ID"), InstallationID: id}, key)
}

func publishCommand(ctx context.Context, args []string, stdout io.Writer, build func() (github.Publisher, error)) error {
	p, err := parsePublish(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return safeForTerminal(err)
	}
	// The publisher checks the evidence too. This only avoids asking for
	// credentials when there is nothing to publish.
	if !p.Result.Accepted {
		return safeForTerminal(fmt.Errorf("%w: %s", errRejected, p.Result.Reason))
	}
	publisher, err := build()
	if err != nil {
		return safeForTerminal(err)
	}
	pr, err := publisher.Publish(ctx, p)
	if err != nil {
		return safeForTerminal(err)
	}
	state := "already exists"
	if pr.Created {
		state = "opened"
	}
	_, err = fmt.Fprintf(stdout, "pull request %d %s: %s\n", pr.Number, state, oneLine(pr.URL))
	return err
}

func parsePublish(args []string, stdout io.Writer) (github.Publication, error) {
	var p github.Publication
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	resultFile := fs.String("result", "", "JSON `file` written by propose or verify")
	repository := fs.String("repository", "", "GitHub repository, as `owner/name`")
	fs.StringVar(&p.Base, "base", "main", "`branch` that receives the pull request")
	fs.StringVar(&p.ModuleDir, "module", ".", "module `directory`, the same that was verified")
	services := fs.String("services", "", "affected services, `names` separated by commas (default: the one of the finding)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, publishUsage)
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return p, err
		}
		return p, usageError("%v", err)
	}
	var ok bool
	p.Owner, p.Repo, ok = strings.Cut(*repository, "/")
	switch {
	case fs.NArg() > 0:
		return p, usageError("unexpected argument %q", fs.Arg(0))
	case *resultFile == "":
		return p, usageError("-result is required")
	case !ok || p.Owner == "" || p.Repo == "":
		return p, usageError("-repository must be owner/name")
	}
	text, err := readInput(*resultFile)
	if err != nil {
		return p, err
	}
	if p.Result, err = decodeResult(text); err != nil {
		return p, usageError("%s is not a result: %v", *resultFile, err)
	}
	if *services != "" {
		p.Services = strings.Split(*services, ",")
	} else if s := p.Result.Patch.Finding.Service; s != "" {
		p.Services = []string{s}
	}
	return p, nil
}

// decodeResult reads the output of verify, or the one of propose, which has the
// result inside.
func decodeResult(text []byte) (verify.Result, error) {
	var outer struct {
		Outcome string          `json:"outcome"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(text, &outer); err != nil {
		return verify.Result{}, err
	}
	if outer.Result != nil {
		text = outer.Result
	} else if outer.Outcome != "" {
		return verify.Result{}, fmt.Errorf("it has no patch: %s", outer.Outcome)
	}
	var res verify.Result
	if err := json.Unmarshal(text, &res); err != nil {
		return res, err
	}
	if res.Reason == "" {
		return res, errors.New("it has no verdict")
	}
	return res, nil
}
