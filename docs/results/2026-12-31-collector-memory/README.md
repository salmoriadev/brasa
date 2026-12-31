# Memory and time of a collection round, 2026-12-31

**With 24 collections at the same time, a simulated round of 1,000 services takes
4 min 34 s, inside the interval of 5 min. In the worst case found, the collector
used at most 379 MiB, and the chart gives it 512 MiB.** With the previous 8
at the same time, the same round takes 12 min 56 s.

## Memory

Every service answers with a profile at the limits of the collector: 2 MiB as
received, 16 MiB decompressed and as many samples as accepted. One process, one
CPU, `GOMEMLIMIT=400MiB`, in a Linux container. Peak resident memory of three
runs each, from [after.txt](after.txt):

| At the same time | Peak, MiB |
|---:|---|
| 8 | 249, 311, 274 |
| **24 (new default)** | 372, 379, 358 |
| 64 (largest accepted) | 433, 430, 410 |

**The measure found a defect.** The limit on records only counted the top level
of the file. A profile with one location and millions of empty lines inside it
passed that check, and took 706 MiB to be refused, even with **one** collection
at a time: a service that answered with it could get the collector killed. The
count now includes what is inside samples and locations, before parsing. With
24 services answering like that, the peak was 192 MiB.

1,322 profiles taken before from the examples and from open source projects were
read again with the new count, and none was refused.

## Time

The round runs with a simulated clock. 950 services take 5.2 s each, and 50 never
answer and hold their place for 25 s. The collector now also logs a warning when
a round takes longer than the interval.

## Limits of this result

- The times are simulated. It is not a cluster with 1,000 services.
- "Worst case" is the worst profile found, not a proof that there is no worse one.
- The container allowed 1 GiB, because the simulated services run in it too. The
  512 MiB were checked by the program, not imposed by the kernel.
- The 706 MiB were measured once, with an earlier version of the program. The
  runs shared a laptop on battery, which matters for time but little for memory.

## Reproduce

    go test -v ./test/load/memory
    go test -v -run TestARoundOf1000ServicesFitsInTheInterval ./internal/collect
