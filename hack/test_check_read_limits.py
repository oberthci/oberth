"""Pin the release read limits with invented, deterministic measurements."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


JUDGE = Path(__file__).with_name("limit97c.py")


class ReadLimits(unittest.TestCase):
    def judge(self, read, new):
        samples = []
        for round_number in range(3):
            for who, value in (("old", 2), ("control", 2.1), ("new", new)):
                samples.append({"round": round_number, "who": who,
                                "s": {read: [value]}})
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "samples.jsonl"
            path.write_text("".join(json.dumps(row) + "\n" for row in samples))
            return subprocess.run([sys.executable, "-I", str(JUDGE), str(path)],
                                  capture_output=True, text=True, check=False)

    def test_missing_read_names_each_absent_version(self):
        for missing in ("old", "control", "new"):
            with self.subTest(missing=missing), tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / "samples.jsonl"
                path.write_text("".join(json.dumps({"round": 0, "who": who,
                    "s": {"run_logs first": [1]}}) + "\n"
                    for who in ("old", "control", "new") if who != missing))
                result = subprocess.run([sys.executable, "-I", str(JUDGE), str(path)],
                                        capture_output=True, text=True, check=False)
                self.assertNotEqual(0, result.returncode)
                self.assertIn("run_logs first", result.stdout)
                self.assertIn(missing, result.stdout)
                self.assertNotIn("Traceback", result.stderr)

    def test_ref_and_since_are_limits_for_every_cache_state(self):
        for read in ("run_list_ref", "run_list_since"):
            for phase in ("first", "after commit", "warm"):
                with self.subTest(read=read, phase=phase):
                    result = self.judge(read + " " + phase, 2.701)
                    self.assertEqual(1, result.returncode, result.stdout)
                    self.assertIn("OVER the limit: ['" + read, result.stdout)

    def test_allowance_includes_ten_percent_and_half_a_millisecond(self):
        result = self.judge("run_list_ref first", 2.699)
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn("OVER the limit: none", result.stdout)


if __name__ == "__main__":
    unittest.main()
