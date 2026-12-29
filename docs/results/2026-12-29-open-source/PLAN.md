# Open source benchmark plan

Freeze this plan before collecting external profiles. [Projects](projects.txt)
lists name, GitHub repository, tag, peeled commit and license. Check each
shallow checkout against the commit. Chi exercises HTTP routing, Goldmark
parses Markdown and Miniflux processes feeds. Miniflux replaces GJSON to
include a service alongside two libraries. No project will be replaced
based on findings.

[Packages](packages.txt) gives project, output label, directory, Go
benchtime per leaf and the complete list of benchmark names without the
Benchmark prefix. Inventory with `git grep -nE '^func[[:space:]]+Benchmark' -- '*_test.go'`
in each checkout, including nested modules. Include all 21 Go benchmarks
in 10 packages and all their default subcases. No Go benchmark excluded.
No ordinary tests, non-Go drivers, optional extra input files or live
services. Linktaco's HTTP test server uses only container loopback.
Goldmark's nested module banchmark replaces v2 with the checkout root.
Keep all five renderers on commonmark-spec.md in that single profile.
Analyze the root go.mod module for each project, including Goldmark v2.

Budget from the subcases in source is 51 seconds of nominal benchtime,
plus Go calibration, downloads and builds. Expect under 30 minutes given
the successful cold address-intake pilot. Target at least 200 CPU samples
per package. Keep insufficient data and failures, without extending short
runs. Fix environment problems only. Do not change rules or thresholds.

From the Brasa root, with the pinned image already in colima-brasa, use
[run.sh](run.sh) for the exact commands. Use a fresh .tmp/open-source.

```sh
d=docs/results/2026-12-29-open-source
bash "$d/run.sh" clone
bash "$d/run.sh" pilot
bash "$d/run.sh" deps
bash "$d/run.sh" measure
```

Only dependency downloads use bridge networking after checkout.
Build and run sequentially offline. Use the Brasa CLI on the host to
read each pair of profiles and the matching source with default limits.
Save both profiles, benchmark output and unedited analyzer JSON before
review. If a project fails, record it and continue with remaining rows.
Replay saved data in a fresh Brasa clone with the same project checkouts
using `bash "$d/run.sh" clone` then `bash "$d/run.sh" replay`.

Review each finding against pinned lines and distinguish project,
benchmark and dependency code. Record real waste, false alarm or
inconclusive, with reasons. Count GC separately as a weak process signal.
Count insufficient data separately from clean outcomes.
