#!/usr/bin/env bash
# Asks for the proposals that had no answer in run-1, as in the second part of
# PLAN.md. From the root of the repository, with the machine plugged in.
set -euo pipefail
out=${1:?usage: complete.sh <new output directory>}
here=$(cd "$(dirname "$0")" && pwd)
fail() { echo "complete: $*" >&2; exit 1; }
[ ! -e "$out" ] || fail "$out already exists"
[ -z "$(git status --porcelain)" ] || fail "there are uncommitted changes"
[ -z "$(docker ps -q)" ] || fail "there are containers running"
pmset -g batt | grep -q "AC Power" || fail "the machine is on battery"
mkdir -p "$out/work/tmp"
out=$(cd "$out" && pwd)
go build -o "$out/work/brasa" ./cmd/brasa
commit=$(git rev-parse HEAD)
conditions() { echo "== $1: $(date -u +%Y-%m-%dT%H:%M:%SZ) $(uptime | sed 's/.*load averages/load averages/') $(pmset -g batt | head -1)"; }
{ echo "commit $commit"; conditions start; } >"$out/conditions.txt"

unanswered() { grep -q '"outcome": *"proposal_unavailable"' "$1"; }
for pass in 1 2 3; do
	for n in 1 2 3; do
		for before in "$here"/run-1/*-ai-"$n".json; do
			name=$(basename "$before" .json)
			unanswered "$before" || continue
			[ ! -e "$out/$name.json" ] || unanswered "$out/$name.json" || continue
			[ "$SECONDS" -lt 6000 ] || { conditions "out of time" >>"$out/conditions.txt"; exit 0; }
			finding=$here/findings/${name%-ai-*}.json
			module=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["module"].rsplit("/", 1)[1])' "$finding")
			code=0
			GEMINI_API_KEY="$(security find-generic-password -s brasa-gemini -w)" \
				"$out/work/brasa" propose -commit "$commit" -module "examples/$module" -finding "$finding" \
				-workdir "$out/work/tmp" -format json -output "$out/$name.json" -author ai -model gemini-3.6-flash \
				-input-price 0.75 -output-price 3.75 -max-calls 3 >"$out/$name.txt" 2>"$out/work/$name.log" || code=$?
			echo "pass $pass $name exit=$code" | tee -a "$out/exits.txt"
			if unanswered "$out/$name.json"; then sleep 120; fi
		done
	done
	conditions "after pass $pass" >>"$out/conditions.txt"
done
