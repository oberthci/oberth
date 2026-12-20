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
    printf 'check-clock: stage=%s wall=%ss status=%s\n' "$name" "$((SECONDS-started))" "$result" | tee -a "$CHECK_ARTIFACTS/prepare.clock"
    return "$result"
}
verify_base_index() {
    local sum
    sum=$(sha256sum < "$RELEASE_BASE/index.json") || return
    if [[ sha256:${sum%% *} != "$(<.oberth/pins/base-image.digest)" ]]; then
        printf 'Prepared base index does not match the source pin.\n' >&2
        return 1
    fi
}
timed tools gate_tools go
export CI_PREPARED=$stage
export OBERTH_CLI="$stage/oberth"
timed source python3 -B -I hack/ci_artifacts.py --record "$stage"
case $kind in
    go)
        # prepare-base verified the layout. Bind that handoff to this checkout
        # before reusing it for the race-test build.
        timed base-index verify_base_index
        fixture_args=(stage "$stage/git-fixtures")
        if [[ -f .oberth/cold-cache ]]; then fixture_args+=(--cold); fi
        timed git-fixtures python3 -B -I hack/git_fixtures.py "${fixture_args[@]}"
        export OBERTH_TEST_GIT="$stage/git-fixtures/2.56.0/bin/git"
        timed product go build -p=1 -o "$stage/oberth" ./cmd/oberth
        timed race-compile python3 -B -I hack/check_go.py --ci-shard prepare
        if [[ -f $CHECK_ARTIFACTS/go-packages.clock ]]; then
            awk '/^check-clock: stage=prepare-(packages|controller|native-compile) /' "$CHECK_ARTIFACTS/go-packages.clock"
        fi
        ;;
    browser) timed browser-compile python3 -B -I hack/check_go.py --ci-shard prepare-browser ;;
    *) echo 'Unknown CI compilation kind.' >&2; exit 2 ;;
esac
mv "$stage" "$output"
trap - EXIT
