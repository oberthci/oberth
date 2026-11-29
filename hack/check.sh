#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
export GOTMPDIR=${GOTMPDIR:-$HOME/.cache/go-tmp}
export TMPDIR=$GOTMPDIR
mkdir -p "$GOTMPDIR"
source hack/steps.sh

store_check() {
    command -v bao >/dev/null || failure 1 'store-check requires bao on PATH'
    local output status=0
    # GOFLAGS also reaches the signed-fixture rebuild inside the test process.
    output=$(run env GOFLAGS="$GOFLAGS -tags=store_integration" go test -v -race -count=1 -timeout=10m ./cmd/oberth -run '^TestComposedStoreRefusesConditionedPathFromBranchPod$') || status=$?
    printf '%s\n' "$output"
    ((status == 0)) || exit "$status"
    [[ $output == *'--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod ('* ]] || failure 1 'store-check did not pass the real-store condition test'
}

tests() {
    local required=${1:-${OBERTH_REQUIRE_HOLD_NAMESPACES:-0}}
    # The command-line package approaches the default 10-minute limit in landing checks.
    # Local checks require namespaces; sandboxed CI reports unavailable tests visibly.
    run env OBERTH_REQUIRE_HOLD_NAMESPACES="$required" go test -v -race -count=1 -timeout=20m ./...
    run go -C test/ordering test -race -count=1 -timeout=10m ./...
    run env GOOS=darwin GOARCH=arm64 go vet -p=2 -buildvcs=false ./cmd/oberth/... ./internal/client/... ./internal/installer/... ./agent/...
    run go vet -p=2 -buildvcs=false -tags base_image_qualification ./internal/sshserver ./cmd/oberth-release
    run python3 -I -m unittest discover -s hack -p 'test_history.py'
    run python3 -I -m unittest discover -s hack -p 'test_gate.py'
    run python3 -I -m unittest discover -s hack -p 'test_ui.py'
    run python3 -I -m unittest discover -s hack -p 'test_docs.py'
    run python3 -I -m unittest discover -s hack/guards -p 'test_*.py'
    run python3 -I -m unittest discover -s hack/plans -p 'test_*.py'
    run python3 -I -m unittest discover -s hack/base-image -p 'test_*.py'
}
lint() {
    local pin tool
    pin=$(cat hack/lint-version)
    tool=${GOLANGCI_LINT:-$PWD/hack/lint-tool.sh}
    if [[ $("$tool" version --short) != "${pin#v}" ]]; then
        printf 'FAIL: require linter %s; install: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@%s\n' "$pin" "$pin" >&2
        exit 1
    fi
    run "$tool" run --config .golangci.yml ./...
}
guards() {
    python3 -I hack/guards/run.py || exit "$?"
}
case ${1:-check} in
    test) tests ;;
    store-check) store_check ;;
    lint) lint ;;
    lint-selftest) run python3 -I hack/test_lint.py ;;
    guards) guards ;;
    check) run python3 -I hack/plans/parity.py --check; store_check; tests 1; lint; guards; run bash hack/ui-check.sh ;;
    *) printf 'usage: %s test|store-check|lint|lint-selftest|guards|check\n' "$0" >&2; exit 2 ;;
esac
