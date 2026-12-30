# Off-target noise, 2026-12-30

**C wins under the [precommitted plan](PLAN.md).** These are simulations,
not measurements. Each cell in [results.csv](results.csv) counts acceptances
out of 1,000 paired trials. Noise, gain and loss are percentages.

| Target gain | Other slowdown | Trials | A (old) | B | C |
|---:|---:|---:|---:|---:|---:|
| 0% | 0% | 16,000 | 3 | 6 | 3 |
| 5% | 0% | 16,000 | 1,894 | 3,460 | 1,978 |
| 20% | 0% | 16,000 | 3,860 | 7,046 | 6,068 |
| 20% | 2% | 12,000 | 318 | 3,307 | 2,403 |
| 20% | 5% | 12,000 | 28 | 1,059 | 731 |
| 20% | 20% | 12,000 | 0 | 0 | 0 |

B doubled false gains. C matched A in every A/A cell (0.01875% overall),
missed no 20% slowdown and detected 8,046 gains against 5,754.
With 72 benchmarks and 1% noise, C accepted 819 of 1,000 isolated
20% gains against 131 for A. At 6% and 10% noise with 72, both missed all.

**Cost:** C let through many more small regressions. Even a true 5% loss
can look smaller in ten samples. With 72 benchmarks and 3% noise, 166
of 1,000 such patches passed C. Review the named uncertainties before merging.
Equal counts do not establish equal risks. The simulation has one target,
independent draws and no drift, correlated load or changes to memory.
It cannot establish how often this happens in real packages.

Run from the repository root with the heavy-work lock held:

    BRASA_NOISE=1 go test -count=1 -v -run '^TestNoiseRule$' ./internal/verify/bench

## Thanos replay after selection

This reuses saved samples and coverage labels. It recomputes comparisons
from samples without running Thanos or the gate. **No patch was approved.**
The original tests failed before the change.

| Comparison | Attempt | Off-target slowdowns at raw p < 0.05 | A ignoring noise | C benchmark only | Uncertain off-target times |
|---|---:|---:|---|---|---:|
| Handler settings | 1 | 6 | trade-off | pass | 32/70 |
| | 2 | 4 | trade-off | pass | 50/70 |
| Handler settings, idle | 1 | 9 | trade-off | trade-off | 21/70 |
| | 2 | 11 | trade-off | trade-off | 34/70 |
| Project benchmarks | 1 | 7 | trade-off | noisy | 16/16 |
| | 2 | 4 | trade-off | noisy | 16/16 |

C would stop after attempt 1 in both handler comparisons. Attempt 2 is
shown only because it was recorded under A. On the idle Mac, one off-target
time was 1.09% slower in attempt 1 with p about 0.000043, below 0.05/70.
In the project comparison, C would retry once and still refuse for noise.

    BRASA_REPLAY="$PWD/docs/results/2026-12-30-thanos/raw" go test -count=1 -v -run '^TestReplay$' ./internal/verify/bench
