# Storage lab resources

Phase 1 is offline. Run `go test -race ./cmd/awslab` for the SDK fixtures.
With fresh Moto and DynamoDB Local endpoints, use one random ID and one OS user
throughout the run. For example, from the repository root in Bash:

```bash
run=$(openssl rand -hex 8)
args=(-run "$run" -moto-endpoint "$motoURL" -dynamodb-endpoint "$dbURL")
go run ./cmd/awslab check "${args[@]}"
go run ./cmd/awslab create "${args[@]}"
go run ./cmd/awslab list "${args[@]}"
go run ./cmd/awslab destroy "${args[@]}" -usage "usage-$run.json"
```

Local check validates configuration only. The optional usage file must be new.
It includes the run ID, cumulative usage across processes and both budgets,
and the rounded estimate in USD. A repeated destroy needs a different output
path or no file. Only list and destroy use the cleanup reserve. They check the
account and the run, but not the plan or the credits, so they still work after
the time for the work or the credits run out. Keep the same run ID even if creation failed.

## Ownership and cleanup

Each run gets a bucket, standard queue and table named `brasa-RUN_ID` plus
`brasa-RUN_ID-dlq`. Live creation sends `brasa-run=RUN_ID` on all four create
requests. Never reuse an ID or mutate these resources concurrently. Tag checks
and deletion are separate calls. The account must be dedicated to the lab.

- The unversioned bucket blocks public access and expires objects after one
  day. Expiration is asynchronous and leaves the bucket itself in place.
- The source queue retains messages for one hour, with five receives before
  dead lettering. The dead letter queue retains them for two hours.
- The on-demand table and Index1 each request a maximum of 500 read and 500
  write request units per second. These proposed limits allow bursts.
  The shared client budget provides the separate stop condition.
- Destroy checks the exact names and owner markers, drains objects in batches,
  checks per-object errors and continues with other resources on failure.
  It then queries all four names again. Only service-specific absence responses
  count. The result describes what the APIs returned at that time. Visibility
  may lag an interrupted create. Repeat list and destroy if in doubt.
- An unverified owner, a failed final lookup or remaining resources require
  inspection. Check permissions, session validity, plan, and the cleanup
  allowance before retrying. Never retag an unknown resource to force deletion.
  If the credentials or the account cannot be verified, the CLI stops even
  during cleanup. The account owner must then check the resources in the console.

Moto 5.2.7 ignored create-time bucket tags in the local smoke test. The local
path sets them immediately after creation. A crash in that gap leaves an
unverified bucket. Destroy refuses it and the disposable emulator must be
removed. DynamoDB Local returned UnknownOperationException for tag lookup.
Only locally, a sparse local secondary index named `brasa-run-RUN_ID` on
an unused attribute serves as an atomic owner marker. No live fallback exists.

## Policy template

[policy.json](policy.json) is an identity policy for one run. Before a separately
authorized live pilot, replace ACCOUNT_ID with the 12-digit account and RUN_ID
with the selected 16 lowercase hex digits outside the repository. Review it
before use. Keep it available through final cleanup. It grants access to the
specific regional resources and profile objects only. The plan read requires
a wildcard resource. STS identity lookup needs no grant. There is no permission
to list all resources, change plans or manage identities. This template has
not been tested against AWS.

Official API and authorization references checked 2026-12-29:

- [STS identity](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html),
  [plan and credit response](https://docs.aws.amazon.com/aws-cost-management/latest/APIReference/API_freetier_GetAccountPlanState.html),
  [Free Tier permissions](https://docs.aws.amazon.com/service-authorization/latest/reference/list_freetier.html).
- S3 [tags on creation](https://docs.aws.amazon.com/AmazonS3/latest/API/API_CreateBucketConfiguration.html),
  [public access block](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutPublicAccessBlock.html),
  [lifecycle](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutBucketLifecycleConfiguration.html),
  [batch deletion](https://docs.aws.amazon.com/AmazonS3/latest/API/API_DeleteObjects.html)
  and [permissions](https://docs.aws.amazon.com/service-authorization/latest/reference/list_s3.html).
- SQS [retention and redrive](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_CreateQueue.html),
  [deletion delay](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_DeleteQueue.html)
  and [permissions](https://docs.aws.amazon.com/service-authorization/latest/reference/list_sqs.html).
- DynamoDB [table creation](https://docs.aws.amazon.com/amazondynamodb/latest/APIReference/API_CreateTable.html),
  [best-effort throughput](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/on-demand-capacity-mode-max-throughput.html)
  and [permissions](https://docs.aws.amazon.com/service-authorization/latest/reference/list_dynamodb.html).
