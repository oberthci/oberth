#!/usr/bin/env python3
"""Opt-in source-download stop test for an installed disposable k3d walk slot.

Coordinator on a Linux host (never a production cluster):
  1. Install the candidate server AND source-plugin images in k3d-walk-1/2.
  2. --prepare DIR --image <pinned Python image> creates an invented 128 MiB
     source fixture and suspended Workflow. Register its repository and push
     with oberth.run=1. Use that single admitted Workflow below; do not rerun it.
     Before resuming it, throttle ONLY the old server Pod's egress. The cluster
     proof measured an unthrottled 136 MB archive arriving in about one second,
     too fast to overlap a stop. Its 8 Mbit/s host-side veth ingress police
     allowed the stop to overlap the transfer. On the disposable node, use:
       tc qdisc add dev VETH clsact
       tc filter add dev VETH ingress matchall action police rate 8mbit burst 1m conform-exceed drop
     VETH must be the old server Pod's host-side veth; leave the replacement
     unthrottled. Remove that qdisc after the test: tc qdisc del dev VETH clsact.
  3. OPS_TEST_CLUSTER=1 python3 -I test/ops/source-stop.py --kubeconfig FILE \
       --context k3d-walk-1 --docker-context NAME --workflow NAME --out NEW.json

The existing walk owns cluster creation, installation and eventual destruction.
This check resumes only the suspended fixture, scales the selected server to
zero after observing a private partial archive on the node. It pauses only the
source-plugin container task so graceful drain cannot finish the transfer, and
restores both that task and one server replica in finally. It requires the same initializer still running after the
old server exits; racing a completed download is INCONCLUSIVE, never a pass.
The replacement server must record a successful source request, so buffered
completion against the old server cannot count as recovery. Use an otherwise
idle slot. All waits follow state; timeouts bound the test, not restart premises.
"""
import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time


class Inconclusive(RuntimeError):
    pass


class Failure(RuntimeError):
    pass


def require(value, message):
    if not value:
        raise Inconclusive(message)


def command(argv):
    return subprocess.run(argv, check=True, capture_output=True, text=True, timeout=330).stdout


def prepare(path, image):
    path.mkdir(parents=True, exist_ok=False)
    (path / "tree").mkdir()
    hashes = {}
    for i in range(128):
        data = os.urandom(1 << 20)
        name = f"tree/file-{i:03d}"
        (path / name).write_bytes(data)
        hashes[name] = hashlib.sha256(data).hexdigest()
    (path / "manifest.json").write_text(json.dumps(hashes))
    (path / "check.py").write_text(
        'import hashlib, json\nfrom pathlib import Path\n'
        'commit = Path(".git/HEAD").read_text().strip()\n'
        'for name, digest in json.loads(Path("manifest.json").read_text()).items():\n'
        '    assert hashlib.sha256(Path(name).read_bytes()).hexdigest() == digest\n'
        'print("source-stop: exact tree", commit)\n')
    workflow = {"apiVersion": "argoproj.io/v1alpha1", "kind": "Workflow", "spec": {
        "entrypoint": "check", "suspend": True, "activeDeadlineSeconds": 1800,
        "templates": [{"name": "check", "inputs": {"artifacts": [{"name": "source", "path": "/work/src", "mode": 0o755,
            "plugin": {"name": "oberth", "key": "{{workflow.parameters.oberth-source}}",
                       "configuration": '{"version":1,"kind":"main"}'}}]},
            "container": {"image": image, "workingDir": "/work/src", "command": ["python3", "-I", "check.py"]}}]}}
    (path / ".oberth").mkdir()
    (path / ".oberth/build.yaml").write_text(json.dumps(workflow, indent=2) + "\n")


def check_tree(output, commit):
    if not commit or "source-stop: exact tree " + commit not in output.splitlines():
        raise Failure("Source tree did not match the admitted commit")


def running_download(pod):
    statuses = pod.get("status", {}).get("initContainerStatuses", [])
    plugins = [s for s in statuses if s["name"] == "init-artifact-oberth"]
    if len(plugins) == 1 and "running" in plugins[0].get("state", {}):
        return plugins[0]
    return None


@contextmanager
def cleanup(evidence):
    """Keep a confirmed failure even if its cleanup fails, e.g. the old task is gone."""
    try:
        yield
    except subprocess.SubprocessError as error:
        if not isinstance(error.__context__, Failure):
            raise
        evidence.setdefault("cleanup_errors", []).append(str(error))


@contextmanager
def paused_source(docker, node, pod, evidence):
    plugin = running_download(pod)
    require(plugin, "Expected the running source-plugin initializer")
    identity = plugin.get("containerID", "")
    require(identity.startswith("containerd://"), "Disposable node must use containerd")
    identity = identity.removeprefix("containerd://")
    runtime = [*docker, "exec", node, "k3s", "ctr"]
    try:
        command([*runtime, "-n", "k8s.io", "tasks", "list"])
    except subprocess.CalledProcessError:
        runtime = [*docker, "exec", node, "ctr"]
        command([*runtime, "-n", "k8s.io", "tasks", "list"])
    task = [*runtime, "-n", "k8s.io", "tasks"]
    command([*task, "pause", identity])
    evidence["source_task_paused_at"] = time.time()
    try:
        yield
    finally:
        with cleanup(evidence):
            command([*task, "resume", identity])
            evidence["source_task_resumed_at"] = time.time()


def check_no_retry(workflow):
    def visit(value):
        if isinstance(value, dict):
            require("retryStrategy" not in value, "Fixture has an authored retry strategy")
            for child in value.values():
                visit(child)
        elif isinstance(value, list):
            for child in value:
                visit(child)
    visit(workflow["spec"])
    require(not any(n.get("type") == "Retry" for n in workflow.get("status", {}).get("nodes", {}).values()),
            "Native retry node appeared")


def inspect(args, evidence):
    require(args.context in ("k3d-walk-1", "k3d-walk-2"), "Select a disposable walk slot")
    kube = ["kubectl", "--kubeconfig", str(args.kubeconfig), "--context", args.context]
    docker = ["docker", "--context", args.docker_context]
    last_pod = None
    def k(*tail):
        return command([*kube, *tail])
    def read(namespace, kind, name):
        return json.loads(k("-n", namespace, "get", kind, name, "-o", "json"))
    def pod():
        nonlocal last_pod
        items = json.loads(k("-n", args.run_namespace, "get", "pods", "-l",
                             "workflows.argoproj.io/workflow=" + args.workflow, "-o", "json"))["items"]
        require(len(items) <= 1, "Expected one source-consuming Pod; never retries")
        if items:
            if last_pod and items[0]["metadata"]["uid"] != last_pod["metadata"]["uid"]:
                raise Failure("Source Pod was replaced")
            last_pod = items[0]
        return items[0] if items else None
    workflow = read(args.run_namespace, "workflow", args.workflow)
    check_no_retry(workflow)
    require(workflow["spec"].get("suspend") is True, "Fixture must be admitted suspended")
    uid = workflow["metadata"]["uid"]
    commit = workflow["metadata"].get("labels", {}).get("oberth.ci/sha")
    require(commit, "Expected the admitted commit on the fixture Workflow")
    workflows = json.loads(k("-n", args.run_namespace, "get", "workflows", "-o", "json"))["items"]
    live = [w for w in workflows if w.get("status", {}).get("phase") not in ("Succeeded", "Failed", "Error")]
    require(len(live) == 1 and live[0]["metadata"]["uid"] == uid, "Use an otherwise idle disposable cluster")
    deployment = read(args.server_namespace, "deployment", args.deployment)
    require(deployment["spec"].get("replicas") == 1, "Expected one server replica")
    selector = ",".join(f"{key}={value}" for key, value in deployment["spec"]["selector"]["matchLabels"].items())
    old = json.loads(k("-n", args.server_namespace, "get", "pods", "-l", selector, "-o", "json"))["items"]
    require(len(old) == 1, "Expected exactly one old server Pod")
    evidence.update(workflow_uid=uid, old_server_uid=old[0]["metadata"]["uid"],
                    server_images=[c["image"] for c in deployment["spec"]["template"]["spec"]["containers"]])
    deadline = time.monotonic() + 1800  # Fixture test budget, not an outage estimate.
    k("-n", args.run_namespace, "patch", "workflow", args.workflow, "--type=merge", "-p", '{"spec":{"suspend":false}}')
    progress = None
    while time.monotonic() < deadline:
        progress = pod()
        if progress and running_download(progress):
            node = progress["spec"]["nodeName"]
            cluster = command([*docker, "inspect", node, "--format", '{{index .Config.Labels "k3d.cluster"}}']).strip()
            require(cluster == args.context.removeprefix("k3d-"), "Pod node is not in this disposable Docker cluster")
            root = "/var/lib/kubelet/pods/" + progress["metadata"]["uid"] + "/volumes"
            sizes = command([*docker, "exec", node, "find", root, "-type", "f", "-name", ".oberth-source-*",
                             "-exec", "stat", "-c", "%s", "{}", ";"]).splitlines()
            if any(int(size) >= 65536 for size in sizes):
                evidence.update(partial_archive_bytes=[int(size) for size in sizes], source_pod_uid=progress["metadata"]["uid"])
                break
        if progress:
            require(not any("running" in s.get("state", {}) or "terminated" in s.get("state", {})
                            for s in progress.get("status", {}).get("containerStatuses", []) if s["name"] == "main"),
                    "Download completed before interruption")
        time.sleep(0.1)  # Observation cadence; success never depends on this interval.
    else:
        raise Inconclusive("No partial source archive was observed")
    with paused_source(docker, node, progress, evidence):
        # A freeze after a completed Load is inconclusive, never an interruption.
        remaining = command([*docker, "exec", node, "find", root, "-type", "f", "-name", ".oberth-source-*", "-print"])
        require(remaining.strip(), "Download completed before the source task could be paused")
        try:
            evidence["stop_requested_at"] = time.time()
            k("-n", args.server_namespace, "scale", "deployment", args.deployment, "--replicas=0")
            k("-n", args.server_namespace, "wait", "--for=delete", "pod/" + old[0]["metadata"]["name"], "--timeout=300s")
            evidence["old_server_gone_at"] = time.time()
            during = pod()
            require(during and running_download(during),
                    "Initializer did not span the outage; download may have raced the stop")
        finally:
            with cleanup(evidence):
                k("-n", args.server_namespace, "scale", "deployment", args.deployment, "--replicas=1")
                k("-n", args.server_namespace, "rollout", "status", "deployment/" + args.deployment, "--timeout=300s")
                evidence["server_restored_at"] = time.time()
    output = None
    while time.monotonic() < deadline:
        final = read(args.run_namespace, "workflow", args.workflow)
        require(final["metadata"]["uid"] == uid, "Workflow was replaced")
        check_no_retry(final)
        phase = final.get("status", {}).get("phase")
        if phase in ("Succeeded", "Failed", "Error"):
            evidence["final_phase"] = phase
            if phase != "Succeeded":
                raise Failure("Interrupted source step did not succeed")
            break
        current = pod()
        # Keep completed evidence before workflow cleanup can remove the Pod.
        if output is None and current and any(
            "terminated" in s.get("state", {})
            for s in current.get("status", {}).get("containerStatuses", []) if s["name"] == "main"
        ):
            output = k("-n", args.run_namespace, "logs", current["metadata"]["name"], "-c", "main")
        time.sleep(1)
    else:
        raise Inconclusive("Fixture exceeded its test budget")
    statuses = last_pod["status"].get("initContainerStatuses", []) + last_pod["status"].get("containerStatuses", [])
    require(all(s.get("restartCount", 0) == 0 for s in statuses), "Container restarted")
    if output is None:
        output = k("-n", args.run_namespace, "logs", last_pod["metadata"]["name"], "-c", "main")
    check_tree(output, commit)
    server_log = k("-n", args.server_namespace, "logs", "deployment/" + args.deployment)
    require(any("Source observation" in line and "load ok " in line for line in server_log.splitlines()),
            "No successful source request observed on the replacement server")
    evidence.update(exact_tree=True, replacement_server_delivered=True, container_restarts=0, verdict="PASS",
                    native_nodes=[{"type": node.get("type"), "phase": node.get("phase")}
                                  for node in final.get("status", {}).get("nodes", {}).values()])


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--prepare", type=Path)
    parser.add_argument("--image", help="Pinned Python image for fixture authoring")
    parser.add_argument("--kubeconfig", type=Path)
    parser.add_argument("--context")
    parser.add_argument("--docker-context")
    parser.add_argument("--workflow")
    parser.add_argument("--server-namespace", default="oberth")
    parser.add_argument("--run-namespace", default="oberth-runs")
    parser.add_argument("--deployment", default="oberth")
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    if args.prepare:
        require(args.image and "@sha256:" in args.image, "Supply a pinned Python image")
        prepare(args.prepare, args.image)
        return 0
    require(os.environ.get("OPS_TEST_CLUSTER") == "1", "Set OPS_TEST_CLUSTER=1 to arm cluster mutations")
    require(all((args.kubeconfig, args.context, args.docker_context, args.workflow, args.out)), "Supply every cluster argument")
    evidence = {"verdict": "INCONCLUSIVE"}
    with args.out.open("x") as output:
        try:
            inspect(args, evidence)
        except Failure as error:
            evidence.update(verdict="FAIL", failure=str(error))
            return 1
        except (Inconclusive, subprocess.SubprocessError) as error:
            evidence["failure"] = str(error)
            return 2
        finally:
            json.dump(evidence, output, indent=2)
            output.write("\n")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Inconclusive as problem:
        print("INCONCLUSIVE:", problem)
        raise SystemExit(2) from None
