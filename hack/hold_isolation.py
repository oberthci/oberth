"""Run and retain the mandatory Linux isolation proof for one clean commit."""
from collections import Counter
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

TESTS = {
    "github.com/oberthci/oberth/internal/argojob": (
        "TestFakeProcCannotGrantRerun", "TestInspectionCannotInvokeRerunEvenWithoutSecrets",
        "TestServerExecParentZeroCanRerun", "TestHoldExecCompletionUsesNativeSweep",
        "TestHoldKillsDetachedSourceWriters", "TestTimeoutHoldUsesNativeSweep",
        "TestHoldKillsLeaderExitSourceWriters",
    ),
    "github.com/oberthci/oberth/internal/service": ("TestCLIAndMCPLeasesWithPodHostname",),
}


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def clean_head():
    if git("status", "--porcelain", "--untracked-files=all"):
        raise ValueError("commit the clean tree before proving isolation")
    return git("rev-parse", "HEAD")


def validate(events):
    expected = Counter((package, name, action) for package, names in TESTS.items()
                       for name in names for action in ("run", "pass"))
    expected.update((package, "", "pass") for package in TESTS)
    observed = Counter()
    for event in events:
        package, name, action = event.get("Package"), event.get("Test", ""), event.get("Action")
        if action in ("skip", "fail"):
            raise ValueError(f"{package} {name}: {action}; isolation proof is missing")
        if action in ("run", "pass") and (not name or "/" not in name):
            observed[package, name, action] += 1
    if observed != expected:
        raise ValueError("all eight isolation tests and both packages must pass exactly once")


def proof():
    head = clean_head()
    directory = Path(git("rev-parse", "--path-format=absolute", "--git-path", "hold-isolation"))
    receipt = directory / (head + ".json")
    receipt.unlink(missing_ok=True)
    if sys.platform != "linux":
        raise ValueError("isolation proof requires Linux private namespaces")
    names = [name for names in TESTS.values() for name in names]
    env = dict(os.environ, GOFLAGS="-p=2 -buildvcs=false", OBERTH_REQUIRE_HOLD_NAMESPACES="1")
    command = ["go", "test", "-json", "-race", "-count=1", "-timeout=10m",
               "./internal/argojob", "./internal/service", "-run", "^(" + "|".join(names) + ")$"]
    started = time.monotonic()
    result = subprocess.run(command, env=env, text=True, capture_output=True)
    seconds = time.monotonic() - started
    print(result.stdout, end="")
    print(result.stderr, end="", file=sys.stderr)
    if result.returncode:
        raise ValueError(f"isolation test command failed ({result.returncode}, {seconds:.3f}s)")
    events = [json.loads(line) for line in result.stdout.splitlines()]
    validate(events)
    if clean_head() != head:
        raise ValueError("commit changed during isolation proof")
    directory.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as output:
        json.dump(dict(head=head, seconds=seconds, events=events), output)
    os.replace(output.name, receipt)
    print(f"isolation: PASS head={head} tests=8 seconds={seconds:.3f} proof={receipt}")


if __name__ == "__main__":
    try:
        if sys.argv[1:]:
            raise ValueError("usage: hold_isolation.py")
        proof()
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        print(f"isolation: MISSING: {error}", file=sys.stderr)
        sys.exit(1)
