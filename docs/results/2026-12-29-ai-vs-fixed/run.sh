#!/usr/bin/env bash
# Runs PLAN.md once. From the root of the repository, with the machine plugged in
# and idle. The key is read from the macOS Keychain and given only to the command
# that uses it.
set -euo pipefail
out=${1:?usage: run.sh <new output directory>}
fail() { echo "run: $*" >&2; exit 1; }
[ ! -e "$out" ] || fail "$out already exists"
[ -z "$(git status --porcelain)" ] || fail "there are uncommitted changes"
[ -z "$(docker ps -q)" ] || fail "there are containers running"
pmset -g batt | grep -q "AC Power" || fail "the machine is on battery"
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$out/work
mkdir "$work"
go build -o "$work/brasa" ./cmd/brasa
commit=$(git rev-parse HEAD)

conditions() {
	echo "== $1: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	uptime | sed 's/.*load averages/load averages/'
	pmset -g batt | head -1
	pmset -g therm
}
{
	echo "commit $commit"
	go version
	sysctl -n machdep.cpu.brand_string
	docker version --format 'docker {{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}'
	docker info --format 'docker machine: {{.NCPU}} CPUs, {{.MemTotal}} bytes'
	conditions start
} >"$out/conditions.txt"

propose() { # name, service, further flags
	local name=$1 service=$2 code=0
	shift 2
	"$work/brasa" propose -commit "$commit" -module "examples/$service" -finding "$work/$service.json" \
		-workdir "$work/tmp" -format json -output "$out/$name.json" "$@" \
		>"$out/$name.txt" 2>"$work/$name.log" || code=$?
	echo "$name exit=$code" | tee -a "$out/exits.txt"
}
mkdir "$work/tmp"
for pair in address-intake:regex-package-variable invoice-export:concat-builder; do
	service=${pair%%:*}
	python3 -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1]))["finding"]))' \
		"testdata/patches/good-${pair#*:}/case.json" >"$work/$service.json"
	propose "$service-fixed" "$service" -author fixed
	for n in 1 2 3; do
		GEMINI_API_KEY="$(security find-generic-password -s brasa-gemini -w)" \
			propose "$service-ai-$n" "$service" -author ai -model gemini-3.6-flash \
			-input-price 0.75 -output-price 3.75 -max-calls 3
	done
	conditions "after $service" >>"$out/conditions.txt"
done
