package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// testID names a test, an example, a fuzz target or a subtest.
type testID struct{ pkg, name string }

func (id testID) String() string {
	if id.name == "" {
		return id.pkg
	}
	return id.pkg + "." + id.name
}

// top is the top-level test that contains id.
func (id testID) top() testID {
	name, _, _ := strings.Cut(id.name, "/")
	return testID{id.pkg, name}
}

func (id testID) isSubtest() bool { return strings.Contains(id.name, "/") }

func compareIDs(a, b testID) int { return strings.Compare(a.String(), b.String()) }

// testRun is what "go test -json" reported.
type testRun struct {
	ended map[string]bool
	// outcome is "run" for a test that started and never ended.
	outcome map[testID]string
	output  map[testID]string
}

func (r testRun) with(outcome string) []testID {
	var ids []testID
	for id, o := range r.outcome {
		if o == outcome {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, compareIDs)
	return ids
}

// passedUnder counts the subtests of a top-level test that passed.
func (r testRun) passedUnder(top testID) int {
	n := 0
	for id, o := range r.outcome {
		if o == "pass" && id.isSubtest() && id.top() == top {
			n++
		}
	}
	return n
}

// parseTestRun reads the output of "go test -json".
//
// The code under test writes to the same stream as the testing package. A JSON
// line that it prints is only the text of an output event. But the go command
// does turn a printed "--- PASS: TestX" into a real event when it starts with
// the framing marker (0x16), or when no marker was seen yet, as in an init
// function. So each test must start once and end once, before its package ends:
// a forged event next to the real one is an error.
//
// A complete forgery that then exits with code 0 looks exactly like a real run.
// It cannot be told apart here. The scope check refuses the imports it needs,
// and the benchmarks would have to be forged as well.
//
// On error, the returned run has what was read until then.
func parseTestRun(stdout []byte) (testRun, error) {
	run := testRun{outcome: map[testID]string{}, output: map[testID]string{}}
	run.ended = map[string]bool{}
	for line := range bytes.Lines(stdout) {
		var e struct{ Action, Package, Test, Output string }
		if err := json.Unmarshal(line, &e); err != nil {
			return run, fmt.Errorf("a line is not a test event: %.200q", line)
		}
		id := testID{e.Package, e.Test}
		state, started := run.outcome[id]
		switch e.Action {
		case "output":
			// Enough to explain a failure, without keeping everything twice.
			if len(run.output[id]) < maxDetail {
				run.output[id] += e.Output
			}
		case "run":
			if started || run.ended[e.Package] {
				return run, fmt.Errorf("%s started more than once or after its package ended", id)
			}
			run.outcome[id] = "run"
		case "pass", "fail", "skip":
			if run.ended[e.Package] {
				return run, fmt.Errorf("%s reported a result after its package ended", id)
			}
			if e.Test == "" {
				run.ended[e.Package] = true
				if e.Action == "fail" {
					run.outcome[id] = "fail"
				}
				continue
			}
			if state != "run" {
				return run, fmt.Errorf("%s reported a result without running or more than once", id)
			}
			run.outcome[id] = e.Action
		}
	}
	return run, nil
}

// readTests turns the execution of a test command into a run in which nothing
// failed. Output that cannot be trusted counts as missing tests.
func readTests(exec Execution, expected ...string) (testRun, error) {
	if err := limits(exec); err != nil {
		return testRun{}, err
	}
	run, err := parseTestRun(exec.Stdout)
	failures := run.with("fail")
	// A package that fails because of a test is not worth listing.
	if tests := slices.DeleteFunc(slices.Clone(failures), func(id testID) bool { return id.name == "" }); len(tests) > 0 {
		failures = tests
	}
	switch {
	case exec.ExitCode != 0 && len(failures) == 0:
		return testRun{}, reject(ReasonTestsFailed, "exit code %d: %s", exec.ExitCode, tail(exec))
	case len(failures) > 0:
		return testRun{}, reject(ReasonTestsFailed, "%s\n%s", list(failures), explain(run, failures, exec))
	case exec.Truncated:
		return testRun{}, reject(ReasonTestsMissing, "the test output was cut at the size limit")
	case err != nil:
		return testRun{}, reject(ReasonTestsMissing, "the test output is not reliable: %v", err)
	}
	for _, pkg := range expected {
		if !run.ended[pkg] {
			return testRun{}, reject(ReasonTestsMissing, "no result for package %s", pkg)
		}
	}
	if len(expected) > 0 && len(run.ended) != len(expected) {
		return testRun{}, reject(ReasonTestsMissing, "unexpected package in the test output")
	}
	return run, nil
}

// explain returns what the failed tests printed. The message of a panic in a
// subtest can be in the output of its parent. When no test failed, only the
// package, the go command has the message.
func explain(run testRun, failures []testID, exec Execution) string {
	if failures[0].name == "" && len(exec.Stderr) > 0 {
		return tail(exec)
	}
	var b strings.Builder
	for _, id := range failures {
		b.WriteString(run.output[id])
	}
	return strings.TrimSpace(b.String())
}

// absent compares a patched run with the reference. The ones in firm are a
// refusal for sure. The ones in subtests did not run at all, which is also what
// happens when the name of a subtest changes on every run.
func absent(reference, patched testRun) (firm []string, subtests []testID) {
	for _, id := range reference.with("pass") {
		switch o := patched.outcome[id]; {
		case o == "pass":
		case o == "skip":
			firm = append(firm, id.String()+" (now skipped)")
		case o == "" && id.isSubtest():
			subtests = append(subtests, id)
		default:
			firm = append(firm, id.String()+" (no result)")
		}
	}
	return firm, subtests
}

// excuse decides about subtests that are missing in the patched version, given
// a second run of the original one. A name that the second run does not have
// either is unstable, and only the number of subtests can be compared: the
// patched version may not have fewer than the smaller of the two original runs.
func excuse(missing []testID, first, second, patched testRun) error {
	var stable []testID
	unstable := map[testID]bool{}
	for _, id := range missing {
		// A skip also proves that the name is stable.
		if _, present := second.outcome[id]; present {
			stable = append(stable, id)
		} else {
			unstable[id.top()] = true
		}
	}
	if len(stable) > 0 {
		return reject(ReasonTestsMissing, "tests of the original version without a result: %s", list(stable))
	}
	for top := range unstable {
		want := min(first.passedUnder(top), second.passedUnder(top))
		if got := patched.passedUnder(top); got < want {
			return reject(ReasonTestsMissing, "%s has %d passing subtests, the original version has at least %d", top, got, want)
		}
	}
	return nil
}

func list[T any](items []T) string {
	const most = 10
	var names []string
	for _, item := range items[:min(most, len(items))] {
		names = append(names, fmt.Sprintf("%.200s", fmt.Sprint(item)))
	}
	text := strings.Join(names, ", ")
	if more := len(items) - most; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

// limits turns a command stopped by the sandbox into a rejection.
func limits(exec Execution) error {
	switch {
	case exec.OOMKilled:
		return reject(ReasonResourceLimit, "out of memory")
	case exec.TimedOut:
		return reject(ReasonTimeout, "stopped after %v", exec.Duration)
	}
	return nil
}

// baseline turns any rejection into baseline_unreliable: the original version
// is what failed, not the patch.
func baseline(err error) error {
	var r *rejection
	if errors.As(err, &r) {
		return reject(ReasonBaselineUnreliable, "the original version fails: %s: %s", r.reason, r.detail)
	}
	return err
}
