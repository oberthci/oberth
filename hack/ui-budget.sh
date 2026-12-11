#!/usr/bin/env bash
# The watchdog handles hangs; a completed lane still has to leave 120s margin.
ui_browser_budget() {
    local elapsed=$1
    if ((elapsed > 600)); then
        printf 'ui-browser: FAIL (%ss exceeds the 600s budget)\n' "$elapsed" >&2
        return 1
    fi
}
