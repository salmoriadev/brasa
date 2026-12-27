#!/usr/bin/env bash
# Builds the example services, applies load and stores one CPU and one heap
# profile of each in testdata/profiles/<service>/, with metadata.json.
#
#   examples/collect-profiles.sh                  every service, at the same time
#   examples/collect-profiles.sh invoice-export   only the ones named
#
# CPU_SECONDS (5), WARMUP_SECONDS (2), PROCS (2) and WORKERS (8) may be set in
# the environment. Existing profiles are replaced only if everything succeeds.
set -euo pipefail

cpu_seconds=${CPU_SECONDS:-5}
warmup_seconds=${WARMUP_SECONDS:-2}
procs=${PROCS:-2}
workers=${WORKERS:-8}

root=$(cd "$(dirname "$0")/.." && pwd)
examples=$root/examples
output=$root/testdata/profiles

if [ $# -eq 0 ]; then
	for file in "$examples"/*/testdata/requests.txt; do
		set -- "$@" "$(basename "${file%/testdata/requests.txt}")"
	done
fi
for service in "$@"; do
	if [ ! -f "$examples/$service/testdata/requests.txt" ]; then
		echo "unknown service: $service" >&2
		exit 2
	fi
done

# A profile records where the binary was. TMPDIR may be under a home directory.
work=$(mktemp -d /tmp/profiles.XXXXXX)

# Stops only the jobs of this shell that are still running.
cleanup() {
	status=$?
	trap - EXIT INT TERM
	for pid in $(jobs -pr); do kill "$pid" 2>/dev/null || true; done
	wait
	if [ "$status" -ne 0 ]; then
		for log in "$work"/*.log; do
			[ -s "$log" ] && { echo "--- $(basename "$log")" >&2; tail -n 20 "$log" >&2; }
		done
	fi
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fetch() { curl --silent --show-error --fail --max-time $((cpu_seconds + 30)) --output "$1" "$2"; }

# Waits for every process given and fails if one of them failed.
wait_all() {
	local failed=0 pid
	for pid in "$@"; do wait "$pid" || failed=1; done
	return "$failed"
}

# -trimpath keeps local directories out of the profiles.
echo "building"
builds=()
for name in load "$@"; do
	(cd "$examples/$name" && exec go build -trimpath -o "$work/$name" .) >"$work/build-$name.log" 2>&1 &
	builds+=($!)
done
wait_all "${builds[@]}"

# Port 0 makes the system choose free ports; each service prints them.
for service in "$@"; do
	mkdir "$work/$service.out"
	(cd "$work" && GOMAXPROCS=$procs exec "./$service" -addr 127.0.0.1:0 -debug-port 0) >"$work/$service.log" 2>&1 &
done

address() { # service, field
	local tries value
	for tries in $(seq 100); do
		value=$(sed -n "s/^listening .*$2=\([^ ]*\).*/\1/p" "$work/$1.log")
		if [ -n "$value" ]; then
			echo "$value"
			return
		fi
		sleep 0.1
	done
	echo "$1 did not start" >&2
	return 1
}

echo "applying load to: $*"
date=$(date -u +%Y-%m-%dT%H:%M:%SZ)
load_average=$(uptime | sed 's/.*average[s]*: *//; s/[, ].*//')
load_seconds=$((warmup_seconds + cpu_seconds + 2))
loads=()
for service in "$@"; do
	addr=$(address "$service" addr)
	"$work/load" -target "http://$addr" -duration "${load_seconds}s" -workers "$workers" \
		<"$examples/$service/testdata/requests.txt" >"$work/load-$service.log" 2>&1 &
	loads+=($!)
done

sleep "$warmup_seconds"
echo "collecting ${cpu_seconds}s of CPU"
collections=()
for service in "$@"; do
	debug=$(address "$service" debug)
	{
		fetch "$work/$service.out/cpu.pb.gz" "http://$debug/debug/pprof/profile?seconds=$cpu_seconds" &&
			fetch "$work/$service.out/heap.pb.gz" "http://$debug/debug/pprof/heap?gc=1"
	} >"$work/collect-$service.log" 2>&1 &
	collections+=($!)
done
wait_all "${collections[@]}"
wait_all "${loads[@]}"

case $(uname -s) in
Darwin) cpu=$(sysctl -n machdep.cpu.brand_string) ;;
*) cpu=$(sed -n 's/^model name[^:]*: //p' /proc/cpuinfo 2>/dev/null | head -n 1) ;;
esac
for service in "$@"; do
	cat >"$work/$service.out/metadata.json" <<JSON
{
  "service": "$service",
  "collected_at": "$date",
  "go_version": "$(cd "$examples/$service" && go env GOVERSION)",
  "platform": "$(go env GOOS)/$(go env GOARCH)",
  "machine": "${cpu:-unknown}, $(getconf _NPROCESSORS_ONLN) CPUs",
  "os_release": "$(uname -sr)",
  "load_average_before": "$load_average",
  "gomaxprocs": $procs,
  "cpu_seconds": $cpu_seconds,
  "warmup_seconds": $warmup_seconds,
  "workers": $workers,
  "load": "$(cat "$work/load-$service.log")",
  "collected_together": "$*"
}
JSON
	for kind in cpu heap; do
		profile=$work/$service.out/$kind.pb.gz
		go tool pprof -raw "$profile" >"$work/raw.txt" 2>"$work/pprof.log"
		# A sample line is a list of values, a colon and a list of locations.
		if ! grep -Eq '^ +[0-9]+ +[0-9]+.*: [0-9]+' "$work/raw.txt"; then
			echo "$service: the $kind profile has no samples" >&2
			exit 1
		fi
		if gzip -dc "$profile" | grep -aqF -e "$HOME" -e "$root"; then
			echo "$service: the $kind profile contains a local path" >&2
			exit 1
		fi
	done
done

for service in "$@"; do
	mkdir -p "$output/$service"
	mv "$work/$service.out"/* "$output/$service/"
	echo "$service: $(cat "$work/load-$service.log")"
done
echo "profiles written to testdata/profiles"
