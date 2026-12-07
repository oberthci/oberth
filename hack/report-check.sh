#!/usr/bin/env bash
# Ported from process/bin/report-check.sh: refuse a coder report that lacks the FIX.md format.
# usage: report-check.sh <report>
# Requires: line 1 "VERDICT: READY|BLOCKED"; a "HEAD: <sha> <branch>" line; sections COMMITS (with at
# least one sha line), BLAST RADIUS, CONTROLS, TRIZ and GATES (each non-empty); rw-gate.sh step lines, GATE head metadata
# and its "RESULT:" line. Every report needs "RESULT: PASS" for the reported HEAD and no failed step.
# A section heading is "## NAME" (any # count) or a line "NAME" / "NAME:" on its own.
# Portable: bash 3.2 and POSIX awk.
set -euo pipefail

[ $# -eq 1 ] || { echo "usage: $0 <report>" >&2; exit 2; }
f=$1
[ -r "$f" ] || { echo "report-check: cannot read $f" >&2; exit 2; }
errs=0
miss() { echo "MISSING: $1"; errs=$((errs + 1)); }

section_lines() { # non-blank lines under the first exact heading named by $1
    awk -v want="$1" '
        function heading(s) { return s ~ /^#+[ \t]/ || s ~ /^[A-Z][A-Z0-9 \/-]*:?[ \t]*$/ }
        heading($0) { h = tolower($0); sub(/^#+[ \t]*/, "", h); sub(/:[ \t]*$/, "", h); sub(/[ \t]*$/, "", h); on = (!seen && h == want); if (on) seen = 1; next }
        /^[A-Z][A-Z0-9 \/-]*:/ { next }
        on && NF { n++ }
        END { print n + 0 }' "$f"
}

verdict=$(head -n 1 "$f")
case $verdict in "VERDICT: READY"|"VERDICT: BLOCKED") ;; *) miss "line 1 'VERDICT: READY' or 'VERDICT: BLOCKED' (got: $verdict)" ;; esac
head_sha=$(grep -m1 -E '^HEAD: [0-9a-f]{7,40}( |$)' "$f" | awk '{print $2}' || true)
[ -n "$head_sha" ] || miss "'HEAD: <sha> <branch>' line"
for s in "commits" "blast radius" "controls" "triz" "gates"; do
    [ "$(section_lines "$s")" -gt 0 ] || miss "non-empty section '$(echo "$s" | tr '[:lower:]' '[:upper:]')'"
done
awk '
    /^#+[ \t]/ || /^[A-Z][A-Z0-9 \/-]*(:|$)/ {
        h=$0; sub(/^#+[ \t]*/, "", h); sub(/:[ \t]*$/, "", h); sub(/[ \t]*$/, "", h)
        on=(h == "COMMITS"); next
    }
    on && /^[-* ]*[0-9a-f]+[ :]/ {
        s=$0; sub(/^[-* ]*/, "", s); sub(/[ :].*$/, "", s)
        if (length(s) >= 7 && length(s) <= 40) found=1
    }
    END { exit !found }' "$f" || miss "a commit line '<sha> <subject>' in COMMITS"
grep -qE '^(PASS|FAIL) [a-z-]+ [0-9]+([.][0-9]+)?s$' "$f" || miss "rw-gate.sh step lines (PASS/FAIL step seconds)"
result=$(grep -E '^RESULT: (PASS|FAIL)$' "$f" | tail -n 1 || true)
[ -n "$result" ] || miss "rw-gate.sh 'RESULT: PASS|FAIL' line (a DRY-RUN result does not count)"

if [ -n "$result" ]; then
    case $result in "RESULT: PASS") ;; *) miss "report needs 'RESULT: PASS' (last gate: $result)" ;; esac
    if grep -qE '^FAIL [a-z-]+ ' "$f"; then miss "report contains a failed gate step"; fi
    gate_head=$(sed -nE 's/^GATE: head=([0-9a-f]{40}) .*/\1/p' "$f" | tail -n 1)
    [ -n "$gate_head" ] || miss "rw-gate.sh GATE: head=<sha> metadata"
    if [ -n "$head_sha" ]; then
        case $gate_head in "$head_sha"*) ;; *) miss "gate RESULT head $gate_head is not the reported HEAD $head_sha" ;; esac
    fi
fi

if [ "$errs" -gt 0 ]; then echo "REPORT-CHECK: FAIL ($errs) $f"; exit 1; fi
echo "REPORT-CHECK: PASS $f"
