"""Deciding controls for the landing gate's actual test accounting."""
import importlib.util
import os
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("gate", Path(__file__).with_name("gate.py"))
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)
source_spec = importlib.util.spec_from_file_location("source", Path(__file__).with_name("source.py"))
source = importlib.util.module_from_spec(source_spec)
source_spec.loader.exec_module(source)


class LandingGateTests(unittest.TestCase):
    def test_writable_checkout_keeps_snapshot_inode_unchanged(self):
        with tempfile.TemporaryDirectory() as directory:
            snapshot, checkout = (Path(directory) / name for name in ("snapshot", "checkout"))
            snapshot.write_text("source")
            snapshot.chmod(0o555)
            os.link(snapshot, checkout)
            source.writable(checkout)
            self.assertNotEqual(snapshot.stat().st_ino, checkout.stat().st_ino)
            self.assertEqual(0o555, snapshot.stat().st_mode & 0o777)
            self.assertEqual(0o755, checkout.stat().st_mode & 0o777)
            self.assertEqual(snapshot.read_bytes(), checkout.read_bytes())
            checkout.write_text("fixed")
            self.assertEqual("source", snapshot.read_text())

    def test_partitions_cover_every_test_once(self):
        names = ["TestA", "TestAB", "ExampleThing", "FuzzSeed"]
        for family, count in (("cmd", 4), ("installer", 2), ("store", 2)):
            selected = [n for i in range(count) for n in gate.selected_for(f"{family}-{i}", names)]
            self.assertCountEqual(selected, names)
        self.assertEqual(gate.check.run_pattern([]), "^$")

    def test_actual_execution_is_required(self):
        events = [dict(Package="p", Test="TestA", Action=a) for a in ("run", "pass")]
        events += [dict(Package="p", Action="pass")]
        self.assertTrue(gate.audit_events(events, [("p", "TestA")], ["p"]))
        for bad in (events[1:], events[:-1], events + events, events + [dict(Action="fail")]):
            self.assertFalse(gate.audit_events(bad, [("p", "TestA")], ["p"]))

    def test_packages_are_exhaustive(self):
        packages = sorted({p[0] for p in gate.SPLITS.values()} | {p for ps in gate.GROUPS.values() for p in ps} | {"new/package"})
        assignments = [p for shard in ["cmd-0", "installer-0", "store-0", *gate.GROUPS, "rest"] for p in gate.packages_for(shard, packages)]
        self.assertCountEqual(assignments, packages)
        self.assertEqual(gate.packages_for("rest", packages), ["new/package"])
