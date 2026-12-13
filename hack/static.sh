#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
source hack/check-group.sh
unset OBERTH_SECRETS_DIR OBERTH_GUARDS_NAMES_FILE
git diff --name-only "$BUILD_DEFAULT_REF" HEAD -- Makefile hack .oberth
checks_begin
check_one lint env GOLANGCI_LINT="$PWD/hack/lint-tool.sh" make lint
check_one guards make guards-public
check_one parity python3 -I hack/plans/parity.py --check
checks_finish
