# Local collection and analysis

From the repository root, run with a dedicated Colima profile and cached images.

```sh
DOCKER_CONTEXT=colima-brasa deploy/helm/flow-test.sh
```

The test needs Go, Docker, k3d 5.9.0, kubectl and Helm. It uses
`rancher/k3s:v1.36.4-k3s1`, `ghcr.io/k3d-io/k3d-tools:5.9.0`,
`amazon/dynamodb-local:latest` and [Moto 5.2.7](https://docs.getmoto.org/en/latest/docs/server_mode.html)
(`motoserver/moto:5.2.7`). Moto supplies S3, SQS and the Python client used for
independent verification. Only the test image is built and removed. The cluster
uses a temporary kubeconfig and a single node. The stores live only in their pods.

The collector takes CPU and heap profiles from address-intake under HTTP load.
After the first analysis, the test pauses DynamoDB Local until SQS reports
an in-flight delivery. It kills the analyzer with SIGKILL, resumes the database,
kills the collector and waits for both containers to restart. A redelivery and
another collection must succeed. The test removes the service annotation to
drain the pipeline, then checks both generations of logs against the stores.

- Loss means a collection logged as sent without its DynamoDB completion marker.
  Unexpected markers also fail the run. This does not cover samples interrupted
  before enqueue or a node or storage failure.
- Duplicate processing means multiple first writes for the same collection ID
  or repeated stored occurrences for a fingerprint and service. A second delivery
  is expected and counted separately.
- Both queues must drain. The audit reads every referenced object, checks its
  content hash and requires a stored regex-hot occurrence. It does not run the
  proposer or publish a PR. No part of this test validates hosted AWS.

## Configuration

Both commands need `-moto-endpoint=http://IP:port` and the analyzer also needs
`-dynamodb-endpoint=http://IP:port`. Use literal loopback or private IPs.
The collector chart takes `motoEndpoint` and `networkPolicy.extraEgress`.
Use a dedicated, disposable emulator pair. Startup initializes the
`brasa-profiles` bucket, `brasa` queue, `brasa-dead` dead letter queue and
`brasa` table. The commands use fixed dummy credentials. Keep these unauthenticated
emulators off public networks. The analyzer still needs `-source` for concat-loop.

## Store contracts

Run the shared contracts against a fresh disposable Moto instance. The tests
use random resource names. Removing the container removes the test data.

```sh
export DOCKER_CONTEXT=colima-brasa
id=$(docker run --rm -d --pull never -p 127.0.0.1::5000 motoserver/moto:5.2.7)
trap 'docker stop "$id"' EXIT
export BRASA_MOTO_ENDPOINT="http://$(docker port "$id" 5000)"
curl -fsS --retry 10 --retry-connrefused "$BRASA_MOTO_ENDPOINT/moto-api/" >/dev/null
go test -race -tags integration -count=1 ./internal/store/aws
```
