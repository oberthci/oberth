"""Exercise the opt-in recipe without a cluster; the real cluster proof is separate."""
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("upgrade_holds", Path(__file__).with_name("upgrade-holds.py"))
PROOF = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(PROOF)


class UpgradeHoldsRecipeTest(unittest.TestCase):
    def test_recipe_uses_cli_forms_and_repairs_unclaimed_first(self):
        self.recipe(10)

    def test_deadline_tolerance_includes_one_millisecond(self):
        self.recipe(1_000_000)

    def test_deadline_tolerance_rejects_larger_drift(self):
        with self.assertRaisesRegex(AssertionError, "open_by"):
            self.recipe(1_000_001)

    def test_before_read_waits_for_claim_window(self):
        self.recipe(10, stale_reads=3)

    def test_before_read_tolerates_nanosecond_deadline_drift(self):
        self.recipe(10, stale_reads=3, before_drift=10)

    def test_claim_window_visibility_is_bounded(self):
        with self.assertRaisesRegex(AssertionError, "Claim window did not become visible"):
            self.recipe(10, stale_reads=10_000)

    def test_upgrade_still_rejects_changed_hold_fields(self):
        changes = {"hold_generation": 2, "pod_uid": "replacement", "node_id": "other-node",
                   "step": "other-step", "held_since": "2026-01-01T00:00:01Z",
                   "open_by": "2026-01-01T00:31:00Z", "actionable": False, "remaining_ms": 0,
                   "participants": []}
        for scenario in ("claimed", "unclaimed", "release"):
            for field, value in changes.items():
                if field == "participants" and scenario == "unclaimed":
                    value = [{"actor": "unexpected", "label": "other-lane", "actions": {"claimed": "now"}}]
                message = {"participants": "Upgrade changed claim attribution",
                           "actionable": "Carried hold is no longer actionable", "remaining_ms": "Hold window lost"}.get(
                               field, "Upgrade changed " + field)
                with self.subTest(scenario=scenario, field=field), self.assertRaisesRegex(AssertionError, message):
                    self.recipe(10, stale_reads=3, change=(scenario, field, value))

    def test_upgrade_still_rejects_changed_claim_attribution(self):
        for scenario in ("claimed", "release"):
            for field, value in (("actor", "other-admin"), ("label", "other-lane"),
                                 ("actions", {"claimed": "2026-01-01T00:00:01Z"})):
                participant = {"actor": "fixture-admin", "label": "fixture-lane",
                               "actions": {"claimed": "2026-01-01T00:00:00Z"}, field: value}
                with self.subTest(scenario=scenario, field=field), self.assertRaisesRegex(AssertionError, "claim attribution"):
                    self.recipe(10, stale_reads=3, change=(scenario, "participants", [participant]))

    def recipe(self, drift, stale_reads=0, change=None, before_drift=0):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = {"OPS_TEST_CLUSTER": "1", "OPS_TEST_OUTPUT": str(root / "out"),
                   "OBERTH_BIN": "fixture-cli", "OBERTH_AGENT": "fixture-lane"}
            env.update({"OPS_TEST_" + k: v for k, v in {
                "PROFILE": "fixture-admin", "CONTEXT": "fixture-context", "NAMESPACE": "fixture-space",
                "CHECKOUT": str(root), "REPO": "forge/team/widget", "VERSION": "v1.2.3",
                "RELEASE_DIR": str(root / "release")}.items()})
            state = {"scenario": "", "upgraded": False, "acted": [], "claimed": set(), "reads": {}}
            clock = [0.0]

            def sleep(seconds):
                self.assertGreater(seconds, 0)
                clock[0] += seconds

            def run(*args, cwd=None, expected=0, env=None):
                if args[0] == "git":
                    if "worktree" in args:
                        tree = Path(args[-1])
                        tree.mkdir()
                        state["scenario"] = tree.name
                    return ""
                if args[0] == "kubectl":
                    return json.dumps({"items": [{"metadata": {"uid": str(state["upgraded"])},
                                                   "spec": {"containers": [{"name": "server"}]}}]})
                self.assertEqual(args[0], "fixture-cli")
                self.assertNotEqual(args[1], "--profile")
                self.assertEqual(env["OBERTH_PROFILE"], "fixture-admin")
                self.assertEqual(env["OBERTH_AGENT"], "fixture-lane")
                command = args[1:]
                if command[0] == "upgrade":
                    # Upgrade selects its installation by --profile or the current profile, never OBERTH_PROFILE.
                    self.assertEqual(command, ("upgrade", "--profile", "fixture-admin", "--version", "v1.2.3",
                                               "--release-dir", str(root / "release"), "--yes"))
                    state["upgraded"] = True
                    return "Carried live holds: 3.\nHold clocks continue during server downtime\n"
                if command[:2] == ("run", "list"):
                    return json.dumps({"runs": [{"id": state["scenario"]}]})
                if command[:2] == ("run", "wait"):
                    rid = command[2]
                    if "finished" in command:
                        if rid != "unclaimed":
                            self.assertEqual(state["acted"][0], "unclaimed")
                        self.assertEqual(expected, 1 if rid == "release" else 0)
                    return json.dumps({"run": {"status": "failed" if rid == "release" else "passed"}})
                if command[:3] == ("run", "hold", "claim"):
                    self.assertEqual(command[command.index("--agent") + 1], "fixture-lane")
                    state["claimed"].add(command[3])
                    state["reads"][command[3]] = 0
                    return json.dumps({"end": "2026-01-01T00:30:00Z"})
                if command[:3] == ("run", "hold", "list"):
                    rid = command[3]
                    opened = rid in state["claimed"]
                    if opened and not state["upgraded"]:
                        state["reads"][rid] += 1
                        opened = state["reads"][rid] > stale_reads
                    minute = "30" if opened else "05"
                    fraction = (before_drift if opened else 0) + (drift if state["upgraded"] else 0)
                    h = {"hold_generation": 1, "pod_uid": rid, "node_id": "node", "step": "fix",
                         "held_since": "2026-01-01T00:00:00Z", "actionable": True,
                         "open_by": f"2026-01-01T00:{minute}:00.{fraction:09d}Z",
                         "remaining_ms": (1_800_000 if opened else 300_000) - (1000 if state["upgraded"] else 0),
                         "participants": []}
                    if rid in state["claimed"]:
                        h["participants"] = [{"actor": "fixture-admin", "label": "fixture-lane",
                                              "actions": {"claimed": "2026-01-01T00:00:00Z"}}]
                    if state["upgraded"] and change and change[0] == rid:
                        h[change[1]] = change[2]
                    return json.dumps({"holds": [h]})
                if command[:3] == ("run", "hold", "exec"):
                    state["acted"].append(command[command.index("--id") + 1])
                if command[:2] == ("run", "patch"):
                    return json.dumps({"available": True, "patch": "+repair.flag"})
                return "{}"

            with patch.dict(os.environ, env, clear=True), patch.object(PROOF, "run", side_effect=run), \
                    patch("time.monotonic", side_effect=lambda: clock[0]), patch("time.sleep", side_effect=sleep):
                PROOF.main()
            self.assertEqual(state["acted"], ["unclaimed", "claimed", "release"])
            self.assertEqual((root / "out" / "unclaimed-before-reads.txt").read_text(), "1\n")
            for scenario in ("claimed", "release"):
                self.assertEqual(state["reads"][scenario], stale_reads + 1)
                self.assertEqual((root / "out" / (scenario + "-before-reads.txt")).read_text(), f"{stale_reads + 1}\n")
                hold = json.loads((root / "out" / (scenario + "-before.json")).read_text())["holds"][0]
                self.assertEqual(PROOF.timestamp_ns(hold["open_by"]),
                                 PROOF.timestamp_ns("2026-01-01T00:30:00Z") + before_drift)
                self.assertEqual(hold["remaining_ms"], 1_800_000)


if __name__ == "__main__":
    unittest.main()
