# Brasa

Brasa collects CPU and memory profiles from many Go services, finds the same
waste across them and tests a fix before proposing it in a pull request.

**AI proposes, measurement decides.** A pull request opens only when the tests
pass and a benchmark proves the gain. A person always decides the merge.

![The brasa banner, its four commands, and the analysis of one service: a regular expression compiled on every call takes 22.6% of the CPU](docs/images/analyze.png)

> Portfolio project. It ran on one laptop, with example services written for it.
> Only a [small storage test](docs/results/2026-12-30-aws-pilot/README.md) ran on
> AWS, nothing ran in production, and some goals were missed. See
> [Results](#results) and [Limits](#limits).

## The problem

Some waste is easy to fix and hard to notice, like compiling the same regular
expression on every request. In a large company it repeats in many services, and
nobody can read thousands of flame graphs. AI made it cheap to suggest a fix. The
hard part is knowing which suggestion makes the service better.

Mercado Libre described this problem in public, in
[Continuous profiling at Mercado Libre](https://medium.com/mercadolibre-tech/continuous-profiling-at-mercado-libre-turning-flamegraphs-into-fixes-2ee371c32bfd)
and [Mutation testing at Mercado Libre](https://medium.com/mercadolibre-tech/mutation-testing-at-mercado-libre-from-pilot-to-everyday-guardrail-2ffe0a273f0e).
Brasa studies one question that those articles leave open: what proof is enough to
open the pull request?

Independent project inspired by public engineering articles. Not affiliated with
Mercado Libre.

## Try it

You need Git, Go 1.27.5, Python 3 and Docker with 2 CPUs and 2 GB. No API key or
account.

```sh
docs/demo/demo.sh
```

It took 86 seconds on an Apple M3 Max with the Go image already downloaded. It:

1. ranks the waste of 17 example services, from recorded profiles;
2. finds the line that causes it in another service;
3. tests a patch written earlier by `gemini-3.6-flash`, and accepts it;
4. tests a patch that is faster and passes the tests, and **rejects** it, because
   it allocates more memory.

Steps 3 and 4 run the tests and benchmarks on your machine. Nothing is published.

The patch written by AI, accepted:

![Accepted: every step passed, and the benchmark takes 81.55% less time](docs/images/accepted.png)

The faster patch that wastes memory, rejected:

![Rejected: 38.89% less time, but 180.20% more memory](docs/images/rejected.png)

The images show the output of one run of the demo, on 2026-12-29, on an Apple M3 Max.
Colors appear only in a terminal, and `NO_COLOR=1` turns them off.

To analyze only one service:

```sh
go run ./cmd/brasa analyze -service address-intake -source examples/address-intake \
  -cpu testdata/profiles/address-intake/cpu.pb.gz -heap testdata/profiles/address-intake/heap.pb.gz
```

## How it works

```mermaid
flowchart LR
  S[Go services in Kubernetes] -->|pprof, a few seconds| C[Collector]
  C --> P[(Profiles, S3)]
  C --> Q[[Queue, SQS]]
  Q --> A[Analyzer]
  P --> A
  A --> F[(Findings, DynamoDB)]
  F -.->|by hand today| W[Fixed patch or AI]
  W --> G{Gate}
  G -->|proven| PR[Pull request]
  G -->|any doubt| R[Rejected, with the reason]
```

S3, SQS and DynamoDB ran as local emulators, and once on AWS with 10 simulated services. The step
from a finding to a patch is started by a person, with `brasa propose` and then `brasa publish`.

| Rule | What it finds | Writes a patch? |
|---|---|---|
| `regex-hot` | A regular expression compiled while serving | Yes |
| `concat-loop` | Text that grows by concatenation in a loop | Yes |
| `gc-pressure` | Too much CPU in the garbage collector | No, only reports |
| `cpu-throttled` | A container held back by its CPU limit | No, only reports |

**The gate** runs the patch in a container without network or secrets. In this
order, the patch must:

1. change only the code of the finding, never tests, benchmarks or dependencies;
2. build, pass `go vet` and compile all tests across the module in both versions;
3. pass the race tests in changed packages and all direct and indirect importers,
   including test-only imports, in the union of both versions;
4. be at least 5% faster in a benchmark that already existed, with p < 0.05 in 10
   interleaved samples of each version;
5. pass the regression checks on memory and time. With a clear target gain,
   the gate [adjusts for multiple comparisons](docs/results/2026-12-30-noise-rule/)
   outside the target. Small slowdowns can pass. Review uncertain timings in the PR.

The report and PR show which packages ran and which were excluded. A test that
reads source files or starts a binary without an import can be missed.

Brasa also changes patched lines to see if local package tests notice. That is a warning in
the pull request, not a decision. The AI has no credentials and no vote.

## Results

Measured in December 2026 on one Apple M3 Max. Each link has the commit, the
conditions, the command and the raw data. The reports are in Portuguese or English.

| Question | Goal | Result |
|---|---|---|
| Does it find the right problems? | 10 of 12, at most 1 false alarm | **First evaluation: missed**, [5 of 12](docs/results/2026-12-29-rules/README.md), on macOS. **Second: met**, [11 of 12](docs/results/2026-12-29-rules-2/README.md), with new services, in Linux. No false alarm in 5 clean services in either |
| Does the gate reject bad patches? | All, for the reason written before | [20 of 20](docs/results/2026-12-27-gate-2/README.md). 3 other bad patches passed, as predicted: no test covered what they broke |
| Does it accept good patches? | Report | [7 of 7](docs/results/2026-12-27-gate-2/README.md). It was [3 of 4](docs/results/2026-12-27-gate/README.md) before a change in the noise rule |
| Is the benchmark fooled by noise? | No approval | [0 in 50](docs/results/2026-12-27-gate-2/README.md) comparisons of a version with itself. The real rate may still be up to about 6% |
| Is the AI worth it? | Report | **Yes, where the fixed patch does not work.** Of [16 defects](docs/results/2026-12-31-ai-hard-cases/README.md), the fixed patch solved 6. Of the other 10, the AI solved 7, failed in 1, and 2 had no answer because the free quota ended. In [two simple cases](docs/results/2026-12-29-ai-vs-fixed/README.md) it had no advantage. Small defects written for this project, and the laptop was on battery for part of both runs |
| What does the AI cost? | Report | At the list price, [US$ 0.012](docs/results/2026-12-31-ai-hard-cases/README.md) per accepted patch in the hard cases and [US$ 0.009](docs/results/2026-12-29-ai-vs-fixed/README.md) in the simple ones. 14 to 212 s to write each |
| Is collecting profiles cheap? | p99 at most 2% higher | **Not proven.** The [only final run](docs/results/2026-12-29-overhead/final/README.md) was invalid by its own rule: 17 of 2.72 million requests were not sent. It observed a p99 35% higher, about 0.5 ms, during a collection |
| Does it scale? | 1,000 simulated services, no loss | [Met twice](docs/results/2026-12-29-simulated-fleet/README.md) with 1,000 **simulated** services and local emulators: nothing lost or duplicated. The collector and workers were stopped inside one process |
| Does a collection round fit in its interval? | 1,000 services in 5 min | [Met](docs/results/2026-12-31-collector-memory/README.md) with a simulated clock: 4 min 34 s, and at most 379 of 512 MiB in the worst case found |
| Does it survive a crash? | No loss, no duplicate | [Nothing lost or duplicated](docs/results/2026-12-29-flow/README.md) when both processes were killed in a local cluster, with only 3 collections in each of 2 runs. A duplicate pull request after a crash was not tested |
| Does it survive a storage outage? | No loss, no duplicate | [Met in a test](internal/analyze/outage_integration_test.go) that runs in CI: the storage of 12 messages goes down until all are given up, and `analyzer -resend-dead` recovers them. The emulators are local, and the waits between attempts are shorter than in production |
| Does it work on other people's code? | Report | On [Chi, Goldmark and Miniflux](docs/results/2026-12-29-open-source/README.md) benchmarks: no finding from the two code rules and 2 inconclusive `gc-pressure` signals. In [Thanos](docs/results/2026-12-30-thanos/README.md) it found regular expressions compiled for every metric and wrote a fix, faster in every measurement but **refused by the gate**: noisy benchmarks, and tests that cannot run in isolation. That is one case, chosen after a search |

## Limits

- The evaluation defects were written for this project, and the samples are small.
  With 11 of 12, the real rate may be anywhere from about 62% to 99.8%.
- A benchmark shows a gain in one function, not in the service.
- The gate is as good as the tests. It accepts a patch that breaks something no
  test covers, so a person reviews every pull request.
- A container is not a perfect barrier. Do not run the gate on code you do not
  trust.
- `invoice-export` has a noisy benchmark, so small gains there cannot be proven.
- Only Go, and only two rules write patches.

The [list of next steps](docs/limites.md) is in Portuguese.

## Development

```sh
make check                              # tidy, lint, vet, tests with -race, vulnerabilities
go run ./test/load -services 1000       # 1,000 simulated services, in memory
```

`make check` also needs [golangci-lint](https://golangci-lint.run) 2.16.0. The other tests
have their own guides: [local cluster](deploy/helm/flow.md),
[load and overhead](test/load/README.md) and [example services](examples/README.md).

The design documents are in Portuguese:
[specification](docs/especificacao.md), [architecture and threats](docs/arquitetura.md),
[evaluation](docs/avaliacao.md) and [decisions, with the reasons](docs/decisoes.md).

## Similar projects

- [Pyroscope](https://github.com/grafana/pyroscope) and
  [Parca](https://github.com/parca-dev/parca) collect and show profiles.
- [Codeflash](https://github.com/codeflash-ai/codeflash) writes verified
  optimizations.
- [pprof_advisor](https://github.com/joaolaureano/pprof_advisor) measures, applies
  and judges fixes in Go, one package at a time.

Brasa starts from the fleet: the same waste in many services, ranked by CPU.

## License

Copyright 2026 Arthur de Farias Salmoria. Licensed under the [Apache License 2.0](LICENSE).
