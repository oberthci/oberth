"""Run the complete Go suite, with one signed CLI binary and disjoint shards."""
from collections import Counter
from contextlib import ExitStack
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import threading
import time

ROOT = Path(__file__).resolve().parents[1]
CLI = "github.com/oberthci/oberth/cmd/oberth"
INSTALLER = "github.com/oberthci/oberth/internal/installer"


def shard_plan(names, count):
    if count < 1 or len(names) != len(set(names)) or not names:
        raise ValueError("shards require unique, nonempty test names and a positive count")
    shards = [[] for _ in range(count)]
    for name in sorted(names):
        slot = int.from_bytes(hashlib.sha256(name.encode()).digest()[:8], "big") % count
        shards[slot].append(name)
    return shards


def run_pattern(names):
    # An empty shard must match nothing, never the default (all tests).
    return "^(" + "|".join(re.escape(name) for name in names) + ")$" if names else "^$"


def coverage(expected, events):
    ran = Counter(e["Test"] for e in events if e.get("Action") == "run" and "/" not in e.get("Test", "/"))
    ended = Counter(e["Test"] for e in events if e.get("Action") in ("pass", "fail", "skip") and "/" not in e.get("Test", "/"))
    want = Counter(expected)
    return ran == ended == want, f"tests run: {sum(ran.values())}/{len(expected)}"


def inventory(paths):
    names = []
    for path in paths:
        for line in Path(path).read_text().splitlines():
            event = json.loads(line)
            test = event.get("Test", "") if event.get("Action") == "run" else event.get("Output", "").strip()
            if re.fullmatch(r"(?:Test|Fuzz|Example)\w*", test):
                names.append(event["Package"] + " " + test)
    return sorted(names)


def lane_environment(base, name):
    env = dict(base)
    for key, leaf in (("GOTMPDIR", "go"), ("TMPDIR", "tmp"), ("GOLANGCI_LINT_CACHE", "lint")):
        directory = Path(base["TMPDIR"]) / name if key == "TMPDIR" else Path(base["GOTMPDIR"]) / name / leaf
        directory.mkdir(parents=True, exist_ok=True)
        env[key] = str(directory)
    return env


class Runner:
    def __init__(self, artifacts):
        self.artifacts = artifacts
        self.children = set()
        self.lock = threading.RLock()
        self.clocks = []
        self.cancelled = 0

    def stop(self, received, _frame):
        with self.lock:
            self.cancelled = 128 + received
            children = tuple(self.children)
        for child in children:
            try:
                os.killpg(child.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
        deadline = time.monotonic() + 2
        while any(child.poll() is None for child in children) and time.monotonic() < deadline:
            time.sleep(0.01)
        # A terminated command may have left descendants holding its output pipe.
        for child in children:
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        raise SystemExit(128 + received)

    def run(self, name, args, env, cwd=ROOT, capture=False):
        started = time.monotonic()
        events, output = [], []
        with ExitStack() as resources:
            diagnostics = resources.enter_context((self.artifacts / (name + ".stderr.log")).open("w+")) if capture else None
            with self.lock:
                if self.cancelled:
                    return self.cancelled, [], ""
                print("+ " + " ".join(map(str, args)), flush=True)
                child = subprocess.Popen(args, cwd=cwd, env=env, text=True, stdout=subprocess.PIPE,
                                         stderr=diagnostics if capture else subprocess.STDOUT, start_new_session=True)
                self.children.add(child)
            with child:
                try:
                    with (self.artifacts / (name + ".log")).open("w") as log:
                        for line in child.stdout:
                            log.write(line)
                            if capture:
                                output.append(line)
                                continue
                            try:
                                event = json.loads(line)
                            except ValueError:
                                print(line, end="", flush=True)
                                continue
                            events.append(event)
                            if "Output" in event:
                                print(event["Output"], end="", flush=True)
                            if "Test" not in event and event.get("Action") in ("pass", "fail", "skip"):
                                self.clock("package=" + event["Package"], event.get("Elapsed", 0), event["Action"])
                        status = child.wait()
                        if diagnostics:
                            diagnostics.seek(0)
                            for line in diagnostics:
                                log.write(line)
                                print(line, end="", flush=True)
                finally:
                    with self.lock:
                        self.children.discard(child)
        status = status if status >= 0 else 128 - status
        self.clock("stage=" + name, time.monotonic() - started, status)
        if capture and status:
            print("".join(output), end="", flush=True)
        return status, events, "".join(output)

    def clock(self, label, elapsed, status):
        with self.lock:
            self.clocks.append(f"check-clock: {label} wall={elapsed:.3f}s status={status}\n")

    def finish(self):
        (self.artifacts / "go-packages.clock").write_text("".join(sorted(self.clocks)))


def run_shards(runner, base, count, parallel, index=None):
    env = lane_environment(base, "cli-build")
    if index is None:
        directory = Path(env["GOTMPDIR"]) / "fixture"
        directory.mkdir()
        status, _, raw = runner.run("cli-compile", ["go", "run", "-race", "../../hack/checkfixture/main.go", str(directory)],
                                    env, ROOT / "cmd/oberth", capture=True)
        if status:
            return status
        fixture = json.loads(raw)
    else:
        fixture = json.loads((Path(base["CI_TEST_BINARIES"]) / "cli.json").read_text())
    # Only the test executable embeds the fixture pin. Product builds keep caller overlays.
    env["GOFLAGS"] = fixture["GOFLAGS"]
    binary = fixture["binary"]
    status, _, listing = runner.run("cli-list", [binary, "-test.timeout=30m", "-test.list=."],
                                    env, ROOT / "cmd/oberth", capture=True)
    if status:
        return status
    names = [name for name in listing.splitlines() if name.startswith(("Test", "Fuzz", "Example"))]
    plan = shard_plan(names, count)
    expected = names if index is None else plan[index]
    (runner.artifacts / "cli-before.txt").write_text("\n".join(sorted(expected)) + "\n")
    (runner.artifacts / "cli-shards.json").write_text(json.dumps(plan, indent=2) + "\n")

    def shard(slot, selected):
        return runner.run(f"cli-shard-{slot}", ["go", "tool", "test2json", "-t", "-p", CLI, binary,
                          "-test.v=test2json", "-test.count=1", "-test.timeout=" + ("30m" if index is None else "12m"),
                          f"-test.parallel={parallel}", "-test.run=" + run_pattern(selected)],
                          lane_environment(env, f"shard-{slot}"), ROOT / "cmd/oberth")

    with ThreadPoolExecutor(max_workers=count) as pool:
        futures = [pool.submit(shard, slot, selected) for slot, selected in enumerate(plan) if selected and (index is None or slot == index)]
        results = [future.result() for future in futures]
    events = [event for _, recorded, _ in results for event in recorded]
    valid, line = coverage(expected, events)
    print(line + " (cmd/oberth; exact-once=" + str(valid).lower() + ")", flush=True)
    after = sorted(event["Test"] for event in events if event.get("Action") == "run" and "/" not in event.get("Test", "/"))
    (runner.artifacts / "cli-after.txt").write_text("\n".join(after) + "\n")
    return next((status for status, _, _ in results if status), 0 if valid else 1)


def ci_package_plan(packages):
    weights = json.loads((ROOT / "hack/ci-shards.json").read_text())
    prefix = CLI.removesuffix("cmd/oberth")
    declared = [prefix + package for item in weights.values() for package in item["packages"]]
    if Counter(declared) != Counter(packages) or len(declared) != len(set(declared)):
        raise ValueError("CI package inventory drift; review hack/ci-shards.json placements: "
                         + repr({"unplanned": sorted(set(packages) - set(declared)),
                                 "removed": sorted(set(declared) - set(packages)),
                                 "duplicates": sorted(p for p, n in Counter(declared).items() if n > 1)}))
    plan = {}
    for name, item in weights.items():
        selected, count = sorted(prefix + p for p in item["packages"]), item["test_shards"]
        if not selected or type(count) is not int or count < 1 or (count > 1 and len(selected) != 1):
            raise ValueError("CI test subdivisions require one explicit heavyweight package")
        for index in range(count):
            plan[f"{name}-{index}"] = selected, count, index
    return plan


def ci_shard(name, packages):
    plan = ci_package_plan(packages)
    if name not in plan:
        raise ValueError("unknown CI shard: " + name)
    return plan[name]


def run_ci_shard(runner, base, name):
    env = lane_environment(base, name)
    status, _, listing = runner.run("go-list", ["go", "list", "./..."], env, capture=True)
    if status:
        return status
    packages, count, index = ci_shard(name, listing.splitlines())
    if not packages:
        return 0
    if packages == [CLI]:
        return run_shards(runner, base, count, int(base["CHECK_PARALLEL"]), index)
    # Listing and execution use the same race build and flags. Partition by fully
    # qualified test identity, so equal names in separate packages never collide.
    common = ["go", "test", "-race", "-count=1", "-timeout=12m", "-parallel=" + base["CHECK_PARALLEL"]]
    tests = {package: [] for package in packages}
    binary = Path(base["CI_TEST_BINARIES"]) / (name.rsplit("-", 1)[0] + ".test") if count > 1 else None
    if packages == [INSTALLER]:
        fixture = json.loads((Path(base["CI_TEST_BINARIES"]) / "installer.json").read_text())
        binary, env["GOFLAGS"] = Path(fixture["binary"]), fixture["GOFLAGS"]
    if binary:
        status, _, listing = runner.run("ci-list", [str(binary), "-test.timeout=12m", "-test.list=."], env, ROOT / packages[0].removeprefix(CLI.removesuffix("cmd/oberth")), capture=True)
        tests[packages[0]] = [line for line in listing.splitlines() if re.fullmatch(r"(?:Test|Fuzz|Example)\w*", line)]
    else:
        status, _, listing = runner.run("ci-list", [*common, "-json", "-list=.", *packages], env, capture=True)
        if not status:
            for line in listing.splitlines():
                event = json.loads(line)
                test = event.get("Output", "").strip()
                if re.fullmatch(r"(?:Test|Fuzz|Example)\w*", test):
                    tests[event["Package"]].append(test)
    if status:
        return status
    expected = [package + " " + test for package, names in tests.items() for test in names]
    selected = shard_plan(expected, count)[index] if expected else []
    (runner.artifacts / "ci-inventory.json").write_text(json.dumps({"all": sorted(expected), "selected": selected}, indent=2) + "\n")
    for package, names in tests.items():
        chosen = [test for test in names if package + " " + test in selected]
        # Packages without tests still compile once, and empty partitions match
        # nothing. Never let an empty regex turn into Go's default complete suite.
        if not chosen and (names or index != 0):
            continue
        command = (["go", "tool", "test2json", "-t", "-p", package, str(binary),
                    "-test.v=test2json", "-test.count=1", "-test.timeout=12m",
                    "-test.parallel=" + base["CHECK_PARALLEL"], "-test.run=" + run_pattern(chosen)]
                   if binary else [*common, "-json", "-run=" + run_pattern(chosen), package])
        status, events, _ = runner.run("ci-" + package.replace("/", "_"), command, env,
                                      ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth")))
        valid, line = coverage(chosen, events)
        print(package + ": " + line + " (exact-once=" + str(valid).lower() + ")", flush=True)
        if status or not valid:
            return status or 1
    return 0


def prepare_ci(runner, base):
    """Compile repeated race binaries once, using this run's writable volume."""
    directory = Path(base["CI_TEST_BINARIES"])
    directory.mkdir(parents=True, exist_ok=True)
    env = lane_environment(base, "prepare")
    status, _, listing = runner.run("go-list", ["go", "list", "./..."], env, capture=True)
    if status:
        return status
    plan = ci_package_plan(listing.splitlines())
    for name, package in (("cli", CLI), ("installer", INSTALLER)):
        fixture = directory / name
        fixture.mkdir()
        status, _, raw = runner.run(name + "-compile", ["go", "run", "-race", "../../hack/checkfixture/main.go", str(fixture)],
                                    env, ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth")), capture=True)
        if status:
            return status
        (directory / (name + ".json")).write_text(json.dumps(json.loads(raw)) + "\n")
    for name, (packages, count, index) in plan.items():
        if count == 1 or index != 0 or packages in ([CLI], [INSTALLER]):
            continue
        binary = directory / (name.rsplit("-", 1)[0] + ".test")
        status, _, _ = runner.run(name + "-compile", ["go", "test", "-race", "-c", "-o", str(binary), *packages], env)
        if status:
            return status
    return 0


def main(ci=None):
    base = dict(os.environ)
    artifacts = Path(base["CHECK_ARTIFACTS"])
    artifacts.mkdir(parents=True, exist_ok=True)
    runner = Runner(artifacts)
    for received in (signal.SIGTERM, signal.SIGINT):
        signal.signal(received, runner.stop)
    try:
        if ci == "prepare":
            with ThreadPoolExecutor(max_workers=1) as pool:
                return pool.submit(prepare_ci, runner, base).result()
        if ci is not None:
            # Keep launch/registration off the signal-handling thread here too.
            with ThreadPoolExecutor(max_workers=1) as pool:
                return pool.submit(run_ci_shard, runner, base, ci).result()
        with ThreadPoolExecutor(max_workers=4) as pool:
            # Signals run on the main thread; keep launch/registration on workers.
            env = lane_environment(base, "packages")
            status, _, packages = pool.submit(runner.run, "go-list", ["go", "list", "./..."],
                                              env, capture=True).result()
            if status:
                return status
            packages = packages.splitlines()
            if CLI not in packages or INSTALLER not in packages:
                raise ValueError("heavy packages missing from go list")
            common = ["go", "test", "-json", "-race", "-count=1", "-timeout=30m"]
            futures = [
                pool.submit(run_shards, runner, base, int(base["CHECK_SHARDS"]), int(base["CHECK_PARALLEL"])),
                pool.submit(runner.run, "go-packages", [*common, *(p for p in packages if p not in (CLI, INSTALLER))], env),
                pool.submit(runner.run, "go-installer", [*common, "-parallel=" + base["CHECK_PARALLEL"], INSTALLER],
                            lane_environment(base, "installer")),
                pool.submit(runner.run, "go-ordering", ["go", "-C", "test/ordering", "test", "-json", "-race",
                            "-count=1", "-timeout=10m", "./..."], lane_environment(base, "ordering")),
            ]
            results = [future.result() for future in futures]
        statuses = [value if isinstance(value, int) else value[0] for value in results]
        return next((status for status in statuses if status), 0)
    finally:
        runner.finish()


if __name__ == "__main__":
    if sys.argv[1:2] == ["--inventory"]:
        print("\n".join(inventory(sys.argv[2:])))
    else:
        sys.exit(main("prepare" if sys.argv[1:2] == ["--ci-prepare"] else sys.argv[2] if sys.argv[1:2] == ["--ci-shard"] else None))
