"""Local coder gate; no containers, VMs, or filtered package test runs."""
from pathlib import Path, PurePosixPath
from collections import defaultdict
import json
import os
import re
import subprocess
import sys


HIGH_RISK = ("internal/argojob", "internal/service", "internal/app", "internal/store", "internal/api")
LITERALS = re.compile(r'"((?:\\.|[^"\\\n])*)"|`([^`]*)`')


def git(root, *args):
    return subprocess.check_output(["git", *args], cwd=root)


def reverse_dependencies(root, selected):
    # -e retains import edges to deleted packages; the whole-package test then
    # reports broken imports instead of silently omitting their consumers.
    raw = subprocess.check_output(["go", "list", "-e", "-json", "./..."], cwd=root).decode()
    decoder, rows = json.JSONDecoder(), []
    while raw.strip():
        row, end = decoder.raw_decode(raw.lstrip())
        rows.append(row)
        raw = raw.lstrip()[end:]
    directories, reverse, modules = {}, defaultdict(set), set()
    for row in rows:
        directories[row["ImportPath"]] = str(Path(row["Dir"]).resolve().relative_to(root.resolve()))
        if row.get("Module", {}).get("Main"):
            modules.add(row["Module"]["Path"])
        for field in ("Imports", "TestImports", "XTestImports"):
            for dependency in row.get(field, []):
                reverse[dependency].add(row["ImportPath"])
    pending = [module + ("/" + name if name != "." else "") for module in modules for name in selected]
    seen = set(pending)
    while pending:
        for importer in reverse[pending.pop()]:
            if importer not in seen:
                seen.add(importer)
                pending.append(importer)
    return {directories[name] for name in seen if name in directories}


def packages(root, base):
    # Disable renames so both sides of moves (including deletions) are considered.
    changed = git(root, "diff", "--no-renames", "--name-only", "-z", base + "...HEAD").decode().split("\0")[:-1]
    selected = {str(PurePosixPath(name).parent) for name in changed if name.endswith(".go")}
    selected.update(reverse_dependencies(root, selected))
    selected.update(HIGH_RISK)
    # Hold and promotion ports include their shared contract tests and fake.
    selected.update(str(path.parent.relative_to(root)) for path in (root / "internal/stateport").rglob("*.go"))
    # Assertion edits already select their whole package and its importers.
    # Supplemental message matching reads production/data edits, not test code.
    patch = git(root, "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--unified=0", base + "...HEAD",
                "--", ".", ":(glob,exclude)**/*_test.go", ":(glob,exclude)**/test_*.py").decode(errors="replace")
    # Collect each removed hunk separately, including multiline raw strings.
    chunks, removed = [], []
    for line in patch.splitlines():
        if line.startswith("-") and not line.startswith("---"):
            removed.append(line[1:])
        elif removed:
            chunks.append("\n".join(removed))
            removed = []
    if removed:
        chunks.append("\n".join(removed))
    literals = {match[1] if match[1] is not None else match[2] for chunk in chunks for match in LITERALS.finditer(chunk)} - {""}
    # A zero-context hunk can omit both delimiters of an edited raw literal.
    # Conservatively include complete old raw literals from each changed Go file.
    preimage = git(root, "merge-base", base, "HEAD").decode().strip()
    old_files = set(git(root, "ls-tree", "-r", "--name-only", "-z", preimage).decode().split("\0"))
    for name in changed:
        if name.endswith(".go") and not name.endswith("_test.go") and name in old_files:
            old = git(root, "show", preimage + ":" + name).decode(errors="replace")
            literals.update(value for value in re.findall(r"`([^`]*)`", old) if value)
    # Punctuation alone also matches Go syntax; import edges cover those messages.
    literals = {value for value in literals if any(character.isalnum() for character in value)}
    # Literal substring search, deliberately without regex interpretation.
    for name in git(root, "ls-files", "-z", "--", "*_test.go").decode().split("\0")[:-1]:
        path = root / name
        if path.is_file():
            text = path.read_text(errors="replace")
            if any(value in text for value in literals):
                selected.add(str(PurePosixPath(name).parent))
    # As in the process draft, root-module invocations exclude fixture/vendor
    # directories and nested modules; Go cannot address these as ./ packages.
    nested = [PurePosixPath(name).parent for name in
              git(root, "ls-files", "-z", "--", "*/go.mod").decode().split("\0")[:-1]]
    selected = {name for name in selected
                if not {"testdata", "vendor"}.intersection(PurePosixPath(name).parts)
                and not any(PurePosixPath(name).is_relative_to(module) for module in nested)}
    # A fully deleted package has nothing left to test. Build tags are left to Go.
    return ["./" + name if name != "." else "." for name in sorted(selected)
            if any((root / name).glob("*.go"))]


def attribution(root, base):
    if git(root, "rev-list", "--count", base + "..HEAD").strip() == b"0":
        print("no commits over base")
        return 0
    messages = git(root, "log", "--format=%B", base + "..HEAD").decode(errors="replace")
    bad = [line for line in messages.splitlines()
           if re.search(r"Co-Authored-By|Generated with|Claude|Anthropic", line, re.IGNORECASE)]
    if bad:
        print("Forbidden attribution lines:\n" + "\n".join(bad), file=sys.stderr)
        return 1
    return 0


def cache_root(root):
    branch = git(root, "rev-parse", "--abbrev-ref", "HEAD").decode().strip()
    if branch == "HEAD":
        branch = "detached-" + git(root, "rev-parse", "HEAD").decode().strip()
    cache = Path.home() / ".cache/rwg" / branch
    worktree = root.resolve()
    if any(path.resolve().is_relative_to(worktree) for path in (cache, cache / "tmp", cache / "logs")):
        raise ValueError("gate cache and temporary paths must resolve outside the checkout")
    return cache.resolve()


def untracked_files(root):
    # Keep declared tooling caches ignored, as in Git status; compare new paths.
    return set(git(root, "ls-files", "--others", "--exclude-standard", "-z").decode(errors="surrogateescape").split("\0")) - {""}


def test_litter(root, before=(), artifacts=None):
    created = untracked_files(root) - set(before)
    if artifacts is not None:
        # Check logs are intentional output, including logs from concurrent lanes.
        directory = artifacts.resolve()
        created = {name for name in created if not (root.resolve() / name).is_relative_to(directory)}
    created = sorted(created)
    if created:
        print("Tests left untracked source files: " + repr(created), file=sys.stderr)
    return bool(created)


def race_flags(base):
    # sqlite carries a copy of sync.Map. Without instrumentation that copy ends up in the whole binary
    # and the detector reports correct code, for example in encoding/json. The last matching flag wins.
    policy = "-gcflags=modernc.org/...=-race=false -gcflags=modernc.org/sqlite="
    flags = base.get("GOFLAGS", "")
    return flags if policy in flags else flags + " " + policy


def main():
    if sys.argv[1:] == ["--race-flags"]:
        print(race_flags(os.environ))
        return 0
    if len(sys.argv) > 3 and sys.argv[1] == "--test-tree":
        root = Path(sys.argv[2])
        before = untracked_files(root)
        status = subprocess.run(sys.argv[3:], cwd=root).returncode
        litter = test_litter(root, before)
        return (128 - status if status < 0 else status) or int(litter)
    if len(sys.argv) == 3 and sys.argv[1] == "--cache-root":
        try:
            print(cache_root(Path(sys.argv[2])))
        except ValueError as error:
            print(error, file=sys.stderr)
            return 1
        return 0
    if len(sys.argv) == 3 and sys.argv[1] == "--attribution":
        return attribution(Path.cwd(), sys.argv[2])
    if len(sys.argv) == 4 and sys.argv[1] == "--packages":
        for package in packages(Path(sys.argv[2]), sys.argv[3]):
            print(package)
        return 0
    print("usage: rw_gate.py --race-flags | --packages <worktree> <base> | --attribution <base> | --cache-root <worktree> | --test-tree <worktree> <command...>", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main())
