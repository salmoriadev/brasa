#!/usr/bin/env bash
# Collects one CPU and one heap profile of each service of this module in Linux
# containers, one service at a time, into <output>/<service>/.
#
#   examples/eval2/collect-linux.sh <new output directory> [service...]
#
# The conditions are the ones of examples/collect-linux.sh: the service has 2
# CPUs, and the load runs in another container, in the same network, so that it
# does not use them. CPUS (2), CPU_SECONDS (5), WARMUP_SECONDS (2), WORKERS (8)
# and IMAGE (golang:1.27) may be set in the environment. The image is never pulled.
# MODULE (eval2) may be eval, to try the script with the first evaluation set.
set -euo pipefail

if [ $# -lt 1 ]; then
	echo "usage: $0 <new output directory> [service...]" >&2
	exit 2
fi
cpus=${CPUS:-2}
cpu_seconds=${CPU_SECONDS:-5}
warmup_seconds=${WARMUP_SECONDS:-2}
workers=${WORKERS:-8}
image=${IMAGE:-golang:1.27}
module=${MODULE:-eval2}

root=$(cd "$(dirname "$0")/../.." && pwd)
case $module in eval | eval2) ;; *) echo "unknown module: $module" >&2; exit 2 ;; esac
module_dir=$root/examples/$module
mkdir -p "$(dirname "$1")"
mkdir "$1" # fails if it exists, so that no result is replaced
output=$(cd "$1" && pwd)
shift
if [ $# -eq 0 ]; then
	for file in "$module_dir"/*/testdata/requests.txt; do
		set -- "$@" "$(basename "${file%/testdata/requests.txt}")"
	done
fi
for service in "$@"; do
	[ -f "$module_dir/$service/testdata/requests.txt" ] || { echo "unknown service: $service" >&2; exit 2; }
done

# Docker runs in a virtual machine that only sees the home directory.
mkdir -p "$root/.tmp"
work=$(mktemp -d "$root/.tmp/linux.XXXXXX")
name=brasa-eval2-$$
cleanup() {
	status=$?
	trap - EXIT INT TERM
	if [ "$status" -ne 0 ]; then docker logs "$name" 2>&1 | tail -n 20 >&2 || true; fi
	docker rm -f "$name" "$name-load" >/dev/null 2>&1 || true
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

arch=$(docker version --format '{{.Server.Arch}}')
for package in load "$module"; do
	(cd "$root/examples/$package" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$work/$package" .)
done

{
	echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "commit: $(git -C "$root" rev-parse HEAD)"
	echo "settings: module=$module cpus=$cpus cpu_seconds=$cpu_seconds warmup_seconds=$warmup_seconds workers=$workers"
	echo "go: $(go env GOVERSION), linux/$arch"
	echo "image: $(docker image inspect --format '{{.Id}}' "$image")"
	echo "docker host: $(docker info --format '{{.OperatingSystem}}, {{.KernelVersion}}, {{.NCPU}} CPUs')"
	echo "machine: $(uname -srm), load before: $(uptime | sed 's/.*average[s]*: *//')"
	if command -v pmset >/dev/null; then echo "power: $(pmset -g batt | tr '\n' ' ')"; fi
} >"$output/conditions.txt"

for service in "$@"; do
	out=$output/$service
	mkdir -p "$out" "$work/out"
	cp "$module_dir/$service/testdata/requests.txt" "$work/requests.txt"
	docker run -d --pull never --name "$name" --network none --read-only --cpus "$cpus" \
		-v "$work/$module:/service:ro" "$image" \
		/service -service "$service" -addr 127.0.0.1:8080 -debug-addr 127.0.0.1:6060 >/dev/null
	docker run --rm --pull never --name "$name-load" --network "container:$name" -v "$work:/work" "$image" bash -euc "
		for _ in \$(seq 100); do curl -so /dev/null http://127.0.0.1:6060/debug/pprof/ && break; sleep 0.1; done
		/work/load -target http://127.0.0.1:8080 -duration $((warmup_seconds + cpu_seconds + 2))s -workers $workers </work/requests.txt >/work/out/load.txt 2>&1 &
		sleep $warmup_seconds
		curl -fsS -o /work/out/cpu.pb.gz 'http://127.0.0.1:6060/debug/pprof/profile?seconds=$cpu_seconds'
		curl -fsS -o /work/out/heap.pb.gz 'http://127.0.0.1:6060/debug/pprof/heap?gc=1'
		wait %1"
	docker rm -f "$name" >/dev/null
	mv "$work/out"/* "$out/"
	for kind in cpu heap; do
		if gzip -dc "$out/$kind.pb.gz" | grep -aqF -e "$HOME" -e "$root"; then
			echo "$service: the $kind profile contains a local path" >&2
			exit 1
		fi
	done
	echo "$service: $(cat "$out/load.txt")"
done
