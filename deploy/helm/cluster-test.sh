#!/usr/bin/env bash
# Tests the collector in a real cluster: it collects from 5 services, and goes on
# after the node of the leader freezes.
#
# It creates its own k3d cluster and removes it at the end. It never uses the
# current kubectl context: the credentials go to a temporary file.
#
#   ALLOW_IMAGE_PULLS=1 DOCKER_CONTEXT=colima-brasa deploy/helm/cluster-test.sh
#
# Needs k3d, kubectl, helm, docker and Go. It downloads the k3s images, which is
# why ALLOW_IMAGE_PULLS is required. The collector must have a storage connected
# in cmd/collector/sink.go; without it the pods stop and this test fails.
set -euo pipefail

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cluster=brasa-13-$$
work=$(mktemp -d)
paused=""
export KUBECONFIG=$work/kubeconfig

fail() { echo "FAIL: $*" >&2; exit 1; }

[ "${ALLOW_IMAGE_PULLS:-}" = 1 ] || fail "set ALLOW_IMAGE_PULLS=1 to let k3d download its images"
[ -n "${DOCKER_CONTEXT:-}" ] || fail "set DOCKER_CONTEXT, so that the wrong Docker is not used"
for tool in k3d kubectl helm docker go; do command -v "$tool" >/dev/null || fail "$tool is not installed"; done

# k3d reads DOCKER_HOST. DOCKER_SOCK is the path inside the virtual machine.
DOCKER_HOST=$(docker context inspect "$DOCKER_CONTEXT" --format '{{.Endpoints.docker.Host}}')
export DOCKER_HOST DOCKER_SOCK=/var/run/docker.sock
unset DOCKER_CONTEXT

created=0
cleanup() {
	status=$?
	[ -z "$paused" ] || docker unpause "$paused" >/dev/null 2>&1 || true
	if [ "$status" -ne 0 ] && [ "$created" = 1 ]; then
		kubectl get pods -A -o wide || true
		kubectl -n brasa logs -l app.kubernetes.io/name=brasa-collector --prefix --tail=30 || true
	fi
	[ "$created" = 0 ] || k3d cluster delete "$cluster" || true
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
export CGO_ENABLED=0 GOOS=linux GOARCH=$arch
mkdir "$work/collector"
go -C "$root" build -trimpath -o "$work/collector/collector" ./cmd/collector
docker build -q -f "$root/cmd/collector/Dockerfile" -t "brasa-collector:$cluster" "$work/collector"
images=("brasa-collector:$cluster")
modules=(address-intake invoice-export product-search shipping-quote)
for module in "${modules[@]}"; do
	# The examples open the profiling port on the loopback only. A copy is changed
	# to open it on the address of the pod.
	cp -R "$root/examples/$module" "$work/$module"
	sed -i.bak 's/net.JoinHostPort("127.0.0.1", strconv.Itoa(debugPort))/net.JoinHostPort("", strconv.Itoa(debugPort))/' "$work/$module/server.go"
	! cmp -s "$work/$module/server.go" "$work/$module/server.go.bak" || fail "$module/server.go changed: update this script"
	mkdir "$work/$module.image"
	go -C "$work/$module" build -trimpath -o "$work/$module.image/service" .
	printf 'FROM scratch\nCOPY service /service\nUSER 65532:65532\nENTRYPOINT ["/service", "-addr", ":8080"]\n' >"$work/$module.image/Dockerfile"
	docker build -q -t "brasa-example-$module:$cluster" "$work/$module.image"
	images+=("brasa-example-$module:$cluster")
done

echo "== cluster"
# The collectors run on the agents and the services on the server, so freezing
# the node of the leader does not affect the services or the API.
created=1
k3d cluster create "$cluster" --agents 2 --no-lb --wait --timeout 180s --kubeconfig-update-default=false \
	--k3s-arg '--disable=traefik,metrics-server@server:0' \
	--k3s-arg '--node-taint=node-role.kubernetes.io/control-plane:NoSchedule@server:0'
k3d kubeconfig get "$cluster" >"$KUBECONFIG"
k3d image import --cluster "$cluster" "${images[@]}"

echo "== services"
kubectl create namespace shop
kubectl create namespace brasa
deploy() { # deploy <service> <module>
	kubectl apply -f - <<-YAML
		apiVersion: apps/v1
		kind: Deployment
		metadata: {name: $1, namespace: shop}
		spec:
		  replicas: 2
		  selector: {matchLabels: {app.kubernetes.io/name: $1}}
		  template:
		    metadata:
		      labels: {app.kubernetes.io/name: $1}
		      annotations:
		        brasa/enabled: "true"
		        brasa/port: "6060"
		        brasa/module: github.com/salmoriadev/brasa/examples/$2
		    spec:
		      nodeName: k3d-$cluster-server-0
		      automountServiceAccountToken: false
		      containers:
		        - name: service
		          image: brasa-example-$2:$cluster
		          imagePullPolicy: Never
	YAML
}
for module in "${modules[@]}"; do deploy "$module" "$module"; done
deploy shipping-quote-eu shipping-quote
services=("${modules[@]}" shipping-quote-eu)
kubectl apply -f "$root/deploy/helm/examples/service-networkpolicy.yaml"
for service in "${services[@]}"; do kubectl -n shop rollout status "deployment/$service" --timeout=120s; done

echo "== collector"
helm install brasa "$root/deploy/helm/brasa-collector" --namespace brasa --wait --timeout 120s \
	--set image.tag="$cluster" --set image.pullPolicy=Never \
	--set collector.interval=20s --set collector.spread=3s --set collector.cpuDuration=2s

# The identity of the leader is "<pod>_<random>".
leader() { kubectl -n brasa get lease brasa -o jsonpath='{.spec.holderIdentity}' 2>/dev/null | cut -d_ -f1; }

# Waits until the logs of a pod show a collection of each one of the services.
wait_for_all() { # wait_for_all <pod>
	for _ in $(seq 90); do
		missing=()
		logs=$(kubectl -n brasa logs "$1" 2>/dev/null || true)
		for service in "${services[@]}"; do
			grep '"msg":"collected"' <<<"$logs" | grep -qF "\"service\":\"shop/$service\"" || missing+=("$service")
		done
		[ "${#missing[@]}" -gt 0 ] || return 0
		sleep 1
	done
	fail "$1 did not collect: ${missing[*]}"
}

first=""
for _ in $(seq 60); do first=$(leader); [ -z "$first" ] || break; sleep 1; done
[ -n "$first" ] || fail "no leader"
wait_for_all "$first"
echo "PASS: $first collected from ${#services[@]} services"

node=$(kubectl -n brasa get pod "$first" -o jsonpath='{.spec.nodeName}')
others=$(kubectl -n brasa get pods -l app.kubernetes.io/name=brasa-collector -o jsonpath='{.items[*].spec.nodeName}')
[ "$(tr ' ' '\n' <<<"$others" | sort -u | wc -l)" -eq 2 ] || fail "the replicas share a node: $others"
echo "== freezing $node, where the leader is"
docker pause "$node" >/dev/null
paused=$node
start=$SECONDS
second=$first
for _ in $(seq 60); do
	second=$(leader)
	[ -z "$second" ] || [ "$second" = "$first" ] || break
	sleep 1
done
[ -n "$second" ] && [ "$second" != "$first" ] || fail "nobody took over in 60s"
echo "PASS: $second took over after $((SECONDS - start))s"
wait_for_all "$second"
echo "PASS: $second collected from ${#services[@]} services"

echo "== the old leader comes back"
docker unpause "$node" >/dev/null
paused=""
sleep 40
[ "$(leader)" = "$second" ] || fail "the old leader took the lease from a healthy one"
# Its log cannot have a collection after it saw that it lost the lease.
kubectl -n brasa logs "$first" >"$work/first.log" || fail "no logs of the old leader"
last=$(grep -E '"msg":"(collected|stopped leading)"' "$work/first.log" | tail -1)
grep -q 'stopped leading' <<<"$last" || fail "the old leader did not stop: $last"
echo "PASS: the old leader stopped and $second is still the leader"
echo "ALL PASSED"
