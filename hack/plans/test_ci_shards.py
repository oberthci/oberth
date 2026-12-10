"""Own-CI package placements require review when Go inventory changes."""
import importlib.util
import os
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ci_plan", ROOT / "hack/check_go.py")
CI = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CI)


class CIInventoryTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.packages = subprocess.check_output(
            ["go", "list", "-mod=readonly", "./..."], cwd=ROOT,
            env={**os.environ, "GOWORK": "off"}, text=True, timeout=60).splitlines()

    def test_repository_packages_have_reviewed_placements(self):
        plan = CI.ci_package_plan(self.packages)
        ordinary = [p for selected, count, _ in plan.values() if count == 1 for p in selected]
        self.assertEqual(len(ordinary), len(set(ordinary)), "ordinary packages must belong to one Pod")

    def test_new_and_removed_packages_require_a_plan_update(self):
        for change, packages in (("added", self.packages + ["github.com/oberthci/oberth/internal/unreviewed"]), ("removed", self.packages[1:])):
            with self.subTest(change=change), self.assertRaisesRegex(ValueError, "CI package inventory drift"):
                CI.ci_package_plan(packages)
