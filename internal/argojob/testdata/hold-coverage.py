"""Native hold coverage using the disposable walk VM's installed fixture.

Usage: python3 hold-coverage.py BUILD PROFILE PIPELINE_NAMESPACE BASE_TAG KUBECONFIG
BUILD contains bin/oberth, config/ and the walk's demo Git checkout. Only this
fixture's VM-local Oberth remote receives pushes. No product remote is used.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import time


build = Path(sys.argv[1]).resolve()
profile, namespace, base_tag, kubeconfig = sys.argv[2:]
repo = build / "demo"
env = dict(os.environ, XDG_CONFIG_HOME=str(build / "config"),
           OBERTH_PROFILE=profile, KUBECONFIG=kubeconfig)
cli = str(build / "bin/oberth")
results = []


def call(args):
    result = subprocess.run(list(map(str, args)), cwd=repo, env=env,
                            capture_output=True, text=True, timeout=180)
    if result.returncode:
        raise RuntimeError(f"{args[:3]}: {result.stderr[-2000:]} {result.stdout[-2000:]}")
    return result.stdout


def c(*args):
    return json.loads(call([cli, *args, "--json"]))


def wait_hold(run, generation=1):
    end = time.monotonic() + 180
    while time.monotonic() < end:
        holds = c("run", "hold", "list", run)["holds"] or []
        for hold in holds:
            if hold.get("actionable") and hold.get("hold_generation") == generation:
                return hold
        time.sleep(0.2)
    raise RuntimeError(f"no actionable generation {generation} hold: {run}")


def resume(run, hold):
    return c("run", "resume", run, "--step", hold["step"], "--pod-uid",
             hold["pod_uid"], "--hold-generation", str(hold["hold_generation"]))


def check_native(run, hold):
    pods = json.loads(call(["sudo", "k3s", "kubectl", "-n", namespace,
                            "get", "pods", "-o", "json"]))["items"]
    pod = next(p for p in pods if p["metadata"]["uid"] == hold["pod_uid"])
    assert pod["status"]["phase"] == "Running", pod["status"]
    assert all(s.get("restartCount", 0) == 0 for s in pod["status"]["containerStatuses"])
    return pod["metadata"]["name"]


def scenario(kind, scope="leaf", policy="OnFailure", limit=0):
    name = f"{kind}-{scope}-{policy}"
    call(["git", "switch", "-C", "testing/coverage-" + str(time.time_ns()) + "-" + name, base_tag])
    w = json.loads((repo / ".oberth/build.yaml").read_text())
    group, leaf = w["spec"]["templates"][:2]
    w["spec"]["templates"] = [group, leaf]
    group["steps"] = [[{"name": "build", "template": "build"}]]
    leaf["container"]["command"] = ["sh", "check.sh"]
    if kind in ("zero", "false"):
        target = {"leaf": leaf, "group": group, "workflow": w["spec"]}[scope]
        target["retryStrategy"] = {"limit": limit, "retryPolicy": policy, "expression": "false" if kind == "false" else "true"}
        (repo / "check.sh").write_text('#!/bin/sh\ntest "$(cat build.value)" = 3 || exit 7\nsleep 2\n')
        (repo / "build.value").write_text("0\n")
    else:
        leaf["container"]["command"] = ["/work/src/repair.sh"]
        repair = repo / "repair.sh"
        if kind != "missing":
            repair.write_text("#!/missing-interpreter\n" if kind == "interpreter" else "#!/bin/sh\nexit 0\n")
            repair.chmod(0o755 if kind == "interpreter" else 0o644)
    (repo / ".oberth/build.yaml").write_text(json.dumps(w))
    call(["git", "add", "."])
    call(["git", "commit", "-m", "Exercise native hold coverage " + name])
    sha = call(["git", "rev-parse", "HEAD"]).strip()
    call(["git", "push", "oberth", "HEAD", "-o", "oberth.run=1"])
    run = next(r["id"] for r in c("run", "list", "--limit", "50")["runs"] if r["commit_sha"] == sha)
    try:
        hold = wait_hold(run)
        pod = check_native(run, hold)
        original_uid = hold["pod_uid"]
        if kind == "missing":
            resume(run, hold)
            hold = wait_hold(run, 2)
            assert hold["pod_uid"] == original_uid
        edit = "printf '3\\n' > .frcover-edit; mv .frcover-edit build.value" if kind in ("zero", "false") else "printf '#!/bin/sh\\nsleep 2\\nexit 0\\n' > .frcover-edit; chmod 755 .frcover-edit; mv .frcover-edit repair.sh"
        fixed = c("run", "hold", "exec", "--id", run, "--step", hold["step"],
                  "--argv", json.dumps(["sh", "-ec", edit]), "--reason", "Fix disposable coverage fixture")
        assert fixed["exit_code"] == 0, fixed
        patch = c("run", "patch", run)
        resume(run, hold)
        end = time.monotonic() + 180
        while time.monotonic() < end:
            current = c("run", "get", run)
            if current["status"] == "passed":
                break
            assert current["status"] not in ("failed", "cancelled"), current
            time.sleep(0.2)
        else:
            raise RuntimeError("run did not pass after fix " + run)
        results.append(dict(case=name, run=run, pod=pod, pod_uid=original_uid,
                            hold_generation=hold["hold_generation"], status=current["status"],
                            assist_count=current["assist_count"], patch_read=bool(patch)))
        assert current["assist_count"] == (2 if kind == "missing" else 1), current
        (build / "evidence/hold-coverage.json").write_text(json.dumps(results, indent=2) + "\n")
        print(json.dumps(results[-1]), flush=True)
    except BaseException:
        subprocess.run([cli, "run", "cancel", run], cwd=repo, env=env,
                       capture_output=True, timeout=60, check=False)
        raise


for retry_scope, retry_policy, retry_limit in [
    ("leaf", "OnFailure", 0), ("leaf", "OnTransientError", "0"),
    ("group", "Always", 0), ("group", "OnError", "0"),
    ("workflow", "Always", 0),
]:
    scenario("zero", retry_scope, retry_policy, retry_limit)
for retry_scope, retry_policy in [("leaf", "OnFailure"), ("group", "OnError"), ("workflow", "Always")]:
    scenario("false", retry_scope, retry_policy, 2)
for failure in ["missing", "permission", "interpreter"]:
    scenario(failure)
