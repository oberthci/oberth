"""List test names lost between two commits; require a reasoned review per removal."""
from io import BytesIO
from pathlib import Path
import re
import subprocess
import sys


def git(repo, *args, input=None):
    return subprocess.check_output(['git', '-C', str(repo), *args], input=input)


def sources(repo, commit):
    entries = []
    for row in git(repo, 'ls-tree', '-rz', commit).split(b'\0'):
        if not row:
            continue
        metadata, raw_path = row.split(b'\t', 1)
        path = raw_path.decode()
        if path.endswith('_test.go') or path.startswith('hack/webui/') and path.endswith('.mjs'):
            entries.append((metadata.split()[2], path))
    if not entries:
        return
    requested = b''.join(oid + b'\n' for oid, _ in entries)
    batch = BytesIO(git(repo, 'cat-file', '--batch', input=requested))
    for oid, path in entries:
        header = batch.readline().split()
        if len(header) != 3 or header[:2] != [oid, b'blob']:
            raise ValueError(f'Cannot read test source {commit}:{path}')
        raw = batch.read(int(header[2]))
        if batch.read(1) != b'\n':
            raise ValueError(f'Incomplete test source {commit}:{path}')
        yield path, raw.decode()


def names(repo, commit):
    found = set()
    for path, source in sources(repo, commit):
        if path.endswith('_test.go'):
            found.update('go:' + str(Path(path).parent) + ':' + name for name in
                         re.findall(r'^func (Test[A-Z0-9_]\w*)\s*\(', source, re.M))
        else:
            prefix = 'webui:'
            found.update(prefix + 'function:' + name for name in
                         re.findall(r'^export (?:async )?function (\w+)\(', source, re.M))
            found.update(prefix + 'test:' + name for _, name in
                         re.findall(r'\btest\(\s*([\'"])(.*?)\1', source))
            if path.endswith('-controls.mjs'):
                prefix += path.removeprefix('hack/webui/') + ':'
                found.update(prefix + 'control:' + name for _, name in
                             re.findall(r'\bname\s*[\'"]?\s*:\s*([\'"])(.*?)\1', source))
    return found


def compare(repo, base, head):
    # Resolve revisions before appending paths; only committed reviews count.
    base, head = [git(repo, 'rev-parse', '--verify', '--end-of-options', c + '^{commit}').decode().strip()
                  for c in (base, head)]
    removed = sorted(names(repo, base) - names(repo, head))
    allowed = reviewed_names(repo, head)
    return removed, [name for name in removed if name not in allowed]


def reviewed_names(repo, head):
    path = 'hack/reviewed-test-removals.txt'
    files = git(repo, 'ls-tree', '--name-only', head, '--', path).decode().splitlines()
    reviews = git(repo, 'show', head + ':' + path).decode().splitlines() if files else []
    return {name.lstrip() for line in reviews for name, sep, reason in [line.partition(' # ')]
            if sep and name.strip() and reason.strip()}


def main():
    if len(sys.argv) != 4:
        raise SystemExit('usage: test_names.py <worktree> <base> <head>')
    repo, base, head = sys.argv[1:]
    head = git(repo, 'rev-parse', '--verify', '--end-of-options', head + '^{commit}').decode().strip()
    removed, unreviewed = compare(repo, base, head)
    unused = sorted(reviewed_names(repo, head) - set(removed))
    for name in removed:
        print(('UNREVIEWED ' if name in unreviewed else 'REVIEWED ') + name)
    for name in unused:
        print('UNUSED REVIEW ' + name)
    print(f'test-names: {len(removed)} disappeared, {len(unreviewed)} unreviewed')
    if unreviewed or unused:
        print('Review list: hack/reviewed-test-removals.txt; committed line format: <name> # <reason>')
    return bool(unreviewed)


if __name__ == '__main__':
    sys.exit(main())
