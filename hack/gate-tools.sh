#!/usr/bin/env bash
# Shared preflight for local, Makefile and pipeline gates.
GATE_HACK=$(dirname "${BASH_SOURCE[0]}")
export GOTOOLCHAIN=local

gate_pins() {
    if [[ ! -r $GATE_HACK/gate-pins ]]; then
        printf 'Tool pins are missing; use the complete checkout.\n' >&2
        return 1
    fi
    source "$GATE_HACK/gate-pins"
}

gate_tools() {
    local found tool
    gate_pins || return 1
    found=$(go env GOVERSION 2>/dev/null) || found=
    if [[ $found != "go$GO_VERSION" ]]; then
        printf 'use go %s\n' "$GO_VERSION" >&2
        return 1
    fi
    case ${1:-check} in lint|lint-selftest|check)
        tool=${GOLANGCI_LINT:-$GATE_HACK/lint-tool.sh}
        found=$("$tool" version --short 2>/dev/null) || found=
        if [[ $found != "${LINT_VERSION#v}" ]]; then
            printf 'install golangci-lint %s\n' "$LINT_VERSION" >&2
            return 1
        fi
        ;;
    esac
}

gate_python() {
    gate_pins || return 1
    local directory candidate name executable
    local -a directories
    IFS=: read -r -a directories <<< "$PATH"
    for directory in "${directories[@]}"; do
        [[ $directory == /* ]] || directory="$PWD/${directory:-.}"
        for candidate in "$directory/python3" "$directory"/python3.[0-9]*; do
            name=${candidate##*/}
            [[ $name =~ ^python3(\.[0-9]+)?$ ]] || continue
            [[ -f $candidate && -x $candidate ]] || continue
            if executable=$("$candidate" -I -c 'import os, sys; minimum = tuple(map(int, sys.argv[1].split("."))); sys.exit(1) if sys.version_info[:3] < minimum else print(os.path.abspath(sys.executable))' "$PYTHON_MIN_VERSION" 2>/dev/null) && [[ -f $executable && -x $executable ]]; then
                GATE_PYTHON=$executable
                return 0
            fi
        done
    done
    printf 'use Python %s or newer; put python3 on PATH\n' "$PYTHON_MIN_VERSION" >&2
    return 1
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    gate_tools "${1:-check}"
fi
