"""Exercise the opt-in recipe without a cluster; the real cluster proof is separate."""
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("upgrade_holds", Path(__file__).resolve().parents[1] / "upgrade-holds.py")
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

    def recipe(self, drift):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = {"OPS_TEST_CLUSTER": "1", "OPS_TEST_OUTPUT": str(root / "out"),
                   "OBERTH_BIN": "fixture-cli", "OBERTH_AGENT": "fixture-lane"}
            env.update({"OPS_TEST_" + k: v for k, v in {
                "PROFILE": "fixture-admin", "CONTEXT": "fixture-context", "NAMESPACE": "fixture-space",
                "CHECKOUT": str(root), "REPO": "forge/team/widget", "VERSION": "v1.2.3",
                "RELEASE_DIR": str(root / "release")}.items()})
            state = {"scenario": "", "upgraded": False, "acted": [], "claimed": set()}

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
                    return "{}"
                if command[:3] == ("run", "hold", "list"):
                    rid = command[3]
                    fraction = drift if state["upgraded"] else 0
                    h = {"hold_generation": 1, "pod_uid": rid, "node_id": "node", "step": "fix",
                         "held_since": "2026-01-01T00:00:00Z", "actionable": True,
                         "open_by": f"2026-01-01T00:05:00.{fraction:09d}Z", "remaining_ms": 1000,
                         "participants": []}
                    if rid in state["claimed"]:
                        h["participants"] = [{"actor": "fixture-admin", "label": "fixture-lane",
                                              "actions": {"claimed": "2026-01-01T00:00:00Z"}}]
                    return json.dumps({"holds": [h]})
                if command[:3] == ("run", "hold", "exec"):
                    state["acted"].append(command[command.index("--id") + 1])
                if command[:2] == ("run", "patch"):
                    return json.dumps({"available": True, "patch": "+repair.flag"})
                return "{}"

            with patch.dict(os.environ, env, clear=True), patch.object(PROOF, "run", side_effect=run):
                PROOF.main()
            self.assertEqual(state["acted"], ["unclaimed", "claimed", "release"])


if __name__ == "__main__":
    unittest.main()
