"""Offline checks for the source interruption walk."""
import json
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch


class SourceStopTest(unittest.TestCase):
    def test_containerd_tools_and_pause_cleanup(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        paused = stop["paused_source"]
        invoke = paused.__wrapped__.__globals__
        pod = {"status": {"initContainerStatuses": [{"name": "init-artifact-oberth",
               "state": {"running": {}}, "containerID": "containerd://fixture"}]}}
        for fallback in (False, True):
            for fail_inside in (False, True):
                with self.subTest(fallback=fallback, fail_inside=fail_inside):
                    calls = []
                    def command(argv):
                        calls.append(argv)
                        if fallback and "k3s" in argv:
                            raise subprocess.CalledProcessError(3, argv, stderr="No help topic for 'ctr'")
                        return ""
                    evidence = {}
                    with patch.dict(invoke, command=command):
                        try:
                            with paused(["docker"], "fixture-node", pod, evidence):
                                if fail_inside:
                                    raise RuntimeError("fixture failure")
                        except RuntimeError:
                            self.assertTrue(fail_inside)
                    runtime = ["ctr"] if fallback else ["k3s", "ctr"]
                    task = ["docker", "exec", "fixture-node", *runtime, "-n", "k8s.io", "tasks"]
                    self.assertIn([*task, "pause", "fixture"], calls)
                    self.assertEqual(calls[-1], [*task, "resume", "fixture"])
                    self.assertIn("source_task_resumed_at", evidence)

    def test_failed_pause_does_not_resume(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        paused = stop["paused_source"]
        pod = {"status": {"initContainerStatuses": [{"name": "init-artifact-oberth",
               "state": {"running": {}}, "containerID": "containerd://fixture"}]}}
        calls = []
        def command(argv):
            calls.append(argv)
            if "pause" in argv:
                raise subprocess.CalledProcessError(1, argv)
            return ""
        with patch.dict(paused.__wrapped__.__globals__, command=command):
            with self.assertRaises(subprocess.CalledProcessError):
                with paused(["docker"], "fixture-node", pod, {}):
                    self.fail("failed pause entered the stop walk")
        self.assertFalse(any("resume" in argv for argv in calls))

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
