// Command gatecheck runs every case of testdata/patches through "brasa verify"
// and compares the reason with the one written in the case. It measures the
// gate and does not change any verdict: a disagreement is reported, never
// retried.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

type patchCase struct {
	Name            string          `json:"-"`
	Kind            string          `json:"kind"`
	ModuleDir       string          `json:"module_dir"`
	Finding         finding.Finding `json:"finding"`
	Expected        verify.Reason   `json:"expected_reason"`
	ExpectSurvivors bool            `json:"expect_surviving_mutants"`
}

// record is one execution of one case.
type record struct {
	Case            string        `json:"case"`
	Round           int           `json:"round"`
	Kind            string        `json:"kind"`
	Expected        verify.Reason `json:"expected_reason"`
	ExpectSurvivors bool          `json:"expect_surviving_mutants"`
	AsExpected      bool          `json:"as_expected"`
	Seconds         float64       `json:"seconds"`
	Result          verify.Result `json:"result"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gatecheck:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	brasa := flag.String("brasa", "", "compiled brasa `binary`")
	work := flag.String("workdir", ".tmp/gatecheck", "`directory` visible to the Docker daemon")
	output := flag.String("output", "", "`file` for the raw results, in JSON")
	rounds := flag.Int("rounds", 1, "times the whole suite runs")
	only := flag.String("only", "", "run only the cases whose name contains this `text`")
	flag.Parse()
	if *brasa == "" || *output == "" || *rounds < 1 || flag.NArg() > 0 {
		return errors.New("-brasa and -output are required, and -rounds must be positive")
	}
	cases, err := load(*only)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*work, 0o700); err != nil {
		return err
	}
	var records []record
	different := 0
	for round := 1; round <= *rounds; round++ {
		for _, c := range cases {
			r, err := verifyCase(ctx, *brasa, *work, c)
			if err != nil {
				return fmt.Errorf("%s: %w", c.Name, err)
			}
			r.Round = round
			mark := "ok"
			if !r.AsExpected {
				mark = "DIFFERENT, expected " + string(c.Expected)
				different++
			}
			fmt.Printf("%d  %-28s %-26s %5.0fs  %s\n", round, c.Name, r.Result.Reason, r.Seconds, mark)
			records = append(records, r)
			// Written after each case, so that an interruption loses nothing.
			text, err := json.MarshalIndent(records, "", " ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(*output, append(text, '\n'), 0o600); err != nil {
				return err
			}
		}
	}
	fmt.Printf("%d executions, %d with another reason\n", len(records), different)
	return nil
}

func load(only string) ([]patchCase, error) {
	files, err := filepath.Glob("testdata/patches/*/case.json")
	if err != nil {
		return nil, err
	}
	var cases []patchCase
	for _, file := range files {
		c := patchCase{Name: filepath.Base(filepath.Dir(file))}
		if !strings.Contains(c.Name, only) {
			continue
		}
		text, err := os.ReadFile(file) //nolint:gosec // files of this repository
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(text, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		cases = append(cases, c)
	}
	if len(cases) == 0 {
		return nil, errors.New("no case found; run it from the root of the repository")
	}
	return cases, nil
}

func verifyCase(ctx context.Context, brasa, work string, c patchCase) (record, error) {
	r := record{Case: c.Name, Kind: c.Kind, Expected: c.Expected, ExpectSurvivors: c.ExpectSurvivors}
	text, err := json.Marshal(c.Finding)
	if err != nil {
		return r, err
	}
	findingFile, resultFile := filepath.Join(work, "finding.json"), filepath.Join(work, "result.json")
	if err := os.WriteFile(findingFile, text, 0o600); err != nil {
		return r, err
	}
	start := time.Now()
	cmd := exec.CommandContext(ctx, brasa, "verify", //nolint:gosec // the user chose the binary
		"-module", c.ModuleDir, "-patch", filepath.Join("testdata/patches", c.Name, "patch.diff"),
		"-finding", findingFile, "-author", "fixed", "-workdir", work,
		"-test-timeout", "1m", "-format", "json", "-output", resultFile)
	// Lets brasa remove its containers when this program is interrupted.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = time.Minute
	out, runErr := cmd.CombinedOutput()
	r.Seconds = time.Since(start).Seconds()
	code := cmd.ProcessState.ExitCode()
	if code != 0 && code != 3 {
		return r, fmt.Errorf("brasa verify failed: %w\n%s", runErr, out)
	}
	if text, err = os.ReadFile(resultFile); err != nil { //nolint:gosec // written above
		return r, err
	}
	if err := json.Unmarshal(text, &r.Result); err != nil {
		return r, err
	}
	if r.Result.Accepted != (code == 0) {
		return r, fmt.Errorf("exit code %d does not match the result", code)
	}
	r.AsExpected = r.Result.Reason == c.Expected
	return r, nil
}
