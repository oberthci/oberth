"""Check-lifetime product sharing and persistent analysis cache probes."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import check_go
import unittest

import test_check


class CheckSpeed(unittest.TestCase):
    fixture = test_check.CheckFlow.fixture

    def test_product_is_fresh_and_shared_with_command_consumers(self):
        directory, env = self.fixture()
        env["OBERTH_CLI"] = "/caller/stale-cli"
        result = subprocess.run(["bash", "hack/check.sh", "check"], cwd=directory,
                                env=env, text=True, capture_output=True, timeout=30)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        events = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
        builds = [e for e in events if e["stage"] == "product"]
        self.assertEqual(1, len(builds))
        product = builds[0]["OBERTH_CLI"]
        self.assertNotEqual(env["OBERTH_CLI"], product)
        for event in events:
            if event["stage"] in ("store", "go", "python"):
                self.assertEqual(product, event["OBERTH_CLI"])
        self.assertFalse(Path(product).exists(), "product survived check cleanup")

    def test_lint_cache_survives_worktrees_and_tracks_tool_versions(self):
        directory, env = self.fixture()
        env.pop("GOLANGCI_LINT_CACHE", None)
        env["CHECK_CACHE_DIR"] = str(directory / "trusted-cache")
        def lint():
            result = subprocess.run(["bash", "hack/check.sh", "lint"], cwd=directory,
                                    env=env, text=True, capture_output=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
            return Path(json.loads((directory / "events").read_text().splitlines()[-1])["GOLANGCI_LINT_CACHE"])
        first = lint()
        marker = first / "warm"
        marker.touch()
        self.assertEqual(first, lint())
        self.assertTrue(marker.exists())
        cache_root = env["CHECK_CACHE_DIR"]
        directory, env = self.fixture()
        env.pop("GOLANGCI_LINT_CACHE", None)
        env["CHECK_CACHE_DIR"] = cache_root
        self.assertEqual(first, lint(), "trusted worktrees did not share the analysis cache")
        self.assertTrue(marker.exists())
        env["PROBE_GO_VERSION"] = "go1.27.0"
        newer_go = lint()
        self.assertNotEqual(first, newer_go)
        env["PROBE_LINT_VERSION"] = "2.9.0"
        (directory / "hack/lint-version").write_text("v2.9.0\n")
        self.assertNotEqual(newer_go, lint())
        env["GOLANGCI_LINT_CACHE"] = str(directory / "caller-cache")
        self.assertEqual(Path(env["GOLANGCI_LINT_CACHE"]), lint())

    def test_capture_keeps_build_diagnostics_out_of_structured_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            runner = check_go.Runner(root)
            program = 'import sys, json; print("build warning", file=sys.stderr); print(json.dumps({"binary": "fixture"}))'
            status, _, raw = runner.run("compile", [sys.executable, "-I", "-c", program], os.environ, capture=True)
            self.assertEqual(0, status)
            self.assertEqual({"binary": "fixture"}, json.loads(raw))
            self.assertIn("build warning", (root / "compile.log").read_text())
            self.assertEqual("build warning\n", (root / "compile.stderr.log").read_text())
