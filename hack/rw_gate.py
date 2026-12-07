"""Local coder gate; no containers, VMs, or filtered package test runs."""
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys


HOLD = ("internal/argojob", "internal/service", "internal/store", "internal/api")
LITERALS = re.compile(r'"((?:\\.|[^"\\\n])*)"|`([^`]*)`')


def git(root, *args):
    return subprocess.check_output(["git", *args], cwd=root)


def packages(root, base):
    # Disable renames so both sides of moves (including deletions) are considered.
    changed = git(root, "diff", "--no-renames", "--name-only", "-z", base + "...HEAD").decode().split("\0")[:-1]
    selected = {str(PurePosixPath(name).parent) for name in changed if name.endswith(".go")}
    if any(name.startswith(package + "/") for name in changed for package in HOLD):
        selected.update(HOLD)
    patch = git(root, "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--unified=0", base + "...HEAD").decode(errors="replace")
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
        if name.endswith(".go") and name in old_files:
            old = git(root, "show", preimage + ":" + name).decode(errors="replace")
            literals.update(value for value in re.findall(r"`([^`]*)`", old) if value)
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


def main():
    if len(sys.argv) == 3 and sys.argv[1] == "--attribution":
        return attribution(Path.cwd(), sys.argv[2])
    if len(sys.argv) == 4 and sys.argv[1] == "--packages":
        for package in packages(Path(sys.argv[2]), sys.argv[3]):
            print(package)
        return 0
    print("usage: rw_gate.py --packages <worktree> <base> | --attribution <base>", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main())
