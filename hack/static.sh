#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
source hack/check-group.sh
unset OBERTH_SECRETS_DIR OBERTH_GUARDS_NAMES_FILE
base=${BUILD_DEFAULT_REF:-refs/heads/main}
git diff --name-only "$base" HEAD -- Makefile hack .oberth
checks_begin
check_one lint env GOLANGCI_LINT="$PWD/hack/lint-tool.sh" make lint
check_one guards make guards-public
check_one parity python3 -I hack/plans/parity.py --check
check_one test-names python3 -I hack/test_names.py "$PWD" "$base" HEAD
checks_finish
