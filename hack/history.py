#!/usr/bin/env python3
"""Verify names, contributor identity and attribution in repository history."""
import re
import json
from dataclasses import dataclass, field
from itertools import groupby
import subprocess
import sys

ATTRIBUTION = re.compile(r"^\s*(?:co[- ]?authored[- ]by\s*:|generated\s+(?:with|by)\b|"
                         r"ai[- ](?:assisted|generated|authored)\b)|\U0001f916", re.I)

CREDIT_TEXT = ("author", "generated", "written", "created", "contributor", "assisted", "owner", "maintainer", "built", "made", "powered", "\U0001f916")
CREDIT_KEYS = r"authors?|contributors?|owner|maintainers"

def source_attribution(text, hosts):
    line = re.sub(r"^\s*(?://|#|<!--)\s*", "", text)
    if ATTRIBUTION.search(line):
        return True
    label = re.match(r"^\s*(?:"+CREDIT_KEYS+r")\s*:\s*(.+)$",line,re.I)
    if label and hosts.search(label[1]): return True
    credit = re.search(r"(?:generated|written|created|authored|built|made|powered)\s+(?:with|by)\b", line, re.I)
    author = re.search(r"[\"'](?:"+CREDIT_KEYS+r")[\"']\s*:\s*(?:\{\s*[\"']name[\"']\s*:\s*)?[\"']([^\"']*)[\"']", line, re.I)
    return bool((credit and hosts.search(line)) or (author and hosts.search(author[1])))


def credit_values(raw, hosts):
    try: data = json.loads(raw)
    except (ValueError, UnicodeError): return set()
    def credited(value):
        if isinstance(value, dict):
            for key, item in value.items():
                if re.fullmatch(CREDIT_KEYS, key, re.I) and hosts.search(json.dumps(item)):
                    yield json.dumps(item, sort_keys=True)
                yield from credited(item)
        elif isinstance(value, list):
            for item in value:
                yield from credited(item)
    return set(credited(data))


def structured_credit(raw, hosts):
    return bool(credit_values(raw, hosts))


IDENTITY = re.compile(rb"(?m)^(author|committer|tagger) (.*) <([^>\n]*)> (-?[0-9]+ [+-][0-9]{4})$")


def objects(identifiers):
    data = subprocess.check_output(["git", "--no-replace-objects", "cat-file", "--batch"], input=b"\n".join(identifiers)+b"\n", stderr=subprocess.PIPE)
    offset = 0
    for expected in identifiers:
        end = data.index(b"\n", offset)
        sha, kind, size = data[offset:end].split()
        if sha != expected:
            raise ValueError("Unable to read repository metadata.")
        start = end+1
        offset = start+int(size)+1
        yield sha.decode(), kind, data[start:offset-1]


def metadata(head, published=None):
    commits = subprocess.check_output(["git", "--no-replace-objects", "rev-list", head, "--tags", *(["--not", published] if published else [])], stderr=subprocess.PIPE).splitlines()
    tags = subprocess.check_output(["git", "for-each-ref", "--format=%(objecttype) %(objectname)", "refs/tags"], stderr=subprocess.PIPE).splitlines()
    # rev-list owns commit selection, including lightweight tag targets.
    tags = [tag.split()[1] for tag in tags if tag.startswith(b"tag ")]
    pending, seen = list(dict.fromkeys(commits+tags)), set()
    while pending:
        following = []
        for sha, kind, raw in objects(pending):
            seen.add(sha.encode())
            if kind in (b"commit", b"tag"):
                yield sha, kind, raw
            if kind == b"tag" and raw.splitlines()[1] == b"type tag":
                following.append(raw.splitlines()[0].split()[1])
        pending = list(dict.fromkeys(sha for sha in following if sha not in seen))


def public_metadata(raw, address):
    headers, separator, message = raw.partition(b"\n\n")
    def redact(match):
        return (match[1]+b" "+match[2]+b" <> "+match[4]) if match[3] == address else match[0]
    return IDENTITY.sub(redact, headers)+separator+message


def verify(head):
    name = subprocess.check_output(["git", "config", "user.name"]).strip()
    address = subprocess.check_output(["git", "config", "user.email"]).strip()
    count, errors = 0, []
    for sha, kind, raw in metadata(head):
        headers, _, body = raw.partition(b"\n\n")
        if kind == b"commit":
            identities = [(m[1], m[2], m[3]) for m in IDENTITY.finditer(headers) if m[1] != b"tagger"]
            if identities != [(b"author", name, address), (b"committer", name, address)]:
                errors.append(f"{sha}: author and committer must match the repository identity")
            if not body.strip():
                errors.append(f"{sha}: empty commit message")
            count += 1
        for line, text in enumerate(body.decode("utf-8", errors="replace").splitlines(), 1):
            if ATTRIBUTION.search(text):
                errors.append(f"{kind.decode()}/{sha}/message:{line}: [AUTHOR-ATTRIBUTION] "
                              "attribution line; remove the attribution before merging")
    if errors:
        raise ValueError("\n".join(errors))
    print(f"history: {count} commits verified")



class IncompleteHistory(ValueError):
    pass


def names_base(head):
    if subprocess.check_output(['git', '--no-replace-objects', 'rev-parse', '--is-shallow-repository'], stderr=subprocess.DEVNULL).strip() != b'false':
        raise IncompleteHistory('Names history requires a complete checkout.')
    # Own CI archives export the repository's main ref and a detached HEAD.
    for ref in ('refs/remotes/origin/HEAD', 'refs/heads/main'):
        if ref == 'refs/heads/main' and (subprocess.check_output(['git', 'remote'], stderr=subprocess.DEVNULL).strip() or subprocess.run(['git', 'symbolic-ref', '--quiet', 'HEAD'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 1):
            break
        result = subprocess.run(['git', '--no-replace-objects', 'rev-parse', '--verify', '--quiet', ref+'^{commit}'],
                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        if result.returncode == 0:
            return result.stdout.strip().decode('ascii')
        if result.returncode != 1:
            raise ValueError('Unable to resolve the published branch.')
    return None


def name_zero(stream):
    value = bytearray()
    while (byte := stream.read(1)) != b'\0':
        if not byte:
            raise ValueError('Incomplete names history record.')
        value.extend(byte)
    return bytes(value)


def name_records(stream, commits):
    serial = 0
    while stream.peek(1):
        if stream.read(1) != b'\0':
            raise ValueError('Invalid names history header.')
        commit = name_zero(stream).decode('ascii')
        if not re.fullmatch(r'[0-9a-f]{40}|[0-9a-f]{64}', commit) or stream.read(1) != b'\0':
            raise ValueError('Invalid names history commit.')
        commits.add(commit)
        if stream.peek(1)[:1] == b'\n':
            stream.read(1)
        paths = []
        while stream.peek(1)[:1] == b':':
            metadata = name_zero(stream).split()
            if len(metadata) != 5 or not re.fullmatch(rb'[AMDT]|R[0-9]+', metadata[-1]):
                raise ValueError('Invalid names history path record.')
            name = name_zero(stream)
            if metadata[-1].startswith(b'R'):
                name = name_zero(stream)
            paths.append((name.decode('utf-8', errors='surrogateescape'), metadata[-1].startswith((b'A', b'R'))))
            if metadata[-1] == b'T':
                paths.append((name.decode('utf-8', errors='surrogateescape'), False))
        if not paths:
            continue
        if stream.read(1) != b'\0':
            raise ValueError('Invalid names history patch boundary.')
        index, old, new, number, before = -1, 0, 0, 0, 0
        while stream.peek(1) and (old or new or stream.peek(1)[:1] != b'\0'):
            line = stream.readline()
            if line.startswith(b'\\ '):
                continue
            if old or new:
                kind, value = line[:1], line[1:]
                if kind not in (b' ', b'+', b'-'):
                    raise ValueError('Invalid names history hunk line.')
                old -= kind != b'+'
                new -= kind != b'-'
                if min(old, new) < 0:
                    raise ValueError('Invalid names history hunk length.')
                if kind == b'-':
                    yield serial, commit, paths[index][0], -before, False, value
                if kind != b'+':
                    before += 1
                if kind != b'-':
                    yield serial, commit, paths[index][0], number, kind == b'+', value
                    number += 1
            elif line.startswith(b'diff --git '):
                index += 1
                if index >= len(paths):
                    raise ValueError('Unexpected names history patch.')
                serial += 1
                yield serial, commit, paths[index][0], 0, paths[index][1], b''
            elif line.startswith(b'@@ '):
                match = re.match(rb'@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@', line)
                if not match or index < 0:
                    raise ValueError('Invalid names history hunk.')
                before, old, number, new = int(match[1]), int(match[2] or 1), int(match[3]), int(match[4] or 1)
        if old or new or index + 1 != len(paths):
            raise ValueError('Incomplete names history patch.')


def names_lines(head, published, summary=True):
    commits = set()
    args = ['git', '--no-replace-objects', '-c', 'diff.suppressBlankEmpty=false', 'log',
            '--format=%x00%H%x00', '--raw', '-z', '--no-abbrev', '--patch', '--root',
            '--diff-merges=separate', '--full-history', '--find-renames', '--rename-empty', '--text',
            '--no-ext-diff', '--no-textconv', '--no-show-signature', '--color=never',
            '--word-diff=none', '--output-indicator-new=+', '--output-indicator-old=-',
            '--output-indicator-context= ', '--unified=2147483647', head]
    if published:
        args += ['--not', published]
    args += ['--']
    with subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as process:
        try:
            yield from name_records(process.stdout, commits)
            if process.wait():
                raise ValueError('Unable to read names history.')
            note = ' (no public base; scanned all history)' if not published else ' (already public; no unpublished range)' if head == published else ''
            if summary: print(f"names history: base={published or 'ROOT'} commits={len(commits)}{note}")
        finally:
            if process.poll() is None:
                process.kill()
            process.wait()


def name_pattern(terms, indices):
    return re.compile("|".join(re.escape(t) for i, t in enumerate(terms, 1) if i in indices) or r"(?!)", re.I)


@dataclass(frozen=True)
class PendingName:
    """Keep the original finding in order without displaying matched text."""
    finding: str
    text: str = field(repr=False)


class NamePolicy:
    """One text/host/credit policy for current contents and historical additions."""
    def __init__(self, patterns, scope, allowed, finding, yaml):
        self.patterns, self.scope, self.allowed = patterns, scope, allowed
        self.finding, self.yaml = finding, yaml
        self.published = None

    def mask(self, name):
        return "/".join("[masked]" if "[masked]" in part else part for part in self.patterns[0].sub("[masked]", name).split("/"))

    def resolve(self, rows):
        # Track only matching lines, never the whole published repository.
        unseen = {row.text for row in rows if isinstance(row, PendingName)}
        if not unseen:
            return rows
        # Consume the full stream even after the last match so Git and parse
        # failures remain fatal. Deleted lines aren't evidence of publication.
        for _, _, _, line, _, raw in names_lines(self.published, None, summary=False):
            if line > 0 and unseen:
                for value in raw.decode(errors="replace").splitlines():
                    unseen.discard(value.replace("\0", ""))
        return [row.finding if isinstance(row, PendingName) else row for row in rows
                if not isinstance(row, PendingName) or row.text in unseen]

    def hits(self, pattern, place, value, offset=0, public=False):
        for line, text in enumerate(value.splitlines(), offset+1):
            text = text.replace("\0", "")
            if pattern.search(text):
                row = self.finding("NAME", place, line)
                yield PendingName(row, text) if public and self.published and text else row

    def text(self, name, lines, rows, prefix=""):
        patterns, scope, allowed, finding = self.patterns, self.scope, self.allowed, self.finding
        pattern, plain, host = patterns
        place = prefix + self.mask(name)
        depth, fence, seen = 0, "", False
        for line, value, added in lines:
            raw = value
            value = value.replace("\0", "")
            boundary = re.match(r"^ {0,3}(`{3,}(?=[^`]*$)|~{3,})(.*)$", value)
            if boundary and (not fence or re.fullmatch(re.escape(fence[0])+"{"+str(len(fence))+r",}\s*", value.strip())):
                fence = "" if fence else boundary[1]
            heading = re.match(r"^ {0,3}(#{1,6})(?:[ \t]+(.*?)(?:[ \t]+#+)?)?[ \t]*$",value) if not fence and not boundary else None
            if heading and name in scope["sections"]:
                if len(heading[1]) <= 2: depth = 0
                if heading[2] == scope["sections"][name]:
                    if added and (seen or len(heading[1]) != 2):
                        rows.append(finding("NAME-SECTION", place,line,
                                            "duplicate Agent plugins heading" if seen else "Agent plugins heading must be level 2"))
                    depth, seen = (2 if not seen and len(heading[1]) == 2 else 0), True
            if added: rows.extend(self.hits(plain if allowed(name) or depth else pattern,place,raw,line-1,public=True))
            if added and source_attribution(value,host) and (credit := finding("CREDIT",place,line)) not in rows:
                rows.append(credit)


    def added(self, head, published):
        self.published = published
        patterns, scope, allowed, finding = self.patterns, self.scope, self.allowed, self.finding
        changes = names_lines(head, published)
        rows, manifests, manifest_places, total = [], [], [], 0
        try:
            for _, group in groupby(changes, key=lambda row: row[0]):
                _, commit, name, _, created, _ = next(group)
                prefix = "commit/" + commit + "/"
                if created:
                    rows.extend(self.hits(patterns[1] if allowed(name) else patterns[0],
                                          prefix + self.mask(name), name))
                manifest = allowed(name) and name.endswith((".json", ".yaml", ".yml")) and patterns[2].pattern != r"(?!)"
                content, previous, changed = [], [], []
                def scanned():
                    nonlocal total
                    for _, _, _, line, added, raw in group:
                        value = raw.decode(errors="replace")
                        if manifest:
                            total += len(raw)
                            if total > 64 * 1024 * 1024:
                                raise ValueError("Plugin manifest history exceeds the parsing budget.")
                            if line < 0 or not added: previous.append(value)
                            if line > 0: content.append(value)
                            if added: changed.append(value)
                        if line > 0: yield line, value, added
                self.text(name, scanned(), rows, prefix)
                if manifest and changed:
                    value = "".join(content)
                    # JSON is already parsed by the credit owner. YAML uses that
                    # owner's existing Go decoder, in one batch for the range.
                    place = prefix + self.mask(name)
                    if name.endswith(".json"):
                        if credit_values(value, patterns[2]) - credit_values("".join(previous), patterns[2]) and (credit := finding("CREDIT", place)) not in rows:
                            rows.append(credit)
                    else:
                        manifests.extend(("".join(previous), value))
                        manifest_places.append(place)
        finally:
            changes.close()
        if manifests:
            values = self.yaml(manifests)
            for index, place in enumerate(manifest_places):
                before, after = values[2*index:2*index+2]
                if credit_values(json.dumps(after), patterns[2]) - credit_values(json.dumps(before), patterns[2]) and (credit := finding("CREDIT", place)) not in rows:
                    rows.append(credit)
        return rows


if __name__ == "__main__":
    try:
        verify(sys.argv[1])
    except (ValueError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
