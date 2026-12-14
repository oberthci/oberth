"""The real shell entry points must enforce the shared Go completion limit."""
import json
import subprocess
import sys
import unittest

import test_check
from test_check import PROBE


GO_EVENTS = '''import json, os, pathlib, sys
if "test" in sys.argv and "-json" in sys.argv:
    seconds = int(os.environ["PROBE_SECONDS"])
    store = any("TestComposedStoreRefusesConditionedPathFromBranchPod" in arg for arg in sys.argv)
    name = "TestComposedStoreRefusesConditionedPathFromBranchPod" if store else "TestOrdering"
    record = dict(Package="probe", Test=name, Action="run", Time="2026-01-01T00:00:00Z")
    print(json.dumps(record))
    record.update(Action="pass", Elapsed=seconds, Time=f"2026-01-01T00:{seconds // 60:02d}:{seconds % 60:02d}Z")
    if not os.environ.get("PROBE_MISSING_PASS"):
        record["Output"] = f"--- PASS: {name} ({seconds}.00s)\\n"
    print(json.dumps(record))
    pathlib.Path(os.environ["PROBE_ROOT"], "test-cli").write_text(json.dumps(os.environ.get("OBERTH_CLI")))
    raise SystemExit(0)
'''


class DurationEntrypoints(unittest.TestCase):
    def fixture(self):
        fixture = test_check.CheckFlow()
        self.addCleanup(fixture.doCleanups)
        directory, env = fixture.fixture(p="1")
        for name in ("go", "python", "ui"):
            (directory / name).touch()
        (directory / "bin/go").write_text("#!" + sys.executable + "\n" + GO_EVENTS + PROBE)
        delegate = '''import os, sys
if "hack/check_go.py" in sys.argv and sys.argv[-1] in ("ordering", "store-check"):
    os.execv(sys.executable, [sys.executable, *sys.argv[1:]])
'''
        (directory / "bin/python3").write_text("#!" + sys.executable + "\n" + delegate + PROBE)
        (directory / "test-cli").write_text("null")
        env.pop("OBERTH_CLI", None)
        return directory, env

    def test_ordering_and_store_entrypoints_fail_over_limit(self):
        for args in (("ci-shard", "ordering"), ("ci-shard", "workflow-0"), ("store-check",)):
            for seconds in (120, 121):
                with self.subTest(args=args, seconds=seconds):
                    directory, env = self.fixture()
                    env["PROBE_SECONDS"] = str(seconds)
                    result = subprocess.run(["bash", "hack/check.sh", *args], cwd=directory, env=env,
                                            capture_output=True, text=True, timeout=30)
                    self.assertEqual(int(seconds > 120), result.returncode, result.stdout + result.stderr)
                    lines = [line for line in result.stdout.splitlines() if line.startswith("test limit:")]
                    self.assertEqual(int(seconds > 120), len(lines), result.stdout)
                    if lines:
                        name = "TestComposedStoreRefusesConditionedPathFromBranchPod" if args == ("store-check",) else "TestOrdering"
                        self.assertIn(name + " 121s > 120s", lines[0])

    def test_standalone_store_preserves_cli_and_requires_named_pass(self):
        for cli, missing in ((None, False), ("/fixture/oberth", False), (None, True)):
            with self.subTest(cli=cli, missing=missing):
                directory, env = self.fixture()
                env["PROBE_SECONDS"] = "1"
                if cli is not None:
                    env["OBERTH_CLI"] = cli
                if missing:
                    env["PROBE_MISSING_PASS"] = "1"
                result = subprocess.run(["bash", "hack/check.sh", "store-check"], cwd=directory, env=env,
                                        capture_output=True, text=True, timeout=30)
                self.assertEqual(int(missing), result.returncode, result.stdout + result.stderr)
                self.assertEqual(cli, json.loads((directory / "test-cli").read_text()))
                self.assertFalse(list(directory.glob("check.*")), "standalone scratch survived")
