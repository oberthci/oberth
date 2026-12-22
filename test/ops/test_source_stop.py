"""Offline checks for the source interruption walk."""
import json
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch


class SourceStopTest(unittest.TestCase):
    def test_containerd_tools_and_pause_cleanup(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        paused = stop["paused_source"]
        invoke = paused.__wrapped__.__globals__
        pod = {"status": {"initContainerStatuses": [{"name": "init-artifact-oberth",
               "state": {"running": {}}, "containerID": "containerd://fixture"}]}}
        for fallback in (False, True):
            for fail_inside in (False, True):
                with self.subTest(fallback=fallback, fail_inside=fail_inside):
                    calls = []
                    def command(argv):
                        calls.append(argv)
                        if fallback and "k3s" in argv:
                            raise subprocess.CalledProcessError(3, argv, stderr="No help topic for 'ctr'")
                        return ""
                    evidence = {}
                    with patch.dict(invoke, command=command):
                        try:
                            with paused(["docker"], "fixture-node", pod, evidence):
                                if fail_inside:
                                    raise RuntimeError("fixture failure")
                        except RuntimeError:
                            self.assertTrue(fail_inside)
                    runtime = ["ctr"] if fallback else ["k3s", "ctr"]
                    task = ["docker", "exec", "fixture-node", *runtime, "-n", "k8s.io", "tasks"]
                    self.assertIn([*task, "pause", "fixture"], calls)
                    self.assertEqual(calls[-1], [*task, "resume", "fixture"])
                    self.assertIn("source_task_resumed_at", evidence)

    def test_failed_pause_does_not_resume(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        paused = stop["paused_source"]
        pod = {"status": {"initContainerStatuses": [{"name": "init-artifact-oberth",
               "state": {"running": {}}, "containerID": "containerd://fixture"}]}}
        calls = []
        def command(argv):
            calls.append(argv)
            if "pause" in argv:
                raise subprocess.CalledProcessError(1, argv)
            return ""
        with patch.dict(paused.__wrapped__.__globals__, command=command):
            with self.assertRaises(subprocess.CalledProcessError):
                with paused(["docker"], "fixture-node", pod, {}):
                    self.fail("failed pause entered the stop walk")
        self.assertFalse(any("resume" in argv for argv in calls))

    def test_cleanup_error_without_a_prior_failure_propagates(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        with self.assertRaises(subprocess.CalledProcessError):
            with stop["cleanup"]({}):
                raise subprocess.CalledProcessError(1, ["resume"])

    def test_only_the_plugin_init_downloads_source(self):
        running = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))["running_download"]
        standard = {"name": "init", "state": {"running": {}}}
        plugin = {"name": "init-artifact-oberth", "state": {"waiting": {}}}
        pod = {"status": {"initContainerStatuses": [standard, plugin]}}
        self.assertFalse(running(pod))
        standard["state"] = {"terminated": {"exitCode": 0}}
        plugin["state"] = {"running": {}}
        self.assertTrue(running(pod))
        plugin["state"] = {"terminated": {"exitCode": 0}}
        self.assertFalse(running(pod))

    def test_push_fixture_and_commit_check(self):
        stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
        with tempfile.TemporaryDirectory() as directory, patch("os.urandom", return_value=b"data"):
            root = Path(directory) / "fixture"
            stop["prepare"](root, "example.invalid/python@sha256:" + "a" * 64)
            spec = json.loads((root / ".oberth/build.yaml").read_text())["spec"]
            template, = spec["templates"]
            source, = template["inputs"]["artifacts"]
            self.assertEqual(source["mode"], 0o755)
            self.assertNotIn("oberth-sha", json.dumps(spec))
        sha = "b" * 40
        marker = "source-stop: exact tree " + sha
        stop["check_tree"](marker + "\n", sha)
        for wrong in ("c" * 40, sha[:-1], ""):
            with self.assertRaises(stop["Failure"]):
                stop["check_tree"](marker, wrong)

    def test_pod_identity_during_step_survives_cleanup(self):
        from types import SimpleNamespace
        from copy import deepcopy
        cases = (
            ("source-a", ("source-a",)),
            ("source-a", ("source-a", "source-a")),
            ("source-a", ("source-a", "source-b")),
            ("source-a", ("source-a", "source-b", "source-a")),
            ("source-b", ()),  # Replacement while the original task is paused.
        )
        for outage_uid, identities in cases:
            outcomes = ("task gone", "rollout timeout") if outage_uid == "source-b" else ("retained", "removed")
            for cleanup in outcomes:
                with self.subTest(outage_uid=outage_uid, identities=identities, cleanup=cleanup):
                    stop = runpy.run_path(str(Path(__file__).with_name("source-stop.py")))
                    args = SimpleNamespace(context="k3d-walk-1", kubeconfig="fixture-config", docker_context="fixture",
                                           workflow="fixture", run_namespace="runs", server_namespace="server", deployment="server")
                    sha = "b" * 40
                    workflow = {"metadata": {"uid": "workflow-a", "labels": {"oberth.ci/sha": sha}},
                                "spec": {"suspend": True}, "status": {"phase": "Running"}}
                    source = {"metadata": {"uid": "source-a", "name": "fixture-source"},
                              "spec": {"nodeName": "fixture-node"},
                              "status": {"initContainerStatuses": [{"name": "init-artifact-oberth", "restartCount": 0,
                                         "containerID": "containerd://fixture", "state": {"running": {}}}]}}
                    reads = 0
                    log_reads = 0
                    terminal = False
                    post_terminal_pods = []
                    def command(argv):
                        nonlocal reads, log_reads, terminal
                        if argv[0] == "docker":
                            if "resume" in argv and cleanup == "task gone":
                                raise subprocess.CalledProcessError(1, argv, stderr="Task not found")
                            if "inspect" in argv:
                                return "walk-1\n"
                            if "stat" in argv:
                                return "65536\n"
                            if "find" in argv:
                                return "/fixture/.oberth-source-partial\n"
                            return ""
                        tail = argv[7:]  # kubectl connection and namespace arguments
                        if tail[:2] == ["get", "workflow"]:
                            result = deepcopy(workflow)
                            if reads:
                                terminal = reads > len(identities)
                                result["status"]["phase"] = "Succeeded" if terminal else "Running"
                            reads += 1
                            return json.dumps(result)
                        if tail[:2] == ["get", "workflows"]:
                            return json.dumps({"items": [workflow]})
                        if tail[:2] == ["get", "deployment"]:
                            return json.dumps({"spec": {"replicas": 1, "selector": {"matchLabels": {"app": "fixture"}},
                                                       "template": {"spec": {"containers": [{"image": "fixture"}]}}}})
                        if tail[:2] == ["get", "pods"]:
                            if argv[6] == "server":
                                return json.dumps({"items": [{"metadata": {"uid": "server-a", "name": "fixture-server"}}]})
                            if terminal:
                                post_terminal_pods.append(True)
                                return json.dumps({"items": [] if cleanup == "removed" else [source]})
                            result = deepcopy(source)
                            if reads > 1:
                                result["metadata"]["uid"] = identities[min(reads - 2, len(identities) - 1)]
                                result["status"]["containerStatuses"] = [{"name": "main", "state": {"terminated": {"exitCode": 0}}}]
                            return json.dumps({"items": [result]})
                        if tail[:1] == ["logs"]:
                            if argv[6] == "server":
                                return "Source observation load ok fixture\n"
                            log_reads += 1
                            # Cleanup can race a second log read after the last Pod list.
                            if cleanup == "removed" and (terminal or log_reads > 1):
                                raise subprocess.CalledProcessError(1, argv, stderr="Pod not found")
                            return "source-stop: exact tree " + sha + "\n"
                        if tail[0] == "wait":
                            source["metadata"]["uid"] = outage_uid
                            return ""
                        if tail[0] == "rollout" and cleanup == "rollout timeout":
                            raise subprocess.TimeoutExpired(argv, 300)
                        if tail[0] in ("patch", "scale", "rollout"):
                            return ""
                        self.fail(f"unexpected command: {argv}")
                    evidence = {}
                    with patch.dict(stop["inspect"].__globals__, command=command), patch("time.sleep"), patch("time.monotonic", return_value=0):
                        if outage_uid == "source-b" or "source-b" in identities:
                            with self.assertRaisesRegex(stop["Failure"], "Source Pod was replaced"):
                                stop["inspect"](args, evidence)
                            if cleanup == "task gone":
                                self.assertIn("resume", evidence["cleanup_errors"][0])
                                self.assertIn("server_restored_at", evidence)
                                self.assertNotIn("source_task_resumed_at", evidence)
                            if cleanup == "rollout timeout":
                                self.assertIn("rollout", evidence["cleanup_errors"][0])
                                self.assertNotIn("server_restored_at", evidence)
                                self.assertIn("source_task_resumed_at", evidence)
                        else:
                            stop["inspect"](args, evidence)
                            self.assertEqual(evidence["verdict"], "PASS")
                            self.assertFalse(post_terminal_pods)
                            self.assertEqual(log_reads, 1)
