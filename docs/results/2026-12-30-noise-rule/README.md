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
