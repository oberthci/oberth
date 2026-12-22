"""Check the documentation corpus against existing binary and contract catalogues."""
import copy
import fnmatch
import functools
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import tempfile
import unittest
from unittest import mock


ROOT = Path(__file__).resolve().parents[1]


class AgentLeaseDocsTests(unittest.TestCase):
    def test_background_publication_has_no_request_lease(self):
        text = " ".join((ROOT / "docs/security.md").read_text().split())
        for phrase in (
            "SIGINT and SIGTERM end command leases on exit",
            "SIGKILL leaves CLI leases to expire within 15 minutes",
            "Background publication audits (prepare after a landing, attempt, bind and settle) have no request lease",
            "the server completes a durable intent independently of the initiating request",
            "Their actor remains the intent's author; request-driven records carry the admitted request's lease id",
        ):
            self.assertIn(phrase, text)


def run(args, *, timeout=180, env=None):
    result = subprocess.run(args, cwd=ROOT, env=env, capture_output=True, text=True,
                            timeout=timeout, check=False)
    if result.returncode:
        raise RuntimeError(f"{args!r} exited {result.returncode}\nstdout:\n{result.stdout}"
                           f"\nstderr:\n{result.stderr}")
    return result.stdout


def fields(schema, prefix="", *, leaf_names=True):
    found = set()
    for name, child in schema.get("properties", {}).items():
        path = prefix + name
        found.add(path)
        if leaf_names:
            found.add(name)
        found.update(fields(child, path + ".", leaf_names=leaf_names))
    for child in schema.get("anyOf", []) + schema.get("oneOf", []):
        found.update(fields(child, prefix, leaf_names=leaf_names))
    if "items" in schema:
        found.update(fields(schema["items"], prefix, leaf_names=leaf_names))
    return found


def argument_errors(value, schema, path=""):
    variants = schema.get("anyOf", []) + schema.get("oneOf", [])
    if variants:
        return min((argument_errors(value, child, path) for child in variants), key=len)
    kind = schema.get("type")
    matches = {"object": isinstance(value, dict), "array": isinstance(value, list),
               "null": value is None, "string": isinstance(value, str),
               "boolean": isinstance(value, bool), "integer": type(value) is int,
               "number": type(value) in (int, float)}
    if kind and not matches[kind]:
        return ["wrong tool field type " + path.rstrip(".")]
    errors = []
    if isinstance(value, dict):
        properties = schema.get("properties", {})
        additional = schema.get("additionalProperties", {})
        for key, child in value.items():
            name = path + key
            if key not in properties and additional is False:
                errors.append("unknown tool field " + name)
            else:
                errors.extend(argument_errors(child, properties.get(key, additional or {}), name + "."))
    if isinstance(value, list):
        for child in value:
            errors.extend(argument_errors(child, schema.get("items", {}), path))
    return errors


def examples(text):
    """Read shell fences and inline references, including wrapped inline commands."""
    if text.count("```") % 2:
        raise ValueError("unfinished fenced example")
    for match in re.finditer(r"```([^\n]*)\n(.*?)```|`([^`]+)`", text, re.S):
        start = text[:match.start()].count("\n") + 1
        if match[3] is not None:
            yield start, " ".join(match[3].split()), False
            continue
        if match[1].strip() not in {"", "sh", "bash", "shell", "console"}:
            continue
        pending = ""
        for number, line in enumerate(match[2].splitlines(), start + 1):
            if not pending:
                first = number
            pending += line.strip().removesuffix("\\") + " "
            if line.rstrip().endswith("\\"):
                continue
            yield first, pending.strip(), True
            pending = ""
        if pending:
            raise ValueError("unfinished command continuation")


def command_words(example):
    example = example.removeprefix("$ ")
    example = example.replace("<absolute-oberth-path>", "oberth")
    if not re.match(r"(?:[A-Za-z_]\w*=|oberth\s)", example):
        return []
    example = re.sub(r"<[a-zA-Z][\w/-]*>", "DOC_VALUE", example)
    lexer = shlex.shlex(example, posix=True, punctuation_chars="|&;")
    lexer.whitespace_split = True
    words = list(lexer)
    while words and re.match(r"^[A-Za-z_]\w*=", words[0]):
        words.pop(0)
    return words if words[:1] == ["oberth"] else []


def command_error(words, catalogue, complete):
    paths = [name for name in catalogue if words[1:1 + len(name.split())] == name.split()]
    if not paths:
        return "unknown command: " + " ".join(words)
    name = max(paths, key=lambda path: len(path.split()))
    syntax = catalogue[name]
    args, index = 0, len(name.split()) + 1
    while index < len(words):
        word = words[index]
        if word == "--":
            args += len(words) - index - 1
            break
        if word in ("<", ">", ">>", "2>"):
            index += 2
            continue
        if word in (";", "&&", "||", "|"):
            return "use one command per example line"
        if word.startswith("-"):
            flag, equal, _ = word.partition("=")
            if flag not in syntax["flags"]:
                return f"{name}: unknown flag {flag}"
            arity = syntax["flags"][flag]
            if arity and not equal:
                index += 1
                if index == len(words):
                    return f"{name}: missing value for {flag}"
        else:
            args += 1
        index += 1
    minimum, maximum = syntax["args"]
    if complete and (args < minimum or (maximum >= 0 and args > maximum)):
        return f"{name}: {args} positional arguments outside {minimum}..{maximum}"
    return ""


def quoted_messages(text):
    for line in text.splitlines():
        if line.startswith("> "):
            yield line[2:]
        reason = re.search(r"(?:reason is|reason:) `([^`]+)`", line, re.I)
        if reason:
            yield reason[1]
        for match in re.finditer(r"`([^`\n]+)`", line):
            message = match[1]
            if message[:1].isupper() and message.endswith(".") and " " in message:
                yield message


def document_checks(text, catalogue, binary):
    errors, commands, messages = [], 0, 0
    flags = {flag for syntax in catalogue.values() for flag in syntax["flags"]}
    for line, example, complete in examples(text):
        words = command_words(example)
        if words:
            commands += 1
            error = command_error(words, catalogue, complete)
            if error:
                errors.append(f"line {line}: {error}")
        elif not complete and example.startswith("--"):
            flag = re.split(r"[=\s]", example, maxsplit=1)[0]
            if flag not in flags:
                errors.append(f"line {line}: unknown flag {flag}")
    for message in quoted_messages(text):
        messages += 1
        if message.encode() not in binary:
            errors.append("quoted message absent from binary: " + message)
    return errors, commands, messages


# Symbol grammar distinguishes references from paths, variables and configuration/data
# assignments. No symbol spelling is exempted; all accepted API names come from schemas.
SYMBOL = r"(?<![\w/.$<>-])[a-z][a-z0-9]*(?:_[a-z0-9]+)+(?![\w/-]|\.[a-zA-Z0-9_])"


def corpus_files():
    return sorted({ROOT / "README.md", ROOT / "AGENTS.md", ROOT / "agent/channel.md", *(ROOT / "docs").glob("*.md"),
                   *(ROOT / "docs/dev").rglob("*.md"),
                   *(p for p in (ROOT / "docs/examples").rglob("*") if p.is_file()),
                   *(ROOT / "internal/api/skills").rglob("*.md"),
                   *(ROOT / "agent/skills").rglob("*.md")})


def mask_json(text):
    """Calls are schema-checked separately; their literal values are not API names."""
    pieces, end = [], 0
    for match in re.finditer(r"[\[{]", text):
        if match.start() < end:
            continue
        try:
            _, size = json.JSONDecoder().raw_decode(text[match.start():])
        except ValueError:
            continue
        pieces.extend((text[end:match.start()], " "))
        end = match.start() + size
    return "".join(pieces) + text[end:]


def reference_text(text):
    """Leave prose/API examples; external shell and structured data have their own grammars."""
    def fence(match):
        language, body = match[1].strip(), match[2]
        if language in ("", "sh", "bash", "shell", "console", "yaml", "json", "hcl"):
            return "\n" * match[0].count("\n")
        return body
    text = re.sub(r"(\[[^\]]*\])\([^)]+\)", r"\1", text)
    text = text.replace("<absolute-oberth-path>", "oberth")
    text = re.sub(r"```([^\n]*)\n(.*?)```", fence, text, flags=re.S)
    text = re.sub(r"`([^`]+)`", lambda m: "" if re.search(r"\boberth\s+|^git\s+", m[1]) else m[0], text)
    text = mask_json(text)
    text = re.sub(r"\b(?:chart|configuration|setting)\s+`[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+`", "", text)
    text = re.sub(r"(?:\$[A-Za-z_]\w*|[\w.-]+/)[\w./-]+", "", text)
    text = re.sub(r"<[\w/-]+>|(?<![\w-])\w+\s*[:=]\s*(?:true|false)\b", "", text)
    return text


def tool_call_errors(name, value, tools, events):
    if name not in tools:
        return ["unknown tool " + name]
    errors = argument_errors(value, tools[name]["inputSchema"])
    if isinstance(value, dict) and "kinds" in tools[name]["inputSchema"].get("properties", {}):
        for kind in value.get("kinds", []):
            if kind not in events:
                errors.append("unknown event " + str(kind))
    return errors


def structured_calls(value):
    if isinstance(value, dict):
        if value.get("method") == "tools/call" and isinstance(value.get("params"), dict):
            yield value["params"].get("name", ""), value["params"].get("arguments", {})
        for child in value.values():
            yield from structured_calls(child)
    elif isinstance(value, list):
        for child in value:
            yield from structured_calls(child)


@functools.lru_cache(maxsize=8)
def schema_symbols(wire):
    """Memoize only by schema contents, so edits to an existing catalogue stay visible."""
    tools = json.loads(wire)
    paths, api_fields = set(), set()
    for tool in tools.values():
        api_fields.update(fields(tool["inputSchema"]))
        api_fields.update(fields(tool.get("outputSchema", {})))
        paths.update(fields(tool["inputSchema"], leaf_names=False))
        paths.update(fields(tool.get("outputSchema", {}), leaf_names=False))
        for schema in (tool["inputSchema"], tool.get("outputSchema", {})):
            api_fields.update(tool["name"] + "." + field for field in fields(schema, leaf_names=False))
    return frozenset(paths), frozenset(api_fields)


def data_checks(text, catalogue, tools, events):
    errors = []
    for match in re.finditer(r"(?m)^\s*command:\s*\[([^]\n]+)\]", text):
        lexer = shlex.shlex(match[1], posix=True)
        lexer.whitespace += ","
        lexer.whitespace_split = True
        words = list(lexer)
        if words[:1] == ["oberth"]:
            error = command_error(words, catalogue, False)
            if error:
                errors.append(error)
    for match in re.finditer(r"[\[{]", text):
        try:
            value, _ = json.JSONDecoder().raw_decode(text[match.start():])
        except ValueError:
            continue
        for name, arguments in structured_calls(value):
            errors.extend(tool_call_errors(name, arguments, tools, events))
    return errors


def corpus_checks(text, catalogue, tools, events, enums, *, markdown=True):
    if not markdown:
        return data_checks(text, catalogue, tools, events)
    errors = []
    roots = {name.split()[0] for name in catalogue}
    flags = {flag for row in catalogue.values() for flag in row["flags"]}
    # CLI occurrences include prose, inline references, scripts and example-plan commands.
    for match in re.finditer(r"(?<![\w/.-])oberth[ \t]+([a-z][a-z-]*(?:[ \t]+[a-z][a-z-]*)*)", text):
        before = text[:match.start()].rsplit("\n", 1)[-1]
        if re.search(r"\bgit\s+[^;`]*$", before):
            continue
        words = match[1].split()
        paths = [name.split() for name in catalogue if words[:len(name.split())] == name.split()]
        groups = [name.split() for name in catalogue if name.split()[:len(words)] == words]
        if not paths and not groups:
            errors.append("unknown command reference: oberth " + match[1])
    prose = reference_text(text)
    for span in re.findall(r"(?<!`)`([^`\n]+)`(?!`)", prose):
        words = span.split()
        invocation = len(words) > 1 and words[0] in tools and words[1].startswith(("{", "["))
        if len(words) > 1 and words[0] in roots and not invocation and span not in set(quoted_messages(text)):
            # Unprefixed names denote command paths, not complete invocations.
            path = span.split(" --", 1)[0].split(" <", 1)[0].strip()
            if path not in catalogue and not any(name.startswith(path + " ") for name in catalogue):
                errors.append("unknown command reference: " + path)
    for flag in re.findall(r"(?<![\w-])--[a-z][a-z0-9*-]*", prose):
        if not any(fnmatch.fnmatchcase(known, flag) for known in flags):
            errors.append("unknown flag " + flag)
    paths, api_fields = schema_symbols(json.dumps(tools, sort_keys=True))
    symbols = set(tools) | set(enums) | api_fields
    for symbol in re.findall(SYMBOL, prose):
        if symbol not in symbols:
            errors.append("unknown tool or field " + symbol)
    for tool, field in re.findall(r"(?<![\w/.-])([a-z][a-z0-9_]*)\.([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)*)(?![\w/-]|\.[a-zA-Z0-9_])", prose):
        if tool in tools and field not in fields(tools[tool]["inputSchema"], leaf_names=False) | fields(tools[tool].get("outputSchema", {}), leaf_names=False):
            errors.append("unknown tool field " + tool + "." + field)
        elif tool not in tools and tool + "." + field not in events:
            if any(path.startswith(tool + ".") for path in paths) and tool + "." + field not in paths:
                errors.append("unknown nested tool field " + tool + "." + field)
    # Calls are decoded, so malformed JSON and unknown nested input fields cannot hide
    # behind a valid leaf field on another tool or a nullable schema alternative.
    for match in re.finditer(r"\b([a-z][a-z0-9_]*)\s+(?=[{\[])", text):
        name = match[1]
        if name not in tools and "_" not in name:
            # Plain names need an explicit invocation span, not ordinary prose/Go templates.
            before = text[:match.start()]
            if not (before.endswith("`") and not before.endswith("```")) and not re.search(r"\b(?:call|invoke|read)\s+$", before, re.I):
                continue
        try:
            value, _ = json.JSONDecoder().raw_decode(text[match.end():])
        except ValueError:
            errors.append("invalid tool arguments " + name)
            continue
        errors.extend(tool_call_errors(name, value, tools, events))
    for match in re.finditer(r"\boberth\s+tool\s+([a-z][a-z0-9_]*)(?:[ \t]+('.*?'|\".*?\"))?", text):
        name, raw = match[1], match[2]
        if "tool " + name in catalogue:
            continue
        try:
            value = json.loads(shlex.split(raw)[0]) if raw else {}
        except ValueError:
            errors.append("invalid tool arguments " + name)
        else:
            errors.extend(tool_call_errors(name, value, tools, events))
    errors.extend(data_checks(text, catalogue, tools, events))
    for match in re.finditer(r"\bIt (takes|returns) ([^.;\n]+)", prose):
        paragraph = prose[:match.start()].rsplit("\n\n", 1)[-1]
        named = [m[0] for m in re.finditer(r"\b[a-z][a-z0-9_]*\b", paragraph) if m[0] in tools]
        if named:
            schema = tools[named[-1]]["inputSchema" if match[1] == "takes" else "outputSchema"]
            for field in re.split(r",\s*| and ", match[2]):
                field = field.removeprefix("optional ").strip(" `")
                if field not in fields(schema):
                    errors.append("unknown tool field " + named[-1] + "." + field)
    for match in re.finditer(r"\b(?:Read|Use|Check) ((?:[a-z][a-z0-9_]*, )+[a-z][a-z0-9_]* and [a-z][a-z0-9_]*)", prose):
        for field in re.split(r", | and ", match[1]):
            if field not in api_fields:
                errors.append("unknown tool field " + field)
    for category, name in re.findall(r"\b(tool|MCP field|event)\s+`([a-z][a-z0-9_.]*)`", prose):
        allowed = {"tool": tools, "MCP field": api_fields, "event": events}[category]
        if name not in allowed:
            errors.append("unknown API reference " + name)
    event_roots = {name.split(".")[0] for name in events}
    event_suffixes = {name.split(".")[1] for name in events}
    for name in re.findall(r"(?<![\w/$.-])[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*(?![\w/-]|\.[a-zA-Z0-9_])", prose):
        root, suffix = name.split(".")
        if (root in event_roots or suffix in event_suffixes) and name not in events:
            errors.append("unknown event " + name)
    return errors


def embedded_references():
    """Every skill source must be covered by the product's embed declaration."""
    directory = ROOT / "internal/api"
    patterns = re.findall(r"^//go:embed (.+)$", (directory / "skills.go").read_text(), re.M)
    embedded = {path for declaration in patterns for pattern in shlex.split(declaration)
                for path in directory.glob(pattern) if path.is_file()}
    expected = {path for path in (directory / "skills").rglob("*") if path.is_file()}
    if not expected or embedded != expected:
        raise ValueError("skill source/embed coverage mismatch")
    return embedded


@functools.lru_cache(maxsize=2)
def api_catalogues(package="./internal/api", test="TestDocumentationCatalogue"):
    output = run(["go", "test", "-count=1", "-v", "-timeout=120s", package,
                  "-run", "^" + test + "$"], timeout=600,
                 env={**os.environ, "OBERTH_DOCS_CATALOGUE": "1"})
    wire = json.loads(next(line for line in output.splitlines() if line.startswith('{"tools":')))
    return {tool["name"]: tool for tool in wire["tools"]}


def descriptions(value):
    if isinstance(value, dict):
        for key, child in value.items():
            if key in ("description", "summary") and isinstance(child, str):
                yield child
            else:
                yield from descriptions(child)
    elif isinstance(value, list):
        for child in value:
            yield from descriptions(child)


def enum_catalogues():
    declarations = (ROOT / "internal/stepmodel/enums.go").read_text()
    enums = set(re.findall(r'\w+\s+\w+\s+=\s+"([^"\n]+)"', declarations))
    events = set(json.loads((ROOT / "internal/model/testdata/event-kinds.golden").read_text()))
    return events, enums


class DevelopmentDocumentation(unittest.TestCase):
    def test_budgets_and_home_paths(self):
        for name in ("AGENTS.md", "docs/dev/FIX.md", "docs/dev/REVIEW.md"):
            self.assertTrue((ROOT / name).is_file(), name + " is required")
        paths = [ROOT / "AGENTS.md", *(p for p in (ROOT / "docs/dev").rglob("*") if p.is_file())]
        for path in paths:
            with self.subTest(path=path.relative_to(ROOT)):
                body = path.read_bytes()
                for home in (b"~/", b"/home/", b"/Users/"):
                    self.assertNotIn(home, body, "home path in public development guidance")
                if path.suffix == ".md":
                    limit = 40 if path == ROOT / "AGENTS.md" else 60
                    self.assertLessEqual(len(body.splitlines()), limit, "line budget exceeded")
                    if path != ROOT / "AGENTS.md":
                        self.assertLessEqual(len(body), 4500, "byte budget exceeded")


class CurrentToolPlanDocumentation(unittest.TestCase):
    def test_current_plans_use_commit_wait_and_one_log_tool(self):
        for name in ("c1-transport-and-tool-registry.md", "c8-logs.md", "c11-cli-and-server-composition.md", "c12-agent-client.md"):
            text = (ROOT / "docs/plans" / name).read_text()
            with self.subTest(name=name):
                self.assertNotRegex(text, r"`(?:wait|logs)`|`logs(?:\.| \{)|MCP wait\b")
        logs = (ROOT / "docs/plans/c8-logs.md").read_text()
        self.assertIn("one MCP `run_logs` tool", logs)
        self.assertIn("id or sha with optional repo", logs)


class AdviceUpgradeDocumentation(unittest.TestCase):
    def test_event_advice_upgrade(self):
        releases = ROOT / "docs/releases"
        self.assertIn("(v0.30.67.md)", (releases / "v0.30.71.md").read_text())
        text = " ".join((releases / "v0.30.67.md").read_text().split())
        for phrase in ("client matching the server release", "v0.30.66 or later",
                       "CLI v0.30.65", "`oberth run get`", "`oberth events wait`",
                       '"Command failed."', "`next_command`", "same client version", "host's version"):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)


class PayloadRetentionDocumentation(unittest.TestCase):
    def test_schedule_pruning_explains_payload_lifetime_and_cost(self):
        text = " ".join((ROOT / "docs/operations.md").read_text().split())
        for phrase in ("Shared payloads remain for the database lifetime",
                       "including after schedule pruning",
                       "runs, receipts and immutable audit details share digests",
                       "unreferenced blobs keep consuming disk without reference accounting"):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)


MARKDOWN_LINK = re.compile(r"\]\(\s*<?([^)\s>]+)|^\s*\[[^\]]+\]:\s*<?([^\s>]+)", re.M)


def links_leaving(folder):
    """List relative Markdown links that point outside the installed folder."""
    found = []
    for path in sorted(folder.rglob("*.md")):
        for match in MARKDOWN_LINK.finditer(path.read_text()):
            target = (match[1] or match[2]).split("#", 1)[0]
            if not target or re.match(r"[A-Za-z][A-Za-z0-9+.-]*:", target):
                continue
            if not (path.parent / target).resolve().is_relative_to(folder.resolve()):
                found.append(f"{path.relative_to(folder)}: {target}")
    return found


class AgentPluginLinks(unittest.TestCase):
    def test_plugin_links_stay_inside_the_installed_folder(self):
        self.assertEqual(links_leaving(ROOT / "agent"), [], "agent/ is installed alone")
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp) / "agent"
            (folder / "skills").mkdir(parents=True)
            (folder / "README.md").write_text("[x](skills/a.md)\n")
            (folder / "skills/a.md").write_text(
                "[in](../README.md#top) [web](https://example.com/a.md) [here](#a)\n"
                "[out](../../docs/x.md) [root](/docs/y.md)\n[ref]: ../../z.md\n")
            self.assertEqual(links_leaving(folder), [
                "skills/a.md: ../../docs/x.md", "skills/a.md: /docs/y.md", "skills/a.md: ../../z.md"])


class DocumentationCommands(unittest.TestCase):
    maxDiff = None

    @classmethod
    def setUpClass(cls):
        scratch = Path(os.environ.get("GOTMPDIR", Path.home() / ".cache/go-tmp"))
        scratch.mkdir(parents=True, exist_ok=True)
        cls.directory = tempfile.TemporaryDirectory(prefix="oberth-docs-", dir=scratch)
        cls.addClassCleanup(cls.directory.cleanup)
        shared = os.environ.get("OBERTH_CLI")
        binary = Path(shared) if shared else Path(cls.directory.name) / "oberth"
        if not shared:
            run(["go", "build", "-p=1", "-buildvcs=false", "-o", str(binary), "./cmd/oberth"])
        cls.catalogue = json.loads(run([str(binary), "help", "-o", "json"], timeout=30))["commands"]
        cls.help = run([str(binary), "help"], timeout=30)
        cls.binary = binary.read_bytes()
        cls.tools = api_catalogues()
        embedded_references()
        names = run([str(binary), "tool", "list"], timeout=30)
        if set(names.splitlines()) != set(cls.tools):
            raise ValueError("CLI and MCP tool catalogues differ")
        cls.channel_tools = api_catalogues("./internal/client", "TestChannelDocumentationCatalogue")
        cls.events, cls.enums = enum_catalogues()

    def test_documented_commands_and_messages_exist_in_binary(self):
        commands, messages = 0, 0
        for path in corpus_files():
            text = path.read_text()
            errors, command_count, message_count = (document_checks(text, self.catalogue, self.binary)
                                                     if path.suffix == ".md" else ([], 0, 0))
            tools = self.tools | self.channel_tools if path == ROOT / "agent/channel.md" else self.tools
            errors += corpus_checks(text, self.catalogue, tools, self.events, self.enums,
                                    markdown=path.suffix == ".md")
            commands += command_count
            messages += message_count
            with self.subTest(file=path.name):
                self.assertEqual(errors, [])
        self.assertGreater(commands, 50, "command extraction lost the guide examples")
        self.assertGreater(messages, 5, "message extraction lost the guide quotations")

    def test_channel_catalogue_stays_separate_from_server_tools(self):
        self.assertEqual(set(self.channel_tools), {"channel_catch_up"})
        self.assertFalse(set(self.channel_tools) & set(self.tools))
        example = '`channel_catch_up {"event_id":8}`'
        combined = self.tools | self.channel_tools
        self.assertEqual(corpus_checks(example, self.catalogue, combined, self.events, self.enums), [])
        for bad in (example.replace("event_id", "invented"), example.replace("8", '"wrong-type"')):
            self.assertTrue(corpus_checks(bad, self.catalogue, combined, self.events, self.enums))
        self.assertTrue(corpus_checks(example, self.catalogue, self.tools, self.events, self.enums))

    def test_corpus_guard_rejects_each_symbol_category(self):
        drifts = {
            "command": "Run oberth run invented <id>.",
            "unprefixed command": "Use `run hold invented`.",
            "flag": "Use --documentation-drift.",
            "tool prose": "Read run_documentation_drift.",
            "tool single name": "Use tool `invented`.",
            "tool prose invocation": "Invoke invented {}.",
            "field used as tool": "Use tool `after_id`.",
            "tool used as event": "Observe event `run_get`.",
            "enum used as field": "Read MCP field `retry_publication`.",
            "tool used as listed field": "Read actionable, detail and run_get.",
            "field prose": "Read `documentation_drift`.",
            "input field": '`run_get {"id":"11111111","invented":true}`',
            "foreign input field": '`run_get {"id":"11111111","max_bytes":10}`',
            "qualified output": "Read `run_patch.holds_drained`.",
            "single tool output": "Read `promote.invented`.",
            "nested output": "Read `run_get.failure.documentation_drift`.",
            "flattened output": "Read `run_get.action`.",
            "nested field prose": "Read `failure.retry_hint.invented`.",
            "single output": "Read run_patch. It returns invented.",
            "prose field list": "Read actionable, detail and invented.",
            "nested input": '`workflow_capability_grant {"repo":"r","capability":{"namespace":"n","invented":true}}`',
            "event": "Observe run.documentation_drift.",
            "event root": "Observe retired.updated.",
            "event namespace": "Observe event `retired.invented`.",
            "event argument": '`events_wait {"kinds":["retired.invented"]}`',
            "raw CLI tool": "`oberth tool invented '{}'`",
            "raw CLI field": "`oberth tool run_get '{\"invented\":true}'`",
            "JSON-RPC tool": '{"method":"tools/call","params":{"name":"invented","arguments":{}}}',
            "JSON-RPC field": '{"method":"tools/call","params":{"name":"run_get","arguments":{"invented":true}}}',
        }
        for category, text in drifts.items():
            for wrapper in ("{}", "```text\n{}\n```", "# Reference\n\n{}"):
                with self.subTest(category=category, wrapper=wrapper):
                    self.assertTrue(corpus_checks(wrapper.format(text), self.catalogue, self.tools, self.events, self.enums))

    def test_reference_categories_distinguish_names_and_argument_data(self):
        for text in ("Use tool `run_get`.", "Read MCP field `run_get.failure.retry_hint.action`.",
                     "Observe event `run.updated`."):
            with self.subTest(reference=text):
                self.assertEqual(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums), [])
        data = '```json\n{"original_body_bytes":140000,"full_text_location":"previous installation"}\n```'
        self.assertEqual(corpus_checks(data, self.catalogue, self.tools, self.events, self.enums), [])
        call = '`issue_create {"title":"check_the_logs","body":"read_the_output"}`'
        self.assertEqual(corpus_checks(call, self.catalogue, self.tools, self.events, self.enums), [])
        envelope = {"method": "tools/call", "params": {"name": "issue_create",
                    "arguments": {"title": "check_the_logs", "body": "read_the_output"}}}
        self.assertEqual(corpus_checks(json.dumps(envelope), self.catalogue, self.tools,
                                      self.events, self.enums, markdown=False), [])
        self.assertEqual(corpus_checks('`access_list {"kind":"store_path"}`', self.catalogue,
                                      self.tools, self.events, self.enums), [])

    def test_data_examples_check_cli_vectors_and_mcp_envelopes(self):
        for text in ("command: [oberth, run, documentation-drift]",
                     "command: [oberth, status, --documentation-drift]",
                     '{"method":"tools/call","params":{"name":"documentation_drift","arguments":{}}}',
                     '{"method":"tools/call","params":{"name":"run_get","arguments":{"invented":true}}}',
                     '{"method":"tools/call","params":{"name":"events_wait","arguments":{"kinds":["retired.invented"]}}}'):
            with self.subTest(text=text):
                self.assertTrue(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums, markdown=False))

    def test_generated_references_use_live_symbols(self):
        for line in self.help.splitlines():
            match = re.match(r"^([a-z][a-z -]*):", line)
            if match:
                self.assertIn(match[1], self.catalogue)
        references = [self.help, *descriptions(self.catalogue), *descriptions(self.tools)]
        self.assertGreater(len(references), len(self.tools))
        for number, text in enumerate(references):
            with self.subTest(reference=number):
                self.assertIsInstance(text, str)
                self.assertEqual(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums), [])
                self.assertTrue(corpus_checks(text + " Read run_documentation_drift.", self.catalogue,
                                              self.tools, self.events, self.enums))

    def test_schema_union_cannot_hide_unknown_nullable_or_array_fields(self):
        schema = self.tools["workflow_capability_grant"]["inputSchema"]
        value = {"capability": {"resource_kinds": [{"invented": True}]}}
        self.assertIn("unknown tool field capability.resource_kinds.invented", argument_errors(value, schema))
        nullable = {"anyOf": [schema, {"type": "null"}]}
        self.assertTrue(argument_errors(value, nullable))
        self.assertEqual(argument_errors(None, nullable), [])

    def test_guard_uses_current_catalogues_without_symbol_exemptions(self):
        tools = copy.deepcopy(self.tools)
        self.assertEqual(corpus_checks("`run_patch.available`", self.catalogue, tools, self.events, self.enums), [])
        del tools["run_patch"]["inputSchema"]["properties"]["max_bytes"]
        del tools["run_patch"]["outputSchema"]["properties"]["available"]
        del tools["run_hold_list"]
        for text in ('`run_patch {"max_bytes":10}`', "`run_patch.available`", "Read run_hold_list."):
            with self.subTest(text=text):
                self.assertTrue(corpus_checks(text, self.catalogue, tools, self.events, self.enums))
        self.assertTrue(corpus_checks("Observe run.updated.", self.catalogue, self.tools,
                                     self.events - {"run.updated"}, self.enums))
        self.assertTrue(corpus_checks("Choose retry_publication.", self.catalogue, self.tools,
                                     self.events, self.enums - {"retry_publication"}))

    def test_schema_field_removal_is_seen_after_an_earlier_lookup(self):
        tools = copy.deepcopy(self.tools)
        reference = "Read `expected_revision`."
        self.assertEqual(corpus_checks(reference, self.catalogue, tools, self.events, self.enums), [])
        def remove(value):
            if isinstance(value, dict):
                value.get("properties", {}).pop("expected_revision", None)
                if "required" in value:
                    value["required"] = [name for name in value["required"] if name != "expected_revision"]
                for child in value.values():
                    remove(child)
            elif isinstance(value, list):
                for child in value:
                    remove(child)
        remove(tools)
        self.assertTrue(corpus_checks(reference, self.catalogue, tools, self.events, self.enums))

    def test_every_corpus_location_is_checked(self):
        paths = corpus_files()
        self.assertIn(ROOT / "AGENTS.md", paths)
        for directory in ("docs/dev", "docs/examples", "internal/api/skills", "agent/skills"):
            expected = {p for p in (ROOT / directory).rglob("*") if p.is_file() and (directory == "docs/examples" or p.suffix == ".md")}
            self.assertTrue(expected)
            self.assertLessEqual(expected, set(paths))
        for path in paths:
            with self.subTest(path=path.relative_to(ROOT)):
                drift = "oberth run documentation-drift" if path.suffix == ".md" else "command: [oberth, run, documentation-drift]"
                text = path.read_text() + "\n" + drift
                self.assertTrue(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums,
                                              markdown=path.suffix == ".md"))

    def test_embed_glob_covers_every_skill_source(self):
        with tempfile.TemporaryDirectory(dir=self.directory.name) as directory:
            root = Path(directory)
            for source in (ROOT / "internal/api").rglob("*"):
                if source.is_file() and (source.name == "skills.go" or "skills" in source.parts):
                    target = root / source.relative_to(ROOT)
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(source.read_bytes())
            with mock.patch.dict(globals(), ROOT=root):
                self.assertTrue(embedded_references())
                extra = root / "internal/api/skills/unserved.md"
                extra.write_text("Unserved reference.")
                with self.assertRaisesRegex(ValueError, "coverage mismatch"):
                    embedded_references()

    def test_yaml_values_are_data(self):
        text = ("value: hello_world_value\ncommand: [sh, -c, echo build_done]\n"
                "message: oberth imaginary data\n")
        self.assertEqual(corpus_checks(text, self.catalogue, self.tools, self.events,
                                      self.enums, markdown=False), [])

    def test_subprocess_failure_includes_stdout_and_stderr(self):
        result = subprocess.CompletedProcess(["go"], 7, "catalogue output", "build failure")
        with mock.patch.object(subprocess, "run", return_value=result) as process:
            with self.assertRaisesRegex(RuntimeError, "(?s)exited 7.*catalogue output.*build failure"):
                run(["go"])
        self.assertIs(process.call_args.kwargs["check"], False)

    def test_guard_refuses_command_flag_and_message_drift(self):
        for text in ("oberth schedules list", "oberth upgrade --chart local", "oberth secretstore setup --print", "oberth install --context",
                     "oberth access allow --kind release-rerun|release-identity --repo r --identity u",
                     "OBERTH_PROFILE=uplink oberth repo list --profile uplink",
                     "OBERTH_PROFILE=uplink oberth repo add forge-url --profile uplink"):
            with self.subTest(example=text):
                self.assertTrue(command_error(command_words(text), self.catalogue, True))
        errors, _, _ = document_checks("`Secret documentation drift must fail.`", self.catalogue, self.binary)
        self.assertEqual(errors, ["quoted message absent from binary: Secret documentation drift must fail."])
        self.assertEqual(list(quoted_messages("For a branch containing `{{`, the reason is `schedule ref contains template syntax`:")),
                         ["schedule ref contains template syntax"])

    def test_inline_flag_symbols_resolve_in_the_current_catalogue(self):
        for example in ("--documentation-drift", "--documentation-drift=value", "--documentation-drift <value>"):
            with self.subTest(example=example):
                errors, _, _ = document_checks(f"Use `{example}`.", self.catalogue, self.binary)
                self.assertEqual(errors, ["line 1: unknown flag --documentation-drift"])
        errors, _, _ = document_checks("Use `--timeout-s=30` or `--timeout-s <seconds>`.", self.catalogue, self.binary)
        self.assertEqual(errors, [])

    def test_joined_checkout_section_checks_profile_commands_and_messages(self):
        text = (ROOT / "docs/agents.md").read_text().split("## Connect the tools", 1)[0]
        errors, commands, messages = document_checks(text, self.catalogue, self.binary)
        self.assertEqual(errors, [])
        self.assertGreaterEqual(commands, 7)
        self.assertGreaterEqual(messages, 2)
        for action in ("list", "add <forge-url>"):
            example = "OBERTH_PROFILE=<uplink-profile> oberth repo " + action
            self.assertIn(example, text)
            words = command_words(example)
            self.assertEqual(words[:2], ["oberth", "repo"])
            self.assertEqual(command_error(words, self.catalogue, True), "")

    def test_wrapped_inline_commands_are_checked_as_one_reference(self):
        text = "Use `oberth restore-database --destination /restore/oberth.db\n--documentation-drift value`."
        rows = list(examples(text))
        self.assertEqual(len(rows), 1)
        errors, count, _ = document_checks(text, self.catalogue, self.binary)
        self.assertEqual(count, 1)
        self.assertEqual(errors, ["line 1: restore-database: unknown flag --documentation-drift"])

    def test_only_shell_fences_supply_commands(self):
        for language in ("yaml", "json", "hcl"):
            with self.subTest(language=language):
                self.assertEqual(list(examples(f"```{language}\noberth invented\n```")), [])
        for language in ("", "sh", "bash", "shell", "console"):
            with self.subTest(language=language):
                rows = list(examples(f"```{language}\noberth invented\n```"))
                self.assertEqual(len(rows), 1)
                self.assertTrue(command_error(command_words(rows[0][1]), self.catalogue, rows[0][2]))
        with self.assertRaises(ValueError):
            list(examples("```yaml\nmaxPods: 110"))

    def test_shell_examples_keep_quotes_continuations_and_redirects_as_data(self):
        text = "```sh\noberth secret put --repo 'forge/team/app' \\\n  --file .oberth/release.yaml --step release key < <value-file>\n```"
        rows = list(examples(text))
        self.assertEqual(len(rows), 1)
        self.assertEqual(command_error(command_words(rows[0][1]), self.catalogue, True), "")
        for text in ("```sh\noberth init \\", "```sh\noberth init\n"):
            with self.subTest(example=text), self.assertRaises(ValueError):
                list(examples(text))
