"""Offline checks for the source interruption walk."""
from pathlib import Path
import runpy
import unittest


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
