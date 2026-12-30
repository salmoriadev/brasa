# Collection overhead

Follow test/load/README.md on the idle Mac with AC power and caffeinate -i.
Use the default invoice-export workload for a separate 20-pair pilot.
Commit the pilot recommendation capped at 340 pairs before the single
final run. Use the script's 95% interval and 2% threshold unchanged.
Keep the compressed samples up to 20 MB, otherwise keep per-pair values
and summaries. Record load and power before and after each run.

## Final size fixed after the pilot

The [pilot](pilot/summary.txt) measured 14.6% deviation and requested
429 pairs. Use **340 pairs once** under the pre-set cap. The result may
be inconclusive. Exclude every pilot sample. Keep the same workload.

```sh
PAIRS=340 test/load/overhead/run.sh .tmp/measure-18/final
```
