"""The required store gate must execute its deciding test, without skips."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class StoreCheck(unittest.TestCase):
    def run_gate(self, *, bao=True, result="pass", target="store-check"):
        root = Path(__file__).resolve().parents[2]
        pins = dict(line.split("=", 1) for line in (root / "hack/gate-pins").read_text().splitlines())
        with tempfile.TemporaryDirectory(dir=os.environ.get("GOTMPDIR")) as tmp:
            binary = Path(tmp)
            for name in ("bash", "dirname", "env", "mkdir", "mktemp", "cat", "find"):
                (binary / name).symlink_to(shutil.which(name))
            bodies = {
                "python3": 'case "$*" in *--race-flags) printf "%s\\n" "$GOFLAGS" ;; esac\n',
                "linter": 'echo ' + pins["LINT_VERSION"].removeprefix("v") + '\n',
                "go": 'if [ "$*" = "env GOVERSION" ]; then echo go' + pins["GO_VERSION"] + '; exit; fi\n'
                      'printf "GOFLAGS=%s\\n" "$GOFLAGS"\n'
                      'case "$*" in *TestComposedStoreRefusesConditionedPathFromBranchPod*) ;; *) exit 23 ;; esac\n',
            }
            if bao:
                bodies["bao"] = "exit 0\n"
            bodies["go"] += {
                "pass": "printf '%s\\n' '--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (1.00s)'\n",
                "zero": "printf '%s\\n' 'testing: warning: no tests to run' 'PASS'\n",
                "skip": "printf '%s\\n' '--- SKIP: TestComposedStoreRefusesConditionedPathFromBranchPod (0.00s)' 'PASS'\n",
                "fail": "exit 19\n",
            }[result]
            for name, body in bodies.items():
                path = binary / name
                path.write_text("#!/bin/sh\n" + body)
                path.chmod(0o700)
            return subprocess.run([shutil.which("make"), target], cwd=root,
                                  env=dict(os.environ, PATH=str(binary), GOTMPDIR=tmp,
                                           GOLANGCI_LINT=str(binary / "linter")),
                                  text=True, capture_output=True, timeout=30)

    def test_store_check_passes_tag_through_fixture_rebuild(self):
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn("GOFLAGS=", result.stdout)
        self.assertIn("-tags=store_integration", result.stdout)

    def test_store_check_requires_local_store(self):
        result = self.run_gate(bao=False)
        self.assertNotEqual(0, result.returncode)
        self.assertIn("store-check requires bao on PATH", result.stderr)

    def test_store_check_rejects_zero_skipped_and_failed_tests(self):
        for mode in ("zero", "skip", "fail"):
            with self.subTest(mode=mode):
                result = self.run_gate(result=mode)
                self.assertNotEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertIn("store-check did not pass" if mode != "fail" else "FAIL (19)", result.stderr)

    def test_make_check_requires_store_before_whole_suite(self):
        result = self.run_gate(bao=False, target="check")
        self.assertNotEqual(0, result.returncode)
        self.assertIn("store-check requires bao on PATH", result.stderr)
        self.assertNotIn("GOFLAGS=", result.stdout)
