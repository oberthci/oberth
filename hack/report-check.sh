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

# Share heading recognition between section counts, commit entries and gate runs.
HEADINGS='
    function heading(s) {
        if (s !~ /^#+[ \t]/ && s !~ /^[A-Z][A-Z0-9 \/-]*:?[ \t]*$/) return ""
        sub(/^#+[ \t]*/, "", s); sub(/:[ \t]*$/, "", s); sub(/[ \t]*$/, "", s)
        return tolower(s)
    }'
section_lines() { # non-blank lines under the first exact heading named by $1
    awk -v want="$1" "$HEADINGS"'
        heading($0) != "" { on = (!seen && heading($0) == want); if (on) seen = 1; next }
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
awk "$HEADINGS"'
    heading($0) != "" { on=(heading($0) == "commits"); next }
    on && /^[-* ]*[0-9a-f]+[ :]/ {
        s=$0; sub(/^[-* ]*/, "", s); sub(/[ :].*$/, "", s)
        if (length(s) >= 7 && length(s) <= 40) found=1
    }
    END { exit !found }' "$f" || miss "a commit line '<sha> <subject>' in COMMITS"
# A result belongs only to steps after its own GATE header, inside GATES.
# Starting another run invalidates the previous result until that run completes.
gate_errors=$(awk -v report_head="$head_sha" "$HEADINGS"'
    heading($0) != "" { in_gates=(heading($0) == "gates"); next }
    !in_gates { next }
    /^GATE:/ {
        runs++; gate_head=""; steps=0; failed=0; result=""
        if ($2 ~ /^head=[0-9a-f]+$/ && length($2) == 45) gate_head=substr($2, 6)
        next
    }
    /^(PASS|FAIL) [a-z-]+ [0-9]+([.][0-9]+)?s$/ {
        if (runs) { steps++; if ($1 == "FAIL" || result != "") failed=1 }
        next
    }
    /^RESULT: (PASS|FAIL)$/ { if (runs) result=$2; next }
    END {
        if (!runs || gate_head == "") print "MISSING: rw-gate.sh GATE: head=<sha> metadata"
        if (!steps) print "MISSING: rw-gate.sh step lines (PASS/FAIL step seconds) in last run"
        if (result == "") print "MISSING: completed last gate run with RESULT: PASS|FAIL (a DRY-RUN result does not count)"
        else if (result != "PASS") print "MISSING: report needs RESULT: PASS (last gate: " result ")"
        if (failed) print "MISSING: report contains a failed gate step in last run"
        if (report_head != "" && index(gate_head, report_head) != 1)
            print "MISSING: gate RESULT head " gate_head " is not the reported HEAD " report_head
    }' "$f")
if [ -n "$gate_errors" ]; then printf '%s\n' "$gate_errors"; errs=$((errs + 1)); fi

if [ "$errs" -gt 0 ]; then echo "REPORT-CHECK: FAIL ($errs) $f"; exit 1; fi
echo "REPORT-CHECK: PASS $f"
