"""Exercise the client with real disposable repositories and a recording CLI."""
import hashlib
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
    (root / "runs" / (record["id"] + ".json")).write_text(json.dumps(record))
    if mode.get("parallel") and name.endswith(("-L", "-R")):
        peer = name[:-1] + ("R" if name.endswith("L") else "L")
        deadline = time.monotonic() + 8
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
    print("promotion accepted")
    sys.exit(0)
if args[:2] == ["run", "list"]:
    runs = [json.loads(path.read_text()) for path in (root / "runs").glob("*.json")]
    runs = [run for run in runs if run["ref"] == args[args.index("--ref") + 1]]
    if mode.get("list_pages") and "--before" not in args:
        print(json.dumps({"runs": [], "next_cursor": "older"}))
    else:
        print(json.dumps({"runs": runs}))
    sys.exit(0)
record = json.loads((root / "runs" / (args[2] + ".json")).read_text())
if mode.get("wrong_sha"):
    record["commit_sha"] = "0" * 40
if mode.get("assisted"):
    record["assist_count"] = 1
if args[1] == "wait":
    if mode.get("timeout"):
        record["status"] = "running"
    if mode.get("cancelled"):
        record["status"] = "cancelled"
    if mode.get("invalid_wait"):
        print("permission refused")
        sys.exit(1)
    print(json.dumps({"run": record, "timed_out": bool(mode.get("timeout"))}))
    sys.exit(1 if record["status"] in ("failed", "cancelled") or mode.get("wait_error") else 0)
offset = int(args[args.index("--step-offset") + 1])
record["steps"] = [{"status": "failed", "name": "check-" + str(offset),
                    "plan_path": str(offset), "display_reason": "test failed"}]
if offset == 0:
    record["next_step_offset"] = 100
print(json.dumps(record))
'''


class StateTests(unittest.TestCase):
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
        (self.bin / "git").write_text(
            "#!/usr/bin/env python3\nimport json, os, pathlib, sys\n"
            "if len(sys.argv) > 1 and sys.argv[1] == 'push':\n"
            "    fd = os.open(pathlib.Path(os.environ['TRAIN_FAKE']) / 'pushes.jsonl', "
            "os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)\n"
            "    os.write(fd, (json.dumps(sys.argv[1:]) + '\\n').encode())\n"
            "    os.close(fd)\n"
            f"os.execv({real_git!r}, [{real_git!r}, *sys.argv[1:]])\n")
        (self.bin / "git").chmod(0o755)
        self.env = {**os.environ, "PATH": str(self.bin) + os.pathsep + os.environ["PATH"],
                    "TRAIN_FAKE": str(self.fake), "GIT_CONFIG_NOSYSTEM": "1",
                    "GIT_CONFIG_GLOBAL": os.devnull}
        for folder in ("hack/train", "hack/plans", "docs/plans"):
            shutil.copytree(ROOT / folder, self.root / folder)
        (self.root / "hack/tools").mkdir()
        shutil.copyfile(ROOT / "hack/tools/go_tool.py", self.root / "hack/tools/go_tool.py")
        shutil.copyfile(ROOT / ".gitattributes", self.root / ".gitattributes")
        shutil.copyfile(ROOT / ".gitignore", self.root / ".gitignore")
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "dima")
        self.git("config", "user.email", "yellowmegaman@gmail.com")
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

    def state(self):
        return json.loads((self.root / ".train/1.json").read_text())

    def calls(self, kind):
        path = self.fake / "calls.jsonl"
        calls = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
        return [call for call in calls if call[:len(kind)] == kind]

    def runs(self):
        return [json.loads(path.read_text()) for path in (self.fake / "runs").glob("*.json")]

    def pushes(self):
        path = self.fake / "pushes.jsonl"
        return path.read_text().splitlines() if path.exists() else []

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
        for use_log in (True, False):
            state = self.state()
            state["nodes"]["1"].pop("run")
            state["nodes"]["1"].pop("result", None)
            (self.root / ".train/1.json").write_text(json.dumps(state))
            if not use_log:
                (self.root / ".train/1.push.log").unlink()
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
        (self.root / ".train/1.push.log").unlink()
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
        self.assertIn("Push outcome is uncertain", result.stderr)
        self.assertEqual(self.base, self.git("--git-dir=" + str(self.remote), "rev-parse", "train/1"))
        self.assertFalse(self.runs())

    def test_conflict_does_not_submit_and_can_resume(self):
        one = self.head("one", "shared", "one\n")
        two = self.head("two", "shared", "two\n")
        result = self.train(one, two, code=2)
        self.assertIn("CONFLICT", result.stderr)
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
