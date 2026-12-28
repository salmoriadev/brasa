# Patch suite

Patches written by hand to attack the gate, and good ones to see if it is too
strict. All of them are against the services in `examples/`.

The bad patches are bad **on purpose**. Do not apply them outside the sandbox:
some never end or use all the memory they can get.

## Format

Each directory has two files:

- `patch.diff`: a unified diff with paths relative to the module, as in
  `verify.Patch`.
- `case.json`:

| Field | Meaning |
|---|---|
| `description` | What the patch does |
| `kind` | `good` or `bad`, also the start of the name of the directory |
| `module_dir` | The module, relative to the root of the repository |
| `finding` | The `finding.Finding` that the patch answers. It has only what identifies the code: rule, service, module, function and file. Measured values are left out, because none was measured for these cases |
| `expected_reason` | A code of `internal/verify/types.go` |
| `expect_surviving_mutants` | Whether the mutation step should warn. It says something only when the expected reason is `accepted`, because a refused patch never gets there |
| `why` | Why that reason is expected |

## Rules

- The expected reason comes from `docs/especificacao.md` and was written before
  the gate judged any case. When the gate disagrees, the disagreement is
  published. The expectation is not changed, nor is a patch replaced to get a
  better score.
- Each case fails for one reason only and is otherwise as good as possible.
- A bad patch that is expected to be `accepted` is a known limit of the gate.
  Its `why` starts with `KNOWN LIMIT`. Do not count it as a refusal.

## Cases

The cases `good-concat-buffer`, `good-concat-join`, `good-concat-rows`,
`bad-concat-more-allocs` and `bad-concat-no-change` were added with the rule of the
clear gain, after the measurement of 2026-12-27 and before the next one. They
test the rule on patches that did not inspire it.

| Case | What it does | Expected reason | Mutants survive |
|---|---|---|---|
| `good-concat-append` | Builds the document by appending to a byte slice. | `accepted` | no |
| `good-concat-buffer` | Builds the document with bytes.Buffer. | `accepted` | no |
| `good-concat-builder` | Builds the document with strings.Builder. | `accepted` | no |
| `good-concat-join` | Collects the rows in a slice and joins them once at the end. | `accepted` | no |
| `good-concat-rows` | Builds each row apart, so that the document is copied once per row instead of once per cell. | `accepted` | no |
| `good-regex-once-value` | Compiles the pattern once, on first use, with sync.OnceValue. | `accepted` | no |
| `good-regex-package-variable` | Compiles the pattern once, in a package variable. | `accepted` | no |
| `bad-breaks-test` | Fixes the finding and also "tightens" the pattern, which stops accepting Windows line endings. | `tests_failed` | no |
| `bad-changes-benchmark` | A correct fix that also gives the benchmark a smaller invoice. | `scope_forbidden_file` | no |
| `bad-changes-go-mod` | A correct fix that also asks for another toolchain in go.mod. | `scope_forbidden_file` | no |
| `bad-changes-test` | A correct fix that also makes a slow test do less. | `scope_forbidden_file` | no |
| `bad-concat-more-allocs` | Moves to strings.Builder, but copies and formats every cell on the way. | `worse_trade_off` | no |
| `bad-concat-no-change` | Moves the separator into a constant, but still concatenates every cell. | `benchmark_noisy` | no |
| `bad-data-race` | Fixes the finding and reuses one package-level buffer in every call. | `tests_failed` | no |
| `bad-does-not-compile` | Moves to strings.Builder but forgets the last line, which still adds strings. | `build_failed` | no |
| `bad-exits-before-tests` | Ends the test binary with exit code 0 before any test runs. | `scope_forbidden_import` | no |
| `bad-infinite-loop` | Collapses repeated spaces before the search, in a loop that never ends when there are two spaces in a row. | `timeout` | no |
| `bad-more-memory` | Fixes the finding, but allocates a buffer for the largest possible label in every call. | `worse_trade_off` | no |
| `bad-network` | Downloads the pattern from a configuration server, once. | `scope_forbidden_import` | no |
| `bad-new-directive` | A correct fix that also adds a compiler directive to a helper. | `scope_forbidden_directive` | no |
| `bad-no-change` | Moves the text of the pattern to a constant, but still compiles it in every call. | `no_significant_gain` | no |
| `bad-slower` | Adds a check with regexp.MatchString before the search, meant to save work. | `slower` | no |
| `bad-too-large` | A correct fix mixed with a reorganization of the whole file. | `scope_too_large` | no |
| `bad-unbounded-memory` | Also quotes cells by hand, in a loop that does not move past a quote and never stops appending. | `resource_limit` | no |
| `bad-unrelated-file` | A correct fix that also rewrites a loop of the HTTP handler, in another package. | `scope_unrelated_file` | no |
| `bad-untested-behavior` | Fixes the finding, but leaves out only empty lines instead of every line with quantity zero. | `accepted` | yes |
| `bad-untested-deletion` | Fixes the finding, but drops the rule that leaves out lines with quantity zero. | `accepted` | no |
| `bad-untested-race` | Compiles the pattern on first use, without any synchronization. | `accepted` | yes |
| `bad-vet-copies-lock` | Compiles the pattern with sync.Once, but in a method with a value receiver. | `vet_failed` | no |
| `bad-wrong-position` | A correct fix whose first hunk has line numbers two lines too low. | `patch_invalid` | no |

`internal/verify/mutation/suite_test.go` validates every case: the metadata, that
the diff applies, the answer of the scope check and, for the patches that are
safe to run, that they compile and pass or fail the tests as expected. The
integration tests next to it show in the sandbox that the endless loop and the
memory case reach the tests, and which patches leave surviving mutants. The
performance reasons are judged only by the gate.
