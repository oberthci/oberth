#!/usr/bin/env bash
set -Eeuo pipefail
cd "${BASH_SOURCE[0]%/*}/.."
source hack/gate-tools.sh
source hack/check-group.sh
if [[ -n ${CI_INPUT_ROOT:-} && $CI_INPUT_ROOT != "$PWD" ]]; then
    unset CI_PREPARED CI_PRODUCT CI_INPUT_ROOT CI_NATIVE_INVENTORY CI_EXECUTOR
fi
part=${BROWSER_PART:?Browser task required}
case $part in go|ui-0|ui-1) ;; *) echo 'Unknown browser task.' >&2; exit 2 ;; esac
gate_tools go
: "${GOTMPDIR:?Private scratch required}"
mkdir -p "$GOTMPDIR/bin"
export CI_TEST_BINARIES
CI_TEST_BINARIES=$(mktemp -d "$GOTMPDIR/browser-tests.XXXXXX")
trap 'find "$CI_TEST_BINARIES" -depth -delete' EXIT
export HOME="$CI_TEST_BINARIES/home"
export XDG_CONFIG_HOME="$HOME/.config" XDG_CACHE_HOME="$HOME/.cache"
mkdir -p "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME"

unset CI_PRODUCT
if [[ -n ${CI_PREPARED:-} ]]; then
    source hack/ci-inputs.sh
    ci_inputs
else
    bash hack/base-image/check.sh --base "$RELEASE_BASE" --pin .oberth/pins/base-image.digest --git-out "$GOTMPDIR/git"
    export OBERTH_TEST_GIT="$GOTMPDIR/git/git"
fi
command -v node >/dev/null || { echo 'Pinned Node executable is missing.' >&2; exit 1; }
node -e 'if (Number(process.versions.node.split(".")[0]) < 22 || typeof WebSocket !== "function") process.exit(1)' || { echo 'Node requires version 22 and WebSocket.' >&2; exit 1; }
# The executor ships Chrome; expose the existing Chromium command contract.
browser=$(command -v google-chrome-stable) || { echo 'Pinned browser executable is missing.' >&2; exit 1; }
[[ -x $browser ]] || { echo 'Pinned browser executable is missing.' >&2; exit 1; }
printf '#!/bin/sh\nexec "%s" "$@"\n' "$browser" > "$GOTMPDIR/bin/chromium"
chmod 700 "$GOTMPDIR/bin/chromium"
export PATH="$GOTMPDIR/bin:$PATH"
export CHROMIUM_BIN="$GOTMPDIR/bin/chromium"
export FONTCONFIG_FILE
FONTCONFIG_FILE=$(bash hack/browser-fonts.sh "$CI_TEST_BINARIES/fonts")
artifact_base=${CHECK_ARTIFACTS:-$GOTMPDIR/browser-artifacts}
mkdir -p "$artifact_base"
export CHECK_ARTIFACTS
CHECK_ARTIFACTS=$(mktemp -d "$artifact_base/$part.XXXXXX")
export TMPDIR="${TMPDIR:-/tmp}"
export OBERTH_CLI="${CI_PRODUCT:-$CI_TEST_BINARIES/oberth}"
export OBERTH_UI_ARTIFACTS="$CHECK_ARTIFACTS/ui"
checks_begin
if [[ -z ${CI_PRODUCT:-} ]]; then check_one product go build -p=1 -o "$OBERTH_CLI" ./cmd/oberth; fi
case $part in
    go)
        check_one browser-go python3 -I hack/check_go.py --ci-shard browser
        unset CI_PREPARED CI_PRODUCT CI_INPUT_ROOT CI_NATIVE_INVENTORY CI_EXECUTOR
        check_one browser-units python3 -I -m unittest discover -s hack -p test_ui.py
        ;;
    ui-*) check_one browser-ui bash hack/ui-check.sh "--shard=${part#ui-}" ;;
esac
checks_finish
