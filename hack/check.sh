#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
source hack/gate-tools.sh
gate_tools "${1:-check}" || exit 1
export GOTMPDIR=${GOTMPDIR:-$HOME/.cache/go-tmp}
mkdir -p "$GOTMPDIR"
source hack/steps.sh
source hack/check-group.sh
CHECK_LINT_CACHE=${GOLANGCI_LINT_CACHE:-}
if [[ -n ${CI_INPUT_ROOT:-} && $CI_INPUT_ROOT != "$PWD" ]]; then
    unset CI_PREPARED CI_PRODUCT CI_INPUT_ROOT CI_NATIVE_INVENTORY CI_EXECUTOR
fi

unset CI_PRODUCT

store_check() {
    command -v bao >/dev/null || failure 1 'store-check requires bao on PATH'
    local output status=0
    # GOFLAGS also reaches the signed-fixture rebuild inside the test process.
    output=$(run env GOFLAGS="$GOFLAGS -tags=store_integration" python3 -I hack/check_go.py --ci-shard store-check) || status=$?
    printf '%s\n' "$output"
    ((status == 0)) || exit "$status"
    [[ $output == *'--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod ('* ]] || failure 1 'store-check did not pass the real-store condition test'
}

python_tests() {
    local CHECK_GROUP_FAILURES=() CHECK_GROUP_STATUS=0
    check_one history run python3 -I -m unittest discover -s hack -p 'test_history.py'
    check_one gate run python3 -I -m unittest discover -s hack -p 'test_gate.py'
    if [[ ${1:-} != ci ]]; then
        check_one ui run python3 -I -m unittest discover -s hack -p 'test_ui.py'
    fi
    check_one docs run python3 -I -m unittest discover -s hack -p 'test_docs.py'
    check_one guard-tests run python3 -I -m unittest discover -s hack/guards -p 'test_*.py'
    check_one train run python3 -I -m unittest discover -s hack/train -p 'test_*.py'
    check_one base-image run python3 -I -m unittest discover -s hack/base-image -p 'test_*.py'
    checks_finish
}
plan_tests() {
    local CHECK_GROUP_FAILURES=() CHECK_GROUP_STATUS=0
    # The CI runner tests already run the complete plans suite from a
    # read-only source tree. Standalone checks also exercise the live tree.
    if [[ ${1:-} != ci ]]; then
        check_one plans run python3 -I -m unittest discover -s hack/plans -p 'test_*.py'
    fi
    check_one runner-tests run python3 -I -m unittest discover -s hack -p 'test_check*.py'
    checks_finish
}
build_cli() {
    if [[ -n ${CI_PRODUCT:-} ]]; then
        [[ $OBERTH_CLI = "$CI_PRODUCT" && -x $OBERTH_CLI ]] || failure 1 'Verified CI product is missing'
        return 0
    fi
    # One fresh product belongs to this check; caller handoffs are never reused.
    mkdir -p "$(dirname "$OBERTH_CLI")"
    run go build -p=1 -o "$OBERTH_CLI" ./cmd/oberth
    chmod 0555 "$OBERTH_CLI"
}
go_tests() {
    if [[ ${1:-} == store ]]; then lane store store_check; fi
    run python3 -I hack/check_go.py
}
vet() {
    local CHECK_GROUP_FAILURES=() CHECK_GROUP_STATUS=0
    check_one root run go vet ./...
    check_one fixture run go vet hack/checkfixture/main.go
    check_one darwin run env GOOS=darwin GOARCH=arm64 go vet ./cmd/oberth/... ./internal/client/... ./internal/installer/... ./agent/...
    check_one base-image run go vet -tags base_image_qualification ./internal/sshserver ./cmd/oberth-release
    checks_finish
}
workflow_checks() {
    local CHECK_GROUP_FAILURES=() CHECK_GROUP_STATUS=0
    check_one workflow run python3 -I hack/check_go.py --ci-shard workflow-0
    check_one vet vet
    check_one ordering run python3 -I hack/check_go.py --ci-shard ordering
    check_one git-floor run bash hack/git-floor.sh
    checks_finish
}
lint() {
    local pin tool checkout
    pin=$LINT_VERSION
    tool=${GOLANGCI_LINT:-$PWD/hack/lint-tool.sh}
    local cache=${CHECK_LINT_CACHE:-}
    if [[ -z $cache ]]; then
        # Cached diagnostics include absolute source paths. Reuse them only
        # inside the same physical checkout, even across trusted worktrees.
        checkout=$(pwd -P | git hash-object --stdin)
        cache="${CHECK_CACHE_DIR:-$(go env GOCACHE)/oberth-check}/lint/$(go env GOVERSION)/$pin/$checkout"
    fi
    mkdir -p "$cache"
    run env GOLANGCI_LINT_CACHE="$cache" "$tool" run --config .golangci.yml ./...
    # The browser tests compile only without the tag in that file. A flag cannot clear it.
    local -a browser=()
    mapfile -t browser < <(grep -rlE --include='*_test.go' '^//go:build !ci_go$' . | xargs -r -n1 dirname | sort -u)
    if ((${#browser[@]})); then
        sed '/^  build-tags:/d' .golangci.yml > "$cache/browser.yml"
        run env GOLANGCI_LINT_CACHE="$cache" "$tool" run --config "$cache/browser.yml" --path-mode abs "${browser[@]}"
    fi
}
guards() {
    local CHECK_GROUP_FAILURES=() CHECK_GROUP_STATUS=0
    check_one short-clocks run go test -count=1 ./hack/guards -run '^Test(ShortFixtureClocks|TrackedFixturesKeepShortClocksAfterStartup)$'
    check_one guards run python3 -I hack/guards/run.py "$@"
    (
        local -a config=(GIT_CONFIG_COUNT=0)
        local index key value count=0
        for ((index=0; index<${GIT_CONFIG_COUNT:-0}; index++)); do
            key=GIT_CONFIG_KEY_$index value=GIT_CONFIG_VALUE_$index
            if [[ ${!key} != user.name && ${!key} != user.email ]]; then
                config+=("GIT_CONFIG_KEY_$count=${!key}" "GIT_CONFIG_VALUE_$count=${!value}")
                count=$((count+1))
            fi
            unset "$key" "$value"
        done
        unset OBERTH_GUARDS_NAMES_FILE OBERTH_SECRETS_DIR
        config[0]="GIT_CONFIG_COUNT=$count"
        export "${config[@]}"
        check_one docs-go run go test -count=1 -timeout=120s ./pkg/argoworkflow -run '^Test(Documentation|ReleaseExample|OwnWorkflowsSubmitAdmission)'
        checks_finish
    )
}

# Logs survive scratch cleanup, including failed stages and package timings.
init_check() {
    CHECK_ROOT=$(mktemp -d "$GOTMPDIR/check.XXXXXX")
    # Browser singleton sockets must fit the Unix-domain socket path limit.
    CHECK_TMP_ROOT=$(mktemp -d /tmp/oc.XXXXXX)
    mkdir -p "${CHECK_ARTIFACTS:-$PWD/.cache/check}"
    CHECK_ARTIFACTS=$(mktemp -d "${CHECK_ARTIFACTS:-$PWD/.cache/check}/run.XXXXXX")
    export CHECK_ARTIFACTS
    CHECK_PIDS=()
    if [[ ${1:-} != store ]]; then
        export OBERTH_CLI="${CI_PRODUCT:-$CHECK_ROOT/product/oberth}"
    fi
    # Give each lane a process group, including gates that run sequentially.
    set -m
    trap finish_check EXIT
    trap 'cancel_check 15' TERM
    trap 'cancel_check 2' INT
    printf 'check: p=%s parallel=%s shards=%s artifacts=%s\n' "$CHECK_P" "$CHECK_PARALLEL" "$CHECK_SHARDS" "$CHECK_ARTIFACTS"
}
groups_alive() {
    ps -axo pgid=,stat= | awk -v groups="${CHECK_PIDS[*]}" '
        BEGIN { split(groups, ids); for (i in ids) active[ids[i]]=1 }
        $1 in active && $2 !~ /^Z/ { alive=1 }
        END { exit !alive }'
}
cancel_check() {
    local received=$1 pid deadline=$((SECONDS+5))
    trap '' TERM INT
    # Include a launch interrupted before start_lane recorded $!.
    for pid in $(jobs -p); do
        case " ${CHECK_PIDS[*]} " in
            *" $pid "*) ;;
            *) CHECK_PIDS+=("$pid") ;;
        esac
    done
    for pid in "${CHECK_PIDS[@]}"; do kill -TERM -- "-$pid" 2>/dev/null || :; done
    while groups_alive; do
        if ((SECONDS >= deadline)); then
            for pid in "${CHECK_PIDS[@]}"; do kill -KILL -- "-$pid" 2>/dev/null || :; done
            break
        fi
        sleep 0.05
    done
    for pid in "${CHECK_PIDS[@]}"; do wait "$pid" || :; done
    # A lane leader can exit before its descendants. Zombies hold no scratch.
    while groups_alive; do sleep 0.05; done
    CHECK_PIDS=()
    exit "$((128+received))"
}
finish_check() {
    local status=$?
    trap - EXIT
    local file
    for file in "$CHECK_ARTIFACTS"/*.clock; do
        [[ ! -f $file ]] || cat "$file"
    done
    find "$CHECK_ROOT" "$CHECK_TMP_ROOT" -depth -delete || status=1
    printf 'check-clock: total=%ss status=%s\n' "$SECONDS" "$status"
    exit "$status"
}
start_lane() {
    (
        set +m
        local name=$1
        shift
        export GOTMPDIR="$CHECK_ROOT/$name/go" TMPDIR="$CHECK_TMP_ROOT/$name"
        export GOLANGCI_LINT_CACHE="$CHECK_ROOT/$name/lint"
        export OBERTH_UI_ARTIFACTS="$CHECK_ARTIFACTS/$name/ui"
        mkdir -p "$GOTMPDIR" "$TMPDIR" "$GOLANGCI_LINT_CACHE"
        local started=$SECONDS
        trap 'status=$?; printf "check-clock: stage=%s wall=%ss status=%s\n" "$name" "$((SECONDS-started))" "$status" > "$CHECK_ARTIFACTS/$name.clock"' EXIT
        trap 'exit 143' TERM
        trap 'exit 130' INT
        "$@"
    ) &
    CHECK_PIDS+=("$!")
}
join_lanes() {
    local status=0 result pid
    for pid in "${CHECK_PIDS[@]}"; do
        result=0
        wait "$pid" || result=$?
        if ((status == 0 && result != 0)); then status=$result; fi
    done
    CHECK_PIDS=()
    return "$status"
}
lane() {
    start_lane "$@"
    join_lanes
}
tails() {
    local required=$1
    # Prepare the product in the existing Go lane before its consumers start.
    lane go build_cli
    export OBERTH_REQUIRE_HOLD_NAMESPACES="$required"
    start_lane go go_tests "${3:-}"
    start_lane python python_tests
    if [[ ${2:-} == ui ]]; then
        start_lane ui run bash hack/ui-check.sh
    fi
    # Join every lane even on failure, so nothing outlives scratch cleanup.
    join_lanes
}
case ${1:-check} in
    test) init_check; lane plans plan_tests; lane vet vet; tails "${OBERTH_REQUIRE_HOLD_NAMESPACES:-0}" ;;
    ci-shard)
        if [[ -n ${CI_PREPARED:-} ]]; then source hack/ci-inputs.sh; ci_inputs; fi
        init_check
        lane go build_cli
        case ${2:-} in plans|python) unset CI_PREPARED CI_PRODUCT CI_INPUT_ROOT CI_NATIVE_INVENTORY CI_EXECUTOR ;; esac
        case ${2:?CI shard name required} in
            plans) lane plans plan_tests ci ;;
            python) lane python python_tests ci ;;
            vet) lane vet vet ;;
            ordering) lane ordering run python3 -I hack/check_go.py --ci-shard ordering ;;
            workflow-0) lane workflow workflow_checks ;;
            *) lane go run python3 -I hack/check_go.py --ci-shard "$2" ;;
        esac
        ;;
    isolation) run python3 -I hack/hold_isolation.py ;;
    store-check) init_check store; lane store store_check ;;
    lint) lint ;;
    lint-selftest) run env GOLANGCI_LINT="${GOLANGCI_LINT:-$PWD/hack/lint-tool.sh}" python3 -I hack/test_lint.py ;;
    guards) guards ;;
    guards-public) guards public ;;
    check)
        init_check
        lane parity run python3 -I hack/plans/parity.py --check
        lane isolation run python3 -I hack/hold_isolation.py
        lane plans plan_tests
        source hack/ci-inputs.sh
        git_fixture_inputs
        command -v bao >/dev/null || failure 1 'store-check requires bao on PATH'
        command -v chromium >/dev/null || failure 1 'check requires chromium on PATH'
        lane vet vet
        lane lint lint
        lane guards guards
        lane git-floor run bash hack/git-floor.sh
        tails 1 ui store
        ;;
    *) printf 'usage: %s test|isolation|store-check|lint|lint-selftest|guards|check\n' "$0" >&2; exit 2 ;;
esac
