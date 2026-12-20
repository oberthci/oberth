"""Exercise the client with real disposable repositories and a recording CLI."""
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
writable_copytree = runpy.run_path(str(ROOT / "hack/tools/fixtures.py"))["writable_copytree"]
API = runpy.run_path(str(ROOT / "hack/train/train.py"))

HOOK = r'''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys, time
root = pathlib.Path(os.environ["TRAIN_FAKE"])
mode = json.loads((root / "mode.json").read_text())
for line in sys.stdin:
    old, sha, ref = line.split()
    name = ref.removeprefix("refs/heads/train/")
    record = {"id": "run-" + name, "commit_sha": sha, "ref": ref, "assist_count": 0}
    files = subprocess.check_output(["git", "ls-tree", "-r", "--name-only", sha], text=True).splitlines()
    record["status"] = "failed" if any(path.startswith("bad-") for path in files) else "passed"
    if mode.get("interaction") and "good-a" in files and "good-b" in files:
        record["status"] = "failed"
    options = [os.environ["GIT_PUSH_OPTION_" + str(i)] for i in range(int(os.environ["GIT_PUSH_OPTION_COUNT"]))]
    record["options"] = options
    pending = root / "runs" / (record["id"] + ".tmp")
    pending.write_text(json.dumps(record))
    pending.replace(pending.with_suffix(".json"))
    if mode.get("parallel") and name.endswith(("-L", "-R")):
        peer = name[:-1] + ("R" if name.endswith("L") else "L")
        deadline = time.monotonic() + 30
        while not (root / "runs" / ("run-" + peer + ".json")).exists():
            if time.monotonic() > deadline:
                (root / "not-parallel").touch()
                break
            time.sleep(.02)
    if not mode.get("no_feedback"):
        print(ref + " " + record["id"] + " .oberth/build.yaml: run started.", flush=True)
'''

OBERTH = r'''#!/usr/bin/env python3
import json, os, pathlib, sys
root = pathlib.Path(os.environ["TRAIN_FAKE"])
args = sys.argv[1:]
fd = os.open(root / "calls.jsonl", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
os.write(fd, (json.dumps(args) + "\n").encode())
os.close(fd)
mode = json.loads((root / "mode.json").read_text())
if args[0] == "promote":
    print(mode.get("diagnostic", "promotion accepted"))
    sys.exit(17 if mode.get("cli_error") == "promote" else 0)
if args[:2] == ["run", "list"]:
    runs = [json.loads(path.read_text()) for path in (root / "runs").glob("*.json")]
    runs = [run for run in runs if run["ref"] == args[args.index("--ref") + 1]]
    if mode.get("list_pages") and "--before" not in args:
        print(json.dumps({"runs": [], "next_cursor": "older"}))
    else:
        print(json.dumps({"runs": runs}))
    sys.exit(17 if mode.get("cli_error") == "run list" else 0)
record = json.loads((root / "runs" / (args[2] + ".json")).read_text())
if mode.get("wrong_sha"):
    record["commit_sha"] = "0" * 40
if mode.get("assisted"):
    record["assist_count"] = 1
if mode.get("evidence_command", "wait") == args[1]:
    for field in mode.get("omit_fields", []):
        record.pop(field, None)
    record.update(mode.get("evidence_values", {}))
if args[1] == "wait":
    if mode.get("timeout"):
        record["status"] = "running"
    if mode.get("cancelled"):
        record["status"] = "cancelled"
    if mode.get("invalid_wait"):
        print("permission refused")
        sys.exit(1)
    result = {"run": record, "timed_out": bool(mode.get("timeout"))}
    for field in mode.get("omit_wait_fields", []):
        result.pop(field, None)
    result.update(mode.get("wait_values", {}))
    print(json.dumps(result))
    sys.exit(17 if mode.get("cli_error") == "run wait" else
             1 if record.get("status") in ("failed", "cancelled") or mode.get("wait_error") else 0)
offset = int(args[args.index("--step-offset") + 1])
record["steps"] = [{"status": "failed", "name": "check-" + str(offset),
                    "plan_path": str(offset), "display_reason": "test failed"}]
if offset == 0:
    record["next_step_offset"] = 100
print(json.dumps(record))
sys.exit(17 if mode.get("cli_error") == "run get" else 0)
'''

GIT = r'''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys
root = pathlib.Path(os.environ["TRAIN_FAKE"])
mode = json.loads((root / "mode.json").read_text())
args = sys.argv[1:]
if mode.get("git_error") in args or (mode.get("git_error") == "train-ref" and "--format=%(objectname)" in args):
    print(mode.get("diagnostic", "injected Git error"), file=sys.stderr)
    sys.exit(128)
if args and args[0] == "push":
    fd = os.open(root / "pushes.jsonl", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
    os.write(fd, (json.dumps(args) + "\n").encode())
    os.close(fd)
    if mode.get("push_before_error"):
        url = subprocess.check_output([REAL_GIT, "remote", "get-url", "oberth"], text=True).strip()
        print("fatal: unable to access '" + url + "': HTTP 403", file=sys.stderr)
        sys.exit(17)
    code = subprocess.call([REAL_GIT, *args])
    if mode.get("diagnostic"):
        print(mode["diagnostic"], file=sys.stderr)
    sys.exit(mode.get("push_exit", code))
os.execv(REAL_GIT, [REAL_GIT, *args])
'''


class StateTests(unittest.TestCase):
    def test_hook_publishes_only_complete_records_to_cli_readers(self):
        for replacing in (False, True):
            with self.subTest(replacing=replacing), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                (root / "runs").mkdir()
                (root / "mode.json").write_text("{}")
                record = root / "runs/run-topic.json"
                previous = '{"status":"running"}'
                if replacing:
                    record.write_text(previous)
                visible = [previous] if replacing else []
                write_text = Path.write_text
                checkpoints = []

                def paused_write(path, text, *args, **kwargs):
                    if path.parent != record.parent:
                        return write_text(path, text, *args, **kwargs)
                    with path.open("w") as stream:
                        cut = len(text) // 2
                        stream.write(text[:cut])
                        stream.flush()
                        checkpoints.append(path)
                        self.assertEqual([p.read_text() for p in record.parent.glob("*.json")], visible,
                                         "partial hook record exposed to live CLI readers")
                        stream.write(text[cut:])
                    return len(text)

                with patch.dict(os.environ, {"TRAIN_FAKE": str(root), "GIT_PUSH_OPTION_COUNT": "0"}), \
                        patch("sys.stdin", io.StringIO("old " + "a" * 40 + " refs/heads/train/topic\n")), \
                        patch("sys.stdout", io.StringIO()), \
                        patch.object(subprocess, "check_output", return_value="good-source\n"), \
                        patch.object(Path, "write_text", paused_write):
                    exec(HOOK, {"__name__": "__main__"})
                self.assertEqual(len(checkpoints), 1)
                self.assertEqual(json.loads(record.read_text()), {
                    "id": "run-topic", "commit_sha": "a" * 40, "ref": "refs/heads/train/topic",
                    "assist_count": 0, "status": "passed", "options": []})
                self.assertEqual(list(record.parent.iterdir()), [record])

    def test_command_preserves_binary_output_and_sanitizes_errors(self):
        code = "import sys; sys.stdout.buffer.write(bytes([13, 10, 255]))"
        reply = API["command"](API["sys"].executable, "-c", code, text=False)
        self.assertEqual(bytes([13, 10, 255]), reply.stdout)
        self.assertEqual("\n\udcff", API["command"](API["sys"].executable, "-c", code).stdout)
        with self.assertRaises(API["TrainError"]) as refused:
            API["command"](API["sys"].executable, "-c",
                           "import sys; print('synthetic-private-address'); sys.exit(17)", text=False)
        self.assertIn("exit 17", str(refused.exception))
        self.assertNotIn("synthetic-private-address", str(refused.exception))

    def test_interrupted_replace_preserves_previous_state(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            path = root / "1.json"
            train = API["Train"](root, root, {"version": 1}, path)
            train.save()
            train.state["version"] = 2
            with patch.object(API["os"], "replace", side_effect=OSError("interrupted")):
                with self.assertRaises(OSError):
                    train.save()
            self.assertEqual({"version": 1}, json.loads(path.read_text()))


class TrainTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)
        self.root = self.directory / "repo"
        self.root.mkdir()
        self.fake = self.directory / "fake"
        (self.fake / "runs").mkdir(parents=True)
        self.mode()
        self.bin = self.directory / "bin"
        self.bin.mkdir()
        (self.bin / "oberth").write_text(OBERTH)
        (self.bin / "oberth").chmod(0o755)
        real_git = shutil.which("git")
        (self.bin / "git").write_text(GIT.replace("REAL_GIT", repr(real_git)))
        (self.bin / "git").chmod(0o755)
        self.env = {**os.environ, "PATH": str(self.bin) + os.pathsep + os.environ["PATH"],
                    "TRAIN_FAKE": str(self.fake), "GIT_CONFIG_NOSYSTEM": "1",
                    "GIT_CONFIG_GLOBAL": os.devnull}
        for folder in ("hack/train", "hack/plans", "docs/plans"):
            writable_copytree(ROOT / folder, self.root / folder)
        (self.root / "hack/tools").mkdir()
        shutil.copyfile(ROOT / "hack/tools/go_tool.py", self.root / "hack/tools/go_tool.py")
        shutil.copyfile(ROOT / ".gitattributes", self.root / ".gitattributes")
        shutil.copyfile(ROOT / ".gitignore", self.root / ".gitignore")
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "fixture")
        self.git("config", "user.email", "fixture@example.test")
        self.git("config", "commit.gpgsign", "false")
        self.git("config", "core.hooksPath", ".git/hooks")
        # A conflicting caller driver must not defeat the train's driver selection.
        self.git("config", "merge.plan-witness.driver", "false")
        self.base = self.commit("Base")
        self.remote = self.directory / "remote.git"
        self.run_command("git", "init", "-q", "--bare", str(self.remote))
        self.git("--git-dir=" + str(self.remote), "config", "receive.advertisePushOptions", "true")
        hook = self.remote / "hooks/post-receive"
        hook.write_text(HOOK)
        hook.chmod(0o755)
        self.git("remote", "add", "oberth", str(self.remote))

    def mode(self, **values):
        (self.fake / "mode.json").write_text(json.dumps(values))

    def run_command(self, *args, check=True):
        result = subprocess.run(args, cwd=self.root, env=self.env, text=True, capture_output=True)
        if check:
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        return result

    def git(self, *args, check=True):
        return self.run_command("git", *args, check=check).stdout.strip()

    def commit(self, message):
        self.git("add", ".")
        self.git("commit", "-qm", message)
        return self.git("rev-parse", "HEAD")

    def head(self, branch, path=None, content="ready\n", base=None):
        self.git("checkout", "-q", "-B", branch, base or self.base)
        target = self.root / (path or branch)
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)
        result = self.commit(branch)
        self.git("checkout", "-q", "main")
        return result

    def train(self, *args, code=0):
        result = self.run_command("bash", "hack/train/train.sh", "--main", "main", *args, check=False)
        self.assertEqual(code, result.returncode, result.stdout + result.stderr)
        return result

    def state(self, number=1):
        return json.loads((self.root / f".train/{number}.json").read_text())

    def calls(self, kind):
        path = self.fake / "calls.jsonl"
        calls = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
        return [call for call in calls if call[:len(kind)] == kind]

    def runs(self):
        return [json.loads(path.read_text()) for path in (self.fake / "runs").glob("*.json")]

    def pushes(self):
        path = self.fake / "pushes.jsonl"
        return path.read_text().splitlines() if path.exists() else []

    def assert_private_train_files(self, secret):
        directory = self.root / ".train"
        self.assertEqual(0o700, directory.stat().st_mode & 0o777)
        for path in directory.rglob("*"):
            if path.is_file():
                self.assertEqual(0o600, path.stat().st_mode & 0o777, str(path))
                self.assertNotIn(secret.encode(), path.read_bytes(), str(path))

    def test_order_and_private_checkout(self):
        first = self.head("first")
        second = self.head("second", base=first)
        third = self.head("third")
        (self.root / "untracked").write_text("leave this alone")
        self.run_command("git", "config", "core.hooksPath", ".git/hooks")
        result = self.train(second, third, first)
        state = self.state()
        self.assertEqual([third, first, second], [head["sha"] for head in state["heads"]])
        tip = state["nodes"]["1"]["tip"]
        parents = self.git("rev-list", "--first-parent", "--reverse", self.base + ".." + tip).splitlines()
        self.assertEqual([third, first, second], [self.git("rev-parse", commit + "^2") for commit in parents])
        self.assertIn("oberth promote " + tip, result.stdout)
        self.assertFalse(self.calls(["promote"]))
        self.assertFalse(self.calls(["run", "list"]))
        self.assertEqual("main", self.git("branch", "--show-current"))
        self.assertEqual("?? untracked", self.git("status", "--porcelain"))
        self.assertEqual(1, len(self.git("worktree", "list", "--porcelain").split("worktree ")) - 1)
        self.assertEqual(["oberth.run=1", "oberth.assist=0"], self.runs()[0]["options"])

    def test_serial_isolation_and_current_main(self):
        good1 = self.head("good-a")
        schema = self.head("schema", "internal/store/schema11.go")
        good2 = self.head("good-b")
        parity = self.head("parity", "docs/plans/PARITY.md",
                           (self.root / "docs/plans/PARITY.md").read_text() + "\n")
        manifest = self.head("manifest", "docs/plans/dispositions.json",
                             (self.root / "docs/plans/dispositions.json").read_text() + "\n")
        good3 = self.head("good-c")
        (self.root / "main-only").write_text("fresh main")
        base = self.commit("Advance main")
        self.train(good1, schema, good2, parity, manifest, good3)
        state = self.state()
        self.assertEqual(base, state["base"])
        self.assertEqual(6, len(state["roots"]))
        for node in state["nodes"].values():
            self.assertEqual(1, len(node["heads"]))
            self.git("merge-base", "--is-ancestor", base, node["tip"])
        for path in ("internal/store/migrations/11.sql", "charts/values.schema.json", "schema/file"):
            self.assertTrue(API["serial"](path))

    def test_adjacent_ordinary_heads_batch(self):
        heads = [self.head(name) for name in ("good-a", "good-b", "good-c")]
        self.train(*heads)
        self.assertEqual(1, len(self.state()["roots"]))
        self.assertEqual(3, len(self.state()["nodes"]["1"]["heads"]))

    def test_quoted_and_non_ascii_paths_are_serial(self):
        paths = ('schema"odd/file', 'schéma/schema file', 'schema\todd/file',
                 'schema\nodd/file', 'é space/migrations/file\n')
        heads = [self.head("quoted-" + str(i), path) for i, path in enumerate(paths)]
        ordinary = self.head("ordinary", 'ordinary"é/file')
        with patch.dict(os.environ, self.env):
            ordered = API["ordered"](self.root, self.base, [*heads, ordinary])
        self.assertEqual([True] * len(paths) + [False], [head["serial"] for head in ordered])
        self.assertEqual(len(heads) + 1, len(API["groups"](ordered)))

    def test_ancestry_error_aborts_instead_of_reordering(self):
        older = self.head("older")
        newer = self.head("newer", base=older)
        self.mode(git_error="merge-base")
        result = self.train(newer, older, "--promote", code=2)
        self.assertIn("Ancestry check failed", result.stderr)
        self.assertFalse(self.pushes())
        self.assertFalse(self.calls([]))
        self.mode()
        self.train(newer, older)
        self.assertEqual([older, newer], [head["sha"] for head in self.state()["heads"]])

    def test_digest_regenerated_and_plan_driver_used(self):
        parity = self.root / "docs/plans/PARITY.md"
        original = parity.read_text()
        def header(text, digest):
            lines = text.splitlines(keepends=True)
            index = next(i for i, line in enumerate(lines) if line.startswith("Spec input:"))
            prefix, rest = lines[index].split("SHA256 ")
            lines[index] = prefix + "SHA256 " + digest + rest[64:]
            return "".join(lines)
        side = self.head("review", "docs/plans/PARITY.md", header(original, "a" * 64))
        parity.write_text(header(original, "b" * 64))
        self.commit("Different derived header on main")
        result = self.train(side)
        tip = self.state()["nodes"]["1"]["tip"]
        manifest = self.run_command("git", "show", tip + ":docs/plans/dispositions.json").stdout
        merged = self.git("show", tip + ":docs/plans/PARITY.md")
        self.assertIn(hashlib.sha256(manifest.encode()).hexdigest(), merged)
        self.assertNotIn("a" * 64, merged)
        self.assertNotIn("b" * 64, merged)
        self.assertIn("oberth promote " + tip, result.stdout)

    def test_manifest_formatting_and_stale_digest_normalize_together(self):
        original = (self.root / "docs/plans/dispositions.json").read_text()
        head = self.head("manifest", "docs/plans/dispositions.json", original + "\n")
        self.train(head)
        tip = self.state()["nodes"]["1"]["tip"]
        manifest = self.run_command("git", "show", tip + ":docs/plans/dispositions.json").stdout
        self.assertIn(hashlib.sha256(manifest.encode()).hexdigest(),
                      self.git("show", tip + ":docs/plans/PARITY.md"))

    def bisect_case(self, bad):
        heads = [self.head(name) for name in ("good-a", "bad-1", "good-b", "bad-2" if bad == 2 else "good-c")]
        self.mode(parallel=True)
        result = self.train("--bisect", *heads, code=1)
        state = self.state()
        self.assertEqual(bad, len(state["summary"]["culprits"]))
        self.assertEqual(4 - bad, len(state["summary"]["clean"]))
        self.assertEqual(set(heads[1::2] if bad == 2 else [heads[1]]),
                         {head["sha"] for head in state["summary"]["culprits"]})
        self.assertEqual([], state["summary"]["interactions"])
        self.assertFalse((self.fake / "not-parallel").exists())
        self.assertIn("refs/heads/bad-1", result.stdout)
        self.assertIn("failed: check-0", result.stdout)
        self.assertIn("failed: check-100", result.stdout)
        clean = [node for name, node in state["nodes"].items() if "-clean-" in name]
        self.assertEqual(1, len(clean))
        self.assertEqual("passed", clean[0]["result"]["status"])
        self.assertFalse(self.calls(["promote"]))
        runs, waits, pushes = len(self.runs()), len(self.calls(["run", "wait"])), len(self.pushes())
        self.train("--resume", "1", "--bisect", code=1)
        self.assertEqual(runs, len(self.runs()))
        self.assertEqual(waits, len(self.calls(["run", "wait"])))
        self.assertEqual(pushes, len(self.pushes()))

    def test_bisect_one_culprit(self):
        self.bisect_case(1)

    def test_bisect_two_culprits(self):
        self.bisect_case(2)

    def test_interaction_does_not_accuse_individuals(self):
        heads = [self.head(name) for name in ("good-a", "good-b")]
        self.mode(interaction=True)
        result = self.train("--bisect", *heads, code=1)
        self.assertEqual([], self.state()["summary"]["culprits"])
        self.assertEqual([], self.state()["summary"]["clean"])
        self.assertEqual(1, len(self.state()["summary"]["interactions"]))
        self.assertIn("interaction unresolved:", result.stdout)

    def test_timeout_is_not_green_and_resume_does_not_push(self):
        head = self.head("good-a")
        self.mode(timeout=True)
        result = self.train(head, code=2)
        self.assertNotIn("oberth promote", result.stdout)
        self.assertNotIn("result", self.state()["nodes"]["1"])
        self.mode()
        self.train("--resume", "1")
        self.assertEqual(1, len(self.runs()))
        self.assertEqual(1, len(self.pushes()))
        self.assertEqual(2, len(self.calls(["run", "wait"])))
        self.assertEqual("passed", self.state()["nodes"]["1"]["result"]["status"])

    def test_resume_recovers_push_receipt_or_paginated_list(self):
        head = self.head("good-a")
        self.mode(timeout=True)
        self.train(head, code=2)
        for use_receipt in (True, False):
            state = self.state()
            state["nodes"]["1"].pop("run")
            state["nodes"]["1"].pop("result", None)
            (self.root / ".train/1.json").write_text(json.dumps(state))
            if not use_receipt:
                (self.root / ".train/1.push.json").unlink()
            self.mode(list_pages=True)
            self.train("--resume", "1")
            self.assertEqual(1, len(self.runs()))
            self.assertEqual(1, len(self.pushes()))
        self.assertEqual(2, len(self.calls(["run", "list"])))

    def test_missing_receipt_never_repushes(self):
        head = self.head("good-a")
        self.mode(timeout=True)
        self.train(head, code=2)
        state = self.state()
        state["nodes"]["1"].pop("run")
        (self.root / ".train/1.json").write_text(json.dumps(state))
        (self.root / ".train/1.push.json").unlink()
        for run in (self.fake / "runs").iterdir():
            run.unlink()
        result = self.train("--resume", "1", code=2)
        self.assertIn("Push outcome is uncertain", result.stderr)
        self.assertEqual([], self.runs())
        self.assertEqual(1, len(self.pushes()))

    def test_invalid_or_assisted_evidence_never_green(self):
        head = self.head("good-a")
        for mode in ("wrong_sha", "assisted", "invalid_wait", "wait_error", "cancelled"):
            with self.subTest(mode=mode):
                self.mode(**{mode: True})
                args = [head] if not (self.root / ".train/1.json").exists() else ["--resume", "1"]
                result = self.train(*args, "--bisect", "--promote", code=2)
                self.assertNotIn("oberth promote", result.stdout)
                self.assertFalse(self.calls(["promote"]))
        self.assertEqual(1, len(self.runs()))

    def test_nonzero_push_never_observes_or_promotes_on_resume(self):
        head = self.head("good-a")
        self.mode(push_exit=17)
        self.train(head, "--promote", code=2)
        self.assertEqual(1, len(self.runs()))  # Submission succeeded before Git failed.
        self.assertEqual(17, self.state()["nodes"]["1"]["push_exit"])
        receipt = json.loads((self.root / ".train/1.push.json").read_text())
        self.assertEqual({"run_ids": ["run-1"], "exit_code": 17}, receipt)
        self.assertFalse(self.calls([]))
        self.mode()
        for saved_result in (False, True):
            if saved_result:
                state = self.state()
                state["nodes"]["1"].update(run="run-1", result={**self.runs()[0], "failed_steps": []})
                (self.root / ".train/1.json").write_text(json.dumps(state))
            self.train("--resume", "1", "--promote", code=2)
        self.assertEqual(1, len(self.pushes()))
        self.assertFalse(self.calls([]))

    def test_push_receipts_are_minimal_private_and_secret_free(self):
        head = self.head("good-a")
        secret = "synthetic-train-token-8921"
        diagnostic = "https://example.invalid/repo?token=" + secret
        self.mode(diagnostic=diagnostic)
        result = self.train(head, "--promote")
        self.assertNotIn(secret, result.stdout + result.stderr)
        receipt = json.loads((self.root / ".train/1.push.json").read_text())
        self.assertEqual({"run_ids": ["run-1"], "exit_code": 0}, receipt)
        self.assertNotIn("promotion_receipt", self.state()["nodes"]["1"])
        self.assert_private_train_files(secret)
        second = self.head("good-b")
        self.git("remote", "set-url", "oberth", diagnostic)
        self.mode(push_before_error=True)
        result = self.train(second, "--promote", code=2)
        self.assertNotIn(secret, result.stdout + result.stderr)
        self.assertEqual(17, self.state(2)["nodes"]["2"]["push_exit"])
        self.assert_private_train_files(secret)
        directory = self.root / ".train"
        legacy = directory / "old.push.log"
        legacy.write_text(diagnostic)
        legacy.chmod(0o644)
        (directory / "lock").chmod(0o644)
        self.train("--resume", "2", code=2)
        result = self.train(second, "--remote", diagnostic, "--promote", code=2)
        self.assertNotIn(secret, result.stdout + result.stderr)
        self.assertEqual(2, len(self.pushes()))
        self.assertFalse(list(directory.glob("*.push.log")))
        self.assert_private_train_files(secret)
        self.assertEqual(1, len(self.calls(["promote"])))

    def test_interrupted_push_requires_a_known_successful_exit(self):
        self.mode(timeout=True)
        self.train(self.head("good-a"), code=2)
        path = self.root / ".train/1.json"
        state = self.state()
        state["nodes"]["1"].pop("push_exit")
        path.write_text(json.dumps(state))
        self.mode()
        self.train("--resume", "1")  # The private receipt survived the state-save gap.
        self.assertEqual(0, self.state()["nodes"]["1"]["push_exit"])
        for exit_code in (None, False, "0", 17):
            state = self.state()
            state["nodes"]["1"].pop("push_exit", None)
            path.write_text(json.dumps(state))
            receipt = {"run_ids": ["run-1"], "exit_code": exit_code}
            (self.root / ".train/1.push.json").write_text(json.dumps(receipt))
            self.train("--resume", "1", "--promote", code=2)
        self.assertEqual(1, len(self.pushes()))
        self.assertFalse(self.calls(["promote"]))

    def test_every_required_run_field_is_validated(self):
        head = self.head("good-a")
        cases = []
        for field in ("id", "commit_sha", "ref", "status", "assist_count"):
            cases.append({"omit_fields": [field]})
            cases.extend({"evidence_values": {field: value}} for value in (None, False, [], {}))
        cases.extend({"evidence_values": {"assist_count": value}} for value in ("", "0", 0.0, -1))
        cases.append({"omit_wait_fields": ["timed_out"]})
        cases.extend({"wait_values": {"timed_out": value}} for value in (None, 0, "", True))
        for mode in cases:
            with self.subTest(mode=mode):
                self.mode(**mode)
                args = [head] if not (self.root / ".train/1.json").exists() else ["--resume", "1"]
                self.train(*args, "--promote", code=2)
                self.assertNotIn("result", self.state()["nodes"]["1"])
                self.assertFalse(self.calls(["promote"]))
        self.mode()
        self.train("--resume", "1", "--promote")
        self.assertEqual(1, len(self.pushes()))
        self.assertEqual(1, len(self.calls(["promote"])))

    def test_step_and_saved_evidence_require_complete_identity(self):
        self.mode(evidence_command="get", omit_fields=["assist_count"])
        self.train(self.head("bad-1"), code=2)
        self.mode(evidence_command="get", evidence_values={"status": "passed"})
        self.train("--resume", "1", code=2)
        self.assertNotIn("result", self.state()["nodes"]["1"])
        self.mode()
        self.train("--resume", "1", code=1)
        state = self.state()
        state["nodes"]["1"]["result"].pop("assist_count")
        (self.root / ".train/1.json").write_text(json.dumps(state))
        self.train("--resume", "1", "--promote", code=2)
        self.assertFalse(self.calls(["promote"]))

    def test_other_git_and_cli_errors_fail_closed(self):
        head = self.head("good-a")
        for phase in ("remote", "rev-parse", "cat-file", "diff", "for-each-ref", "worktree", "train-ref", "merge", "update-ref"):
            with self.subTest(git_error=phase):
                self.mode(git_error=phase, diagnostic="https://example.invalid/?token=synthetic-git-token")
                result = self.train(head, "--promote", code=2)
                self.assertNotIn("synthetic-git-token", result.stdout + result.stderr)
                self.assertFalse(self.pushes())
                self.assertFalse(self.calls(["promote"]))
        for phase in ("run list", "run wait", "promote"):
            with self.subTest(cli_error=phase):
                self.mode(no_feedback=True, cli_error=phase)
                args = [head] if not self.runs() else ["--resume", "1"]
                self.train(*args, "--promote", code=2)
                self.assertNotIn("promoted", self.state()["nodes"]["1"])
        self.mode()
        self.train("--resume", "1", "--promote", code=2)
        self.assertEqual(1, len(self.pushes()))
        self.assertEqual(1, len(self.calls(["promote"])))
        self.mode(cli_error="run get")
        self.train(self.head("bad-1"), "--promote", code=2)
        self.assertNotIn("result", self.state(2)["nodes"]["2"])
        self.assertEqual(1, len(self.calls(["promote"])))

    def test_explicit_promotion_is_idempotent(self):
        self.train("--promote", self.head("good-a"))
        self.assertEqual(1, len(self.calls(["promote"])))
        self.train("--resume", "1", "--promote")
        self.assertEqual(1, len(self.calls(["promote"])))

    def test_identical_submission_reuses_state(self):
        head = self.head("good-a")
        self.train(head)
        self.train(head)
        self.assertEqual(1, len(self.pushes()))
        self.assertEqual(1, len(self.calls(["run", "wait"])))
        self.assertFalse((self.root / ".train/2.json").exists())

    def test_changed_remote_invalidates_saved_evidence(self):
        head = self.head("good-a")
        self.train(head)
        self.git("remote", "set-url", "--push", "oberth", str(self.directory / "elsewhere.git"))
        result = self.train("--resume", "1", "--promote", code=2)
        self.assertIn("Train remote changed", result.stderr)
        self.assertEqual(1, len(self.pushes()))
        self.assertFalse(self.calls(["promote"]))

    def test_remote_identity_preserves_exact_addresses(self):
        seen = set()
        with patch.dict(os.environ, self.env, clear=True):
            for name in ("remote.git", "remote .git", "remote.git ", "remote\r.git", "remote\n.git", "remote\r\n.git"):
                self.git("remote", "set-url", "oberth", str(self.directory / name))
                identity = API["remote_identity"](self.root, "oberth")
                self.assertNotIn(identity, seen, "distinct address bytes shared an evidence key")
                self.assertEqual(identity, API["remote_identity"](self.root, "oberth"))
                seen.add(identity)

    def test_remote_newline_change_refuses_saved_evidence(self):
        first = self.directory / "remote\r.git"
        second = self.directory / "remote\n.git"
        self.remote.rename(first)
        self.git("init", "-q", "--bare", str(second))
        self.git("remote", "set-url", "oberth", str(first))
        self.train(self.head("good-a"))
        self.git("remote", "set-url", "oberth", str(second))
        result = self.train("--resume", "1", "--promote", code=2)
        self.assertIn("Train remote changed", result.stderr)
        self.assertEqual(1, len(self.pushes()))
        self.assertFalse(self.calls(["promote"]))

    def test_old_state_has_clear_refusal_and_preserves_evidence(self):
        head = self.head("good-a")
        self.train(head)
        path = self.root / ".train/1.json"
        state = self.state()
        del state["remote_identity"]
        original = json.dumps(state)
        path.write_text(original)
        for args in (("--resume", "1", "--promote"), (head,)):
            result = self.train(*args, code=2)
            self.assertIn("Train state unsupported.", result.stderr)
            self.assertIn("Make an empty commit; submit its SHA. Keep this state.", result.stderr)
            self.assertNotIn("'remote_identity'", result.stderr)
        self.assertEqual(original, path.read_text())
        self.assertEqual(state["nodes"]["1"]["tip"], self.git("rev-parse", "refs/heads/train/1"))
        self.assertEqual(1, len(self.pushes()))
        self.assertFalse(self.calls(["promote"]))

    def test_old_state_does_not_block_different_heads(self):
        original_head = self.head("good-a")
        self.train(original_head)
        path = self.root / ".train/1.json"
        state = self.state()
        del state["remote_identity"]
        original = json.dumps(state)
        path.write_text(original)
        self.git("checkout", "-q", "good-a")
        self.git("commit", "--allow-empty", "-qm", "Fresh train binding")
        head = self.git("rev-parse", "HEAD")
        self.assertEqual(self.git("rev-parse", original_head + "^{tree}"), self.git("rev-parse", head + "^{tree}"))
        self.git("checkout", "-q", "main")
        self.train(head)
        self.assertEqual(original, path.read_text())
        self.assertEqual([head], [item["sha"] for item in self.state(2)["heads"]])
        self.assertEqual(state["nodes"]["1"]["tip"], self.git("rev-parse", "refs/heads/train/1"))
        self.assertEqual(2, len(self.pushes()))
        self.assertFalse(self.calls(["promote"]))

    def test_changed_remote_creates_new_state(self):
        head = self.head("good-a")
        self.train(head)
        self.git("remote", "set-url", "oberth", str(self.directory / "elsewhere.git"))
        # A fresh submission selects a fresh state through the existing start key.
        with patch.dict(os.environ, self.env, clear=True):
            args = API["argparse"].Namespace(heads=[head], remote="oberth", repo="", main="main")
            path, _ = API["start"](self.root, self.root / ".train", args, API["argparse"].ArgumentParser())
        self.assertEqual("2.json", path.name)

    def test_changed_commit_and_pipeline_invalidate_saved_verdict(self):
        head = self.head("good-a")
        self.train(head)
        self.git("checkout", "-q", "good-a")
        self.git("commit", "--allow-empty", "-qm", "Same tree, different commit")
        same_tree = self.git("rev-parse", "HEAD")
        self.assertEqual(self.git("rev-parse", head + "^{tree}"),
                         self.git("rev-parse", same_tree + "^{tree}"))
        self.git("checkout", "-q", "main")
        self.train(same_tree)
        pipeline = self.head("pipeline", ".oberth/build.yaml", "new pipeline\n")
        self.train(pipeline)
        self.assertEqual(3, len(self.pushes()))
        self.assertEqual(3, len(self.calls(["run", "wait"])))

    def test_red_never_promotes_even_with_approval(self):
        bad = self.head("bad-1")
        self.train("--promote", "--bisect", bad, code=1)
        self.assertFalse(self.calls(["promote"]))
        good = self.head("schema", "internal/store/schema11.go")
        self.train("--promote", good, bad, code=1)
        self.assertFalse(self.calls(["promote"]))

    def test_failed_steps_include_every_page(self):
        result = self.train(self.head("bad-1"), code=1)
        self.assertIn("failed: check-0", result.stdout)
        self.assertIn("failed: check-100", result.stdout)

    def test_changed_branch_and_unknown_promotion_stop(self):
        head = self.head("good-a")
        self.train(head)
        state = self.state()
        node = state["nodes"]["1"]
        node["promoting"] = True
        (self.root / ".train/1.json").write_text(json.dumps(state))
        self.train("--resume", "1", "--promote", code=2)
        self.assertFalse(self.calls(["promote"]))
        self.git("update-ref", "refs/heads/train/1", self.base)
        result = self.train("--resume", "1", code=2)
        self.assertIn("Train branch moved", result.stderr)

    def test_remote_branch_is_never_overwritten(self):
        head = self.head("good-a")
        self.git("--git-dir=" + str(self.remote), "fetch", str(self.root), "main:refs/heads/train/1")
        result = self.train(head, code=2)
        self.assertIn("Push failed or was interrupted", result.stderr)
        self.assertEqual(self.base, self.git("--git-dir=" + str(self.remote), "rev-parse", "train/1"))
        self.assertFalse(self.runs())

    def test_conflict_does_not_submit_and_can_resume(self):
        one = self.head("one", "shared", "one\n")
        two = self.head("two", "shared", "two\n")
        result = self.train(one, two, code=2)
        self.assertIn("git command failed", result.stderr)
        self.assertFalse(self.runs())
        self.assertEqual("main", self.git("branch", "--show-current"))
        self.assertFalse(list((self.root / ".train").glob("work-*")))
        self.train("--resume", "1", code=2)

    def test_input_bounds_and_full_shas(self):
        for args in ([], ["main"], [self.base] * 2, [f"{i:040x}" for i in range(1, 8)]):
            result = self.train(*args, code=2)
            self.assertIn("supply one to six distinct full READY commit SHAs", result.stderr)
        self.train("-bad", code=2)
        self.assertFalse(self.runs())

    def test_lock_excludes_another_client(self):
        directory = self.root / ".train"
        directory.mkdir()
        with (directory / "lock").open("a") as lock:
            API["fcntl"].flock(lock, API["fcntl"].LOCK_EX | API["fcntl"].LOCK_NB)
            result = self.train(self.base, code=2)
            self.assertIn("Another train client is active", result.stderr)


if __name__ == "__main__":
    unittest.main()
