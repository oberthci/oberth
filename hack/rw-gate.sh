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
HELPER=$(python3 -I -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$HELPER")
WT=$(git -C "$WT" rev-parse --show-toplevel) || { echo 'RESULT: FAIL'; exit 1; }
BASE=$(git -C "$WT" rev-parse --verify --end-of-options "$BASE^{commit}") || { echo 'FAIL package-selection 0s'; echo 'RESULT: FAIL'; exit 1; }
HEAD_SHA=$(git -C "$WT" rev-parse HEAD)
PKGLIST=$(python3 -I "$HELPER" --packages "$WT" "$BASE") || { echo 'FAIL package-selection 0s'; echo 'RESULT: FAIL'; exit 1; }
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
    if [ "$name" = lint ] && [ "$rc" != 0 ] &&
        grep -q 'export data version .* greater than maximum supported version' "$log"; then
        printf 'The pinned linter %s cannot decode this Go export data. Rerun with the repository Go toolchain:\n' "$(cat "$WT/hack/lint-version")"
        printf 'RW_GATE_GO_ROOT=$(GOTOOLCHAIN=go%s go env GOROOT)\n' "$(sed -n 's/^go[[:space:]]//p' "$WT/go.mod")"
        printf 'PATH="$RW_GATE_GO_ROOT/bin:$PATH" bash %q %q %q\n' "$WT/hack/rw-gate.sh" "$WT" "$BASE"
    fi
    if [ "$rc" = 0 ]; then
        printf 'PASS %s %ss\n' "$name" "$((SECONDS - start))"
    else
        FAILS=$((FAILS + 1))
        printf 'FAIL %s %ss\n' "$name" "$((SECONDS - start))"
    fi
}
no_packages() { echo 'no changed Go packages'; }

if [ "$DRY" = 1 ]; then
    CACHE="$WT/.cache/rw-gate.DRY-RUN"
else
    mkdir -p "$WT/.cache"
    CACHE=$(mktemp -d "$WT/.cache/rw-gate.XXXXXX")
fi
export GOTMPDIR="$CACHE/go" GOLANGCI_LINT_CACHE="$CACHE/lint"
# Inherited -run, -skip or cached counts must not narrow the final package tests.
export GOFLAGS='-p=2 -buildvcs=false'
LOGS="$CACHE/logs"
if [ "$DRY" = 1 ]; then
    printf 'cd %q\n' "$WT"
    printf 'export GIT_CONFIG_GLOBAL=%q GIT_CONFIG_NOSYSTEM=%q\n' "$GIT_CONFIG_GLOBAL" "$GIT_CONFIG_NOSYSTEM"
    printf 'export GOTMPDIR=%q GOLANGCI_LINT_CACHE=%q GOFLAGS=%q\n' "$GOTMPDIR" "$GOLANGCI_LINT_CACHE" "$GOFLAGS"
    printf 'mkdir -p "$GOTMPDIR" "$GOLANGCI_LINT_CACHE"\n'
else
    mkdir -p "$GOTMPDIR" "$GOLANGCI_LINT_CACHE" "$LOGS"
    # Keep logs for the report; scratch and lint data belong only to this run.
    trap 'find "$GOTMPDIR" "$GOLANGCI_LINT_CACHE" -depth -delete' EXIT
    printf 'GATE: head=%s base=%s logs=%s\n' "$HEAD_SHA" "$BASE" "$LOGS"
fi
step tree-clean bash -c 'status=$(git status --porcelain); if [ -n "$status" ]; then printf "%s\n" "$status"; exit 1; fi'
if [ ${#PKGS[@]} -gt 0 ]; then
    step race go test -race -count=1 "${PKGS[@]}"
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
