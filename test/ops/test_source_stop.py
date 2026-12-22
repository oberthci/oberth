"""Offline checks for the source interruption walk."""
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


class SourceStopTest(unittest.TestCase):
    def test_only_the_plugin_init_downloads_source(self):
        running = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))["running_download"]
        standard = {"name": "init", "state": {"running": {}}}
        plugin = {"name": "init-artifact-oberth", "state": {"waiting": {}}}
        pod = {"status": {"initContainerStatuses": [standard, plugin]}}
        self.assertFalse(running(pod))
        standard["state"] = {"terminated": {"exitCode": 0}}
        plugin["state"] = {"running": {}}
        self.assertTrue(running(pod))
        plugin["state"] = {"terminated": {"exitCode": 0}}
        self.assertFalse(running(pod))

    def test_push_fixture_and_commit_check(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        with tempfile.TemporaryDirectory() as directory, patch("os.urandom", return_value=b"data"):
            root = Path(directory) / "fixture"
            stop["prepare"](root, "example.invalid/python@sha256:" + "a" * 64)
            spec = json.loads((root / ".oberth/build.yaml").read_text())["spec"]
            template, = spec["templates"]
            source, = template["inputs"]["artifacts"]
            self.assertEqual(source["mode"], 0o755)
            self.assertNotIn("oberth-sha", json.dumps(spec))
        sha = "b" * 40
        marker = "source-stop: exact tree " + sha
        stop["check_tree"](marker + "\n", sha)
        for wrong in ("c" * 40, sha[:-1], ""):
            with self.assertRaises(stop["Failure"]):
                stop["check_tree"](marker, wrong)
