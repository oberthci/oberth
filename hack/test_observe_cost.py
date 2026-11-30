import copy
from pathlib import Path
import runpy
import unittest


COMPARE = runpy.run_path(str(Path(__file__).with_name("observe_cost.py")))["compare"]


class ReceiptCostGate(unittest.TestCase):
    def setUp(self):
        self.records = [{"source": source, "repeat": repeat, "total": total, "matching": matching,
                         "p95_read_ms": 1.0, "p95_write_ms": 1.0}
                        for repeat in range(1, 4) for source in ("S1", "S2")
                        for total, matching in ((30, 10), (30, 30), (100, 10), (100, 100))]

    def test_each_cell_enforces_ten_percent(self):
        for metric in ("read", "write"):
            records = copy.deepcopy(self.records)
            for row in records:
                if row["source"] == "S2" and (row["total"], row["matching"]) == (100, 10):
                    row[f"p95_{metric}_ms"] = 1.101
            self.assertEqual(COMPARE(records, 3)["failures"], [f"100/10/{metric}"])
        self.assertEqual(COMPARE(self.records, 3)["failures"], [])

    def test_absolute_ceiling_cannot_hide_in_median(self):
        self.records[0]["p95_read_ms"] = 100
        self.assertIn("30/10/read", COMPARE(self.records, 3)["failures"])

    def test_missing_repetition_refuses(self):
        with self.assertRaises(ValueError):
            COMPARE(self.records[:-1], 3)
