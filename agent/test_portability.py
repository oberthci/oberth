"""Run the contracts with an unrelated HOME and checkout path."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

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
            result = subprocess.run([sys.executable, "-m", "unittest", "test_fetch", "test_fetch_install", "test_guidance", "test_evidence_guard"], cwd=checkout / "agent", env=env, capture_output=True, timeout=180, check=False)
            self.assertEqual(result.returncode, 0, result.stdout.decode() + result.stderr.decode())
            self.assertFalse((home / "work").exists())


if __name__ == "__main__":
    unittest.main()
