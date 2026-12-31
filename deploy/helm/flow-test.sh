#!/usr/bin/env bash
# DOCKER_CONTEXT=colima-brasa deploy/helm/flow-test.sh
# Uses cached images only. See flow.md for prerequisites and measurement scope.
set -euo pipefail
fail() { echo "FAIL: $*" >&2; exit 1; }
# GitHub's machines are disposable, so the default Docker is safe there.
case "${CI:-}:${DOCKER_CONTEXT:-}" in
 *:colima-brasa | true:default) ;;
 *) fail "use DOCKER_CONTEXT=colima-brasa" ;;
esac
for tool in docker k3d kubectl helm go; do command -v "$tool" >/dev/null || fail "missing $tool"; done
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cd "$root"
moto=motoserver/moto:5.2.7
ddb=amazon/dynamodb-local:latest
k3s=rancher/k3s:v1.36.4-k3s1
tools=ghcr.io/k3d-io/k3d-tools:$(k3d version | awk '/^k3d version/{sub(/^v/,"",$3);print $3}')
docker image inspect "$moto" "$ddb" "$k3s" "$tools" >/dev/null
DOCKER_HOST=$(docker context inspect "$DOCKER_CONTEXT" --format '{{.Endpoints.docker.Host}}')
export DOCKER_HOST DOCKER_SOCK=/var/run/docker.sock
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig"
cluster=brasa-16-$$-$RANDOM
node=k3d-$cluster-server-0
image=brasa-flow:$cluster
created=0
built=0
load=""
cleanup() {
 status=$?
 trap - EXIT INT TERM
 if [ -n "$load" ]; then kill "$load" 2>/dev/null || true; wait "$load" 2>/dev/null || true; fi
 if [ "$created" = 1 ]; then
  if [ "$status" != 0 ] && [ -s "$KUBECONFIG" ]; then
   kubectl get pods -A -o wide || true
   kubectl -n brasa logs deployment/brasa --tail=20 || true
   kubectl -n brasa logs analyzer --tail=20 || true
   tail -5 "$work/load.log" 2>/dev/null || true
  fi
  k3d cluster delete "$cluster" || status=1
 fi
 if [ "$built" = 1 ]; then docker image rm "$image" >/dev/null || status=1; fi
 rm -rf "$work"
 exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if docker image inspect "$image" >/dev/null 2>&1 ||
 docker network inspect "k3d-$cluster" >/dev/null 2>&1 ||
 docker volume inspect "k3d-$cluster-images" >/dev/null 2>&1 ||
 k3d cluster get "$cluster" >/dev/null 2>&1; then
 fail "name already in use: $cluster"
fi
echo "== building $cluster"
export CGO_ENABLED=0 GOOS=linux
GOARCH=$(docker version --format '{{.Server.Arch}}')
export GOARCH
mkdir "$work/image"
for name in collector analyzer; do go build -trimpath -o "$work/image/$name" "./cmd/$name"; done
for name in address-intake load; do go -C "examples/$name" build -trimpath -o "$work/image/$name" .; done
printf 'FROM scratch\nCOPY . /\nUSER 65532:65532\nENTRYPOINT ["/collector"]\n' >"$work/image/Dockerfile"
docker build -q -t "$image" "$work/image"
built=1
created=1
k3d cluster create "$cluster" --image "$k3s" --no-lb --api-port 127.0.0.1:random --wait --timeout 180s \
 --kubeconfig-update-default=false --kubeconfig-switch-context=false \
 --k3s-arg '--disable=traefik,metrics-server,local-storage,coredns@server:0'
k3d kubeconfig get "$cluster" >"$KUBECONFIG"
# Import directly to the single node, without pulling a tools image.
for ref in "$image" "$moto" "$ddb"; do
 docker image save "$ref" | docker exec -i "$node" ctr -n k8s.io images import -
done
"$root/deploy/helm/wait-ready.sh"
kubectl create namespace shop
kubectl create namespace brasa
k() { kubectl -n brasa "$@"; }
pod() {
 local name=$1 ref=$2
 shift 2
 k run "$name" --image="$ref" --image-pull-policy=Never \
  --overrides='{"spec":{"automountServiceAccountToken":false}}' "$@"
}
pod moto "$moto"
pod dynamo "$ddb" -- -jar DynamoDBLocal.jar -inMemory -sharedDb
kubectl -n shop run address-intake --image="$image" --image-pull-policy=Never \
 --overrides='{"spec":{"automountServiceAccountToken":false}}' \
 --labels=app.kubernetes.io/name=address-intake --annotations=brasa/enabled=true \
 --annotations=brasa/module=github.com/salmoriadev/brasa/examples/address-intake \
 --command -- /address-intake -addr :8080 -debug-host 0.0.0.0
sed s/shipping-quote/address-intake/g deploy/helm/examples/service-networkpolicy.yaml | kubectl apply -f -
# Neither the emulator pods nor the analyzer need a route off the cluster.
k apply -f - <<'YAML'
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: local-storage}
spec:
  podSelector:
    matchExpressions:
      - {key: run, operator: In, values: [moto, dynamo, analyzer]}
  policyTypes: [Egress]
  egress:
    - to:
        - podSelector:
            matchExpressions:
              - {key: run, operator: In, values: [moto, dynamo]}
      ports: [{port: 5000}, {port: 8000}]
YAML
k wait --for=condition=Ready pod/moto pod/dynamo --timeout=90s
kubectl -n shop wait --for=condition=Ready pod/address-intake --timeout=90s
motoIP=$(k get pod moto -o jsonpath='{.status.podIP}')
dbIP=$(k get pod dynamo -o jsonpath='{.status.podIP}')
k exec moto -- python -c 'import socket,sys,time
for host,port in [("127.0.0.1",5000),(sys.argv[1],8000)]:
 for i in range(60):
  try:
   socket.create_connection((host,port),1).close()
   break
  except OSError:
   time.sleep(1)
 else: sys.exit("emulator not ready")' "$dbIP"
pod analyzer "$image" --command -- /analyzer -moto-endpoint="http://$motoIP:5000" \
 -dynamodb-endpoint="http://$dbIP:8000" -visibility=10s -concurrency=1
k wait --for=condition=Ready pod/analyzer --timeout=60s
kubectl -n shop exec -i address-intake -- /load -target http://127.0.0.1:8080 -workers 8 -duration 180s \
 < examples/address-intake/testdata/requests.txt >"$work/load.log" 2>&1 &
load=$!
cat >"$work/values.yaml" <<YAML
replicas: 1
image: {repository: brasa-flow, tag: $cluster, pullPolicy: Never}
namespaces: [shop]
motoEndpoint: http://$motoIP:5000
collector: {interval: 8s, spread: 0s, cpuDuration: 5s}
networkPolicy:
  extraEgress:
    - to: [{podSelector: {matchLabels: {run: moto}}}]
      ports: [{port: 5000, protocol: TCP}]
YAML
helm install brasa deploy/helm/brasa-collector -n brasa -f "$work/values.yaml" --wait --timeout 90s
collector=$(k get pods -l app.kubernetes.io/name=brasa-collector -o jsonpath='{.items[0].metadata.name}')
task() {
 local id
 id=$(k get pod "$1" -o jsonpath='{.status.containerStatuses[0].containerID}')
 [[ "$id" == containerd://* ]] || fail "missing container ID"
 shift
 docker exec "$node" ctr -n k8s.io tasks "$@" "${id#containerd://}"
}
wait_log() {
 for _ in $(seq 60); do
  if k logs "$1" 2>/dev/null | grep -F "$2" >/dev/null; then return; fi
  sleep 1
 done
 fail "$1 did not log $2"
}
audit() { k exec -i moto -- python -c "$(cat deploy/helm/flow-audit.py)" "$1" "$dbIP"; }
wait_log analyzer '"msg":"analyzed"'
echo "== hold the next delivery open, then kill both processes"
task dynamo pause
audit inflight </dev/null
task analyzer kill --signal SIGKILL
task dynamo resume
task "$collector" kill --signal SIGKILL
for name in analyzer "$collector"; do
 for _ in $(seq 60); do
  if [ "$(k get pod "$name" -o jsonpath='{.status.containerStatuses[0].restartCount}')" = 1 ]; then break; fi
  sleep 1
 done
 [ "$(k get pod "$name" -o jsonpath='{.status.containerStatuses[0].lastState.terminated.exitCode}')" = 137 ] || fail "$name was not killed"
 k logs "$name" --previous >>"$work/events"
done
wait_log analyzer '"attempt":2'
wait_log "$collector" '"msg":"collected"'
kubectl -n shop annotate pod/address-intake brasa/enabled-
# Let any final round finish, then wait for a round without a target.
wait_log "$collector" '"services":0'
sleep 2
for name in analyzer "$collector"; do
 [ "$(k get pod "$name" -o jsonpath='{.status.containerStatuses[0].restartCount}')" = 1 ] || fail "unexpected restart count for $name"
 k logs "$name" >>"$work/events"
done
kill -0 "$load" || fail "load stopped early"
audit check <"$work/events"
echo "PASS: both processes restarted under load"
