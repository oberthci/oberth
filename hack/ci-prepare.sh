#!/usr/bin/env bash
set -Eeuo pipefail
cd "${BASH_SOURCE[0]%/*}/.."
source hack/gate-tools.sh
kind=${1:?CI compilation kind required}
output=${CI_PREPARED:?CI compilation output required}
[[ ! -e $output ]] || { echo 'CI compilation output exists; use a fresh run.' >&2; exit 1; }
export TMPDIR="$GOTMPDIR"
mkdir -p "$GOTMPDIR" "${output%/*}" "${CHECK_ARTIFACTS:?}"
stage=$(mktemp -d "${output%/*}/.compile.XXXXXX")
trap 'find "$stage" -depth -delete' EXIT
export CHECK_ARTIFACTS
CHECK_ARTIFACTS=$(mktemp -d "$CHECK_ARTIFACTS/compile-$kind.XXXXXX")
timed() {
    local name=$1 started=$SECONDS result=0
    shift
    "$@" || result=$?
    printf 'check-clock: stage=%s wall=%ss status=%s\n' "$name" "$((SECONDS-started))" "$result" >> "$CHECK_ARTIFACTS/prepare.clock"
    return "$result"
}
timed tools gate_tools go
export CI_PREPARED=$stage
export OBERTH_CLI="$stage/oberth" OBERTH_TEST_GIT="$stage/git"
timed source python3 -B -I hack/ci_artifacts.py --record "$stage"
case $kind in
    go)
        fixture_args=(stage "$stage/git-fixtures")
        if [[ -f .oberth/cold-cache ]]; then fixture_args+=(--cold); fi
        timed git-fixtures python3 -B -I hack/git_fixtures.py "${fixture_args[@]}"
        export OBERTH_TEST_GIT="$stage/git-fixtures/2.56.0/bin/git"
        timed base-image bash hack/base-image/check.sh --base "$RELEASE_BASE" --pin .oberth/pins/base-image.digest --git-out "$stage/base-git"
        mv "$stage/base-git/git" "$stage/git"
        rmdir "$stage/base-git"
        timed product go build -p=1 -o "$stage/oberth" ./cmd/oberth
        timed race-compile python3 -B -I hack/check_go.py --ci-shard prepare
        ;;
    browser) timed browser-compile python3 -B -I hack/check_go.py --ci-shard prepare-browser ;;
    *) echo 'Unknown CI compilation kind.' >&2; exit 2 ;;
esac
mv "$stage" "$output"
trap - EXIT
