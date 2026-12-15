#!/usr/bin/env bash
# Check an immutable branch snapshot with main's tooling in a capped VM.
# Supply OBERTH_TEST_GIT_FIXTURES from make prepare-git-tests in the pinned
# Linux executor. OBERTH_GATE_BRANCH_GIT_FIXTURES may supply a separate bundle
# when the candidate changes its fixture builder. Neither check downloads Git.
set -Eeuo pipefail
cd "$(dirname "$0")/.."
source hack/steps.sh
[[ $# == 1 ]] || { printf 'usage: %s <branch>\n' "$0" >&2; exit 2; }
branch=$1
head=unresolved
tooling=unresolved
container=
scratch=
changed=
phase=resolve
phase_started=$SECONDS
started=$SECONDS
docker=(docker --context colima-oberth-next)
next_phase() {
    printf 'gate: phase=%s seconds=%s\n' "$phase" "$((SECONDS-phase_started))"
    phase=$1
    phase_started=$SECONDS
}
cleanup() {
    local status=$? verdict=FAIL final_phase=$phase
    trap - EXIT
    next_phase cleanup
    if [[ -n $container ]]; then
        "${docker[@]}" rm -f "$container" >/dev/null || status=1
    fi
    if [[ -n $scratch ]]; then
        find "$scratch" -depth -delete || status=1
    fi
    printf 'gate: phase=cleanup seconds=%s\ngate: total=%ss\n' "$((SECONDS-phase_started))" "$((SECONDS-started))"
    [[ $status != 0 ]] || verdict=PASS
    printf '\nVERDICT: %s\nBRANCH: %s\nHEAD: %s\nTOOLING HEAD: %s\nGATE FILES CHANGED: %s\nPHASE: %s\nSTATUS: %s\n' \
        "$verdict" "$branch" "$head" "$tooling" "${changed:-none}" "$final_phase" "$status"
    exit "$status"
}
trap cleanup EXIT
run git check-ref-format --branch "$branch"
head=$(git rev-parse --verify "refs/heads/$branch^{commit}")
tooling=$(git rev-parse --verify "refs/heads/main^{commit}")
if ! git merge-base --is-ancestor "$tooling" "$head"; then
    printf 'FAIL: branch does not contain current main; merge or rebase onto main and rerun\n' >&2
    exit 1
fi
next_phase tooling
tool_paths=(
    Makefile
    .golangci.yml
    hack/README.md
    hack/check.sh
    hack/check-group.sh
    hack/check_go.py
    hack/rw_gate.py
    hack/hold_isolation.py
    hack/ci_artifacts.py
    hack/ci-inputs.sh
    hack/git_fixtures.py
    hack/git-floor.sh
    hack/test_check_git_fixtures.py
    hack/test_check_git_cache.py
    hack/checkfixture
    hack/test_check.py
    hack/lint-tool.sh
    hack/tools
    hack/test_docs.py
    hack/train
    hack/base-image/build.py
    hack/base-image/layout.py
    hack/base-image/test_driver.py
    hack/base-image/test_recipe.py
    hack/base-image/check.sh
    hack/base-image/compile.sh
    hack/base-image/Dockerfile
    hack/base-image/Dockerfile.layout
    hack/ui-check.sh
    hack/webui
    hack/test_ui.py
    hack/dev.sh
    hack/devloop/Dockerfile
    hack/devloop/placeholder/chart/Chart.yaml
    hack/devloop/placeholder/chart/templates/server.yaml
    hack/devloop/placeholder/chart/values.yaml
    hack/devloop/placeholder/main.go
    hack/devloop/placeholder/main_test.go
    hack/gate.sh
    hack/history.py
    internal/workflowpolicy/release-version.pattern
    hack/gate-pins
    hack/gate-tools.sh
    hack/test_check_pins.py
    hack/parity.sh
    hack/plans/parity.py
    hack/plans/policy.py
    hack/plans/portable.py
    hack/plans/scan.go
    hack/plans/scan_test.go
    hack/plans/test_dependencies.py
    hack/plans/test_portable.py
    hack/plans/test_requirements.py
    hack/plans/test_policy.py
    hack/steps.sh
    hack/test_gate.py
    hack/test_history.py
    hack/test_lint.py
    hack/guards/README.md
    hack/guards/messages.json
    hack/guards/host_paths.json
    hack/guards/main.go
    hack/guards/policy.go
    hack/guards/requirements.go
    hack/guards/main_test.go
    hack/guards/run.py
    hack/guards/test_run.py
    docs/plans
    hack/guards
    hack/plans
)
changed=$({
    git diff --name-only "$tooling" "$head" -- "${tool_paths[@]}" docs/plans hack/guards hack/plans hack/devloop hack/base-image go.mod go.sum go.work go.work.sum vendor ':(top,glob)**/vendor/modules.txt' ':(top,glob)**/.gitattributes'
    git diff --no-renames --diff-filter=A --name-only "$tooling" "$head" -- hack ':(top,glob)**/*.py' ':(top,glob)**/*.pth'
} | LC_ALL=C sort -u | paste -sd ' ' -)
for file in "${tool_paths[@]}"; do
    git cat-file -e "$tooling:$file" 2>/dev/null || { printf 'FAIL: main lacks %s; review and bootstrap main tooling first\n' "$file" >&2; exit 1; }
done
scratch=$(mktemp -d "$GOTMPDIR/gate.XXXXXX")
run git archive --output="$scratch/tooling.tar" "$tooling" -- "${tool_paths[@]}"
run tar -xf "$scratch/tooling.tar" -C "$scratch"
git show "$tooling:go.mod" > "$scratch/go.mod"
git show "$tooling:go.sum" > "$scratch/go.sum"
source "$scratch/hack/gate-tools.sh"
gate_tools go || exit 1
next_phase history
run python3 -I "$scratch/hack/history.py" "$head"
next_phase names
[[ -n ${OBERTH_GUARDS_NAMES_FILE:-} ]] || { printf 'FAIL: external names policy is required; set OBERTH_GUARDS_NAMES_FILE\n' >&2; exit 1; }
if git cat-file -e "$tooling:test/parity" 2>/dev/null && ! git cat-file -e "$head:test/parity" 2>/dev/null; then
    printf 'FAIL: parity harness was removed; restore test/parity\n' >&2; exit 1
fi
run env OBERTH_TOOLS_MODFILE="$scratch/go.mod" python3 -I "$scratch/hack/guards/run.py" names "$head"
next_phase prepare
linter=$(command -v "${GOLANGCI_LINT:-golangci-lint}")
test_git=$(command -v "${OBERTH_TEST_GIT:-git}")
image=$(sed -n 's/^ARG GO_IMAGE=//p' "$scratch/hack/devloop/Dockerfile")
cache_prefix=${GATE_CACHE_PREFIX:-oberth-dev}
[[ $cache_prefix =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || { printf 'FAIL: invalid GATE_CACHE_PREFIX\n' >&2; exit 2; }
run "${docker[@]}" image inspect "$image" --format '{{.Id}}'
architecture=$("${docker[@]}" image inspect "$image" --format '{{.Architecture}}')
run python3 -I -c 'import hashlib, json, subprocess, sys
record = json.loads(subprocess.check_output(["git", "show", sys.argv[3] + ":internal/staticgit/qualified-artifacts.json"]))
observed = hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest()
if observed != record[sys.argv[2]]["git_sha256"]:
    raise SystemExit("FAIL: packaged Git differs from main\nSet OBERTH_TEST_GIT to the reviewed binary and rerun.")
' "$test_git" "$architecture" "$tooling"
# Resolve prepared inputs without executing Linux binaries on the host.
fixtures=${OBERTH_TEST_GIT_FIXTURES:-}
if [[ -z $fixtures ]]; then
    fixtures=$(python3 -I -c 'import sys; sys.dont_write_bytecode=True; sys.path.insert(0,sys.argv[1]); import git_fixtures; print(git_fixtures.location())' "$scratch/hack")
fi
branch_fixtures=${OBERTH_GATE_BRANCH_GIT_FIXTURES:-$fixtures}
for input in "$fixtures" "$branch_fixtures"; do
    [[ -f $input/manifest.json ]] || { printf 'FAIL: prepared native Git missing\nSet OBERTH_TEST_GIT_FIXTURES to a bundle prepared before the gate.\n' >&2; exit 1; }
done
run git bundle create "$scratch/source.bundle" "$head" refs/heads/main
# Container limits and the measured source gate are recorded in hack/README.md.
# The positional arguments are expanded by the shell inside the VM.
# shellcheck disable=SC2016
container=$("${docker[@]}" create --cpus 6 --memory 7681m --pids-limit 512 --cap-drop DAC_OVERRIDE \
    --label oberth.gate=true \
    --mount "type=volume,src=$cache_prefix-go-build,dst=/go/cache" \
    --mount "type=volume,src=$cache_prefix-go-mod,dst=/go/pkg/mod" \
    -e GOCACHE=/go/cache -e GOTMPDIR=/go/tmp -e GOMAXPROCS=6 -e OBERTH_GUARDS_NAMES_FILE=/guard-names.txt \
    "$image" \
    bash -ec 'mkdir -p /go/tmp
        chown "$(id -u):$(id -g)" /guard-names.txt /trusted.mod /trusted.sum
        git -c init.defaultBranch=main clone -q --bare /source.bundle /repo.git
        git --git-dir=/repo.git update-ref refs/heads/main "$5"
        git --git-dir=/repo.git worktree add -q --detach /src "$1"
        cd /src
        git diff --no-renames --diff-filter=A --name-only -z main "$1" -- hack > /repo.git/added-hack-files
        while IFS= read -r -d "" file; do
            if [[ -e $file || -L $file ]]; then find "$file" -depth -delete; fi
        done < /repo.git/added-hack-files
        for dir in hack/guards hack/plans hack/devloop docs/plans hack/webui hack/tools; do
            if [[ -e $dir || -L $dir ]]; then find "$dir" -depth -delete; fi
        done
        if [[ -L hack/base-image || ! -d hack/base-image ]]; then
            if [[ -e hack/base-image || -L hack/base-image ]]; then find hack/base-image -depth -delete; fi
        else
            find hack/base-image -depth -type l -delete
        fi
        tar -xf /tooling.tar
        git config user.name "$3"
        git config user.email "$4"
        timed() {
            local phase=$1 started=$SECONDS status=0
            shift
            "$@" || status=$?
            printf "gate: phase=%s seconds=%s status=%s\n" "$phase" "$((SECONDS-started))" "$status"
            return "$status"
        }
        native_git_inputs() {
            source hack/ci-inputs.sh || return
            unset OBERTH_TEST_GIT
            git_fixture_inputs "$1"
        }
        timed native-inputs native_git_inputs /gate-git-trusted
        timed check env OBERTH_TOOLS_MODFILE=/trusted.mod make -f Makefile check
        if [[ -n $2 ]]; then timed lint-selftest env OBERTH_TOOLS_MODFILE=/trusted.mod make -f Makefile lint-selftest; fi
        timed parity env OBERTH_TOOLS_MODFILE=/trusted.mod bash hack/parity.sh
        if [[ -n $2 ]]; then
            git --git-dir=/repo.git worktree add -q --detach /branch "$1"
            cd /branch
            timed branch-native-inputs native_git_inputs /gate-git-branch
            timed branch-check make -f Makefile check
            timed branch-parity bash hack/parity.sh
        fi
        printf "install: not run; requires a live environment\nwalk: not run; requires a live environment\n"' \
    gate "$head" "$changed" "$(git config user.name)" "$(git config user.email)" "$tooling")
run "${docker[@]}" cp "$scratch/source.bundle" "$container:/source.bundle"
run "${docker[@]}" cp "$scratch/tooling.tar" "$container:/tooling.tar"
run "${docker[@]}" cp "$scratch/go.mod" "$container:/trusted.mod"
run "${docker[@]}" cp "$scratch/go.sum" "$container:/trusted.sum"
run "${docker[@]}" cp "$linter" "$container:/usr/local/bin/golangci-lint"
run "${docker[@]}" cp "$test_git" "$container:/usr/local/bin/oberth-test-git"
run "${docker[@]}" cp "$fixtures" "$container:/gate-git-trusted"
run "${docker[@]}" cp "$branch_fixtures" "$container:/gate-git-branch"
run "${docker[@]}" cp -L "$OBERTH_GUARDS_NAMES_FILE" "$container:/guard-names.txt"
next_phase check-and-parity
run timeout --signal=TERM --kill-after=15s 4800 "${docker[@]}" start --attach "$container"
next_phase passed
