"""Run and retain the mandatory Linux isolation proof for one clean commit."""
from collections import Counter
import json
import os
import re
import shlex
import stat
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


def tooling_overlay():
    if not os.environ.get("OBERTH_TOOLS_MODFILE"):
        raise ValueError("commit the clean tree before proving isolation")
    if subprocess.run(["git", "diff", "--cached", "--quiet", "HEAD"]).returncode:
        raise ValueError("isolation proof requires a clean index")
    main = git("rev-parse", "refs/heads/main")
    manifest = re.search(r"tool_paths=\((.*?)\)", git("show", main + ":hack/gate.sh"), re.S)
    paths = shlex.split(manifest[1], comments=True)
    dirty = set()
    for args in (("diff", "--no-renames", "--name-only", "-z", "HEAD"),
                 ("ls-files", "--others", "--exclude-standard", "-z")):
        dirty.update(os.fsdecode(name) for name in subprocess.check_output(["git", *args]).split(b"\0") if name)
    if not dirty:
        raise ValueError("isolation proof cannot identify dirty files")
    for name in sorted(dirty):
        path = Path(name)
        entry = git("ls-tree", main, "--", name)
        removed_hack = name.startswith("hack/") and not entry and not os.path.lexists(path)
        if not removed_hack and not any(name == item or name.startswith(item + "/") for item in paths):
            raise ValueError("uncommitted product or test file: " + name)
        if not entry:
            if os.path.lexists(path):
                raise ValueError("tooling absent from main: " + name)
            continue
        mode, kind, oid = entry.split("\t", 1)[0].split()
        if kind != "blob":
            raise ValueError("unsupported tooling file: " + name)
        info = path.lstat()
        if stat.S_ISLNK(info.st_mode):
            actual_mode, body = "120000", os.fsencode(os.readlink(path))
        elif stat.S_ISREG(info.st_mode):
            actual_mode = "100755" if info.st_mode & stat.S_IXUSR else "100644"
            body = path.read_bytes()
        else:
            raise ValueError("unsupported tooling file: " + name)
        if actual_mode != mode or body != subprocess.check_output(["git", "cat-file", "blob", oid]):
            raise ValueError("tooling differs from main: " + name)
    return dict(tooling_head=main, overlaid_tooling=sorted(dirty))


def clean_head():
    overlay = tooling_overlay() if git("status", "--porcelain", "--untracked-files=all") else {}
    return git("rev-parse", "HEAD"), overlay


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
    head, overlay = clean_head()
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
    if clean_head() != (head, overlay):
        raise ValueError("commit changed during isolation proof")
    directory.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as output:
        json.dump(dict(head=head, seconds=seconds, events=events, **overlay), output)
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
