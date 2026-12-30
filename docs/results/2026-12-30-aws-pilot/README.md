# Storage pilot on AWS, 10 services

Measured on 2026-12-30, in us-east-1, from a laptop. One run, on a new account in
the Free plan, with real S3, SQS and DynamoDB. The services are **simulated**.

```sh
scripts/aws-pilot.sh 10 OUTPUT --aws --region us-east-1 --account ACCOUNT_ID --run RUN_ID --timeout 360
```

**No message was lost or duplicated. The first cleanup could not confirm that the
table was gone, so the script ended with an error.**

| | AWS | [Local emulators](../2026-12-30-storage-pilot/) |
|---|---|---|
| Messages expected / sent | 30 / 30 | 35 / 35 |
| Losses / duplicates / dead letters | 0 / 0 / 0 | 0 / 0 / 0 |
| Deliveries that a stop caused again | 8 | 10 |
| Collections left for the next round by a stop | 10 | 5 |
| Time until the last message | 6.9 s | 6.8 s |
| Requests to S3 / SQS / DynamoDB | 145 / 145 / 238 | 170 / 164 / 256 |
| Estimated cost, rounded up | US$ 0.01 | US$ 0.01 |
| First cleanup | not confirmed | confirmed |

The two runs are not a comparison of speed. The stops fall at different moments,
and on AWS they happen inside one process instead of killing it.

## What failed

The first cleanup deleted the four resources. It saw the bucket and the two
queues absent, but reported the table as `unverified`
([cleanup.txt](cleanup.txt)). The request counts show that the table was still
described while its tags could no longer be read. The program took that as a
final error, and stopped waiting for the deletion to end.

A few seconds later the table was gone. A second cleanup confirmed the four
absences ([cleanup-2.txt](cleanup-2.txt)), and separate queries with the AWS CLI
agreed. The program now keeps waiting, and still demands four confirmed absences.
A test with fake responses reproduces the failure. **The correction has not run
on AWS yet.**

## Mean response time

| Service | Requests | Mean |
|---|---|---|
| DynamoDB | 238 | 33 ms |
| S3 | 145 | 74 ms |
| SQS | 145 | 345 ms |

Calculated from [usage.json](usage.json), over the whole run, including setup and
the first cleanup. The SQS time includes waiting for messages to arrive. The
script did not write `latency.csv`, because it stopped at the cleanup error.

## Not proven

- 1,000 services on AWS, many hours of work, other regions or production.
- Brasa running inside AWS. The collector and the worker ran on the laptop.
- The bill. The cost is an [estimate](../../../internal/cloudlimit/README.md) from
  the public prices, and does not count the second cleanup.
