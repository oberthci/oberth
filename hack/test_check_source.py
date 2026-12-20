"""CI Python fixtures must work without changing their source checkout."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class ReadOnlySourceTests(unittest.TestCase):
    def test_plan_suite_and_mutating_fixtures_from_read_only_source(self):
        with tempfile.TemporaryDirectory() as temporary:
            checkout = Path(temporary) / "source"
            checkout.mkdir()
            files = subprocess.check_output(["git", "ls-files", "-z"], cwd=ROOT, text=True).split("\0")[:-1]
            for name in files:
                source, target = ROOT / name, checkout / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(source, target)
                target.chmod(source.stat().st_mode & ~0o222)
            directories = [checkout, *(path for path in checkout.rglob("*") if path.is_dir())]
            try:
                for path in directories:
                    path.chmod(0o555)
                # Refuse a host that can bypass the permission guard (for example root).
                with self.assertRaises(PermissionError):
                    (checkout / "write-probe").write_text("must fail")
                # CI runs the complete plans suite only here (plan_tests in hack/check.sh).
                suites = (
                    ("plans", "hack/plans", "test_*.py", ()),
                    ("train", "hack/train", "test_train.py", ("test_digest_regenerated_and_plan_driver_used",
                                               "test_manifest_formatting_and_stale_digest_normalize_together")),
                    ("guards", "hack/guards", "test_run.py", ("test_policy_error",)),
                    ("gate", "hack", "test_gate.py", ("test_fixture_edits_its_copies_of_a_read_only_checkout",)),
                )
                for suite, directory, pattern, selected in suites:
                    with self.subTest(suite=suite):
                        result = subprocess.run(
                            [sys.executable, "-I", "-B", "-m", "unittest", "discover", "-s", directory, "-p", pattern,
                             *(arg for name in selected for arg in ("-k", name))],
                            cwd=checkout, env={**os.environ, "TMPDIR": temporary},
                            text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
                        self.assertEqual(0, result.returncode, result.stdout)
                        summary = next(line for line in result.stdout.splitlines() if line.startswith("Ran "))
                        self.assertGreater(int(summary.split()[1]), 0, result.stdout)
                        print(f"read-only {suite}: {summary}", flush=True)
            finally:
                for path in directories:
                    path.chmod(0o755)


if __name__ == "__main__":
    unittest.main()
