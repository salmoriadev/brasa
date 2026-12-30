// Command brasa finds performance waste in Go profiles and verifies fixes.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// Exit codes, stable for scripts.
const (
	exitOK       = 0
	exitError    = 1
	exitUsage    = 2
	exitRejected = 3
)

// errUsage marks a wrong command line; errRejected, a patch that did not pass.
var (
	errUsage    = errors.New("usage error")
	errRejected = errors.New("patch rejected")
)

type command struct {
	name    string
	summary string
	run     func(ctx context.Context, args []string, stdout, stderr io.Writer) error
}

func commands() []command {
	return []command{
		{"analyze", "find waste in a pprof profile", runAnalyze},
		{"verify", "decide whether a patch is a proven improvement", runVerify},
		{"propose", "write a patch for a finding and verify it", runPropose},
		{"publish", "open a pull request for an accepted patch", runPublish},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	stdout, stderr := forPerson(os.Stdout, os.Getenv), forPerson(os.Stderr, os.Getenv)
	code := run(ctx, os.Args[1:], stdout, stderr)
	flush(stdout)
	flush(stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeBanner(stderr)
		usage(stderr)
		return exitUsage
	}
	if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		writeBanner(stdout)
		usage(stdout)
		return exitOK
	}
	for _, c := range commands() {
		if c.name != args[0] {
			continue
		}
		err := c.run(ctx, args[1:], stdout, stderr)
		if err == nil {
			return exitOK
		}
		_, _ = fmt.Fprintf(stderr, "brasa %s: %v\n", c.name, err)
		switch {
		case errors.Is(err, errUsage):
			return exitUsage
		case errors.Is(err, errRejected):
			return exitRejected
		default:
			return exitError
		}
	}
	_, _ = fmt.Fprintf(stderr, "brasa: unknown command %q\n", args[0])
	usage(stderr)
	return exitUsage
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: brasa <command> [flags]")
	for _, c := range commands() {
		_, _ = fmt.Fprintf(w, "  %-8s  %s\n", c.name, c.summary)
	}
}
