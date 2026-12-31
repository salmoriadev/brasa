#!/usr/bin/env bash
# Tests the measurement of CPU limits in a real cluster, under load: the services
# that are held back are reported, and the one with room is not. The services
# are explained in examples/quote-limited/README.md.
#
# It creates its own k3d cluster and removes it at the end. It never uses the
# current kubectl context: the credentials go to a temporary file.
#
#   ALLOW_IMAGE_PULLS=1 DOCKER_CONTEXT=colima-brasa deploy/helm/throttling-test.sh
#
# Needs k3d, kubectl, helm, docker, jq and Go. It downloads the k3s images if they
# are missing, which is why ALLOW_IMAGE_PULLS is required.
set -euo pipefail

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cluster=brasa-15-$$
work=$(mktemp -d)
images=("brasa-collector:$cluster" "brasa-example-quote-limited:$cluster")
export KUBECONFIG=$work/kubeconfig

fail() { echo "FAIL: $*" >&2; exit 1; }

[ "${ALLOW_IMAGE_PULLS:-}" = 1 ] || fail "set ALLOW_IMAGE_PULLS=1 to let k3d download its images"
[ -n "${DOCKER_CONTEXT:-}" ] || fail "set DOCKER_CONTEXT, so that the wrong Docker is not used"
for tool in k3d kubectl helm docker jq go; do command -v "$tool" >/dev/null || fail "$tool is not installed"; done

# k3d reads DOCKER_HOST. DOCKER_SOCK is the path inside the virtual machine.
DOCKER_HOST=$(docker context inspect "$DOCKER_CONTEXT" --format '{{.Endpoints.docker.Host}}')
export DOCKER_HOST DOCKER_SOCK=/var/run/docker.sock
unset DOCKER_CONTEXT

created=0
cleanup() {
	status=$?
	if [ "$status" -ne 0 ] && [ "$created" = 1 ]; then
		kubectl get pods -A -o wide || true
		kubectl -n brasa logs -l app.kubernetes.io/name=brasa-collector --prefix --tail=30 || true
	fi
	[ "$created" = 0 ] || k3d cluster delete "$cluster" || true
	docker rmi "${images[@]}" >/dev/null 2>&1 || true
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT

echo "== build"
case $(docker info --format '{{.Architecture}}') in
	aarch64 | arm64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "unknown architecture" ;;
esac
mkdir "$work/collector" "$work/service"
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go -C "$root" build -trimpath -o "$work/collector/collector" ./cmd/collector
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go -C "$root/examples/quote-limited" build -trimpath -o "$work/service/service" .
docker build -q -f "$root/cmd/collector/Dockerfile" -t "${images[0]}" "$work/collector"
printf 'FROM scratch\nCOPY service /service\nUSER 65532:65532\nENTRYPOINT ["/service", "-addr", ":8080", "-debug-host", "0.0.0.0"]\n' >"$work/service/Dockerfile"
docker build -q -t "${images[1]}" "$work/service"

echo "== cluster"
created=1
k3d cluster create "$cluster" --agents 1 --no-lb --wait --timeout 180s --kubeconfig-update-default=false \
	--k3s-arg '--disable=traefik,metrics-server@server:0'
k3d kubeconfig get "$cluster" >"$KUBECONFIG"
k3d image import --cluster "$cluster" "${images[@]}"
"$root/deploy/helm/wait-ready.sh"

echo "== services"
kubectl create namespace shop
kubectl create namespace brasa
deploy() { # deploy <service> <node> <replicas> <container settings, as JSON>
	kubectl apply -f - <<-YAML
		apiVersion: apps/v1
		kind: Deployment
		metadata: {name: $1, namespace: shop}
		spec:
		  replicas: $3
		  selector: {matchLabels: {app.kubernetes.io/name: $1}}
		  template:
		    metadata:
		      labels: {app.kubernetes.io/name: $1}
		      annotations: {brasa/enabled: "true"}
		    spec:
		      nodeName: k3d-$cluster-$2
		      automountServiceAccountToken: false
		      containers:
		        - name: service
		          image: ${images[1]}
		          imagePullPolicy: Never
		          env: $(jq -c .env <<<"$4")
		          resources: {requests: {cpu: 10m}, limits: $(jq -c .limits <<<"$4")}
	YAML
}
# One pod of quote-limited gets no load: the other one must be the one reported.
deploy quote-limited agent-0 2 '{"env": [], "limits": {"cpu": "500m"}}'
deploy quote-roomy server-0 1 '{"env": [], "limits": {"cpu": "2"}}'
# A busy machine with 4 CPUs cannot use 2 of them here, so the limit is 1.
deploy quote-threads server-0 1 '{"env": [{"name": "GOMAXPROCS", "value": "6"}], "limits": {"cpu": "1"}}'
deploy quote-unlimited agent-0 1 '{"env": [], "limits": {}}'
for service in limited roomy threads unlimited; do kubectl -n shop rollout status "deployment/quote-$service" --timeout=120s; done

echo "== load"
# load <service> <clients> <pause>: from the node, which has a shell and reaches
# the pods. It ends with the cluster. The unlimited service also gets it.
load() {
	ip=$(kubectl -n shop get pods -l "app.kubernetes.io/name=quote-$1" -o jsonpath='{.items[0].status.podIP}')
	order='{"grams":[500,870,1240,1610,1980,2350,2720,3090,3460,3830,4200,4570,4940,5310]}'
	docker exec "k3d-$cluster-server-0" wget -q -O /dev/null --post-data "$order" "http://$ip:8080/splits" || fail "quote-$1 does not answer"
	for _ in $(seq "$2"); do
		docker exec -d "k3d-$cluster-server-0" sh -c "while :; do wget -q -O /dev/null --post-data '$order' http://$ip:8080/splits; sleep $3; done"
	done
}
load limited 1 0.02
load roomy 1 0.02
load unlimited 1 0.02
load threads 6 0

echo "== collector"
helm install brasa "$root/deploy/helm/brasa-collector" --namespace brasa --wait --timeout 120s \
	--set replicas=1 --set image.tag="$cluster" --set image.pullPolicy=Never --set testStorage=true \
	--set collector.interval=30s --set collector.spread=1s --set collector.cpuDuration=1s \
	--set throttling.enabled=true

can() { # can <verb> <resource> [subresource]: prints yes or no
	kubectl auth can-i "$1" "$2" ${3:+--subresource="$3"} --as=system:serviceaccount:brasa:brasa 2>/dev/null || true
}
[ "$(can get nodes metrics)" = yes ] || fail "the collector cannot read the metrics"
[ "$(can get nodes proxy)$(can create nodes proxy)$(can get nodes)$(can get secrets)" = nononono ] || fail "the collector can do more than it needs"
echo "PASS: the collector can get nodes/metrics, and not nodes/proxy, nodes or secrets"

# The first round has nothing to compare with.
for _ in $(seq 120); do
	kubectl -n brasa logs deployment/brasa >"$work/log" 2>/dev/null || true
	[ "$(grep -c '"msg":"round finished"' "$work/log")" -lt 2 ] || break
	sleep 1
done
grep '"msg":"collected"' "$work/log" | jq -c '{service, replicas, throttling}'
! grep -q 'CPU limits not measured' "$work/log" || fail "a kubelet was not read"
first=$(grep '"msg":"collected"' "$work/log" | head -4 | jq -c 'select(.throttling != null)')
[ -z "$first" ] || fail "the first round has an answer: $first"

loaded=$(kubectl -n shop get pods -l app.kubernetes.io/name=quote-limited -o jsonpath='{.items[0].metadata.name}')
got=$(grep '"msg":"collected"' "$work/log" | jq -r 'select(.service == "shop/quote-limited") | "\(.replicas) \(.throttling.pod)"' | tail -1)
[ "$got" = "2 $loaded" ] || fail "quote-limited: replicas and pod are '$got', not '2 $loaded'"

BRASA_COLLECTOR_LOG=$work/log \
	BRASA_EXPECT="shop/quote-limited=found shop/quote-threads=found shop/quote-roomy=clean shop/quote-unlimited=insufficient_data" \
	go -C "$root" test -count=1 -v -run '^TestThrottlingInCluster$' ./deploy/helm || fail "the rule did not conclude what was expected"
echo "ALL PASSED"
