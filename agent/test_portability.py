"""Run the contracts with an unrelated HOME and checkout path."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

from test_guidance import docs_guard


class PortabilityContract(unittest.TestCase):
    def test_unrelated_home_and_checkout_path(self):
        source = Path(__file__).resolve().parent.parent
        with tempfile.TemporaryDirectory(prefix="portable checkout ") as directory:
            root = Path(directory)
            checkout, home, scratch = (root / name for name in ("checkout space", "empty home", "scratch space"))
            home.mkdir()
            scratch.mkdir()
            for name in ("agent", "internal", "pkg", "docs", "hack/train", "cmd/oberth"):
                shutil.copytree(source / name, checkout / name, ignore=shutil.ignore_patterns("__pycache__"))
            for name in ("AGENTS.md", "README.md", "charts/oberth/values.yaml", "hack/test_docs.py",
                         "hack/release-origin.py", "go.mod", "go.sum"):
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(source / name, destination)
            # Reuse build inputs while keeping HOME unrelated to the checkout.
            caches = json.loads(docs_guard.run(["go", "env", "-json", "GOCACHE", "GOMODCACHE"]))
            env = dict(os.environ, HOME=str(home), TMPDIR=str(scratch), PYTHONDONTWRITEBYTECODE="1",
                       **caches)
            if not env.get("OBERTH_CLI"):
                executable = str(scratch / "oberth")
                docs_guard.run(["go", "build", "-p=1", "-o", executable, "./cmd/oberth"])
                env["OBERTH_CLI"] = executable
            groups = (("test_fetch", "test_fetch_install"), ("test_guidance", "test_evidence_guard"))
            with ThreadPoolExecutor(max_workers=2) as pool:
                results = [pool.submit(subprocess.run, [sys.executable, "-m", "unittest", *modules],
                                       cwd=checkout / "agent", env=env, capture_output=True,
                                       timeout=180, check=False) for modules in groups]
                for modules, result in zip(groups, results):
                    with self.subTest(modules=modules):
                        completed = result.result()
                        self.assertEqual(completed.returncode, 0,
                                         completed.stdout.decode() + completed.stderr.decode())
            self.assertFalse((home / "work").exists())


class PortabilityRunner(unittest.TestCase):
    def test_independent_suites_share_checkout_and_cli(self):
        ready = threading.Barrier(2)
        calls = []
        groups = {("test_fetch", "test_fetch_install"), ("test_guidance", "test_evidence_guard")}

        def run(args, **kwargs):
            self.assertIn(tuple(args[3:]), groups)
            calls.append((tuple(args[3:]), kwargs))
            # Both subprocess calls must be live before either returns. This is
            # an event rendezvous; the timeout only bounds a broken runner.
            ready.wait(timeout=10)
            return subprocess.CompletedProcess(args, 0, b"", b"")

        cli = str(Path(__file__).resolve())
        with patch.dict(os.environ, OBERTH_CLI=cli), patch.object(docs_guard, "run", return_value="{}"), \
                patch.object(subprocess, "run", side_effect=run):
            PortabilityContract("test_unrelated_home_and_checkout_path").debug()
        self.assertEqual({modules for modules, _ in calls}, groups)
        self.assertEqual(len(calls), 2)
        first, second = (kwargs for _, kwargs in calls)
        self.assertEqual(first["cwd"], second["cwd"])
        self.assertEqual(first["env"], second["env"])
        self.assertEqual(first["env"]["OBERTH_CLI"], cli)
        self.assertNotEqual(Path(first["env"]["HOME"]), Path.home())


if __name__ == "__main__":
    unittest.main()
