"""Previous-release programs fail closed and share the pinned-tool entry point."""
import hashlib
import json
import os
import shutil
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
TOOLS = runpy.run_path(str(ROOT / "hack/tools/go_tool.py"))


class PreviousClientVersionTests(unittest.TestCase):
    def test_pin_tracks_previous_plugin_patch(self):
        version = json.loads((ROOT / "agent/.claude-plugin/plugin.json").read_text())["version"]
        major, minor, patch_version = map(int, version.split("."))
        self.assertGreater(patch_version, 0, "Plugin version must have a previous patch release.")
        previous = f"v{major}.{minor}.{patch_version - 1}"
        pin = json.loads((ROOT / ".oberth/pins/previous-client.json").read_text())
        self.assertEqual(pin["version"], previous,
                         f"Previous client must precede plugin {version}; with RELEASE_TOOL and verified RELEASE_DIR set, "
                         f"run VERSION={previous} bash hack/release.sh pin-previous-client and commit the pin.")


class PreviousClientTests(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory()
        self.addCleanup(self.scratch.cleanup)
        self.root = Path(self.scratch.name)
        (self.root / ".oberth/pins").mkdir(parents=True)
        (self.root / "internal/workflowpolicy").mkdir(parents=True)
        (self.root / "internal/workflowpolicy/release-version.pattern").write_bytes(
            (ROOT / "internal/workflowpolicy/release-version.pattern").read_bytes())
        (self.root / "internal/releaseverify").mkdir()
        shutil.copyfile(ROOT / "internal/releaseverify/origin.go", self.root / "internal/releaseverify/origin.go")
        self.body = b"invented previous client bytes"
        self.digest = hashlib.sha256(self.body).hexdigest()
        self.pin = {"version": "v1.2.3", "sha256": {"linux-amd64": self.digest}}
        self.pinfile = self.root / ".oberth/pins/previous-client.json"
        self.pinfile.write_text(json.dumps(self.pin))
        self.fetch = TOOLS["previous_client"]
        self.globals = self.fetch.__globals__

    def download(self, argv, **kwargs):
        self.assertIn("--proto-redir", argv)
        self.assertNotIn("--retry", argv)
        self.assertEqual(argv[-1], "https://github.com/oberthci/oberth/releases/download/v1.2.3/oberth-linux-amd64")
        Path(argv[argv.index("--output") + 1]).write_bytes(self.body)
        return subprocess.CompletedProcess(argv, 0)

    def fetch_client(self, download):
        with patch.dict(self.globals, run=download), patch("platform.system", return_value="Linux"), patch("platform.machine", return_value="x86_64"):
            return self.fetch(self.root, self.root / "cache")

    def test_download_and_cached_bytes_are_verified(self):
        program = self.fetch_client(self.download)
        self.assertEqual(program.read_bytes(), self.body)
        self.assertEqual(program.stat().st_mode & 0o777, 0o555)
        def offline(*args, **kwargs):
            self.fail("verified cache used the network")
        self.assertEqual(self.fetch_client(offline), program)
        program.chmod(0o600)
        program.write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "checksum"):
            self.fetch_client(offline)

    def test_bad_download_never_becomes_a_program(self):
        self.pin["sha256"]["linux-amd64"] = "0" * 64
        self.pinfile.write_text(json.dumps(self.pin))
        with self.assertRaisesRegex(ValueError, "checksum"):
            self.fetch_client(self.download)
        self.assertEqual(list((self.root / "cache").rglob("oberth")), [])

    def test_missing_program_is_failure(self):
        def unavailable(argv, **kwargs):
            raise subprocess.CalledProcessError(22, argv)
        with self.assertRaisesRegex(RuntimeError, "Previous client download failed.*22"):
            self.fetch_client(unavailable)
        self.assertEqual(list((self.root / "cache").iterdir()), [])

    def test_unresponsive_host_has_a_deadline_and_diagnostic(self):
        def timeout(argv, **kwargs):
            self.assertEqual(argv[argv.index("--max-time") + 1], "120")
            self.assertNotIn("--retry", argv)
            raise subprocess.CalledProcessError(28, argv, stderr=b"curl: (28) Timeout was reached")
        with self.assertRaisesRegex(RuntimeError, "Previous client download failed.*Timeout was reached"):
            self.fetch_client(timeout)
        self.assertEqual(list((self.root / "cache").iterdir()), [])

    def test_pin_update_reads_all_release_targets_and_refuses_partial_input(self):
        sums = self.root / "SHA256SUMS"
        targets = ("darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64")
        sums.write_text("".join(self.digest + "  oberth-" + target + "\n" for target in targets))
        TOOLS["pin_previous_client"](self.root, "v1.2.4", sums)
        expected = {"version": "v1.2.4", "sha256": dict.fromkeys(targets, self.digest)}
        self.assertEqual(json.loads(self.pinfile.read_text()), expected)
        sums.write_text(self.digest + "  oberth-linux-amd64\n")
        with self.assertRaises(ValueError):
            TOOLS["pin_previous_client"](self.root, "v1.2.5", sums)
        self.assertEqual(json.loads(self.pinfile.read_text()), expected)
        with self.assertRaises(ValueError):
            TOOLS["pin_previous_client"](self.root, "../other", sums)

    def test_release_update_requires_signature_before_writing_pin(self):
        (self.root / "hack/tools").mkdir(parents=True)
        shutil.copyfile(ROOT / "hack/tools/go_tool.py", self.root / "hack/tools/go_tool.py")
        shutil.copyfile(ROOT / "hack/release.sh", self.root / "hack/release.sh")
        targets = ("darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64")
        (self.root / "SHA256SUMS").write_text("".join(self.digest + "  oberth-" + target + "\n" for target in targets))
        tool = self.root / "tool"
        tool.write_text('#!/bin/sh\n[ "$1" = signature ] && [ "$2" = --dir ] && [ "$3" = "$RELEASE_DIR" ]\n')
        tool.chmod(0o700)
        env = {"PATH": os.environ["PATH"], "VERSION": "v1.2.4", "RELEASE_DIR": str(self.root), "RELEASE_TOOL": str(tool)}
        result = subprocess.run(["bash", str(self.root / "hack/release.sh"), "pin-previous-client"], env=env, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        expected = self.pinfile.read_bytes()
        env.update(VERSION="v1.2.5", RELEASE_TOOL="/usr/bin/false")
        result = subprocess.run(["bash", str(self.root / "hack/release.sh"), "pin-previous-client"], env=env, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.pinfile.read_bytes(), expected)


if __name__ == "__main__":
    unittest.main()
