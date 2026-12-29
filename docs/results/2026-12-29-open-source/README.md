# Go benchmarks in three open source projects, 2026-12-29

All 21 Go benchmarks in 10 packages completed. **No regex-hot or
concat-loop findings. Two gc-pressure findings, both inconclusive.**
Of 30 rule outcomes, 28 were clean and zero had insufficient data.
No confirmed waste or false alarm. There is no ground truth for missed
waste here. A benchmark is not the real service. These three projects
cannot establish accuracy elsewhere, and zero findings do not prove
there is no waste. An AI made the classifications. They need the project maintainer's
review.

## Results

Each row links to the raw CLI JSON, benchmark log and CPU and heap
profiles. GC is the share of sampled CPU attributed to garbage collection.
All rows cleared the CPU sample minimum. Both code rules returned clean
on every row.

| Project and package | CPU samples | GC | gc-pressure |
|---|---:|---:|---|
| [Chi root](raw/chi-mux/) | 694 | 22.2% | Found |
| [Chi middleware](raw/chi-middleware/) | 664 | 2.0% | Clean |
| [Goldmark _benchmark/go](raw/goldmark-markdown/) | 936 | 29.0% | Found |
| [Miniflux internal/http/response](raw/miniflux-response/) | 435 | 0.0% | Clean |
| [Miniflux internal/integration/linktaco](raw/miniflux-linktaco/) | 586 | 9.9% | Clean |
| [Miniflux internal/reader/filter](raw/miniflux-filter/) | 638 | 6.1% | Clean |
| [Miniflux internal/reader/parser](raw/miniflux-parser/) | 506 | 9.1% | Clean |
| [Miniflux internal/reader/readability](raw/miniflux-readability/) | 646 | 12.5% | Clean |
| [Miniflux internal/reader/readingtime](raw/miniflux-readingtime/) | 523 | 10.7% | Clean |
| [Miniflux internal/reader/sanitizer](raw/miniflux-sanitizer/) | 1,282 | 8.0% | Clean |

## Classification

GC pressure is a weak signal in tight allocation loops. The rule flags
the process and supplies no source location. The links identify workload
and allocation context found during review. Heap percentages below are
estimates of cumulative allocated bytes, distinct from GC CPU shares.

| Finding | Classification | Origin and evidence |
|---|---|---|
| [Chi GC, 154 CPU samples](raw/chi-mux/analysis.json) | Inconclusive | Project code called by [BenchmarkMux](https://github.com/go-chi/chi/blob/3a33ba578e0dd93444e0ff386cc26e665d92e31e/mux_test.go#L2151-L2158). The benchmark reuses a request and recorder while repeatedly routing. Chi [attaches routing state to the request](https://github.com/go-chi/chi/blob/3a33ba578e0dd93444e0ff386cc26e665d92e31e/mux.go#L81-L91) and [sets path values](https://github.com/go-chi/chi/blob/3a33ba578e0dd93444e0ff386cc26e665d92e31e/mux.go#L487). The standard library's WithContext and SetPathValue account for 59.82% and 26.00% of sampled allocation space. The profile cannot show that these operations can be skipped while preserving request semantics. |
| [Goldmark GC, 271 CPU samples](raw/goldmark-markdown/analysis.json) | Inconclusive | Mixed benchmark, project and dependencies. The [loop](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/_benchmark/go/benchmark_test.go#L105-L106) renders one document with [five implementations](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/_benchmark/go/benchmark_test.go#L37-L92). Lute accounts for 39.05% of allocated bytes and the [v2 case](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/_benchmark/go/benchmark_test.go#L70-L79) for 13.04%. The GC share cannot be assigned to Goldmark v2 or to avoidable allocations. |

## Conditions and reproduction

[Plan](PLAN.md) frozen at `65d14b97654541bda6a07343e10a7da99ff58af0`.
[Versions and licenses](projects.txt) were checked against the tags.
Raw data committed at `8d42239`, `9e165e1` and `a5d118a` before classification.
Brasa used the unchanged defaults of that plan commit, 200 samples,
2% for each code rule and 15% for GC. CPU throttling needs separate
cgroup data and was outside this profile evaluation. No planted-case
scores were updated.

Apple M3 Max, Colima Linux arm64, cached golang:1.27 (Go 1.27.5,
image ID in [run.sh](run.sh)). Two CPUs, GOMAXPROCS=2, 2 GiB memory,
150 s test timeout and 240 s outer build and test limit per package.
One run per package. No credentials, home directory or Docker socket
mounted. Only Go module downloads had external network access in
containers. Builds and benchmarks used network none. No benchmark
failed or required an environment fix. The address-intake pilot was
excluded from all counts.

Follow [the plan](PLAN.md) for fresh collection. Output goes under
`.tmp/open-source`. For each project-label pair the published directory
contains the two original profiles from `raw/project-label/`, the unchanged
`project-label.log` as `bench.txt` and `project-label.json` as `analysis.json`.
Decompressed profiles and text were checked for host home paths before
publication. Fresh samples can vary. To repeat just the analysis in a
clean Brasa clone, run from its root with the same cached image available.

```sh
d=docs/results/2026-12-29-open-source
bash "$d/run.sh" clone
bash "$d/run.sh" replay
for f in "$d"/raw/*/cpu.pb.gz; do
    echo "$f"
    go tool pprof -raw "$f" | awk '/^samples\/count/{s=1;next} /^Locations/{s=0} s {n+=$1} END{print n}'
done
for pkg in chi-mux goldmark-markdown; do
    go tool pprof -top -alloc_space -cum -nodecount=300 "$d/raw/$pkg/heap.pb.gz"
done
```

A clean clone at `a5d118a` with fresh project checkouts reproduced all
10 saved JSON reports byte for byte with cmp.
