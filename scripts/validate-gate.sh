#!/usr/bin/env bash
# Measures the gate: every case of testdata/patches once, then 50 A/A runs, half
# in each service that has a patch. Takes about an hour. Run it with the machine
# plugged in and idle, from the root of the repository:
#
#   DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh DIRECTORY
#
# DIRECTORY gets the raw results. It must not exist: a measurement is never
# overwritten or mixed with another.
set -euo pipefail

out=${1:?usage: scripts/validate-gate.sh DIRECTORY}
aa_runs=25

fail() { echo "validate-gate: $*" >&2; exit 1; }
[ ! -e "$out" ] || fail "$out already exists"
[ -z "$(git status --porcelain)" ] || fail "there are uncommitted changes; the results must match a commit"
[ -z "$(docker ps -q)" ] || fail "there are containers running, which would disturb the benchmarks"
if command -v pmset >/dev/null; then
	pmset -g batt | grep -q "AC Power" || fail "the machine is on battery"
	if [ -z "${BRASA_AWAKE:-}" ]; then
		BRASA_AWAKE=1 exec caffeinate -is "$0" "$@"
	fi
fi

work=$PWD/.tmp/validate
mkdir -p "$work" "$out"
go build -o "$work/brasa" ./cmd/brasa
go build -o "$work/gatecheck" ./scripts/gatecheck

conditions() {
	echo "== $1: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	uptime
	if command -v pmset >/dev/null; then pmset -g batt | head -1; pmset -g therm; fi
}
{
	echo "commit $(git rev-parse HEAD)"
	go version
	uname -srm
	if command -v sysctl >/dev/null; then sysctl -n machdep.cpu.brand_string hw.ncpu hw.memsize 2>/dev/null || true; fi
	docker version --format 'docker {{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}'
	docker info --format 'docker machine: {{.NCPU}} CPUs, {{.MemTotal}} bytes'
	conditions start
} >"$out/conditions.txt"

"$work/gatecheck" -brasa "$work/brasa" -workdir "$work/patches" -output "$out/patches.json" | tee "$out/patches.txt"
conditions "after the patches" >>"$out/conditions.txt"

for name in regex-package-variable concat-builder; do
	case_file=testdata/patches/good-$name/case.json
	module=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["module_dir"])' "$case_file")
	python3 -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1]))["finding"]))' "$case_file" >"$work/finding.json"
	service=${module##*/}
	code=0
	"$work/brasa" verify -aa "$aa_runs" -module "$module" -finding "$work/finding.json" -workdir "$work/aa" \
		-format json -output "$out/aa-$service.json" 2>"$work/aa.log" | tee "$out/aa-$service.txt" || code=$?
	# A complete A/A measurement exits with 3, because it accepts no patch.
	[ "$code" -eq 3 ] || { cat "$work/aa.log" >&2; fail "the A/A of $service failed with exit code $code"; }
	conditions "after the A/A of $service" >>"$out/conditions.txt"
done
