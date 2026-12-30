# quote-limited

Splits an order into boxes at the lowest price, for every carrier at the same
time. The code is correct: what is wrong is the configuration it runs with, so
the rule `cpu-throttled` only reports it and never proposes a patch.

`deploy/helm/throttling-test.sh` runs the same image with four configurations:

| Service | CPU limit | `GOMAXPROCS` | Load | Expected |
|---|---|---|---|---|
| `quote-limited` | 0.5 | chosen by Go: 2 | one request at a time | reported |
| `quote-threads` | 1 | set to 6 | six clients, no pause | reported |
| `quote-roomy` | 2 | chosen by Go: 2 | one request at a time | clean |
| `quote-unlimited` | none | all the CPUs | one request at a time | insufficient data |

## Why each one behaves so

The kernel gives a container its limit again every 100 ms. When the threads use it
up before that, all of them stop until the next period.

Since Go 1.25, with `go 1.25` or more in `go.mod`, the runtime reads the limit and
does not run more threads of Go code than it, rounded up. A process with 2 threads
and a limit of 2 CPUs can barely use more than its limit, so **a plain limit
throttles less than people expect**. Two cases are left:

- **A limit below 2 CPUs.** Go never chooses less than 2, unless the machine has
  fewer. With 0.5 CPU, two threads use the 50 ms of a period in 25 ms.
- **`GOMAXPROCS` set by hand**, above the limit. It turns the automatic choice
  off. With 1 CPU, six threads use the 100 ms of a period in about 17 ms.

`quote-roomy` gets the load of `quote-limited`, and it needs much less than 2 CPUs.

## Measured

On 2026-12-27, with one container of this service at a time, a limit of 2 CPUs and
four clients without a pause for 10 s, in a virtual machine with 6 CPUs:

| `GOMAXPROCS` | Periods | Throttled |
|---|---|---|
| chosen by Go | 103 | 15 (14.6%) |
| 6 | 104 | 97 (93.3%) |

One run of each, on a machine in use: it shows the direction, not a precise value.
It also shows that a busy service is throttled a little even with the right number
of threads. A likely reason, not verified here, is that the runtime has a few
threads besides the ones that `GOMAXPROCS` counts.
