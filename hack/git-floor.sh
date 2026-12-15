#!/usr/bin/env bash
# Exercise native cache and client paths with the exact minimum supported Git.
set -euo pipefail
root=$(git -C "$(dirname "$0")/.." rev-parse --show-toplevel)
scratch=$(mktemp -d "${GOTMPDIR:?set an absolute GOTMPDIR}/git-floor.XXXXXX")
trap 'find "$scratch" -depth -delete' EXIT
# Preparation owns network/build work; this lane only consumes verified inputs.
fixtures=$(python3 -I "$root/hack/git_fixtures.py" check)
version=2.51.0
export OBERTH_TEST_GIT="$fixtures/$version/bin/git"
export PATH="$fixtures/$version/bin:$PATH"
export GIT_EXEC_PATH="$fixtures/$version/bin"
test "$(git --version)" = "git version $version"
git --version
# These are native server tests; an unsupported platform is a failure, never a skip.
test "$(uname -s)" = Linux
tests='TestReviewWrapperUsesSelectedGit|TestQuickSecondPushPassesAfterTheFirstIsPublished|TestWaitingPublicationDoesNotBlockOtherBranch|TestQueuedPushEndsALaterPublicationWait|TestThirdPushPassesWaitingPushes|TestRefusedPushWithOpenInputReleasesRepository|TestReceiveRequiresReferencePreparation|TestReceiveStaleOldNeverFencesRepository|TestReceiveUnchangedCommandHasNoEvent|TestNextSingleReadPhysicalForgeBound|TestRepoListColdMirrorDoesNotContactForge|TestRepoAddChecksEffectiveGitBindingBeforeWrites'
if ! go -C "$root" test -json -count=1 -timeout=5m ./internal/gitcache ./cmd/oberth \
    -run "^($tests)$" > "$scratch/tests.json"; then
    cat "$scratch/tests.json"
    exit 1
fi
python3 -I - "$scratch/tests.json" "$tests" <<'PY'
import json
import sys
from pathlib import Path
events = [json.loads(line) for line in Path(sys.argv[1]).read_text().splitlines()]
passed = {event.get("Test") for event in events if event["Action"] == "pass"}
if any(event["Action"] == "skip" for event in events):
    sys.exit("Git floor tests skipped")
missing = set(sys.argv[2].split("|")) - passed
if missing:
    sys.exit("Git floor tests did not pass: " + ", ".join(sorted(missing)))
print("Git floor: all " + str(len(sys.argv[2].split("|"))) + " required tests passed")
PY
