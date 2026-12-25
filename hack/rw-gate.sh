#!/usr/bin/env bash
# Final coder gate, ported from process/bin/rw-gate.sh.
# Usage: rw-gate.sh <worktree> <base-sha> [--dry-run]
# GOLANGCI_LINT may select the pinned linter; no identity is embedded here.
# Portable to macOS bash 3.2 and Linux.
set -euo pipefail

# Keep host Git configuration out of setup and every step descendant.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

usage() { echo "usage: $0 <worktree> <base-sha> [--dry-run]" >&2; exit 2; }
DRY=0 WT="" BASE=""
for a in "$@"; do
    case $a in
        --dry-run) DRY=1 ;;
        -*) usage ;;
        *) if [ -z "$WT" ]; then WT=$a; elif [ -z "$BASE" ]; then BASE=$a; else usage; fi ;;
    esac
done
[ -n "$WT" ] && [ -n "$BASE" ] || usage
HELPER=$(dirname "$0")/rw_gate.py
WT=$(git -C "$WT" rev-parse --show-toplevel) || { echo 'RESULT: FAIL'; exit 1; }
BASE=$(git -C "$WT" rev-parse --verify --end-of-options "$BASE^{commit}") || { echo 'FAIL package-selection 0s'; echo 'RESULT: FAIL'; exit 1; }
HEAD_SHA=$(git -C "$WT" rev-parse HEAD)
export GOTOOLCHAIN=local
# Inherited test filters must not narrow selection or final package tests.
export GOFLAGS='-p=2 -buildvcs=false'
source "$WT/hack/gate-tools.sh"
gate_tools go || exit 1
gate_python || exit 1
HELPER=$("$GATE_PYTHON" -I -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$HELPER")
CACHE_ROOT=$("$GATE_PYTHON" -I "$HELPER" --cache-root "$WT") || exit 1
mkdir -p "$CACHE_ROOT/tmp"
CACHE=$(mktemp -d "$CACHE_ROOT/tmp/rw-gate.XXXXXX")
trap 'find "$CACHE" -depth -delete' EXIT
# Unix sockets must fit even for detached heads and long branch names.
WORK=$(mktemp -d /tmp/rwg.XXXXXXXX)
trap 'find "$WORK" "$CACHE" -depth -delete' EXIT
LOGS="$CACHE_ROOT/logs/${CACHE##*/}"
export GOTMPDIR="$WORK/go" TMPDIR="$WORK/os" TMP="$WORK/os" TEMP="$WORK/os" GOLANGCI_LINT_CACHE="$CACHE/lint"
mkdir -p "$GOTMPDIR" "$TMPDIR" "$GOLANGCI_LINT_CACHE" "$CACHE/bin"
if [ "$DRY" = 0 ]; then
    mkdir -p "$LOGS"
    # Go walk/contract tests and the linter wrapper also exec python3.
    printf '#!/bin/bash\nexec %q "$@"\n' "$GATE_PYTHON" > "$CACHE/bin/python3"
    chmod 700 "$CACHE/bin/python3"
    export PATH="$CACHE/bin:$PATH"
    gate_tools check || exit 1
fi
# Go's platform file constraints retain the Linux suite without narrowing packages.
case $(uname -s) in
    Darwin)
        export OBERTH_REQUIRE_HOLD_NAMESPACES=0
        echo 'NOTE: macOS skips Linux-only native-helper and *_linux tests; required on Linux.'
        ;;
    Linux) export OBERTH_REQUIRE_HOLD_NAMESPACES=1 ;;
esac
PKGLIST=$("$GATE_PYTHON" -I "$HELPER" --packages "$WT" "$BASE") || { echo 'FAIL package-selection 0s'; echo 'RESULT: FAIL'; exit 1; }
# Package names come from Git; use an array so paths with spaces stay intact.
PKGS=()
while IFS= read -r p; do
    [ -z "$p" ] || PKGS+=("$p")
done <<EOF_PACKAGES
$PKGLIST
EOF_PACKAGES

show() { printf '%q ' "$@" | sed 's/ $//'; }
FAILS=0 STEPS=0
step() { # step <name> <command...>; run every step, preserving failures.
    local name=$1 rc=0 start=$SECONDS log
    shift
    STEPS=$((STEPS + 1))
    if [ "$DRY" = 1 ]; then show "$@"; printf '\n'; return 0; fi
    log="$LOGS/$STEPS-$name.log"
    (cd "$WT" && "$@") >"$log" 2>&1 || rc=$?
    cat "$log"
    if [ "$rc" = 0 ]; then
        printf 'PASS %s %ss\n' "$name" "$((SECONDS - start))"
    else
        FAILS=$((FAILS + 1))
        printf 'FAIL %s %ss\n' "$name" "$((SECONDS - start))"
    fi
}
no_packages() { echo 'no changed Go packages'; }

if [ "$DRY" = 1 ]; then
    printf 'cd %q\n' "$WT"
    printf 'export GOTOOLCHAIN=local\n'
    if [ -n "${OBERTH_REQUIRE_HOLD_NAMESPACES:-}" ]; then
        printf 'export OBERTH_REQUIRE_HOLD_NAMESPACES=%q\n' "$OBERTH_REQUIRE_HOLD_NAMESPACES"
    fi
    printf 'export GIT_CONFIG_GLOBAL=%q GIT_CONFIG_NOSYSTEM=%q\n' "$GIT_CONFIG_GLOBAL" "$GIT_CONFIG_NOSYSTEM"
    printf 'export GOTMPDIR=%q GOLANGCI_LINT_CACHE=%q GOFLAGS=%q\n' "$GOTMPDIR" "$GOLANGCI_LINT_CACHE" "$GOFLAGS"
    printf 'export TMPDIR=%q TMP=%q TEMP=%q\n' "$TMPDIR" "$TMP" "$TEMP"
    printf 'mkdir -m 700 %q\n' "$WORK"
    printf 'mkdir -p "$GOTMPDIR" "$TMPDIR" "$GOLANGCI_LINT_CACHE"\n'
    printf 'mkdir -p %q\n' "$CACHE/bin"
    show printf '#!/bin/bash\nexec %q "$@"\n' "$GATE_PYTHON"
    printf ' > %q\n' "$CACHE/bin/python3"
    printf 'chmod 700 %q\n' "$CACHE/bin/python3"
    printf 'export PATH=%q:"$PATH"\n' "$CACHE/bin"
    printf 'bash hack/gate-tools.sh check\n'
    printf 'trap %q EXIT\n' "find $(printf '%q' "$WORK") $(printf '%q' "$CACHE") -depth -delete"
else
    printf 'GATE: head=%s base=%s logs=%s\n' "$HEAD_SHA" "$BASE" "$LOGS"
fi
step test-names python3 -I "$WT/hack/test_names.py" "$WT" "$BASE" "$HEAD_SHA"
step isolation python3 -I "$WT/hack/hold_isolation.py"
step tree-clean bash -c 'status=$(git status --porcelain); if [ -n "$status" ]; then printf "%s\n" "$status"; exit 1; fi'
if [ ${#PKGS[@]} -gt 0 ]; then
    # Match the local runner's budget and instrument the same dependencies in nested builds.
    RACE_FLAGS=$("$GATE_PYTHON" -I "$HELPER" --race-flags)
    step race env "GOFLAGS=$RACE_FLAGS" python3 -I "$HELPER" --test-tree "$WT" go test -race -count=1 -timeout=30m "${PKGS[@]}"
else
    if [ "$DRY" = 1 ]; then step race bash -c ": 'no changed Go packages'"; else step race no_packages; fi
fi
step lint make lint
step byte-budget go test ./internal/api -run Budget
step guidance python3 -I -m unittest discover -s agent -p test_guidance.py
step docs python3 -I -m unittest discover -s hack -p test_docs.py
step docs-go go test -count=1 -timeout=120s ./pkg/argoworkflow -run '^Test(Documentation|ReleaseExample|OwnWorkflowsSubmitAdmission)'
step remedies go test -count=1 -timeout=120s ./cmd/oberth -run '^TestRemediesThatWork$'
step parity python3 -I hack/plans/parity.py --check
step attribution python3 -I "$HELPER" --attribution "$BASE"
if [ "$DRY" = 1 ]; then exit 0; fi
if [ "$FAILS" = 0 ]; then R=PASS; else R=FAIL; fi
printf 'RESULT: %s\n' "$R"
[ "$FAILS" = 0 ]
