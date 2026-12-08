"""Deciding controls for the landing gate's actual test accounting."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("gate", Path(__file__).with_name("gate.py"))
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)


class LandingGateTests(unittest.TestCase):
    def test_partitions_cover_every_test_once(self):
        names = ["TestA", "TestAB", "ExampleThing", "FuzzSeed"]
        for family, count in (("cmd", 4), ("installer", 2)):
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
        assignments = [p for shard in ["cmd-0", "installer-0", *gate.GROUPS, "rest"] for p in gate.packages_for(shard, packages)]
        self.assertCountEqual(assignments, packages)
        self.assertEqual(gate.packages_for("rest", packages), ["new/package"])
