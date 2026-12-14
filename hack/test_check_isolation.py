"""Exact-commit isolation evidence, using real Git and a controlled Go producer."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import test_check_rw_gate as gate_fixtures

ROOT = Path(__file__).resolve().parents[1]
HELPER = ROOT / "hack/hold_isolation.py"


class IsolationProof(unittest.TestCase):
    def setUp(self):
        self.temp = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(self.temp) / "checkout space"
        self.root.mkdir()
        self.env = dict(os.environ, GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "-q")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.test")
        (self.root / "source").write_text("base\n")
        self.commit()
        spec = importlib.util.spec_from_file_location("hold_isolation", HELPER)
        self.helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.helper)
        events = []
        for package, names in self.helper.TESTS.items():
            for name in names:
                events.extend({"Action": action, "Package": package, "Test": name}
                              for action in ("run", "pass"))
            events.append({"Action": "pass", "Package": package})
        self.events = events
        tools = Path(self.temp) / "bin"
        tools.mkdir()
        go = tools / "go"
        go.write_text(f"#!{sys.executable}\n" + '''import json, os, pathlib, sys
pathlib.Path(os.environ["CALL"]).write_text(json.dumps([sys.argv[1:], os.environ.get("GOFLAGS"), os.environ.get("OBERTH_REQUIRE_HOLD_NAMESPACES")]))
if os.environ.get("DIRTY_AFTER"):
    pathlib.Path("source").write_text("changed during run")
for event in json.loads(os.environ["EVENTS"]):
    print(json.dumps(event))
print(os.environ.get("GO_STDERR", ""), end="", file=sys.stderr)
sys.exit(int(os.environ.get("GO_EXIT", "0")))
''')
        go.chmod(0o755)
        self.env.update(PATH=str(tools) + os.pathsep + os.environ["PATH"],
                        CALL=str(Path(self.temp) / "call"), EVENTS=json.dumps(events))

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, env=self.env, text=True).strip()

    def commit(self):
        self.git("add", ".")
        self.git("commit", "-qm", "Fixture")

    def receipt(self):
        return self.root / ".git/hold-isolation" / (self.git("rev-parse", "HEAD") + ".json")

    def proof(self):
        return subprocess.run([sys.executable, "-I", str(HELPER)],
                              cwd=self.root, env=self.env, text=True, capture_output=True, timeout=15)

    def test_exact_commit_and_unfiltered_race_run(self):
        self.env.update(GOFLAGS="-run=Other -skip=Test -tags=other", OBERTH_REQUIRE_HOLD_NAMESPACES="0")
        result = self.proof()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        args, flags, required = json.loads(Path(self.env["CALL"]).read_text())
        self.assertEqual("1", required)
        self.assertEqual("-p=2 -buildvcs=false", flags)
        for flag in ("-race", "-count=1", "-json"):
            self.assertIn(flag, args)
        self.assertIn(self.git("rev-parse", "HEAD"), result.stdout)
        self.assertEqual(self.git("rev-parse", "HEAD"), json.loads(self.receipt().read_text())["head"])
        (self.root / "source").write_text("next commit\n")
        self.commit()
        self.assertFalse(self.receipt().exists())
        self.assertEqual(0, self.proof().returncode)
        self.assertEqual(self.git("rev-parse", "HEAD"), json.loads(self.receipt().read_text())["head"])

    def test_skip_missing_duplicate_and_failure_invalidate_previous_proof(self):
        for fault in ("skip", "child-skip", "missing", "duplicate", "fail", "package-missing", "exit"):
            with self.subTest(fault=fault):
                self.env["EVENTS"] = json.dumps(self.events)
                self.env["GO_EXIT"] = "0"
                self.assertEqual(0, self.proof().returncode)
                events = [dict(event) for event in self.events]
                if fault in ("skip", "fail"):
                    events[1]["Action"] = fault
                elif fault == "child-skip":
                    events.insert(1, dict(events[0], Action="skip", Test=events[0]["Test"] + "/child"))
                elif fault == "missing":
                    del events[:2]
                elif fault == "duplicate":
                    events.insert(2, events[1])
                elif fault == "package-missing":
                    events.pop()
                else:
                    self.env["GO_EXIT"] = "1"
                self.env["EVENTS"] = json.dumps(events)
                result = self.proof()
                self.assertNotEqual(0, result.returncode, result.stdout)
                self.assertIn("MISSING", result.stdout + result.stderr)
                self.assertFalse(self.receipt().exists())

    def test_build_diagnostics_do_not_replace_json_events(self):
        self.env["GO_STDERR"] = "go: downloading example.test/dependency v1.0.0\n"
        result = self.proof()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn(self.env["GO_STDERR"], result.stderr)
        self.assertEqual(self.events, json.loads(self.receipt().read_text())["events"])

    def test_dirty_source_before_or_during_run_has_no_proof(self):
        (self.root / "source").write_text("dirty")
        self.assertNotEqual(0, self.proof().returncode)
        self.assertFalse(Path(self.env["CALL"]).exists())
        self.git("checkout", "--", "source")
        self.env["DIRTY_AFTER"] = "1"
        self.assertNotEqual(0, self.proof().returncode)
        self.assertFalse(self.receipt().exists())

    def test_existing_receipt_never_substitutes_for_a_new_run(self):
        self.receipt().parent.mkdir(parents=True)
        self.receipt().write_text("old or forged evidence")
        self.env["EVENTS"] = "[]"
        self.assertNotEqual(0, self.proof().returncode)
        self.assertTrue(Path(self.env["CALL"]).exists())
        self.assertFalse(self.receipt().exists())


class IsolationGate(unittest.TestCase):
    def test_gate_requires_proof_even_for_non_go_commit(self):
        case = gate_fixtures.CoderGate()
        case.setUp()
        self.addCleanup(case.doCleanups)
        env, _ = case.fake_environment()
        # Execute the real proof helper; all other gate tools stay controlled.
        case.write("hack/hold_isolation.py", HELPER.read_text())
        case.commit("Isolation command fixture")
        python = Path(env["GOLANGCI_LINT"]).parent / "python3"
        body = python.read_text()
        body = body.replace("if any('rw_gate.py' in a for a in sys.argv)",
                            "if any('rw_gate.py' in a or 'hold_isolation.py' in a for a in sys.argv)")
        python.write_text(body)
        result = case.gate(env=env)
        self.assertNotEqual(0, result.returncode, result.stdout)
        self.assertRegex(result.stdout, r"FAIL isolation [0-9]+s")
        self.assertIn("isolation: MISSING", result.stdout)
        self.assertTrue(result.stdout.endswith("RESULT: FAIL\n"))
        self.assertIn("PASS attribution", result.stdout)
        preview = case.gate("--dry-run", env=env)
        self.assertIn("hack/hold_isolation.py", preview.stdout)


if __name__ == "__main__":
    unittest.main()
