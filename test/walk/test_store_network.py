"""The live store-ingress fixture needs both controls and transport-level denial."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


FIXTURE = Path(__file__).parent / "fixture/check-store-network.sh"
FAKE = '''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
namespace = args[1] if args[:1] == ["-n"] else ""
command = args[2] if namespace else args[0]
if command == "get":
    print("10.43.1.10")
elif command == "run":
    overrides = json.loads(next(a.split("=", 1)[1] for a in args if a.startswith("--overrides=")))
    assert overrides["spec"]["automountServiceAccountToken"] is False
    container = overrides["spec"]["containers"][0]
    endpoint = container["command"][-1]
    assert endpoint in ["https://10.43.1.10:8200/v1/sys/health", "https://10.43.1.10:8201/v1/sys/health"]
    Path(os.environ["CURRENT"]).write_text(json.dumps({"namespace": namespace, "endpoint": endpoint, "labels": next(a for a in args if a.startswith("--labels="))}))
    assert "--noproxy" in container["command"][2]
    assert "for attempt in 1 2 3 4 5" in container["command"][2] and "exec 2>&1" in container["command"][2]
    assert container["securityContext"]["allowPrivilegeEscalation"] is False
    with Path(os.environ["CALLS"]).open("a") as out:
        out.write(json.dumps({"namespace": namespace, "endpoint": endpoint, "args": args}) + "\\n")
elif command == "wait" and os.environ.get("MODE") == "not-started":
    sys.exit(1)
elif command == "logs":
    mode = os.environ.get("MODE", "")
    current = json.loads(Path(os.environ["CURRENT"]).read_text())
    unlabelled = namespace == "server" and current["labels"] == "--labels="
    cluster_port = ":8201/" in current["endpoint"]
    denied = namespace.startswith("oberth-store-denied-") or unlabelled or cluster_port
    opened = mode == "open" or mode == "open-server" and unlabelled or mode == "open-cluster" and cluster_port
    code = (0 if opened else 35 if mode == "wrong-error" else 7 if mode == "reject" else 28) if denied else (28 if mode == "outage" else 0)
    print("CURL_EXIT=" + str(code))
'''


class StoreNetworkFixtureTests(unittest.TestCase):
    def run_fixture(self, mode):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake = root / "kubectl"
            fake.write_text(FAKE)
            fake.chmod(0o755)
            calls = root / "calls.jsonl"
            environment = {**os.environ, "PATH": str(root) + os.pathsep + os.environ["PATH"],
                           "CALLS": str(calls), "CURRENT": str(root / "current.json"), "MODE": mode}
            result = subprocess.run(["bash", str(FIXTURE), "server", "runs", "curl@sha256:" + "a" * 64],
                                    env=environment, capture_output=True, text=True, timeout=20)
            recorded = [json.loads(line) for line in calls.read_text().splitlines()] if calls.exists() else []
            return result, recorded

    def test_allowed_clients_and_unrestricted_outsider_denial(self):
        result, calls = self.run_fixture("")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 7)
        self.assertEqual([call["namespace"] for call in calls[:2]], ["runs", "server"])
        self.assertIn("--labels=app.kubernetes.io/name=oberth-backup", calls[1]["args"])
        self.assertEqual(calls[2]["namespace"], "server")
        self.assertIn("--labels=", calls[2]["args"])
        self.assertEqual(calls[3]["namespace"], "runs")
        self.assertIn(":8201/", calls[3]["endpoint"])
        self.assertTrue(calls[4]["namespace"].startswith("oberth-store-denied-"))
        self.assertIn("--labels=", calls[4]["args"])
        self.assertIn("--labels=app=oberth", calls[5]["args"])
        self.assertEqual(calls[-1]["namespace"], "runs")

    def test_cni_connection_rejection_is_denied(self):
        result, _ = self.run_fixture("reject")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_open_store_outage_wrong_error_and_failed_pod_fail(self):
        for mode in ("open", "open-server", "open-cluster", "outage", "wrong-error", "not-started"):
            with self.subTest(mode=mode):
                result, _ = self.run_fixture(mode)
                self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
