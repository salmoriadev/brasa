#!/usr/bin/env bash
# Measures the p99 of one example service with and without collection.
#
#   test/load/overhead/run.sh <new output directory>
#
# PAIRS (40), RATE (500 requests per second), SERVICE (invoice-export) and PROCS
# (2) may be set in the environment. 40 pairs take about 11 minutes. For a result,
# the machine must be plugged in and idle. It needs Go and k6.
set -euo pipefail

if [ $# -ne 1 ]; then
	echo "usage: $0 <new output directory>" >&2
	exit 2
fi
pairs=${PAIRS:-40}
rate=${RATE:-500}
service=${SERVICE:-invoice-export}
procs=${PROCS:-2}

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
mkdir -p "$(dirname "$1")"
mkdir "$1" # fails if it exists, so that no result is replaced
output=$(cd "$1" && pwd)
requests=$root/examples/$service/testdata/requests.txt
[ -f "$requests" ] || { echo "unknown service: $service" >&2; exit 2; }

work=$(mktemp -d)
server=
cleanup() {
	status=$?
	trap - EXIT INT TERM
	if [ -n "$server" ]; then
		kill "$server" 2>/dev/null || true
		wait "$server" || true
	fi
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

(cd "$root/examples/$service" && go build -trimpath -o "$work/service" .)
(cd "$root" && go build -o "$work/overhead" ./test/load/overhead)

GOMAXPROCS=$procs "$work/service" -addr 127.0.0.1:0 -debug-port 0 >"$work/service.log" 2>&1 &
server=$!
for _ in $(seq 100); do
	grep -q '^listening ' "$work/service.log" && break
	sleep 0.1
done
address() { sed -n "s/^listening .*$1=\([^ ]*\).*/\1/p" "$work/service.log"; }
[ -n "$(address addr)" ] || { cat "$work/service.log" >&2; exit 1; }

{
	echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "commit: $(git -C "$root" rev-parse --short HEAD)$(git -C "$root" diff --quiet HEAD || echo -dirty)"
	echo "command: PAIRS=$pairs RATE=$rate SERVICE=$service PROCS=$procs test/load/overhead/run.sh"
	echo "system: $(uname -srm), $(getconf _NPROCESSORS_ONLN) CPUs"
	echo "versions: $(go env GOVERSION), $(k6 version | head -n 1)"
	echo "load before: $(uptime | sed 's/.*average/average/')"
	if command -v pmset >/dev/null; then echo "power: $(pmset -g batt | head -n 1)"; fi
} | tee "$output/environment.txt"

k6 run --quiet --no-usage-report --out "csv=$output/samples.csv.gz" \
	-e "PAIRS=$pairs" -e "RATE=$rate" -e "REQUESTS=$requests" \
	-e "TARGET=http://$(address addr)" -e "DEBUG=http://$(address debug)" \
	"$here/overhead.js" >"$output/k6.txt" 2>&1 || { cat "$output/k6.txt" >&2; exit 1; }
"$work/overhead" "$output/samples.csv.gz" | tee "$output/summary.txt"
