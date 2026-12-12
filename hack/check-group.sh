#!/usr/bin/env bash
# Accumulate independent checks; prerequisite failures remain with their caller.
checks_begin() {
    CHECK_GROUP_FAILURES=()
    CHECK_GROUP_STATUS=0
}
check_one() {
    local name=$1 status=0
    shift
    ("$@") || status=$?
    printf 'check-result: %s status=%s\n' "$name" "$status"
    if ((status)); then
        CHECK_GROUP_FAILURES+=("$name($status)")
        if ((CHECK_GROUP_STATUS == 0)); then CHECK_GROUP_STATUS=$status; fi
    fi
    return 0
}
checks_finish() {
    if ((${#CHECK_GROUP_FAILURES[@]})); then
        printf 'Failed checks:' >&2
        printf ' %s' "${CHECK_GROUP_FAILURES[@]}" >&2
        printf '\n' >&2
    fi
    return "$CHECK_GROUP_STATUS"
}
