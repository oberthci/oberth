#!/usr/bin/env bash
# Materialize verified run inputs privately before starting any test command.
ci_inputs() {
    local result=3 private
    export CI_PRODUCT=
    if [[ -n ${CI_PREPARED:-} ]]; then
        private=$(mktemp -d "$GOTMPDIR/ci-inputs.XXXXXX")
        result=0
        python3 -B -I hack/ci_artifacts.py "$CI_PREPARED" "$private" || result=$?
        case $result in
            0) export CI_PRODUCT="$private/oberth" OBERTH_TEST_GIT="$private/git" CI_INPUT_ROOT="$PWD"; return 0 ;;
            3) ;; # A live source/overlay edit needs the existing fresh build path.
            *) return "$result" ;;
        esac
    fi
    # A resumed step keeps its scratch; the Git output must be a new directory.
    private=$(mktemp -d "$GOTMPDIR/ci-git.XXXXXX")
    bash hack/base-image/check.sh --base "$RELEASE_BASE" --pin .oberth/pins/base-image.digest --git-out "$private/git"
    export OBERTH_TEST_GIT="$private/git/git"
}
