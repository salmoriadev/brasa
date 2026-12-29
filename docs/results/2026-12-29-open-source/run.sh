#!/usr/bin/env bash
# Run from the Brasa root. Keep all generated files out of the checkout's results.
set -euo pipefail
export DOCKER_CONTEXT=colima-brasa
here=$(cd "$(dirname "$0")" && pwd)
work=$PWD/.tmp/open-source
mkdir -p "$work"
image=golang:1.27
[[ $(docker image inspect "$image" --format '{{.Id}}') == sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a ]] || exit 1

container() {
    docker run --rm --pull never --read-only --user "$(id -u):$(id -g)" \
        --cpus 2 --memory 2g --memory-swap 2g --pids-limit 256 \
        --security-opt no-new-privileges --cap-drop ALL --tmpfs /tmp:exec,size=1g \
        -e HOME=/tmp/home -e GOTOOLCHAIN=local -e GOENV=off -e GOWORK=off \
        -e GOMAXPROCS=2 -e GOTELEMETRY=off -e GOMODCACHE=/mods \
        -v "$src:/src:ro" "$@"
}

check_source() {
    src=$work/$project
    [[ $(git -C "$src" rev-parse HEAD) == "$sha" && -z $(git -C "$src" status --porcelain --ignored) ]]
}

analyze() {
    "$work/brasa" analyze -service "$id" -source "$src" \
        -module "$(awk '$1=="module"{print $2;exit}' "$src/go.mod")" \
        -cpu "$profiles/cpu.pb.gz" -heap "$profiles/heap.pb.gz" -format json
}

measure() {
    id=$project-$label
    profiles=$work/raw/$id
    mkdir -p "$work/cache/$project" "$work/mods/$project" "$work/raw"
    mkdir "$profiles"
    echo "$id"
    container --network none -e GOPROXY=off -e GOCACHE=/cache \
        -v "$work/mods/$project:/mods:ro" -v "$work/cache/$project:/cache" \
        -v "$profiles:/out" -w "/src/$pkg" "$image" timeout -k 5s 240s \
        go test -trimpath -buildvcs=false -mod=readonly -o /tmp/bench.test \
        -run '^$' -bench "^Benchmark($names)$" -benchtime="$duration" -count=1 \
        -timeout 150s -cpuprofile=/out/cpu.pb.gz -memprofile=/out/heap.pb.gz . \
        >"$work/$id.log" 2>&1 || { cat "$work/$id.log" >&2; return 1; }
    for file in "$profiles"/{cpu,heap}.pb.gz; do
        [[ -s $file && ! -L $file ]]
        gzip -dc "$file" | LC_ALL=C grep -aF -e "$HOME" -e '/Users/' -e '/home/' >/dev/null && return 1
    done
    analyze >"$work/$id.json"
}

case ${1:-} in
    clone)
        while read -r project repo tag sha license; do
            GIT_TERMINAL_PROMPT=0 GIT_CONFIG_GLOBAL=/dev/null git -c credential.helper= \
                -c core.hooksPath=/dev/null clone -q --depth 1 --single-branch \
                --branch "$tag" "https://github.com/$repo.git" "$work/$project"
            check_source
        done <"$here/projects.txt"
        ;;
    pilot|measure|replay)
        go build -o "$work/brasa" ./cmd/brasa
        if [[ $1 == pilot ]]; then
            src=$PWD/examples/address-intake
            project=example label=address pkg=address names=Parse duration=4s
            measure
            exit
        fi
        ;;
    deps) ;;
    *) echo 'usage: run.sh clone|pilot|deps|measure|replay' >&2; exit 2 ;;
esac
[[ $1 != clone ]] || exit 0
while read -r project repo tag sha license; do
    check_source
    if [[ $1 == deps ]]; then
        dir=.
        if [[ $project == goldmark ]]; then dir=_benchmark/go; fi
        mkdir -p "$work/mods/$project"
        container --network bridge -e GOPROXY=https://proxy.golang.org \
            -v "$work/mods/$project:/mods" -w "/src/$dir" "$image" \
            timeout -k 5s 180s go mod download
        continue
    fi
    while read -r name label pkg duration names; do
        [[ $name == "$project" ]] || continue
        if [[ $1 == measure ]]; then
            measure
        else
            id=$project-$label
            profiles=$here/raw/$id
            analyze >"$work/$id.replay"
            cmp "$profiles/analysis.json" "$work/$id.replay"
            echo "$id identical"
        fi
    done <"$here/packages.txt"
done <"$here/projects.txt"
