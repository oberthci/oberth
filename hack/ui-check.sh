#!/usr/bin/env bash
set -Eeuo pipefail
cd "${BASH_SOURCE[0]%/*}/.."
if ! command -v chromium >/dev/null; then
    printf 'ui-browser: SKIPPED (chromium is not on PATH)\n'
    exit 0
fi
if ! command -v node >/dev/null; then
    printf 'ui-browser: FAIL (node is required when chromium is available)\n' >&2
    exit 1
fi
source hack/gate-tools.sh
source hack/webui/suite-budget.sh
gate_tools go || exit 1
export GOTMPDIR="${GOTMPDIR:-$HOME/.cache/go-tmp}"
export TMPDIR="${TMPDIR:-$GOTMPDIR}"
export GOMAXPROCS=2
export OBERTH_UI_ARTIFACTS="${OBERTH_UI_ARTIFACTS:-$PWD/.cache/webui}"
mkdir -p "$GOTMPDIR" "$OBERTH_UI_ARTIFACTS"
export OBERTH_UI_BINARY="$OBERTH_UI_ARTIFACTS/api.test"
unset OBERTH_UI_SERVICE_BINARY
export CHROMIUM_BIN
CHROMIUM_BIN=$(command -v chromium)
printf 'ui-browser: RUN (chromium is available)\n'
export OBERTH_UI_STEP_FILE="$OBERTH_UI_ARTIFACTS/check-step"
if [[ -n ${CI_PREPARED:-} ]]; then
    result=0
    python3 -B -I - "$OBERTH_UI_BINARY" <<'PYTHON' || result=$?
import os
from pathlib import Path
import sys
sys.path.insert(0, "hack")
import ci_artifacts
prepared = ci_artifacts.load(os.environ["CI_PREPARED"], Path.cwd(), dict(os.environ))
if prepared is None:
    raise SystemExit(3)
row = prepared["packages"]["github.com/oberthci/oberth/internal/api"]
ci_artifacts.copy_file(os.environ["CI_PREPARED"], prepared, row["binary"], sys.argv[1])
row = prepared["packages"]["github.com/oberthci/oberth/internal/service"]
ci_artifacts.copy_file(os.environ["CI_PREPARED"], prepared, row["binary"], Path(sys.argv[1]).with_name("service.test"))
PYTHON
    case $result in
        0) export OBERTH_UI_SERVICE_BINARY="$OBERTH_UI_ARTIFACTS/service.test" ;;
        3) unset CI_PREPARED ;;
        *) exit "$result" ;;
    esac
fi
if [[ -z ${CI_PREPARED:-} ]]; then
    printf 'compile example server' > "$OBERTH_UI_STEP_FILE"
    # Only the browser run has the hang limit.
    if ! timeout --signal=KILL 600s go test -c -p="${CHECK_P:-1}" -buildvcs=false -o "$OBERTH_UI_BINARY" ./internal/api; then
        printf 'ui-browser: FAIL (compile example server)\n' >&2
        exit 1
    fi
fi
# The upstreams lane also exercises the real service's scoped issue fixture.
needs_service=true
for arg in "$@"; do
    case "$arg" in
        --only=upstreams|--shard=1) ;;
        --only=*|--shard=0) needs_service=false ;;
    esac
done
if [[ $needs_service == true && -z ${OBERTH_UI_SERVICE_BINARY:-} ]]; then
    printf 'compile upstream service fixture' > "$OBERTH_UI_STEP_FILE"
    export OBERTH_UI_SERVICE_BINARY="$OBERTH_UI_ARTIFACTS/service.test"
    if ! timeout --signal=KILL 600s go test -c -p="${CHECK_P:-1}" -buildvcs=false -o "$OBERTH_UI_SERVICE_BINARY" ./internal/service; then
        printf 'ui-browser: FAIL (compile upstream service fixture)\n' >&2
        exit 1
    fi
fi
printf 'launch browser' > "$OBERTH_UI_STEP_FILE"
# One hard-kill limit for the full browser lane, not per group. Concurrent runs
# measured 348s on 4 cores and 465s on 2 cores; 720s is about 1.5x the worst run
# and still kills a hung browser lane within 12 minutes.
ui_browser_started=$SECONDS
if { timeout --signal=KILL "${OBERTH_UI_LIMIT:-720}s" node hack/webui/check.mjs "$@"; } 2> "$OBERTH_UI_ARTIFACTS/check-stderr"; then
    cat "$OBERTH_UI_ARTIFACTS/check-stderr" >&2
else
    result=$?
    if [[ $result == 137 ]]; then
        # Lanes that failed before the limit stay visible.
        [[ ! -s $OBERTH_UI_ARTIFACTS/check-stderr ]] || printf '%s\n' "$(< "$OBERTH_UI_ARTIFACTS/check-stderr")" >&2
        printf 'ui-browser: FAIL (%ss limit: %s)\n' "${OBERTH_UI_LIMIT:-720}" "$(< "$OBERTH_UI_STEP_FILE")" >&2
    else
        cat "$OBERTH_UI_ARTIFACTS/check-stderr" >&2
    fi
    exit "$result"
fi
ui_browser_budget "$((SECONDS-ui_browser_started))"
printf 'ui-browser: PASS (%ss)\n' "$((SECONDS-ui_browser_started))"
