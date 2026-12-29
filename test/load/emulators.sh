#!/usr/bin/env bash
# One run with fresh emulators. Never reuse or overwrite a previous result.
# DOCKER_CONTEXT=colima-brasa test/load/emulators.sh 40 .tmp/simulated-pilot
set -euo pipefail
if [ "${DOCKER_CONTEXT:-}" != colima-brasa ]; then
    echo "set DOCKER_CONTEXT=colima-brasa" >&2
    exit 2
fi
if [ "$#" != 2 ] || ! [[ "$1" =~ ^[1-9][0-9]*$ ]]; then
    echo "usage: $0 <number of simulated services> <new output directory>" >&2
    exit 2
fi
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cd "$root"
mkdir -p "$(dirname "$2")"
mkdir "$2"
out=$(cd "$2" && pwd)
moto=motoserver/moto:5.2.7
ddb=amazon/dynamodb-local:latest
work=$(mktemp -d)
cleanup() {
    status=$?
    trap - EXIT INT TERM
    for file in "$work/moto" "$work/ddb"; do
        if [ -s "$file" ]; then
            docker rm -fv "$(cat "$file")" >/dev/null || status=1
        fi
    done
    rm -rf "$work"
    printf 'elapsed_seconds=%d\nexit=%d\n' "$SECONDS" "$status" >>"$out/conditions.txt"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

{
    echo "commit=$(git rev-parse HEAD)"
    echo "simulated_services=$1"
    echo "Collector and workers stop within one process, without SIGKILL."
    go version
    docker info --format 'Docker {{.ServerVersion}}, {{.Architecture}}, {{.NCPU}} CPUs, {{.MemTotal}} bytes'
    docker image inspect --format '{{index .RepoTags 0}} {{.Id}}' "$moto" "$ddb"
} >"$out/conditions.txt"
go build -o "$work/load" ./test/load

docker run -d --pull never --cidfile "$work/moto" -p 127.0.0.1::5000 "$moto" >/dev/null
docker run -d --pull never --cidfile "$work/ddb" -p 127.0.0.1::8000 "$ddb" \
    -jar DynamoDBLocal.jar -inMemory -sharedDb >/dev/null
motoURL=http://$(docker port "$(cat "$work/moto")" 5000)
dbURL=http://$(docker port "$(cat "$work/ddb")" 8000)
# DynamoDB Local answers an unsigned request with HTTP 400 when ready.
for url in "$motoURL/moto-api/" "$dbURL"; do
    curl --noproxy '*' -s --retry 10 --retry-all-errors --retry-delay 1 \
        --max-time 3 "$url" >/dev/null
done
echo "Starting $1 simulated services on fresh emulators"
"$work/load" -services "$1" -moto-endpoint "$motoURL" -dynamodb-endpoint "$dbURL" \
    -details "$2/details.csv" -v 2>"$out/events.jsonl" | tee "$out/report.txt"
