"""Run landing shards using the local gate's fixture, partition and event checks."""
from collections import Counter
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("check_go", ROOT / "hack/check_go.py")
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)
MODULE = "github.com/oberthci/oberth/"
SPLITS = {**{f"cmd-{n}": (MODULE + "cmd/oberth", n, 4) for n in range(4)},
          **{f"installer-{n}": (MODULE + "internal/installer", n, 2) for n in range(2)},
          **{f"store-{n}": (MODULE + "internal/store", n, 2) for n in range(2)}}
GROUPS = {"gitcache": [MODULE + "internal/gitcache"], "api": [MODULE + "internal/api"],
          "runtime": [MODULE + "internal/argojob"], "service": [MODULE + "internal/service", MODULE + "internal/app"],
          "release-tests": [MODULE + "cmd/oberth-release"]}
SHARDS = [*SPLITS, *GROUPS, "rest"]
SHARED = Path(os.environ.get("RELEASE_SHARED", "/work/shared"))


def output(*args, cwd=ROOT, env=None):
    return subprocess.check_output(args, cwd=cwd, env=env, text=True).strip()


def packages_for(shard, packages):
    assigned = {s[0] for s in SPLITS.values()} | {p for ps in GROUPS.values() for p in ps}
    selected = [SPLITS[shard][0]] if shard in SPLITS else GROUPS.get(shard)
    if shard == "rest":
        selected = sorted(set(packages) - assigned)
    if not selected or not set(selected) <= set(packages):
        raise ValueError(f"unknown shard or missing package: {shard}")
    return sorted(selected)


def selected_for(shard, inventory):
    if shard not in SPLITS:
        return sorted(inventory)
    _, index, count = SPLITS[shard]
    return check.shard_plan(inventory, count)[index]


def prepare():
    directory = SHARED / "cli-fixture"
    directory.mkdir()
    fixture = json.loads(output("go", "run", "-race", "../../hack/checkfixture/main.go", str(directory), cwd=ROOT / "cmd/oberth"))
    (directory / "fixture.json").write_text(json.dumps(fixture))
    names = output(fixture["binary"], "-test.list=.", cwd=ROOT / "cmd/oberth").splitlines()
    (directory / "names.json").write_text(json.dumps([n for n in names if n.startswith(("Test", "Fuzz", "Example"))]))
    subprocess.run(["go", "build", "-o", str(SHARED / "test-cli"), "./cmd/oberth"], cwd=ROOT, check=True)
    (SHARED / "test-cli").chmod(0o555)


def run(shard):
    subprocess.run([sys.executable, "-I", str(ROOT / ".oberth/source.py")], cwd=ROOT, check=True)
    packages = packages_for(shard, output("go", "list", "./...").splitlines())
    directory = SHARED / "tests" / shard
    # A live fix-resume explicitly repeats this shard; replace only its own receipts.
    directory.mkdir(parents=True, exist_ok=True)
    runner = check.Runner(directory)
    env = dict(os.environ)
    env["OBERTH_TEST_GIT"] = str(SHARED / "git/git")
    env["OBERTH_REQUIRE_HOLD_NAMESPACES"] = "1"
    env["OBERTH_CLI"] = str(SHARED / "test-cli")
    if shard.startswith("cmd-"):
        fixture = json.loads((SHARED / "cli-fixture/fixture.json").read_text())
        env["GOFLAGS"] = fixture["GOFLAGS"]
        names = json.loads((SHARED / "cli-fixture/names.json").read_text())
        selected = selected_for(shard, names)
        status, events, _ = runner.run("tests", ["go", "tool", "test2json", "-t", "-p", packages[0], fixture["binary"],
            "-test.v=test2json", "-test.count=1", "-test.timeout=30m", "-test.parallel=4", "-test.run=" + check.run_pattern(selected)], env, ROOT / "cmd/oberth")
        inventory = {packages[0]: names}
    else:
        common = ["go", "test", "-json", "-race", "-count=1", "-timeout=30m", "-parallel=4"]
        status, listing, _ = runner.run("list", [*common, "-list", "^(Test|Fuzz|Example)", *packages], env)
        if status:
            return status
        inventory = {p: [] for p in packages}
        for p_name in check.inventory([directory / "list.log"]):
            package, name = p_name.split(" ")
            inventory[package].append(name)
        names = inventory[packages[0]] if shard in SPLITS else []
        selected = selected_for(shard, names)
        pattern = check.run_pattern(selected) if shard in SPLITS else "."
        status, events, _ = runner.run("tests", [*common, "-run", pattern, *packages], env)
    expected = [(p, n) for p, names in inventory.items() for n in (selected if shard in SPLITS else names)]
    valid = audit_events(events, expected, packages)
    receipt = dict(commit=output("git", "rev-parse", "HEAD"), inventory=inventory, expected=expected, valid=valid, status=status)
    (directory / "receipt.json").write_text(json.dumps(receipt))
    runner.finish()
    if shard == "rest":
        status = status or runner.run("ordering", ["go", "-C", "test/ordering", "test", "-race", "-count=1", "-timeout=10m", "./..."], env)[0]
    print(f"test-coverage: {shard} exact-once={valid}", flush=True)
    return status or (0 if valid else 1)


def audit_events(events, expected, packages):
    if {e.get("Package") for e in events} != set(packages):
        return False
    for package in packages:
        names = [name for owner, name in expected if owner == package]
        recorded = [event for event in events if event.get("Package") == package]
        if not check.coverage(names, recorded)[0]:
            return False
    complete = Counter(e["Package"] for e in events if not e.get("Test") and e["Action"] in ("pass", "skip"))
    return complete == Counter(packages) and not any(e["Action"] == "fail" for e in events)


def audit():
    packages = output("go", "list", "./...").splitlines()
    commit = output("git", "rev-parse", "HEAD")
    inventory, observed = {}, Counter()
    for shard in SHARDS:
        receipt = json.loads((SHARED / "tests" / shard / "receipt.json").read_text())
        if receipt["commit"] != commit or not receipt["valid"] or receipt["status"] != 0:
            raise ValueError(f"failed or stale shard: {shard}")
        listed = receipt["inventory"]
        if sorted(listed) != packages_for(shard, packages):
            raise ValueError(f"missing packages: {shard}")
        expected = [(p, n) for p, names in listed.items() for n in selected_for(shard, names)]
        if Counter(map(tuple, receipt["expected"])) != Counter(expected):
            raise ValueError(f"wrong partition: {shard}")
        for p, names in listed.items():
            if len(names) != len(set(names)) or (p in inventory and inventory[p] != names):
                raise ValueError(f"inconsistent inventory: {p}")
            inventory[p] = names
        events = [json.loads(line) for line in (SHARED / "tests" / shard / "tests.log").read_text().splitlines()]
        if not audit_events(events, expected, list(listed)):
            raise ValueError(f"incomplete execution: {shard}")
        observed.update(expected)
    if set(inventory) != set(packages) or observed != Counter((p, n) for p, names in inventory.items() for n in names):
        raise ValueError("suite was omitted or assigned more than once")
    print(f"test-coverage: PASS ({sum(observed.values())} tests, {len(packages)} packages)")


if __name__ == "__main__":
    if sys.argv[1] == "prepare":
        prepare()
    elif sys.argv[1] == "audit":
        audit()
    else:
        sys.exit(run(sys.argv[1]))
