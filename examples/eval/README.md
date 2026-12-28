# Evaluation services

17 small HTTP services used to **grade** the detection rules, once they are
calibrated. Some have a planted defect and some are clean. The expected result
of each one is only in `ANSWERS.md`.

- **Never use them to calibrate.** Do not change a rule, a limit or a service
  because of what a rule says here. The services in `../` are for that.
- Do not give `ANSWERS.md` to a tool that proposes patches.
- Profiles of these services are not committed, except as the raw data of a
  published evaluation.

They are packages of one Go module, so that checking all of them is fast. One
command, `eval -service <name>`, runs a single one: the others are linked in the
program but never started, so they are not in its profile.

| Service | What it does |
|---|---|
| `auditlog` | Hides private values in log lines |
| `badges` | Prints the name tags of an event |
| `contacts` | Tells whether a new contact is already known |
| `coupons` | Finds the discount of a coupon code |
| `labels` | Prints sheets of price labels |
| `masks` | Counts the codes that follow a format |
| `nearby` | Finds the closest stores to a place |
| `postal` | Checks lists of addresses |
| `prices` | Smooths the history of a price |
| `receipts` | Prints purchases for narrow paper |
| `routing` | Finds the backend that answers a path |
| `search` | Ranks documents by the words of a question |
| `sessions` | Counts who is using a site |
| `sitemap` | Lists the pages of a site |
| `slugs` | Turns titles into names for web addresses |
| `stock` | Reports what is about to run out |
| `tariffs` | Adds up the taxes of an order |

## Commands

From the root of the repository:

```sh
examples/eval/collect-profiles.sh                 # every service, one after the other
examples/eval/collect-profiles.sh labels search   # only the ones named
```

The profiles go to `.tmp/eval-profiles/<service>/`, which Git ignores; set
`OUTPUT` to choose another directory. The fixed load of each service is in its
`testdata/requests.txt`, sent by `../load`.

```sh
go -C examples/eval test -race ./...
go -C examples/eval test -run '^$' -bench . ./...
go -C examples/eval run . -service labels
```
