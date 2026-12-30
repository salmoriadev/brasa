#!/usr/bin/env bash
# The whole idea of Brasa in under three minutes, on one machine:
#
#   docs/demo/demo.sh
#
# It needs Go, Docker, Git and python3, and no API key or account. Nothing is
# published. The profiles and the AI patch were recorded before, and the
# benchmarks run now. Docker must see this directory, and needs 2 CPUs and 2 GB.
# The first run also downloads the pinned Go image. For numbers that mean
# something, plug the machine in and leave it idle.
set -euo pipefail
cd "$(dirname "$0")/../.."

fail() { echo "demo: $*" >&2; exit 1; }
for tool in go docker git python3; do
	command -v "$tool" >/dev/null || fail "$tool is not installed"
done
docker info >/dev/null 2>&1 || fail "Docker is not running"

mkdir -p .tmp
work=$(mktemp -d "$PWD/.tmp/demo.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir "$work/gate"
go build -o "$work/" ./cmd/brasa ./cmd/analyzer
start=$SECONDS

color='' reset=''
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
	"$work/brasa" help
	color=$'\e[1;38;5;208m' reset=$'\e[0m'
fi

title() { printf '\n%s== %s%s\n\n' "$color" "$*" "$reset"; }

title "1/4  Rank the waste of 17 example services, from recorded profiles"
modules=()
for d in docs/results/2026-12-29-rules-2/profiles/*/; do
	modules+=(-module "$(basename "$d")=github.com/salmoriadev/brasa/examples/eval2")
done
"$work/analyzer" -profiles docs/results/2026-12-29-rules-2/profiles -source examples/eval2 "${modules[@]}" >"$work/fleet.txt"
grep -E '^ +[0-9]+\. |^Same |^ +function ' "$work/fleet.txt" | sed 's|github.com/salmoriadev/brasa/examples/eval2/||'

title "2/4  Find the line in another service, address-intake"
profiles=testdata/profiles/address-intake
analyze=("$work/brasa" analyze -service address-intake -source examples/address-intake
	-cpu "$profiles/cpu.pb.gz" -heap "$profiles/heap.pb.gz")
"${analyze[@]}"
"${analyze[@]}" -format json >"$work/analysis.json"
python3 - "$work" <<'PY'
import json, sys
work = sys.argv[1]
findings = json.load(open(work + "/analysis.json"))["findings"]
json.dump(next(f for f in findings if f["rule"] == "regex-hot"), open(work + "/finding.json", "w"))
recorded = json.load(open("docs/results/2026-12-29-ai-vs-fixed/address-intake-ai-1.json"))
open(work + "/ai.diff", "w").write(recorded["result"]["patch"]["diff"])
PY

# gate PATCH AUTHOR WANTED_EXIT_CODE
gate() {
	local code=0
	"$work/brasa" verify -patch "$1" -author "$2" -finding "$work/finding.json" \
		-module examples/address-intake -workdir "$work/gate" 2>"$work/gate.log" || code=$?
	[ "$code" -eq "$3" ] || { cat "$work/gate.log" >&2; fail "the gate ended with $code, and $3 was expected"; }
}

title "3/4  Test a patch written by gemini-3.6-flash on 2026-12-29 (about 45 s)"
gate "$work/ai.diff" ai 0

title "4/4  Test a patch that is faster and passes the tests, but wastes memory (about 45 s)"
gate testdata/patches/bad-more-memory/patch.diff fixed 3

printf '\nDone in %d s. The first patch may become a pull request. The second may not.\n' "$((SECONDS - start))"
