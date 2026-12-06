"""Check the documentation corpus against existing binary and contract catalogues."""
import copy
import fnmatch
import functools
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import selectors
import shlex
import signal
import subprocess
import tempfile
import time
import unittest
import urllib.error
import urllib.request
from unittest import mock


ROOT = Path(__file__).resolve().parents[1]


class LiveAPI:
    """Read the product wire catalogues from its existing example-server binary."""
    def __init__(self, directory):
        binary = Path(directory) / "api.test"
        subprocess.run(["go", "test", "-c", "-p=2", "-buildvcs=false", "-o", str(binary), "./internal/api"],
                       cwd=ROOT, check=True, capture_output=True, timeout=600)
        self.token = secrets.token_urlsafe(32)
        env = {k: v for k, v in os.environ.items() if not k.startswith("OBERTH_UI_")}
        env.update(OBERTH_UI_EXAMPLE="127.0.0.1:0", OBERTH_UI_TOKEN=self.token, TMPDIR=str(directory))
        self.process = subprocess.Popen([str(binary), "-test.run=^TestUIExampleServer$", "-test.v", "-test.timeout=5m"],
                                        cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                        start_new_session=True)
        try:
            output, end = b"", time.monotonic() + 30
            with selectors.DefaultSelector() as selector:
                selector.register(self.process.stdout, selectors.EVENT_READ)
                while time.monotonic() < end:
                    if selector.select(0.1):
                        output = (output + os.read(self.process.stdout.fileno(), 65536))[-65536:]
                    match = re.search(rb"Fixed examples at (http://127\.0\.0\.1:\d+)/", output)
                    if match:
                        self.url = match[1].decode()
                        break
                    if self.process.poll() is not None:
                        raise RuntimeError("example server exited: " + output.decode(errors="replace"))
                else:
                    raise TimeoutError("example server did not start")
            self.version = "probe"
            refused = self.rpc("tools/list", errors=True)
            self.version = refused["error"]["data"]["supported"][0]
        except BaseException:
            self.close()
            raise

    def close(self):
        if self.process.poll() is None:
            os.killpg(self.process.pid, signal.SIGTERM)
            try:
                self.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(self.process.pid, signal.SIGKILL)
                self.process.wait()
        self.process.stdout.close()

    def rpc(self, method, params=None, *, errors=False):
        params = dict(params or {})
        params["_meta"] = {"io.modelcontextprotocol/protocolVersion": self.version,
                           "io.modelcontextprotocol/clientInfo": {"name": "docs-check", "version": "1"},
                           "io.modelcontextprotocol/clientCapabilities": {}}
        headers = {"Authorization": "Bearer " + self.token, "Content-Type": "application/json",
                   "MCP-Protocol-Version": self.version, "Mcp-Method": method}
        if method == "resources/read":
            headers["Mcp-Name"] = params["uri"]
        request = urllib.request.Request(self.url + "/mcp", json.dumps({"jsonrpc": "2.0", "id": 1,
                                        "method": method, "params": params}).encode(), headers)
        try:
            response = urllib.request.build_opener(urllib.request.ProxyHandler({})).open(request, timeout=10)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            raw = response.read(8 * 1024 * 1024 + 1)
        if len(raw) > 8 * 1024 * 1024:
            raise ValueError("catalogue response exceeds 8 MiB")
        wire = json.loads(raw)
        if errors:
            return wire
        if "error" in wire:
            raise ValueError("catalogue RPC failed: " + str(wire["error"]))
        return wire["result"]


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
    return sorted({ROOT / "README.md", *(ROOT / "docs").glob("*.md"),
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


def corpus_checks(text, catalogue, tools, events, enums, *, markdown=True):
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
    if not markdown:
        # Data keys belong to the owning example-plan/import validators, not MCP.
        prose = re.sub(r'"(?:[^"\\]|\\.)*"\s*:', "", prose)
        prose = re.sub(r"(?m)^\s*[a-zA-Z][\w-]*\s*:", "", prose)
        for match in re.finditer(r"(?m)^\s*command:\s*\[([^]\n]+)\]", text):
            lexer = shlex.shlex(match[1], posix=True)
            lexer.whitespace += ","
            lexer.whitespace_split = True
            words = list(lexer)
            if words[:1] == ["oberth"]:
                error = command_error(words, catalogue, False)
                if error:
                    errors.append(error)
    for span in re.findall(r"(?<!`)`([^`\n]+)`(?!`)", prose):
        words = span.split()
        invocation = len(words) > 1 and words[0] in tools and words[1].startswith(("{", "["))
        if len(words) > 1 and words[0] in roots and not invocation and span not in set(quoted_messages(text)):
            # Unprefixed names denote command paths, not complete invocations.
            path = span.split(" --", 1)[0].split(" <", 1)[0].strip()
            if path not in catalogue and not any(name.startswith(path + " ") for name in catalogue):
                errors.append("unknown command reference: " + path)
    for flag in re.findall(r"(?<![\w-])--[a-z][a-z0-9*-]*", prose if markdown else ""):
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
            if not before.endswith("`") and not re.search(r"\b(?:call|invoke|read)\s+$", before, re.I):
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
    # JSON-RPC examples use their own envelope rather than prose invocation syntax.
    for match in re.finditer(r"[\[{]", text):
        try:
            value, _ = json.JSONDecoder().raw_decode(text[match.start():])
        except ValueError:
            continue
        for name, arguments in structured_calls(value):
            errors.extend(tool_call_errors(name, arguments, tools, events))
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


def served_references(api):
    """Verify live discovery, manifests and embedded source agree, then check those bytes."""
    resources = api.rpc("resources/list")["resources"]
    listed = {entry["uri"] for entry in resources}
    texts, sources = {}, set()
    manifests = api.rpc("skills/list")["skills"]
    for skill in manifests:
        base = skill["uri"].rsplit("/", 1)[0] + "/"
        directory = ROOT / "internal/api/skills" / skill["frontmatter"]["name"]
        for entry in skill["resources"]:
            uri = entry["uri"]
            if not uri.startswith(base) or uri not in listed or uri in texts:
                raise ValueError("skill resource discovery mismatch: " + uri)
            result = api.rpc("resources/read", {"uri": uri})
            contents = result["contents"]
            if len(contents) != 1 or contents[0]["uri"] != uri:
                raise ValueError("resource content identity mismatch: " + uri)
            text = contents[0]["text"]
            raw = text.encode()
            if entry["size"] != len(raw) or entry["digest"] != "sha256:" + hashlib.sha256(raw).hexdigest():
                raise ValueError("resource manifest mismatch: " + uri)
            source = directory / uri.removeprefix(base)
            if not source.resolve().is_relative_to(directory.resolve()):
                raise ValueError("resource source escapes skill directory")
            version = result["_meta"]["io.modelcontextprotocol/serverInfo"]["version"]
            if source.read_text().replace("{{server-version}}", json.dumps(version)) != text:
                raise ValueError("served resource differs from source: " + uri)
            texts[uri], sources = text, sources | {source}
    expected = set((ROOT / "internal/api/skills").rglob("*.md"))
    if listed != set(texts) or sources != expected:
        raise ValueError("skill source/resource coverage mismatch")
    return texts


@functools.lru_cache(maxsize=1)
def api_catalogues():
    scratch = Path(os.environ.get("GOTMPDIR", Path.home() / ".cache/go-tmp"))
    scratch.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="oberth-docs-api-", dir=scratch) as directory:
        api = LiveAPI(directory)
        try:
            tools = {tool["name"]: tool for tool in api.rpc("tools/list")["tools"]}
            return tools, served_references(api)
        finally:
            api.close()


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
            subprocess.run(["go", "build", "-p=1", "-buildvcs=false", "-o", str(binary), "./cmd/oberth"],
                           cwd=ROOT, check=True, capture_output=True, timeout=180)
        result = subprocess.run([str(binary), "help", "-o", "json"], cwd=ROOT,
                                check=True, capture_output=True, text=True, timeout=15)
        cls.catalogue = json.loads(result.stdout)["commands"]
        cls.help = subprocess.check_output([str(binary), "help"], cwd=ROOT, text=True, timeout=15)
        cls.binary = binary.read_bytes()
        cls.tools, cls.resources = api_catalogues()
        names = subprocess.check_output([str(binary), "tool", "list"], cwd=ROOT, text=True, timeout=15)
        if set(names.splitlines()) != set(cls.tools):
            raise ValueError("CLI and MCP tool catalogues differ")
        # The existing contract test ties this table to compiled EventKind.Valid().
        subprocess.run(["go", "test", "-count=1", "-timeout=120s", "./internal/model",
                        "-run", "^TestEventKindsMatchContractGolden$"], cwd=ROOT,
                       check=True, capture_output=True, timeout=180)
        cls.events, cls.enums = enum_catalogues()

    def test_documented_commands_and_messages_exist_in_binary(self):
        commands, messages = 0, 0
        for path in corpus_files():
            text = path.read_text()
            errors, command_count, message_count = document_checks(text, self.catalogue, self.binary)
            errors += corpus_checks(text, self.catalogue, self.tools, self.events, self.enums,
                                    markdown=path.suffix == ".md")
            commands += command_count
            messages += message_count
            with self.subTest(file=path.name):
                self.assertEqual(errors, [])
        for uri, text in self.resources.items():
            with self.subTest(resource=uri):
                self.assertEqual(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums), [])
        self.assertGreater(commands, 50, "command extraction lost the guide examples")
        self.assertGreater(messages, 5, "message extraction lost the guide quotations")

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
            "single tool output": "Read `status.invented`.",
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
        for directory in ("docs/examples", "internal/api/skills", "agent/skills"):
            expected = {p for p in (ROOT / directory).rglob("*") if p.is_file() and (directory == "docs/examples" or p.suffix == ".md")}
            self.assertTrue(expected)
            self.assertLessEqual(expected, set(paths))
        for path in paths:
            with self.subTest(path=path.relative_to(ROOT)):
                text = path.read_text() + "\noberth run documentation-drift"
                self.assertTrue(corpus_checks(text, self.catalogue, self.tools, self.events, self.enums,
                                              markdown=path.suffix == ".md"))
        for uri, text in self.resources.items():
            with self.subTest(resource=uri):
                self.assertTrue(corpus_checks(text + "\nRead run_documentation_drift.", self.catalogue,
                                              self.tools, self.events, self.enums))

    def test_served_reference_integrity_refuses_drift(self):
        # Construct replies from this run's live resources; no reference fixture is saved.
        roots = [uri for uri in self.resources if uri.endswith("/SKILL.md")]
        entries = []
        for uri in roots:
            base = uri.removesuffix("SKILL.md")
            entries.append({"uri": uri, "frontmatter": {"name": base.rstrip("/").rsplit("/", 1)[-1]},
                            "resources": [{"uri": name, "size": len(text.encode()),
                                           "digest": "sha256:" + hashlib.sha256(text.encode()).hexdigest()}
                                          for name, text in self.resources.items() if name.startswith(base)]})
        version = json.loads(re.search(r"version: (.+)", self.resources[roots[0]])[1])
        replies = {("skills/list", ""): {"skills": entries},
                   ("resources/list", ""): {"resources": [{"uri": uri} for uri in self.resources]}}
        for uri, text in self.resources.items():
            replies["resources/read", uri] = {"contents": [{"uri": uri, "text": text}],
                                              "_meta": {"io.modelcontextprotocol/serverInfo": {"version": version}}}
        def reader(changed):
            return mock.Mock(rpc=lambda method, params=None: copy.deepcopy(changed[method, (params or {}).get("uri", "")]))
        self.assertEqual(served_references(reader(replies)), self.resources)
        for category in ("missing discovery", "digest", "size", "served bytes", "content identity"):
            changed = copy.deepcopy(replies)
            if category == "missing discovery":
                changed["resources/list", ""]["resources"].pop()
            elif category in ("digest", "size"):
                changed["skills/list", ""]["skills"][0]["resources"][0][category] = "drift"
            elif category == "served bytes":
                changed["resources/read", roots[0]]["contents"][0]["text"] += "drift"
            else:
                changed["resources/read", roots[0]]["contents"][0]["uri"] += "drift"
            with self.subTest(category=category), self.assertRaises(ValueError):
                served_references(reader(changed))
        with tempfile.TemporaryDirectory(dir=self.directory.name) as directory:
            root = Path(directory)
            for source in (ROOT / "internal/api/skills").rglob("*.md"):
                target = root / source.relative_to(ROOT)
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(source.read_bytes())
            with mock.patch.dict(globals(), ROOT=root):
                self.assertEqual(served_references(reader(replies)), self.resources)
                extra = root / "internal/api/skills/unserved.md"
                extra.write_text("Unserved reference.")
                with self.assertRaisesRegex(ValueError, "coverage mismatch"):
                    served_references(reader(replies))
                extra.unlink()
                source = next((root / "internal/api/skills").rglob("*.md"))
                source.write_text(source.read_text() + "drift")
                with self.assertRaisesRegex(ValueError, "differs from source"):
                    served_references(reader(replies))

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
