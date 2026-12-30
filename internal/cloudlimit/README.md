# Lab quotas

One user, one local macOS or Linux host and one fresh run ID. Keep the same
account home, filesystem, clock and binary throughout the run. Each process
locks the same file under `~/.brasa/runs`, reads a snapshot, then atomically
renames a complete replacement. Never delete or edit these files during a run.
A process crash leaves a valid reservation. Power loss, disk failure, hostile
local users, clock changes and splitting a run across hosts are outside this
model. No credentials, bodies, URLs or account IDs go in the ledger.

The first attempted request of the work starts a wall clock shared by the run.
Cleanup has a clock for each command, so a failed one can be repeated the next
day. It has its own request and byte limits, shared by the whole run, and $0.10 of the $1
estimate. The workload gets $0.90. Both enforce [Budget](../cloudlab/lab.go)
and the estimate before transport. No billing alert is involved. Cleanup
is finite too. If it fails or runs out, verify and remove remaining resources
manually.

The meter wraps the SDK HTTP client below [SDK retries](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-retries-timeouts.html).
Use a pinned client with redirects disabled. One attempt is one call to
the wrapped HTTP client. Internal TCP reconnects are invisible. RTT divided
by RoundTrips measures mean time from dispatch to headers or transport error,
including connection setup and long polling. It excludes response body
consumption and ledger I/O. It cannot isolate network latency.

Payload means declared request bytes and response body bytes read by the
client, excluding headers, framing and TLS. Charge the full request even on
transport error. Reserve 64 KiB for most responses and 4 MiB for object reads,
object lists, bulk deletes, message receives and queries. Reject bodies that
reach their reservation. The meter can refuse early if insufficient headroom
remains for a response. It cannot control bytes already in transit from a
server. Attempts minus RoundTrips counts outstanding reservations. After a
process crash these can include requests that never reached the network.
Their full response allowance stays in ReceivedBytes and in the estimate.

## Price assumptions

Public references checked 2026-12-29 for us-east-1, in USD, ignoring free
allowances and credits. Integer nanodollars per row, rounded up to whole
cents for the combined run. This estimates the dedicated simulator workload
with prompt teardown. It is neither a billing guarantee nor a general AWS
cost calculator.

| Component | Published rate | Charge in the estimate |
| --- | --- | --- |
| [S3 Standard](https://aws.amazon.com/s3/pricing/) | [0.005 per 1,000 PUTs and 0.023 per GB-month](https://aws.amazon.com/blogs/storage/monitor-data-transfer-costs-related-to-amazon-s3-replication/) | PUT price for every call including reads and deletes |
| [Standard SQS](https://aws.amazon.com/sqs/pricing/) | [0.40 per million](https://docs.aws.amazon.com/solutions/latest/automated-security-response-on-aws/cost.html), 64 KiB chunks | Two units per attempt plus one per complete 64 KiB of combined payload, covering rounding in both directions |
| [DynamoDB Standard on demand](https://aws.amazon.com/dynamodb/pricing/on-demand/) | [0.625 per million writes and 0.125 per million reads](https://aws.amazon.com/blogs/database/cost-effective-bulk-processing-with-amazon-dynamodb/) | 16 write units per write or control call, 100 strong read units per GetItem and 257 per Query |
| [Internet transfer out](https://docs.aws.amazon.com/solutions/latest/data-transfer-hub/cost.html) and [DynamoDB storage](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/CostOptimization_TableLevelCostAnalysis.html) | 0.09 per GB out and 0.25 per GB-month stored in DynamoDB | 0.20 per decimal GB in **both** directions on all services combined, including short-lived storage |
| [STS identity](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html) and [Free Tier plan](https://docs.aws.amazon.com/aws-cost-management/latest/APIReference/API_freetier_GetAccountPlanState.html) | No separate request charge assumed | Count attempts and payloads |

[DynamoDB units](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/read-write-operations.html)
use 1 KiB writes and 4 KiB strong reads. Budget a full 400 KiB item or a
1 MiB query page plus one read unit for query overhead. Only the lab's
small Record writes are supported. Limit serialized PutItem and UpdateItem
to 8 KiB and allow another eight units for the [keys-only index](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/GSI.html)
and item overhead. This assumes short simulator keys, a fresh table and no
other writers. Transactions are rejected. The payload margin assumes deletion
within one day, including the index. Leftovers, backups, replication, customer
KMS keys, unrelated workloads and taxes are outside the estimate.
