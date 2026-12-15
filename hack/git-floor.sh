#!/usr/bin/env bash
# Exercise native cache and client paths with the exact minimum supported Git.
set -euo pipefail
root=$(git -C "$(dirname "$0")/.." rev-parse --show-toplevel)
scratch=$(mktemp -d "${GOTMPDIR:?set an absolute GOTMPDIR}/git-floor.XXXXXX")
trap 'find "$scratch" -depth -delete' EXIT
version=2.51.0
curl -fsSL "https://www.kernel.org/pub/software/scm/git/git-$version.tar.gz" -o "$scratch/git.tar.gz"
curl -fsSL https://zlib.net/fossils/zlib-1.3.1.tar.gz -o "$scratch/zlib.tar.gz"
python3 -I - "$scratch" <<'PY'
import hashlib
import sys
from pathlib import Path
pins = {
    "git.tar.gz": "3d531799d2cf2cac8e294ec6e3229e07bfca60dc6c783fe69e7712738bef7283",
    "zlib.tar.gz": "9a93b2b7dfdac77ceba5a558a580e74667dd6fede4585b91eefb60f03b72df23",
}
for name, digest in pins.items():
    if hashlib.sha256((Path(sys.argv[1]) / name).read_bytes()).hexdigest() != digest:
        sys.exit("Git floor source checksum differs: " + name)
PY
tar -xzf "$scratch/git.tar.gz" -C "$scratch"
tar -xzf "$scratch/zlib.tar.gz" -C "$scratch"
python3 -I - "$scratch" <<'PY'
import subprocess
import sys
from pathlib import Path
root = Path(sys.argv[1])
subprocess.run(["./configure", "--static", "--prefix=" + str(root / "install")],
               cwd=root / "zlib-1.3.1", check=True)
PY
make -s -C "$scratch/zlib-1.3.1" -j2 install
make -s -C "$scratch/git-$version" -j2 prefix="$scratch/install" \
    ZLIB_PATH="$scratch/install" NO_OPENSSL=YesPlease NO_PERL=YesPlease NO_PYTHON=YesPlease \
    NO_TCLTK=YesPlease NO_GETTEXT=YesPlease NO_CURL=YesPlease NO_EXPAT=YesPlease install
export OBERTH_TEST_GIT="$scratch/install/bin/git"
export PATH="$scratch/install/bin:$PATH"
test "$(git --version)" = "git version $version"
git --version
# These are native server tests; an unsupported platform is a failure, never a skip.
test "$(uname -s)" = Linux
tests='TestQuickSecondPushPassesAfterTheFirstIsPublished|TestWaitingPublicationDoesNotBlockOtherBranch|TestQueuedPushEndsALaterPublicationWait|TestThirdPushPassesWaitingPushes|TestRefusedPushWithOpenInputReleasesRepository|TestReceiveRequiresReferencePreparation|TestReceiveStaleOldNeverFencesRepository|TestReceiveUnchangedCommandHasNoEvent|TestNextSingleReadPhysicalForgeBound|TestRepoListColdMirrorDoesNotContactForge|TestRepoAddChecksEffectiveGitBindingBeforeWrites'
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
