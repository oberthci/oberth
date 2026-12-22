#!/usr/bin/env python3
"""Opt-in proof against a coordinator-provisioned disposable cluster and forge.

Run with OPS_TEST_CLUSTER=1; this script never provisions or targets production.
Required env: OPS_TEST_PROFILE (administrator), OPS_TEST_CONTEXT, OPS_TEST_NAMESPACE,
OPS_TEST_CHECKOUT (registered fixture checkout with its 'oberth' remote configured),
OPS_TEST_REPO (visible fixture repository), OPS_TEST_VERSION, OPS_TEST_RELEASE_DIR
(signed target files), OBERTH_AGENT=<label> (the fixture claimant label).
The script sets OBERTH_PROFILE and OBERTH_AGENT for each CLI call. Upgrade ignores
OBERTH_PROFILE, so it gets --profile. OBERTH_BIN selects the target CLI; default: oberth.
OPS_TEST_OUTPUT selects a new evidence directory; default: an OS temporary directory.
The current cluster must run the source release, with assist and source exec enabled.
Keep the worktrees/evidence until reviewed, then remove them with the disposable kit.
The script creates only fixture branches/runs, and never releases anyone else's holds.
"""
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import uuid

DEADLINE_TOLERANCE_NS = 1_000_000


def run(*args, cwd=None, expected=0, env=None):
    result = subprocess.run(args, cwd=cwd, env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    if result.returncode != expected:
        raise RuntimeError(f"Command {args[0]} failed with exit {result.returncode}: {result.stderr}")
    return result.stdout


def timestamp_ns(value):
    # CLI hold timestamps are UTC RFC3339 with up to nanosecond precision.
    assert value.endswith("Z"), "Expected a UTC hold deadline"
    whole, _, fraction = value[:-1].partition(".")
    seconds = datetime.fromisoformat(whole).replace(tzinfo=timezone.utc)
    return int(seconds.timestamp()) * 1_000_000_000 + int(fraction.ljust(9, "0"))


def main():
    if os.environ.get("OPS_TEST_CLUSTER") != "1":
        raise SystemExit("Refusing: set OPS_TEST_CLUSTER=1 for a disposable cluster.")
    names = ("PROFILE", "CONTEXT", "NAMESPACE", "CHECKOUT", "REPO", "VERSION", "RELEASE_DIR")
    settings = {name: os.environ["OPS_TEST_" + name] for name in names}
    agent = os.environ["OBERTH_AGENT"]
    cli_env = {**os.environ, "OBERTH_PROFILE": settings["PROFILE"], "OBERTH_AGENT": agent}
    output = Path(os.environ.get("OPS_TEST_OUTPUT") or tempfile.mkdtemp(prefix="upgrade-holds-"))
    output = output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    cli = os.environ.get("OBERTH_BIN", "oberth")
    seed = Path(settings["CHECKOUT"]).resolve()
    native = ("kubectl", "--context", settings["CONTEXT"], "-n", settings["NAMESPACE"])

    def call(*args, expected=0):
        return run(cli, *args, expected=expected, env=cli_env)

    def save(name, value):
        (output / name).write_text(value)
        return value

    def answer(name, *args, expected=0):
        return json.loads(save(name + ".json", call(*args, "--json", expected=expected)))

    def server_pods():
        result = json.loads(run(*native, "get", "pods", "-l", "app=oberth", "-o", "json"))
        return sorted(p["metadata"]["uid"] for p in result["items"]
                      if any(c["name"] == "server" for c in p["spec"]["containers"]))

    workflow = '''apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata: {generateName: upgrade-proof-}
spec:
  entrypoint: build
  activeDeadlineSeconds: 3600
  templates:
    - name: build
      inputs:
        artifacts:
          - name: source
            path: /work/src
            mode: 0755
            plugin:
              name: oberth
              key: '{{workflow.parameters.oberth-source}}'
              configuration: '{"version":1,"kind":"main"}'
      container:
        image: alpine:3.22
        workingDir: /work/src
        resources:
          requests: {cpu: 10m, memory: 32Mi}
        command: [sh, -c, 'test -f repair.flag']
'''
    cases = []
    for scenario in ("claimed", "unclaimed", "release"):
        branch = "upgrade-proof-" + uuid.uuid4().hex
        tree = output / scenario
        run("git", "-C", str(seed), "worktree", "add", "-b", branch, str(tree))
        (tree / ".oberth").mkdir(exist_ok=True)
        (tree / ".oberth/build.yaml").write_text(workflow)
        flag = tree / "repair.flag"
        flag.unlink(missing_ok=True)
        run("git", "add", "-A", cwd=tree)
        run("git", "commit", "-m", "test: hold across upgrade", cwd=tree)
        save(scenario + "-push.txt", run("git", "push", "oberth", "HEAD:refs/heads/" + branch,
                                        "-o", "oberth.run=1", "-o", "oberth.assist=1", cwd=tree))
        page = answer(scenario + "-runs", "run", "list", "--repo", settings["REPO"],
                      "--ref", "refs/heads/" + branch, "--limit", "1")
        assert len(page["runs"]) == 1, "Expected exactly one admitted fixture run"
        rid = page["runs"][0]["id"]
        waited = answer(scenario + "-wait", "run", "wait", rid, "--until", "held", "--timeout-s", "600")
        assert not waited.get("timed_out"), "Fixture did not reach its hold"
        hold = answer(scenario + "-offered", "run", "hold", "list", rid)["holds"][0]
        claim = None
        if scenario != "unclaimed":
            claim = answer(scenario + "-claim", "run", "hold", "claim", rid, "--step", hold["step"],
                           "--hold-generation", str(hold["hold_generation"]), "--agent", agent, "--planted", "--note", "scenario: hold across upgrade")
        deadline = time.monotonic() + 30
        reads = 0
        while True:
            reads += 1
            hold = answer(scenario + "-before", "run", "hold", "list", rid)["holds"][0]
            # Claim attribution can appear before the helper publishes its assist window.
            if claim is None or abs(timestamp_ns(hold["open_by"]) - timestamp_ns(claim["end"])) <= DEADLINE_TOLERANCE_NS:
                break
            assert time.monotonic() < deadline, "Claim window did not become visible"
            time.sleep(0.1)
        # Keep the lag visible: more than one read means a list after the claim answer still showed the old window.
        save(scenario + "-before-reads.txt", f"{reads}\n")
        cases.append((scenario, rid, hold))

    before = server_pods()
    assert before, "Source server Pod is missing"
    save("server-pods-before.json", json.dumps(before))
    save("upgrade.txt", call("upgrade", "--profile", settings["PROFILE"], "--version", settings["VERSION"],
                             "--release-dir", settings["RELEASE_DIR"], "--yes"))
    assert "Carried live holds: 3." in (output / "upgrade.txt").read_text()
    assert "Hold clocks continue during server downtime" in (output / "upgrade.txt").read_text()
    after = server_pods()
    save("server-pods-after.json", json.dumps(after))
    assert after and set(before).isdisjoint(after), "Proof requires a real server replacement"

    # Capture every carried window before any repair can open or alter it.
    carried = []
    for scenario, rid, old in cases:
        new = answer(scenario + "-after", "run", "hold", "list", rid)["holds"][0]
        for field in ("hold_generation", "pod_uid", "node_id", "step", "held_since"):
            assert new[field] == old[field], "Upgrade changed " + field
        # Real cluster reads drifted by 1-10 ns across restart; allow exactly 1 ms.
        assert abs(timestamp_ns(new["open_by"]) - timestamp_ns(old["open_by"])) <= DEADLINE_TOLERANCE_NS, "Upgrade changed open_by"
        assert new["actionable"], "Carried hold is no longer actionable"
        assert 0 < new["remaining_ms"] <= old["remaining_ms"], "Hold window lost"
        claims = lambda h: [(p["actor"], p["label"], p.get("actions", {}).get("claimed"))
                            for p in h.get("participants", []) if "claimed" in p.get("actions", {})]
        assert claims(new) == claims(old), "Upgrade changed claim attribution"
        assert bool(claims(new)) == (scenario != "unclaimed")
        carried.append((scenario, rid, new))

    # The unclaimed notice window is only five minutes; act before any 600-s wait.
    carried.sort(key=lambda case: case[0] != "unclaimed")
    for scenario, rid, hold in carried:
        answer(scenario + "-exec", "run", "hold", "exec", "--id", rid, "--step", hold["step"],
               "--argv", '["sh","-c","printf fixed > repair.flag"]')
        patch = answer(scenario + "-patch", "run", "patch", rid, "--step", hold["step"])
        assert patch["available"] and "repair.flag" in patch["patch"], "Patch export failed"
        if scenario == "release":
            save(scenario + "-release.txt", call("run", "hold", "release", "--id", rid, "--step", hold["step"],
                                                  "--category", "other", "--reason", "scenario complete"))
        else:
            save(scenario + "-resume.txt", call("run", "resume", rid, "--step", hold["step"],
                                                 "--pod-uid", hold["pod_uid"], "--hold-generation", str(hold["hold_generation"])))
        waited = answer(scenario + "-finished", "run", "wait", rid, "--until", "finished", "--timeout-s", "600",
                        expected=1 if scenario == "release" else 0)
        assert not waited.get("timed_out"), "Fixture did not finish"
        assert waited["run"]["status"] == ("failed" if scenario == "release" else "passed")
    save("RESULT.txt", "PASS: claimed/unclaimed holds carried; exec/patch/resume/pass and release after upgrade.\n")
    print("PASS: upgrade hold proof; evidence:", output)


if __name__ == "__main__":
    main()
