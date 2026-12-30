# A real case in Thanos, 2026-12-30

**Brasa found regular expressions compiled for every metric in
[Thanos](https://github.com/thanos-io/thanos), and wrote the fix without AI. The
gate did not accept it.** The fix was faster in every measurement, but the
benchmarks were noisier than the limit, and the tests of the project cannot all run
in the isolated container. So this is a finding, not a proven gain.

Nothing was sent to the project. Thanos has not reviewed this.

- Commit [`2c2b49a`](https://github.com/thanos-io/thanos/tree/2c2b49a5196d3e24c321acca47dd8d0826b8920c)
- Mac, on AC power, Go 1.27.5 in a Linux arm64 container with 2 CPUs

## How it was found

A text search over 462 popular Go repositories listed places that could have the
problem, and a few were read by hand. Thanos was the only one profiled. **The case was
chosen because it looked bad, so it says nothing about how common the problem is.**

## The finding

`pkg/receive/otlptranslator/normalize_name.go` compiles up to three regular
expressions for each metric it receives through OTLP.

| Benchmark | CPU spent compiling them | Samples |
|---|---:|---:|
| The one in the project, with default settings | 6.2%, in one function | 127 |
| [One added here](benchmark.diff), with the settings of the OTLP handler | 23.4%, in two functions | 361 |

The benchmark in the project does not use `AddMetricSuffixes`, which the handler turns
on, so it does not reach two of the three. [The patch](patch.diff) compiles each
expression once. All three parts came from the fixed author of Brasa, which uses no AI.

## Speed

All rows use the comparison code and the limits of the gate. It measures again once
when there is noise. **All of these comparisons were refused with `benchmark_noisy`.**

| Comparison | Try | Time | Noisy benchmarks |
|---|---:|---:|---:|
| Handler settings, 2 and 20 labels per metric | 1 | -50.3% and -24.1% | 5 of 72 |
| | 2 | -50.3% and -21.7% | 25 of 72 |
| The same, repeated once with the Mac idle | 1 | -50.6% and -24.1% | 3 of 72 |
| | 2 | -50.4% and -24.4% | 12 of 72 |
| The 54 benchmarks of the project that reach the code | 1 | -2.8% to -35.4%, median -10.5% | 16 of 70 |
| | 2 | -2.3% to -36.1%, median -11.5% | 8 of 70 |

With the handler settings, allocated bytes fell by about 74% and 44%. Some benchmarks
that do not reach the code were 0.5% to 2.2% slower, and none that reaches it was.
Even without the noise veto, significant off-target slowdowns would have
blocked all six attempts under the original rule. A later [replay](../2026-12-30-noise-rule/)
shows the effect of the new rule on the saved samples. It does not approve the patch.

Light work ran on the Mac during the first and the last comparison. The repetition
was decided before it ran, and no other was made.

A benchmark is not the service. The effect on a real receiver was not measured.

## Tests

| Run | Result |
|---|---|
| The gate, with `-tags slicelabels` | Refused with `baseline_unreliable`: tests already fail **without** the patch |
| Packages that depend on the changed file, outside the gate | The same with and without the patch, twice each: 649 pass, 2 fail, 1 skipped |

The gate runs every test of the module without network. Many of these need real
storage accounts, and the gate has no way to skip them.

The second run used `go list` to find the packages and left out `test/e2e`, which needs
other services. Its 2 failures come from this environment: one test writes outside
the source folder and the other depends on file permissions. Earlier runs with a
smaller temporary folder failed at random in both versions, because it filled up.
They were discarded.

## What this showed about Brasa

- The gate could not compile a project this large. Fixed in
  [#62](https://github.com/salmoriadev/brasa/pull/62).
- It could not use the build tags of a project. Fixed in
  [#63](https://github.com/salmoriadev/brasa/pull/63).
- It refuses a patch because of tests that cannot run and do not touch the change.
  Open.
- One noisy benchmark among 72 refuses the patch, even when it does not reach the
  changed code. The later rule was chosen by simulation before replaying this case.

## Files

`raw/` has the two analyses, the report of the gate and every sample of the
comparisons. [`compare.go.txt`](compare.go.txt) is the program that called the
comparison code outside the gate. The two `.diff` files have code of Thanos, under the
[Apache 2.0 license](https://github.com/thanos-io/thanos/blob/main/LICENSE).
