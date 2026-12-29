# Example services

Four small HTTP services, in the table below, used to calibrate the detection rules and to test the
patch gate. Each one is its own Go module and uses only the standard library.
They are the **calibration** set: do not use them to evaluate the rules.

This file is the only place that says what is wrong with each service. Names,
comments and tests of the services must not give it away, because a tool reads
them. Do not give this file to a tool that proposes patches.

| Service | What it does | Defect | Function | Benchmark |
|---|---|---|---|---|
| `address-intake` | Turns shipping labels into addresses | `regex-hot`: the pattern is compiled for every label | `address.Parse` in `address/address.go` | `BenchmarkParse` |
| `invoice-export` | Writes invoices for accounting tools | `concat-loop`: the document grows by string concatenation, one line at a time | `invoice.Render` in `invoice/invoice.go` | `BenchmarkRender` |
| `product-search` | Filters a product catalog | `gc-pressure`: every product is copied before it is known to match | `(*Catalog).Search` in `catalog/catalog.go` | `BenchmarkSearch` |
| `shipping-quote` | Prices a parcel with every carrier | None | `shipping.Quote` in `shipping/shipping.go` | `BenchmarkQuote` |

Each defect can be fixed by a few lines in the file named above. The clean
service also uses a regular expression, builds text in a loop and allocates, but
does it well.

A fifth service, [`quote-limited`](quote-limited/README.md), has correct code and
is run with a CPU limit that holds it back. It tests `cpu-throttled` in a cluster
and has no profiles here.

The services in [`eval`](eval/README.md) grade the rules. Never use them to calibrate.

## What to know when calibrating

- **Garbage collection is also high in `address-intake` and `invoice-export`.**
  Both defects produce garbage, so a `gc-pressure` finding there is a true
  symptom and not a false alarm. In `invoice-export` the share may even be higher
  than in `product-search`. Only `shipping-quote` should have no finding.
- A CPU profile from macOS has a large share of system calls and thread signals,
  so shares are not the ones of a Linux container.
- `metadata.json`, next to each profile, has the conditions of the collection.
  A high `load_average_before` means that other programs were using the machine.

## Behavior left without a test

One, on purpose, for the patch suite: `invoice.Render` leaves out lines with
quantity zero. The rule is in its documentation, but no test has such a line, so
a patch that drops the rule passes every test. Do not add that test.

## Commands

From the root of the repository:

```sh
examples/collect-profiles.sh                  # regenerate every profile
examples/collect-profiles.sh invoice-export   # only one
go tool pprof -top testdata/profiles/invoice-export/cpu.pb.gz
```

`examples/collect-linux.sh <new directory>` does the same in Linux containers, one
service at a time. The limits of the rules come from that one. It needs Docker.

The script builds the services, lets the system choose free ports, applies load
with `examples/load`, writes `testdata/profiles/<service>/` and stops what it
started. It needs Go, `curl` and `gzip`. The requests of each service are in its
`testdata/requests.txt`, and the times can be changed as described in the script.

To run one service, with profiling on `127.0.0.1:6060`. In a container,
`-debug-host 0.0.0.0` opens it to the network, so protect the port with a
NetworkPolicy such as `deploy/helm/examples/service-networkpolicy.yaml`:

```sh
cd examples/invoice-export
go run . -addr 127.0.0.1:8080 -debug-port 6060
go test -race ./...
go test -run '^$' -bench . ./...
```
