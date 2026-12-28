#!/usr/bin/env bash
# Runs the evaluation services under load and stores one CPU and one heap profile
# of each in .tmp/eval-profiles/<service>/, with metadata.json.
#
#   examples/eval/collect-profiles.sh                 every service
#   examples/eval/collect-profiles.sh labels search   only the ones named
#
# It follows examples/collect-profiles.sh, but runs one service at a time, so that
# 17 of them do not compete for the machine. OUTPUT, CPU_SECONDS (5),
# WARMUP_SECONDS (2), PROCS (2) and WORKERS (8) may be set in the environment.
set -euo pipefail

cpu_seconds=${CPU_SECONDS:-5}
warmup_seconds=${WARMUP_SECONDS:-2}
procs=${PROCS:-2}
workers=${WORKERS:-8}

root=$(cd "$(dirname "$0")/../.." && pwd)
eval_dir=$root/examples/eval
output=${OUTPUT:-$root/.tmp/eval-profiles}

if [ $# -eq 0 ]; then
	for file in "$eval_dir"/*/testdata/requests.txt; do
		set -- "$@" "$(basename "${file%/testdata/requests.txt}")"
	done
fi
for service in "$@"; do
	if [ ! -f "$eval_dir/$service/testdata/requests.txt" ]; then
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

address() { # log file, field
	local value
	for _ in $(seq 100); do
		value=$(sed -n "s/^listening .*$2=\([^ ]*\).*/\1/p" "$1")
		if [ -n "$value" ]; then
			echo "$value"
			return
		fi
		sleep 0.1
	done
	echo "the service did not start" >&2
	return 1
}

# -trimpath keeps local directories out of the profiles.
echo "building"
(cd "$eval_dir" && go build -trimpath -o "$work/eval" .)
(cd "$root/examples/load" && go build -trimpath -o "$work/load" .)

case $(uname -s) in
Darwin) cpu=$(sysctl -n machdep.cpu.brand_string) ;;
*) cpu=$(sed -n 's/^model name[^:]*: //p' /proc/cpuinfo 2>/dev/null | head -n 1) ;;
esac

for service in "$@"; do
	out=$work/$service.out
	log=$work/$service.log
	mkdir "$out"
	date=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	load_average=$(uptime | sed 's/.*average[s]*: *//; s/[, ].*//')

	# Port 0 makes the system choose free ports; the service prints them.
	(cd "$work" && GOMAXPROCS=$procs exec ./eval -service "$service" -addr 127.0.0.1:0 -debug-addr 127.0.0.1:0) >"$log" 2>&1 &
	server=$!
	addr=$(address "$log" addr)
	debug=$(address "$log" debug)

	"$work/load" -target "http://$addr" -duration "$((warmup_seconds + cpu_seconds + 2))s" -workers "$workers" \
		<"$eval_dir/$service/testdata/requests.txt" >"$work/load-$service.log" 2>&1 &
	load=$!
	sleep "$warmup_seconds"
	fetch "$out/cpu.pb.gz" "http://$debug/debug/pprof/profile?seconds=$cpu_seconds"
	fetch "$out/heap.pb.gz" "http://$debug/debug/pprof/heap?gc=1"
	wait "$load"
	kill "$server"
	wait "$server"

	cat >"$out/metadata.json" <<JSON
{
  "service": "$service",
  "collected_at": "$date",
  "go_version": "$(cd "$eval_dir" && go env GOVERSION)",
  "commit": "$(git -C "$root" rev-parse --short HEAD)$(git -C "$root" diff --quiet HEAD -- examples || echo -dirty)",
  "platform": "$(go env GOOS)/$(go env GOARCH)",
  "machine": "${cpu:-unknown}, $(getconf _NPROCESSORS_ONLN) CPUs",
  "os_release": "$(uname -sr)",
  "load_average_before": "$load_average",
  "gomaxprocs": $procs,
  "cpu_seconds": $cpu_seconds,
  "warmup_seconds": $warmup_seconds,
  "workers": $workers,
  "load": "$(cat "$work/load-$service.log")"
}
JSON
	for kind in cpu heap; do
		profile=$out/$kind.pb.gz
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
	mkdir -p "$output/$service"
	mv "$out"/* "$output/$service/"
	echo "$service: $(cat "$work/load-$service.log")"
done
echo "profiles written to $output"
