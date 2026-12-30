# Load tests

Two separate tools: a **simulator** that counts losses and duplicates in the
collection and analysis, and a script that measures how much a collection
**slows down** a service.

## Fleet simulator

```sh
go run ./test/load -services 1000 -details .tmp/details.csv
```

It ends with an error if anything is lost, duplicated or wrong. `make check` runs
a small size of it, with 40 simulated services.

In the default mode, what is real: the profiles in `testdata/profiles`, HTTP, `collect.Collector`,
`collect.HTTPFetcher`, the storage in `internal/store/files` and
`internal/store/memory`, and the worker of `internal/analyze` with every rule.

What is **simulated**:

- **The services.** One HTTP server answers for all of them, each with its own
  path, and repeats the profiles of four services. They answer at once, unless
  `-cpu-time 5s` makes the CPU profile take as long as a real one.
- **The discovery.** There is no Kubernetes here.
- **The default queue is in memory.** The collector and workers stop within
  one process, without SIGKILL. The default mode does not exercise SQS.

### Local emulators

From the repository root, use a new output directory for each run.

```sh
DOCKER_CONTEXT=colima-brasa test/load/emulators.sh 40 .tmp/simulated-pilot
```

The script starts fresh, empty containers from the cached `motoserver/moto:5.2.7`
and `amazon/dynamodb-local:latest` images. It binds random loopback ports,
passes both `-moto-endpoint` and `-dynamodb-endpoint` to the simulator and
removes only those container IDs on exit. Moto holds the simulated services'
profiles and queue, including dead letters. DynamoDB Local holds the findings.
The adapters use fake credentials. The collector and workers stop within one
process, without SIGKILL. The same counter observes both storage modes.

The output directory contains `conditions.txt`, `report.txt`, `details.csv` and
`events.jsonl`. The report measures the simulator process. Its memory excludes
the emulators, and its time to the last message excludes setup and the final
storage read. The script records elapsed seconds including setup and cleanup.
A send canceled during a collector stop may still reach Moto. Check the cut
round for deliveries without a confirmed send before comparing totals.

### How it counts

Each profile served gets a comment in its gzip header, with the round and the
service. The profile inside is the same, but its identifier in the storage is
unique, so the counter can follow it. The counter sits between the parts and the
storage and compares three things with what the simulated services know: which
profiles they served, which rounds were complete, and which findings each profile
has according to `examples/README.md`.

- **Loss:** a service of a complete round without a message, a message without a
  record, or a finding that is missing or old in the storage in the end.
- **Duplicate:** a collection in more than one message, or recorded twice. A
  message that comes back and is refused as a repetition is not one: it is counted
  apart, as "repetitions refused".
- **Dead letter:** a message given up after 5 attempts.

`TestCounterDetects` causes each of these on purpose, one at a time.

### What stops during the load

- **The collector**, when half of a round was answered. It ends as when it loses
  the leadership, and a new one starts another round. The services that were left
  wait for that round, and are reported as such: they are a delay, not a loss.
- **The workers**, in turns: an orderly stop; the storage taken away just after a
  message was received; and the same just after its findings were recorded, before
  the message is acknowledged. The last two leave messages that must come back.

## Overhead of a collection

```sh
PAIRS=20 test/load/overhead/run.sh .tmp/overhead-pilot
```

`k6` sends a constant number of requests per second to one example service. Time
is cut in slots of 8 s, and in one slot of each pair the script asks for the same
profiles as the collector: 5 s of CPU and then the heap. The side that comes first
changes in every pair. The p99 is the one **during a collection**, the worst
moment, and not an average over the 5 minutes between two collections.

The output has the raw samples (`samples.csv.gz`), the environment, and a summary
with the change of the p99, its 95% interval and a verdict against the limit of 2%.

### How many pairs

The number depends on how much the p99 changes from pair to pair by itself. To
show, 80% of the time, that an increase that does not exist is below 2%:

    pairs = ((1.96 + 0.84) × deviation / ln(1.02))²

| Deviation between pairs | Pairs | Time |
|---|---|---|
| 4% | 32 | 9 min |
| 6% | 72 | 19 min |
| 10% | 200 | 53 min |

An overhead that exists but is below 2% needs more. So:

1. With the machine plugged in and idle, run a pilot of 20 pairs. The summary says
   how many pairs its deviation asks for.
2. Fix that number and write it down **before** the real run. The pilot is not
   part of the result, and the real run is not repeated until it passes.
3. Publish the result as it comes, "undecided" included.

With fewer than 20 pairs there is no verdict: that only shows that the script works.

## Bounded storage pilot

Run `scripts/aws-pilot.sh 10 .tmp/local-10` from the root. See the
[guide](../../docs/aws.md) for prerequisites, a larger run, measured
request times, credit estimates and recovery. The pilot uses disposable
local emulators by default. In this mode it kills a real collector process
halfway through sending a partial round, then a worker after recording
and before acknowledgment. Both share the same run ledger. The surviving
parent counts successful operations reported through pipes. The original
in-process stops still run during the remaining complete rounds.
