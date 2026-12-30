# Storage pilot, on local emulators

Measured on 2026-12-30, with Moto 5.2.7 and DynamoDB Local on a Mac. **Nothing
here ran on AWS.** One run of each size, on a machine in use.

```sh
scripts/aws-pilot.sh 10 .tmp/local-10
scripts/aws-pilot.sh 1000 .tmp/local-1000
```

Each run creates its resources, sends the collections of simulated services
through them, deletes everything and checks that nothing is left. On the way, it
kills a collector process in the middle of a round, and a worker process between
recording and confirming a message.

| | 10 services | 1,000 services |
|---|---|---|
| Messages sent | 35 | 3,500 |
| Losses / duplicates / dead letters | 0 / 0 / 0 | 0 / 0 / 0 |
| Deliveries that a stop caused again | 10 | 9 |
| Time until the last message | 6.8 s | 2 min 34 s |
| Requests to S3 / SQS / DynamoDB | 170 / 164 / 256 | 14,048 / 10,621 / 17,307 |
| Estimated cost on AWS, rounded up | US$ 0.01 | US$ 0.33 |
| Resources left | 0 | 0 |

The requests include the ones that create and remove the resources. The cost is
an [estimate](../../../internal/cloudlimit/README.md) from the public prices, not
a bill. A run stops before it goes over US$ 1.

## Not proven

- Anything about AWS: permissions, real queues, latency, prices or cleanup. The
  emulators ignore some of the settings, such as the tags of a new bucket.
- Brasa in production, a collector in a cluster on AWS, many hours of work or
  other regions.
- The latency in `latency.csv` includes the time that SQS waits for a message.
