# Final run, 340 pairs

The single final run fixed in [the plan](../PLAN.md). It was not repeated.

**Verdict of the script: invalid.** 17 of about 2.72 million requests were
not sent, and the rule set before the run accepts none. That verdict stands.
This run does not show that a collection stays below the 2% goal.

What was measured, for reference and not as a valid result:

| Measure | Value |
|---|---|
| Median p99 without collection | 1.546 ms |
| Median p99 with collection | 2.050 ms (0.504 ms more) |
| Change of the p99 | +35.2%, 95% interval from +33.2% to +37.3% |
| Failed requests | 0 |

The p99 is the one during a collection, the worst moment, and not an average
over the time between two collections.

## The 17 requests, checked after the run

All 17 fall in one second, 2026-12-29T23:34:54Z, 5,183 s after the start.
That is in the rest after a slot of pair 323, outside the measured times. No
request sampled in that second belongs to a measured time. The cause is not
known. The state of the run was read with a few short commands about a minute
before, at 23:33:59Z, and also at 23:09:25Z.

This explains the verdict and does not replace it. The rule was not changed.

## Files

[pairs.csv](pairs.csv) has the p99 of both sides of every pair, computed from
the raw samples with the same definition as the script. 4 of the 340 pairs are
at or below +2%. The raw samples have 86 MB, above the 20 MB of the plan, and
were not published. Their SHA-256 is
`9c50d53732763b841308ae7b9da3d394e8fd42fc4b933565deaa123d7eb18502`.

[Before](before.txt), [after](after.txt), [environment](environment.txt),
[k6 output](k6.txt) and [summary](summary.txt) are unedited.
