#!/usr/bin/env bash
# Materialize verified run inputs privately before starting any test command.
git_fixture_inputs() {
    local directory
    directory=$(python3 -B -I hack/git_fixtures.py check "${1:-}") || return
    export OBERTH_TEST_GIT_FIXTURES="$directory"
    export OBERTH_TEST_GIT="${OBERTH_TEST_GIT:-$directory/2.56.0/bin/git}"
}

ci_inputs() {
    local result=3 private
    export CI_PRODUCT=
    if [[ -n ${CI_PREPARED:-} ]]; then
        private=$(mktemp -d "$GOTMPDIR/ci-inputs.XXXXXX")
        result=0
        python3 -B -I hack/ci_artifacts.py "$CI_PREPARED" "$private" || result=$?
        case $result in
            0) export CI_PRODUCT="$private/oberth" CI_INPUT_ROOT="$PWD" ;;
            3) ;; # A live source/overlay edit needs the existing fresh build path.
            *) return "$result" ;;
        esac
        export OBERTH_TEST_GIT="$private/git-fixtures/2.56.0/bin/git"
        git_fixture_inputs "$private/git-fixtures"
        return
    fi
    # A resumed step keeps its scratch; the Git output must be a new directory.
    private=$(mktemp -d "$GOTMPDIR/ci-git.XXXXXX")
    bash hack/base-image/check.sh --base "$RELEASE_BASE" --pin .oberth/pins/base-image.digest --git-out "$private/git"
    export OBERTH_TEST_GIT="$private/git/git"
}
