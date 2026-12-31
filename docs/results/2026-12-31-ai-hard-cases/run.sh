#!/usr/bin/env bash
# Runs PLAN.md once. From the root of the repository, with the machine plugged in.
# The key is read from the macOS Keychain and given only to the command that uses
# it.
set -euo pipefail
out=${1:?usage: run.sh <new output directory>}
here=$(cd "$(dirname "$0")" && pwd)
fail() { echo "run: $*" >&2; exit 1; }
[ ! -e "$out" ] || fail "$out already exists"
[ -z "$(git status --porcelain)" ] || fail "there are uncommitted changes"
[ -z "$(docker ps -q)" ] || fail "there are containers running"
pmset -g batt | grep -q "AC Power" || fail "the machine is on battery"
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$out/work
mkdir -p "$work/tmp"
go build -o "$work/brasa" ./cmd/brasa
commit=$(git rev-parse HEAD)

conditions() {
	echo "== $1: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	uptime | sed 's/.*load averages/load averages/'
	pmset -g batt | head -1
}
{
	echo "commit $commit"
	go version
	sysctl -n machdep.cpu.brand_string
	docker version --format 'docker {{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}'
	docker info --format 'docker machine: {{.NCPU}} CPUs, {{.MemTotal}} bytes'
	conditions start
} >"$out/conditions.txt"

last=0
propose() { # name, case, further flags
	local name=$1 finding=$here/findings/$2.json module
	shift 2
	module=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["module"].rsplit("/", 1)[1])' "$finding")
	last=0
	"$work/brasa" propose -commit "$commit" -module "examples/$module" -finding "$finding" \
		-workdir "$work/tmp" -format json -output "$out/$name.json" "$@" \
		>"$out/$name.txt" 2>"$out/$name.log" || last=$?
	[ -s "$out/$name.log" ] || rm "$out/$name.log"
	echo "$name exit=$last" | tee -a "$out/exits.txt"
}

hard=()
for finding in "$here"/findings/*.json; do
	name=$(basename "$finding" .json)
	propose "$name-fixed" "$name" -author fixed
	[ "$last" -eq 0 ] || hard+=("$name")
done
conditions "after the fixed patches" >>"$out/conditions.txt"
for n in 1 2 3; do
	for name in "${hard[@]}"; do
		GEMINI_API_KEY="$(security find-generic-password -s brasa-gemini -w)" \
			propose "$name-ai-$n" "$name" -author ai -model gemini-3.6-flash \
			-input-price 0.75 -output-price 3.75 -max-calls 3
	done
	conditions "after AI round $n" >>"$out/conditions.txt"
done
