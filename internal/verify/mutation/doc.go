// Package mutation measures how well the existing tests check the lines that a
// patch changed. It makes small mistakes in those lines, one at a time, and
// reports the ones that no test notices.
//
// # Reading the result
//
// A survivor is a hint, not proof. Equivalent mutants exist: a change can be
// invisible because it does not change behavior, as when the capacity of a
// buffer or a cache is lost. The other direction has limits too:
//
//   - Only lines of the new version are mutated. A rule that the patch deleted
//     leaves no line behind, so its loss gives no warning.
//   - Tests run without the race detector here, because the gate has already run
//     them with it. A mutant whose only effect is a data race survives.
//   - A slow machine or a flaky test can make a mutant look detected.
//   - A line in a file that the platform of the sandbox does not compile always
//     survives.
//
// # Mutants
//
// The operators are few, and chosen for the code that the two fixes touch:
//
//   - a comparison, logical or arithmetic operator becomes another one;
//   - a condition is always true or always false (only false in a loop);
//   - a call or an assignment, as a statement, does not run;
//   - a string literal becomes empty.
//
// Calls to a method named Grow are left alone: they only reserve memory, so the
// mutant would survive in every patch that uses strings.Builder well. All the
// source that a mutant replaces is inside the changed lines. The order is by
// file and position. Above the limit, mutants are picked at regular intervals,
// so that the end of the patch is also checked.
//
// # Execution
//
// Mutants contain patched code, so they only run through a verify.Runner:
//
//  1. The host parses the changed files and writes the mutated copies and one
//     file for the -overlay flag of go per mutant, in the output directory. The
//     source is never copied or changed.
//  2. One command compiles the original tests of the patched package and those
//     of every mutant, with WritableOut. Nothing patched is executed, and the
//     build cache makes every mutant after the first cheap.
//  3. The tests run without mutation. If they fail there is nothing to measure.
//  4. Each mutant runs alone, in its own command and so in its own container,
//     where the source and the binaries are read-only. A mutant cannot change
//     the next one or the report.
//
// A mutant that does not compile is not counted. One that fails a test, passes
// the time limit or exhausts the memory is killed. The number of mutants, the
// time of each and the total time are limited, and the detail of the report says
// what was left out.
//
// Like in the rest of the gate, the patch runs in the process that judges it. It
// could notice that and fail on purpose, to look well tested. The result is
// only a warning for a person who reads the patch.
//
// # Why not Gremlins
//
// Gremlins (https://github.com/go-gremlins/gremlins) was evaluated on
// 2026-12-27, at v0.10.2, by its documentation and source, without running it.
// It fits in several ways: it is maintained, builds with Go 1.27, also uses
// -overlay, selects changed lines with --diff and writes JSON. It was not used
// because:
//
//   - It runs the tests as child processes of its own, next to its working
//     directory and its report. Inside one container, a patched binary could
//     change the next mutants or the result. It has no way to run each mutant
//     through a verify.Runner, in a new container.
//   - --diff calls git and needs a repository. A workspace has only the files of
//     the module, and no git history.
//   - It would have to be added to the pinned official image, or mounted in it.
//   - No limit on the number of mutants or on the total time was found.
//   - Its documented operators have none that fixes a condition to true or
//     false. That is the one that shows a condition no test exercises, such as
//     the one of the case bad-untested-behavior in testdata/patches: negating
//     that condition breaks other tests, so the mutant is killed.
//
// Look at it again if mutation is ever needed for whole packages, or outside
// the sandbox.
package mutation
