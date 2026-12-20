"""Run the complete Go suite, with one signed CLI binary and disjoint shards."""
from collections import Counter
from contextlib import ExitStack
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess
import sys
import threading
import time

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import ci_artifacts
from rw_gate import test_litter, untracked_files

ROOT = Path(__file__).resolve().parents[1]
CLI = "github.com/oberthci/oberth/cmd/oberth"
INSTALLER = "github.com/oberthci/oberth/internal/installer"
STORE = CLI.removesuffix("cmd/oberth") + "internal/store"
CONTROLLER = CLI.removesuffix("cmd/oberth") + "pkg/argoworkflow/controllertest"
CONTROLLER_CONSUMERS = (CLI, INSTALLER, CLI.removesuffix("cmd/oberth") + "internal/argojob",
                        CLI.removesuffix("cmd/oberth") + "pkg/argoworkflow")
MIGRATION_TEST = "TestMigrationReleaseCoverage"
TEST_LIMIT_SECONDS = 120
TEST_LIMIT_EXCEPTIONS = {
    (STORE, "TestObservationFleetBudgets"): (240, "124.96s with race in loaded run 869b1bbd; retain until measured below 120s under load"),
    (CLI.removesuffix("cmd/oberth") + "internal/service", "TestBusyIdentityPollsAndPromotesWithoutRetainedTasks"): (240, "174.16s with race in loaded shards; retain until measured below 120s under load"),
    (CLI, "TestComposedUpgradeRecordsCompletionWithoutReplayingOnAuditFailure"): (240, "real composed upgrade"),
    (CLI, "TestAuditReadsCompleteByteLimitedHistory"): (240, "reads about 4 MB of audit records under race across the reply limit"),
}
# A leaf shares the node with up to seven others, so its tests take several times
# their solo duration. This bound stops a hang; the 45-minute step deadline stays above it.
LEAF_TIMEOUT = "25m"
BROWSER_PACKAGES = (("cli", CLI), ("api", CLI.removesuffix("cmd/oberth") + "internal/api"),
                    ("service", CLI.removesuffix("cmd/oberth") + "internal/service"))


def shard_plan(names, count, weights=None):
    if count < 1 or len(names) != len(set(names)) or not names:
        raise ValueError("shards require unique, nonempty test names and a positive count")
    shards = [[] for _ in range(count)]
    if weights:
        if set(weights) - set(names) or any(type(value) not in (int, float) or not 0 < value < float("inf") for value in weights.values()):
            raise ValueError("test weights require known names and finite positive seconds")
        loads = [0] * count
        for name in sorted(names, key=lambda name: (-weights.get(name, 1), name)):
            slot = min(range(count), key=lambda slot: (loads[slot], len(shards[slot]), slot))
            shards[slot].append(name)
            loads[slot] += weights.get(name, 1)
        return [sorted(shard) for shard in shards]
    for name in sorted(names):
        slot = int.from_bytes(hashlib.sha256(name.encode()).digest()[:8], "big") % count
        shards[slot].append(name)
    return shards


def measured_seconds(package, names=None):
    weights = json.loads((ROOT / "hack/ci-test-weights.json").read_text()).get(package, {})
    if names is not None and sys.platform != "linux":
        # Own CI measures Linux tests that other platforms may exclude from the binary.
        return {name: weights[name] for name in set(names) & weights.keys()}
    return weights


def run_pattern(names):
    # An empty shard must match nothing, never the default (all tests).
    return "^(" + "|".join(re.escape(name) for name in names) + ")$" if names else "^$"


def test_passed(name, events):
    return any(e.get("Test") == name and e.get("Action") == "pass" for e in events)


def test_duration(event, counts):
    elapsed = event.get("Elapsed", 0)
    test, action = event.get("Test", ""), event.get("Action")
    if not test:
        return elapsed
    key = event["Package"], test
    if action == "run":
        counts[key] = False, 0
    elif action == "pause":
        counts[key] = True, counts.get(key, (False, 0))[1]
    elif action in ("pass", "fail", "skip"):
        parallel, longest = counts.pop(key, (False, 0))
        elapsed += longest
        if parallel and "/" in test:
            parent = event["Package"], test.rsplit("/", 1)[0]
            parent_parallel, previous = counts.get(parent, (False, 0))
            # Serial children are in Elapsed; successive parallel waves are queue time, deliberately excluded.
            counts[parent] = parent_parallel, max(previous, elapsed)
    return elapsed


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


def race_flags(base):
    # sqlite carries a copy of sync.Map. Without instrumentation that copy ends up in the whole binary
    # and the detector reports correct code, for example in encoding/json. The last matching flag wins.
    policy = "-gcflags=modernc.org/...=-race=false -gcflags=modernc.org/sqlite="
    flags = base.get("GOFLAGS", "")
    return flags if policy in flags else flags + " " + policy


def lane_environment(base, name):
    env = dict(base, GOFLAGS=race_flags(base))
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
        counts = {}
        slow = False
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
                            test = event.get("Test", "")
                            elapsed = test_duration(event, counts)
                            if test and "/" not in test and event.get("Action") in ("pass", "fail", "skip"):
                                limit, reason = TEST_LIMIT_EXCEPTIONS.get((event["Package"], test), (TEST_LIMIT_SECONDS, ""))
                                if elapsed > limit:
                                    slow = True
                                    detail = f" ({reason})" if reason else ""
                                    print(f"test limit: {event['Package']} {test} {elapsed:g}s > {limit}s{detail}", flush=True)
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
        status = (status if status >= 0 else 128 - status) or int(slow)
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
    directory = Path(env["GOTMPDIR"]) / "fixture"
    directory.mkdir(exist_ok=True)
    status, _, raw = runner.run("cli-compile", ["go", "run", "-race", "../../hack/checkfixture/main.go", str(directory)],
                                env, ROOT / "cmd/oberth", capture=True)
    if status:
        return status
    fixture = json.loads(raw)
    # Only the test executable embeds the fixture pin. Product builds keep caller overlays.
    env["GOFLAGS"] = fixture["GOFLAGS"]
    binary = fixture["binary"]
    status, _, listing = runner.run("cli-list", [binary, "-test.timeout=" + ("30m" if index is None else LEAF_TIMEOUT), "-test.list=."],
                                    ci_artifacts.test_environment(env, ROOT / "cmd/oberth"), ROOT / "cmd/oberth", capture=True)
    if status:
        return status
    names = [name for name in listing.splitlines() if name.startswith(("Test", "Fuzz", "Example"))]
    plan = shard_plan(names, count, None if index is None else measured_seconds("cmd/oberth", names))
    expected = names if index is None else plan[index]
    (runner.artifacts / "cli-before.txt").write_text("\n".join(sorted(expected)) + "\n")
    (runner.artifacts / "cli-shards.json").write_text(json.dumps(plan, indent=2) + "\n")

    def shard(slot, selected):
        shard_env = ci_artifacts.test_environment(lane_environment(env, f"shard-{slot}"), ROOT / "cmd/oberth")
        return runner.run(f"cli-shard-{slot}", test_events(CLI, binary, shard_env) + [
                          "-test.v=test2json", "-test.count=1", "-test.timeout=" + ("30m" if index is None else LEAF_TIMEOUT),
                          f"-test.parallel={parallel}", "-test.run=" + run_pattern(selected)],
                          shard_env, ROOT / "cmd/oberth")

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
    base = {key: value for key, value in base.items() if key not in ('OBERTH_STORE_TEST', 'OBERTH_ARGOJOB_TEST', 'OBERTH_CONTROLLER_TEST')}
    prepared = ci_artifacts.load(base["CI_PREPARED"], ROOT, base) if base.get("CI_PREPARED") else None
    env = lane_environment(base, name)
    env["GOFLAGS"] = env.get("GOFLAGS", "") + " -tags=ci_go"
    if prepared is None:
        status, _, listing = runner.run("go-list", ["go", "list", "./..."], env, capture=True)
        if status:
            return status
        listed = listing.splitlines()
    else:
        listed = list(prepared["packages"])
    packages, count, index = ci_shard(name, listed)
    if prepared is None and CONTROLLER in listed and any(package in CONTROLLER_CONSUMERS for package in packages):
        # A held-step repair invalidates the shared oracle. Build current inputs
        # privately before any test starts its own timeout or per-test clock.
        status, controller = prepare_controller(runner, env, Path(env["GOTMPDIR"]) / "controller")
        if status:
            return status
        base['OBERTH_CONTROLLER_TEST'] = env['OBERTH_CONTROLLER_TEST'] = str(controller)
    if packages == [CLI] and prepared is None:
        return run_shards(runner, dict(base, GOFLAGS=env["GOFLAGS"]), count, int(base["CHECK_PARALLEL"]), index)
    common = ["go", "test", "-race", "-count=1", "-timeout=" + LEAF_TIMEOUT, "-parallel=" + base["CHECK_PARALLEL"]]
    tests = {package: [] for package in packages}
    if prepared is not None:
        tests = {package: prepared["packages"][package]["names"] for package in packages}
    else:
        status, _, listing = runner.run("ci-list", [*common, "-json", "-list=.", *packages], env, capture=True)
        if status:
            return status
        for line in listing.splitlines():
            event = json.loads(line)
            test = event.get("Output", "").strip()
            if re.fullmatch(r"(?:Test|Fuzz|Example)\w*", test):
                tests[event["Package"]].append(test)
    if STORE in tests and MIGRATION_TEST not in tests[STORE]:
        raise ValueError("store test inventory requires " + MIGRATION_TEST)
    expected = [package + " " + test for package, names in tests.items() for test in names]
    weights = {}
    if len(packages) == 1:
        relative = packages[0].removeprefix(CLI.removesuffix('cmd/oberth'))
        weights = {packages[0] + " " + test: seconds for test, seconds in measured_seconds(relative, tests[packages[0]]).items()}
    selected = shard_plan(expected, count, weights)[index] if expected else []
    (runner.artifacts / "ci-inventory.json").write_text(json.dumps({"all": sorted(expected), "selected": selected}, indent=2) + "\n")
    result, failed = 0, []
    controller_binary = None
    if prepared is not None and prepared.get("controller") and any(package in CONTROLLER_CONSUMERS for package in tests):
        relative = prepared["controller"]
        controller_binary = ci_artifacts.copy_file(
            base["CI_PREPARED"], prepared, relative, Path(env["GOTMPDIR"]) / relative)
    for package, names in tests.items():
        chosen = [test for test in names if package + " " + test in selected]
        if not chosen and (names or index != 0):
            continue
        cwd = ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth"))
        command = [*common, "-json", "-run=" + run_pattern(chosen), package]
        test_env = ci_artifacts.test_environment(env, cwd if prepared is not None else None)
        if prepared is not None:
            relative = prepared["packages"][package]["binary"]
            if relative is None:
                continue  # This no-test package compiled successfully in preparation.
            binary = ci_artifacts.copy_file(base["CI_PREPARED"], prepared, relative, Path(env["GOTMPDIR"]) / relative)
            status, _, listing = runner.run("list-" + package.replace("/", "_"),
                                            [str(binary), "-test.timeout=" + LEAF_TIMEOUT, "-test.list=."],
                                            test_env, cwd, capture=True)
            if status:
                return status
            if Counter(test_names(listing)) != Counter(names):
                raise ValueError("compiled CI test inventory differs: " + package)
            if controller_binary is not None and package in CONTROLLER_CONSUMERS:
                test_env['OBERTH_CONTROLLER_TEST'] = str(controller_binary)
            if package == CLI:
                for name in ('store', 'argojob'):
                    relative = prepared["packages"][CLI.removesuffix('cmd/oberth') + 'internal/' + name]["binary"]
                    test_env['OBERTH_' + name.upper() + '_TEST'] = str(ci_artifacts.copy_file(
                        base["CI_PREPARED"], prepared, relative, Path(env["GOTMPDIR"]) / relative))
            command = test_events(package, binary, test_env) + [
                       "-test.v=test2json", "-test.count=1", "-test.timeout=" + LEAF_TIMEOUT,
                       "-test.parallel=" + base["CHECK_PARALLEL"], "-test.run=" + run_pattern(chosen)]
        status, events, _ = runner.run("ci-" + package.replace("/", "_"), command, test_env, cwd)
        valid, line = coverage(chosen, events)
        if package == STORE and MIGRATION_TEST in chosen:
            valid = valid and test_passed(MIGRATION_TEST, events)
        print(package + ": " + line + " (exact-once=" + str(valid).lower() + ")", flush=True)
        if status or not valid:
            result = result or status or 1
            failed.append(package)
    if failed:
        print("Failed Go packages: " + ", ".join(failed), flush=True)
    return result


def test_events(package, binary, env):
    # test2json ignores INT and QUIT, and its child inherits that. Restore them,
    # so interrupt tests see what "go test" gives them.
    # Resolve without launching through cmd/go, which adds Go/Git environment
    # defaults. Direct execution preserves the caller map without a secret carrier.
    tool = subprocess.check_output(["go", "tool", "-n", "test2json"], env=env, text=True, timeout=30).strip()
    restore = "import os,signal,sys; [signal.signal(s, signal.SIG_DFL) for s in (signal.SIGINT, signal.SIGQUIT)]; os.execv(sys.argv[1], sys.argv[1:])"
    return [tool, "-t", "-p", package, sys.executable, "-I", "-c", restore, str(binary), "-test.paniconexit0"]



def test_names(raw):
    return sorted(line for line in raw.splitlines() if re.fullmatch(r"(?:Test|Fuzz|Example)\w*", line))


def prepare_controller(runner, env, target):
    target.mkdir()
    status, _, raw = runner.run("prepare-controller", ["go", "run", "./hack/checkfixture/main.go", "--controller", str(target)],
                                env, ROOT, capture=True)
    return status, Path(json.loads(raw)["binary"]) if not status else None


def prepare_ci(runner, base):
    """Compile each ordinary race binary once before native shards start."""
    directory = Path(base["CI_PREPARED"])
    directory.mkdir(exist_ok=True)
    if (directory / "manifest.json").exists():
        raise ValueError("CI compilation output exists; use a fresh run directory")
    before = json.loads((directory / "context.json").read_text())
    env = lane_environment(base, "prepare")
    env["GOFLAGS"] = env.get("GOFLAGS", "") + " -tags=ci_go"
    status, _, listing = runner.run("prepare-packages", ["go", "list", "-race", "-json=ImportPath,TestGoFiles,XTestGoFiles", "./..."], env, capture=True)
    if status:
        return status
    test_files = package_test_files(listing)
    packages = list(test_files)
    ci_package_plan(packages)
    # Listing starts a race binary without running a test. Keep the race report
    # and remove only the default one-second shutdown delay.
    quick_race_env = dict(env, GORACE=(env.get("GORACE", "") + " atexit_sleep_ms=0").strip())
    list_env = ci_artifacts.test_environment(quick_race_env, ROOT)
    # The shards use Go stack traces, which rely on the runtime symbol table.
    # The controller oracle already links without DWARF; omit it here too.
    link_flags = [] if any(flag.startswith("-ldflags=") for flag in shlex.split(env["GOFLAGS"])) else ["-ldflags=-w"]
    link_command = ["go", "test", "-race", "-c", *link_flags, "-o"]

    def inventory(package, binary):
        cwd = ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth"))
        names = []
        if not binary.is_file() and test_files[package]:
            raise ValueError("CI compilation did not produce its test binary: " + package)
        if binary.is_file():
            name = hashlib.sha256(package.encode()).hexdigest()
            status, _, raw = runner.run(name + "-list", [str(binary), "-test.timeout=" + LEAF_TIMEOUT, "-test.list=."], dict(list_env, PWD=str(cwd)), cwd, capture=True)
            if status:
                return status, None
            names = test_names(raw)
        return 0, {"binary": str(binary.relative_to(directory)) if binary.is_file() else None,
                         "names": names, "cwd": str(cwd.relative_to(ROOT))}

    def compile_package(package):
        name = hashlib.sha256(package.encode()).hexdigest()
        target = directory / name
        target.mkdir()
        cwd = ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth"))
        if package in (CLI, INSTALLER):
            status, _, raw = runner.run(name + "-compile", ["go", "run", "-race", "../../hack/checkfixture/main.go", str(target)], quick_race_env, cwd, capture=True)
            if status:
                return status, None
            return inventory(package, Path(json.loads(raw)["binary"]))
        binary = target / "package.test"
        status, _, _ = runner.run(name + "-compile", [*link_command, str(binary), package], env)
        return (status, None) if status else inventory(package, binary)

    # One cmd/go invocation can reuse its build graph. Packages with colliding
    # output names still get explicit, private paths.
    outputs = {}
    for package in sorted(set(packages) - {CLI, INSTALLER}):
        parent, _, name = package.rpartition("/")
        if re.fullmatch(r"v(?:[2-9]|[1-9][0-9]+)", name) and parent:
            name = parent.rsplit("/", 1)[-1]
        outputs.setdefault(name + ".test", []).append(package)
    batched = {group[0]: name for name, group in outputs.items() if len(group) == 1}
    individual = [package for package in sorted(set(packages) - {CLI}) if package not in batched]

    def compile_batch():
        target = directory / "native"
        target.mkdir()
        status, _, _ = runner.run("prepare-native-compile", [*link_command, str(target), *batched], env)
        if status:
            return status, {}
        batch_rows = {}
        for package, filename in batched.items():
            status, batch_rows[package] = inventory(package, target / filename)
            if status:
                return status, {}
        return 0, batch_rows

    rows = {}
    # Warm the broad CLI dependency graph before two bounded link/list workers.
    # Up to three links can overlap within the existing six-CPU/eight-GiB Pod limit.
    if CLI in packages:
        status, rows[CLI] = compile_package(CLI)
        if status:
            return status
    result, controller = 0, None
    with ThreadPoolExecutor(max_workers=2) as pool:
        # Queue the controller and batch before the individual package links.
        oracle = pool.submit(prepare_controller, runner, env, directory / "controller") if CONTROLLER in packages else None
        batch = pool.submit(compile_batch) if batched else None
        pending = {package: pool.submit(compile_package, package) for package in individual}
        if batch is not None:
            result, batch_rows = batch.result()
            rows.update(batch_rows)
        for package, future in pending.items():
            status, row = future.result()
            result = result or status
            rows[package] = row
        if oracle is not None:
            status, controller = oracle.result()
            result = result or status
            controller = str(controller.relative_to(directory)) if controller is not None else None
    if result:
        return result
    ci_artifacts.publish(directory, ROOT, base, before, rows, controller)
    return 0


def package_test_files(raw):
    packages = {}
    decoder = json.JSONDecoder()
    while raw.strip():
        row, end = decoder.raw_decode(raw.lstrip())
        raw = raw.lstrip()[end:]
        package = row["ImportPath"]
        if package in packages:
            raise ValueError("duplicate Go package inventory: " + package)
        packages[package] = set(row.get("TestGoFiles", []) + row.get("XTestGoFiles", []))
    return packages


def audit_browser_ownership(runner, base):
    """Every excluded test file needs the browser executor's declared owner."""
    env = lane_environment(base, "browser-ownership")
    inventories = []
    for name, flags in (("full", ""), ("native", " -tags=ci_go")):
        status, _, raw = runner.run("browser-packages-" + name,
                                    ["go", "list", "-race", "-json=ImportPath,TestGoFiles,XTestGoFiles", "./..."],
                                    dict(env, GOFLAGS=env.get("GOFLAGS", "") + flags), capture=True)
        if status:
            return status
        packages = package_test_files(raw)
        ci_package_plan(list(packages))
        inventories.append(packages)
    full, native = inventories
    browser_packages = {package for _, package in BROWSER_PACKAGES}
    if len(browser_packages) != len(BROWSER_PACKAGES) or len({name for name, _ in BROWSER_PACKAGES}) != len(BROWSER_PACKAGES):
        raise ValueError("browser package owners must be unique")
    rows = []
    for package in sorted(full):
        excluded, added = full[package] - native[package], native[package] - full[package]
        if added or excluded and package not in browser_packages:
            raise ValueError("unowned ci_go test files: " + package + " "
                             + repr({"excluded": sorted(excluded), "added": sorted(added)}))
        rows.append({"package": package, "go": sorted(native[package]), "browser": sorted(excluded)})
    (runner.artifacts / "browser-ownership.json").write_text(json.dumps(rows, indent=2) + "\n")
    return 0


def prepare_browser(runner, base):
    """Keep tool tests in the browser executor; derive both lanes from binaries."""
    status = audit_browser_ownership(runner, base)
    if status:
        return status
    directory = Path(base["CI_TEST_BINARIES"]) / "browser"
    directory.mkdir()
    env = lane_environment(base, "browser-prepare")
    ordinary = None
    if base.get("CI_NATIVE_INVENTORY"):
        ordinary = json.loads((Path(base["CI_NATIVE_INVENTORY"]) / "manifest.json").read_text())
        current = ci_artifacts.context(ROOT, base)
        identity = ordinary["context"]
        if identity["source"] != current["source"] or identity["flags"] != current["flags"] or any(
                identity["go"][key] != current["go"][key] for key in ("GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED")):
            raise ValueError("browser and ordinary CI compilation inputs differ")
    rows = []
    for name, package in BROWSER_PACKAGES:
        cwd = ROOT / package.removeprefix(CLI.removesuffix("cmd/oberth"))
        binary = directory / (name + ".test")
        if name == "cli":
            fixture = directory / "cli"
            fixture.mkdir()
            status, _, raw = runner.run("browser-cli-compile", ["go", "run", "-race", "../../hack/checkfixture/main.go", str(fixture)], env, cwd, capture=True)
            if status:
                return status
            binary = Path(json.loads(raw)["binary"])
        else:
            status, _, _ = runner.run("browser-" + name + "-compile", ["go", "test", "-race", "-c", "-o", str(binary), package], env)
            if status:
                return status
        status, _, full = runner.run("browser-" + name + "-list", [str(binary), "-test.list=."], ci_artifacts.test_environment(env, cwd), cwd, capture=True)
        if status:
            return status
        command = ["go", "test", "-race", "-list=.", package]
        native_env = dict(env, GOFLAGS=env.get("GOFLAGS", "") + " -tags=ci_go")
        if ordinary is None:
            status, _, native = runner.run("browser-" + name + "-native-list", command, native_env, cwd, capture=True)
        else:
            status, native = 0, "\n".join(ordinary["packages"][package]["names"])
        if status:
            return status
        full, native = test_names(full), test_names(native)
        browser = sorted(set(full) - set(native))
        if not browser or not set(native) < set(full) or len(full) != len(set(full)) or len(native) != len(set(native)):
            raise ValueError("browser test inventory must partition the complete binary")
        rows.append({"package": package, "cwd": str(cwd.relative_to(ROOT)), "binary": str(binary),
                     "all": full, "go": native, "browser": browser})
    (directory / "inventory.json").write_text(json.dumps(rows, indent=2) + "\n")
    return 0


def run_browser(runner, base):
    prepared = ci_artifacts.load(base["CI_PREPARED"], ROOT, base) if base.get("CI_PREPARED") else None
    status = prepare_browser(runner, base) if prepared is None else 0
    if status:
        return status
    if prepared is not None and set(prepared["packages"]) != {p for _, p in BROWSER_PACKAGES}:
        raise ValueError("compiled browser package inventory differs")
    rows = (json.loads((Path(base["CI_TEST_BINARIES"]) / "browser/inventory.json").read_text())
            if prepared is None else list(prepared["packages"].values()))
    result = 0
    failed = []
    for row in rows:
        binary = row["binary"]
        if prepared is not None:
            binary = str(ci_artifacts.copy_file(base["CI_PREPARED"], prepared, binary,
                                               Path(base["CI_TEST_BINARIES"]) / binary))
            status, _, listing = runner.run("browser-list-" + row["cwd"].replace("/", "_"),
                                            [binary, "-test.timeout=" + LEAF_TIMEOUT, "-test.list=."],
                                            ci_artifacts.test_environment(base, ROOT / row["cwd"]), ROOT / row["cwd"], capture=True)
            if status:
                return status
            if Counter(test_names(listing)) != Counter(row["all"]):
                raise ValueError("compiled browser test inventory differs")
        env = ci_artifacts.test_environment(lane_environment(base, "browser-run"), ROOT / row["cwd"])
        command = test_events(row["package"], binary, env) + [
                   "-test.v=test2json", "-test.count=1", "-test.timeout=" + LEAF_TIMEOUT, "-test.parallel=2",
                   "-test.run=" + run_pattern(row["browser"])]
        status, events, _ = runner.run("browser-" + row["cwd"].replace("/", "_"), command,
                                      env, ROOT / row["cwd"])
        valid, line = coverage(row["browser"], events)
        print(row["package"] + ": browser " + line + " (exact-once=" + str(valid).lower() + ")", flush=True)
        if status or not valid or any(event.get("Action") == "skip" for event in events):
            result = result or status or 1
            failed.append(row["package"])
    if failed:
        print("Failed browser packages: " + ", ".join(failed), flush=True)
    return result


def prepare_browser_ci(runner, base):
    directory = Path(base["CI_PREPARED"])
    directory.mkdir(exist_ok=True)
    before = json.loads((directory / "context.json").read_text())
    ordinary = json.loads((Path(base["CI_NATIVE_INVENTORY"]) / "manifest.json").read_text())
    if ordinary["context"]["source"] != before["source"]:
        raise ValueError("browser preparation source differs")
    ci_artifacts.copy_tools(base["CI_NATIVE_INVENTORY"], ordinary, directory)
    # The product crosses pinned executor images; fail here if its loader/ABI
    # cannot run in the browser image, before any consumer can receive it.
    status, _, _ = runner.run("browser-product-runtime", [str(directory / "oberth"), "--help"],
                              ci_artifacts.test_environment(base, ROOT))
    if status:
        return status
    status = prepare_browser(runner, dict(base, CI_TEST_BINARIES=str(directory)))
    if status:
        return status
    rows = json.loads((directory / "browser/inventory.json").read_text())
    for row in rows:
        row["binary"] = str(Path(row["binary"]).relative_to(directory))
    ci_artifacts.publish(directory, ROOT, base, before, {row["package"]: row for row in rows})
    return 0


def run_ordering(runner, base):
    return runner.run("go-ordering", ["go", "-C", "test/ordering", "test", "-json", "-race",
                                     "-count=1", "-timeout=10m", "./..."], lane_environment(base, "ordering"))


def run_stages(ci=None):
    base = dict(os.environ)
    artifacts = Path(base["CHECK_ARTIFACTS"])
    artifacts.mkdir(parents=True, exist_ok=True)
    runner = Runner(artifacts)
    for received in (signal.SIGTERM, signal.SIGINT):
        signal.signal(received, runner.stop)
    try:
        if ci in ("ordering", "store-check"):
            with ThreadPoolExecutor(max_workers=1) as pool:
                if ci == "ordering":
                    return pool.submit(run_ordering, runner, base).result()[0]
                return pool.submit(runner.run, "store-check", ["go", "test", "-json", "-race", "-count=1",
                                   "-timeout=10m", "./cmd/oberth", "-run", "^TestComposedStoreRefusesConditionedPathFromBranchPod$"],
                                   lane_environment(base, "store-check")).result()[0]
        if ci == "prepare":
            with ThreadPoolExecutor(max_workers=1) as pool:
                return pool.submit(prepare_ci, runner, base).result()
        if ci == "prepare-browser":
            with ThreadPoolExecutor(max_workers=1) as pool:
                return pool.submit(prepare_browser_ci, runner, base).result()
        if ci == "browser":
            with ThreadPoolExecutor(max_workers=1) as pool:
                return pool.submit(run_browser, runner, base).result()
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
                pool.submit(run_ordering, runner, base),
            ]
            results = [future.result() for future in futures]
        migration_passed = test_passed(MIGRATION_TEST,
                                     (event for value in results if not isinstance(value, int)
                                      for event in value[1] if event.get("Package") == STORE))
        if not migration_passed:
            print("store suite requires passing " + MIGRATION_TEST, flush=True)
        statuses = [value if isinstance(value, int) else value[0] for value in results] + [int(not migration_passed)]
        return next((status for status in statuses if status), 0)
    finally:
        runner.finish()


def main(ci=None):
    before = untracked_files(ROOT)
    try:
        status = run_stages(ci)
    finally:
        # Stages share the tree and overlap: a file that one of them still uses
        # says nothing about another. Judge only what all of them leave behind.
        litter = test_litter(ROOT, before, Path(os.environ["CHECK_ARTIFACTS"]))
    return status or int(litter)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--inventory"]:
        print("\n".join(inventory(sys.argv[2:])))
    else:
        sys.exit(main(sys.argv[2] if sys.argv[1:2] == ["--ci-shard"] else None))
