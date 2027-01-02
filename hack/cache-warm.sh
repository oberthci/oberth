#!/usr/bin/env bash
set -Eeuo pipefail
cache=${CI_CACHE_DIR:-/cache}
seed=${CI_SEED_DIR:-/cache-seed}
mkdir -p "$cache/build" "$cache/tmp" "$seed/modules" "$seed/build"
if [[ ${1:-} == walk ]]; then
    python3 -I hack/cache-seed.py "$seed/build" "$cache/build"
    go mod download
    go mod download -modfile=hack/tools/crane.mod
    exit 0
fi
mkdir -p "$cache/golangci-lint" "$seed/golangci-lint"
mkdir -p "$cache/git-fixtures" "$seed/git-fixtures"
seed_age=unknown
if [[ ! -f ${CI_COLD_FILE:-.oberth/cold-cache} ]]; then
    python3 -I hack/cache-seed.py --verify "$seed/git-fixtures" "$cache/git-fixtures"
    python3 -I hack/cache-seed.py --build "$seed/build" "$cache/build"
    python3 -I hack/cache-seed.py --build "$seed/golangci-lint" "$cache/golangci-lint"
    if read -r revision run 2>/dev/null <"$seed/build.revision" &&
       [ -n "$revision" ] && [ -n "$run" ] &&
       behind=$(git rev-list --count --end-of-options "$revision..HEAD" -- 2>/dev/null); then
        seed_age="Go seed from $revision ($run), $behind commits behind"
        if [ "$behind" -eq 0 ] && [ "$revision" != "$(git rev-parse HEAD)" ]; then
            seed_age="Go seed from $revision ($run), newer than this commit"
        fi
    fi
fi
printf '%s\n' "$seed_age"
go mod download
go -C test/ordering mod download
go -C test/walk/fixture mod download
native=$(go list -m -json github.com/argoproj/argo-workflows/v4 | python3 -c 'import json,sys; print(json.load(sys.stdin)["Dir"])')
cp "$native/go.mod" "$cache/tmp/argo.mod"
cp "$native/go.sum" "$cache/tmp/argo.sum"
go mod download -modfile="$cache/tmp/argo.mod"
for modfile in hack/tools/go.mod hack/tools/crane.mod hack/tools/deadcode.mod; do
    go mod download -modfile="$modfile"
done
