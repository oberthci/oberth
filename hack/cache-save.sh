#!/usr/bin/env bash
set -Eeuo pipefail
cache=${CI_CACHE_DIR:-/cache}
seed=${CI_SEED_DIR:-/cache-seed}
if [[ ${1:-} == walk ]]; then
    exec python3 -I hack/cache-seed.py "$cache/build" "$seed/build"
fi
if [[ ! -f ${CI_COLD_FILE:-.oberth/cold-cache} ]]; then
    python3 -I hack/cache-seed.py --build "$cache/build" "$seed/build"
    revision=$(git rev-parse HEAD)
    staging=$(mktemp "$seed/build.revision.XXXXXX")
    trap 'rm -f -- "$staging"' EXIT
    printf '%s %s\n' "$revision" "$SEED_WORKFLOW" >"$staging"
    mv -f -- "$staging" "$seed/build.revision"
    python3 -I hack/cache-seed.py --build "$cache/golangci-lint" "$seed/golangci-lint"
fi
python3 -I hack/cache-seed.py --verify "$cache/git-fixtures" "$seed/git-fixtures"
