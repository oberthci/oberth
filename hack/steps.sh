#!/usr/bin/env bash
# Shared command reporting and on-disk temporary space for tooling.
set -Eeuo pipefail
failure() {
    printf "FAIL (%s): %s\n" "$1" "$2" >&2
    exit "$1"
}
trap 'failure "$?" "$BASH_COMMAND"' ERR
export GOTMPDIR="${GOTMPDIR:-$HOME/.cache/go-tmp}"
mkdir -p "$GOTMPDIR"
export TMPDIR="${TMPDIR:-$GOTMPDIR}"
if [[ -z ${CHECK_P:-} ]]; then
    cores=$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || printf 3)
    CHECK_P=$((cores / 3))
    ((CHECK_P > 0)) || CHECK_P=1
    ((CHECK_P <= 8)) || CHECK_P=8
fi
export CHECK_P CHECK_PARALLEL=${CHECK_PARALLEL:-12} CHECK_SHARDS=${CHECK_SHARDS:-6}
for setting in CHECK_P CHECK_PARALLEL CHECK_SHARDS; do
    [[ ${!setting} =~ ^[1-9][0-9]*$ ]] || failure 2 "$setting must be a positive integer"
done
export GOFLAGS="${GOFLAGS:-} -p=$CHECK_P -buildvcs=false"
run() {
    printf '+'
    printf ' %q' "$@"
    printf '\n'
    local started=$SECONDS status=0
    "$@" || status=$?
    printf 'elapsed: %ss\n' "$((SECONDS - started))"
    if ((status)); then
        printf "FAIL (%s):" "$status" >&2
        printf " %q" "$@" >&2
        printf "\n" >&2
        exit "$status"
    fi
}
