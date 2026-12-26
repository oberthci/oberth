"""Deciding probes for check ordering, concurrency, isolation and shard coverage."""
from collections import Counter
import contextlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import check_go
from tools.gate_signal import running

ROOT = Path(__file__).resolve().parents[1]
SQL_RACE_FLAGS = ("-gcflags=modernc.org/...=-race=false", "-gcflags=modernc.org/sqlite=")


class Shards(unittest.TestCase):
    def test_partition_covers_every_name_once_and_is_stable(self):
        names = [f"TestCommand{i}" for i in range(863)] + ["FuzzCommand", "Example_command"]
        for count in (1, 4, 6, 12):
            plan = check_go.shard_plan(names, count)
            self.assertEqual(Counter(names), Counter(name for shard in plan for name in shard))
            self.assertEqual(plan, check_go.shard_plan(list(reversed(names)), count))
            for name in names:
                self.assertEqual(1, sum(bool(re.fullmatch(check_go.run_pattern(shard), name)) for shard in plan))
        self.assertFalse(re.fullmatch(check_go.run_pattern([]), "TestCommand"))

    def test_empty_or_duplicate_inventory_is_refused(self):
        for names, count in (([], 6), (["TestOne", "TestOne"], 6), (["TestOne"], 0)):
            with self.assertRaises(ValueError):
                check_go.shard_plan(names, count)

    def test_inventory_compares_listing_with_actual_runs(self):
        with tempfile.TemporaryDirectory() as directory:
            listing, ran = (Path(directory) / name for name in ("listing", "ran"))
            names = ["TestOne", "FuzzTwo", "Example_three", "Example"]
            listing.write_text("".join(json.dumps({"Package": "probe", "Action": "output", "Output": name + "\n"}) + "\n"
                                       for name in [*names, "BenchmarkExcluded", "ok probe"]))
            ran.write_text("".join(json.dumps({"Package": "probe", "Action": "run", "Test": name}) + "\n"
                                   for name in [*names, "TestOne/child"]))
            self.assertEqual(["probe " + name for name in sorted(names)], check_go.inventory([listing]))
            self.assertEqual(check_go.inventory([listing]), check_go.inventory([ran]))

    def test_coverage_requires_one_start_and_completion_per_test(self):
        names = ["TestOne", "TestTwo", "FuzzThree", "Example_four"]
        events = [{"Test": name, "Action": action} for name in names for action in ("run", "pass")]
        events += [{"Test": "TestOne/subtest", "Action": "run"}]
        self.assertEqual((True, "tests run: 4/4"), check_go.coverage(names, events))
        for broken in (events[1:], events + events[:2], events + [{"Test": "TestExtra", "Action": "run"}], events[:-2]):
            self.assertFalse(check_go.coverage(names, broken)[0])
        events[1]["Action"] = "skip"
        self.assertTrue(check_go.coverage(names, events)[0])

    def test_generic_coverage_keeps_skip_semantics_outside_the_store_owner(self):
        name = check_go.MIGRATION_TEST
        events = [{"Test": name, "Action": action} for action in ("run", "skip")]
        self.assertTrue(check_go.coverage([name], events)[0])

    def test_runner_keeps_failure_and_package_wall_time(self):
        with tempfile.TemporaryDirectory() as directory:
            runner = check_go.Runner(Path(directory))
            probe = 'import json; print(json.dumps({"Action":"fail", "Package":"probe", "Elapsed":1.25})); raise SystemExit(17)'
            status, _, _ = runner.run("probe", [sys.executable, "-I", "-c", probe], os.environ)
            runner.finish()
            self.assertEqual(17, status)
            self.assertIn("package=probe wall=1.250s status=fail", (Path(directory) / "go-packages.clock").read_text())

    def test_top_level_time_limit_fails_successful_commands_without_waiting(self):
        for test, action, elapsed, code in (("TestSlow", "pass", 120.01, 0),
                                            ("TestSlow", "fail", 121, 17),
                                            ("TestSlow", "skip", 121, 0),
                                            ("TestAtLimit", "pass", 120, 0),
                                            ("TestParent/child", "pass", 121, 0),
                                            (None, "pass", 121, 0)):
            with self.subTest(test=test, action=action), tempfile.TemporaryDirectory() as directory:
                event = dict(Package="probe", Action=action, Elapsed=elapsed)
                if test is not None:
                    event["Test"] = test
                probe = "print(" + repr(json.dumps(event)) + "); raise SystemExit(" + str(code) + ")"
                with contextlib.redirect_stdout(io.StringIO()) as output:
                    status, events, _ = check_go.Runner(Path(directory)).run(
                        "elapsed", [sys.executable, "-I", "-c", probe], os.environ)
                slow = test == "TestSlow"
                self.assertEqual(code or int(slow), status)
                self.assertEqual([event], events)
                lines = [line for line in output.getvalue().splitlines() if line.startswith("test limit:")]
                self.assertEqual(int(slow), len(lines))
                if slow:
                    self.assertIn("probe TestSlow", lines[0])
                    self.assertIn("> 120s", lines[0])

    def test_cancelled_runner_never_starts_queued_commands(self):
        for received in (signal.SIGTERM, signal.SIGINT):
            with self.subTest(signal=received), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                runner = check_go.Runner(root)
                with self.assertRaises(SystemExit) as stopped:
                    runner.stop(received, None)
                self.assertEqual(128 + received, stopped.exception.code)
                status, _, _ = runner.run("queued", [sys.executable, "-I", "-c",
                                          "from pathlib import Path; Path('started').touch()"], os.environ, cwd=root)
                self.assertEqual(128 + received, status)
                self.assertFalse((root / "started").exists(), "cancelled runner started queued work")

    def test_go_lanes_have_disjoint_scratch(self):
        with tempfile.TemporaryDirectory() as directory, tempfile.TemporaryDirectory(prefix="oc.", dir="/tmp") as short:
            base = {"GOTMPDIR": str(Path(directory) / ("build-" + "x" * 100)), "TMPDIR": short}
            lanes = [check_go.lane_environment(base, name) for name in ("packages", "installer", "ordering", "shard-0", "shard-1")]
            paths = [lane[key] for lane in lanes for key in ("GOTMPDIR", "TMPDIR", "GOLANGCI_LINT_CACHE")]
            self.assertEqual(len(paths), len(set(paths)))
            self.assertTrue(all(Path(path).is_dir() for path in paths))
            for lane in lanes:
                profile = Path(lane["TMPDIR"]) / ("browser-" + "x" * 24)
                profile.mkdir()
                with socket.socket(socket.AF_UNIX) as singleton:
                    singleton.bind(str(profile / "SingletonSocket"))

    def test_sql_race_flag_is_test_only_and_inherited_once(self):
        with tempfile.TemporaryDirectory() as directory:
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory,
                        GOFLAGS="-p=2 -buildvcs=false")
            env = check_go.lane_environment(base, "sql")
            nested = check_go.lane_environment(env, "nested")
            self.assertEqual(["-p=2", "-buildvcs=false", *SQL_RACE_FLAGS], env["GOFLAGS"].split())
            self.assertEqual(env["GOFLAGS"], nested["GOFLAGS"])
            self.assertEqual("-p=2 -buildvcs=false", base["GOFLAGS"])

    def test_sql_race_flags_stay_single_behind_later_flags(self):
        flags = check_go.race_flags({"GOFLAGS": "-p=2"})
        self.assertEqual(" ".join(["-p=2", *SQL_RACE_FLAGS]), flags)
        for later in (" -tags=ci_go", " '-overlay=/a b/caller.json'"):
            with self.subTest(later=later):
                self.assertEqual(flags + later, check_go.race_flags({"GOFLAGS": flags + later}))

    def test_uninstrumented_sql_packages_carry_no_shared_synchronization(self):
        # The linker keeps the largest copy of a generic function. The instrumented sync/atomic methods are
        # larger than the plain ones; the other packages named here only compute.
        harmless = {"sync/atomic", "reflect", "slices", "cmp"}
        policy = check_go.race_flags({}).split()
        env = dict(os.environ, GOFLAGS=check_go.race_flags(os.environ))
        listing = subprocess.check_output(
            ["go", "list", "-race", "-deps", "-export", "-f", '{{.ImportPath}}{{"\t"}}{{.Standard}}{{"\t"}}{{.Export}}',
             "modernc.org/sqlite"], cwd=ROOT, env=env, text=True, timeout=120)
        packages = [line.split("\t") for line in listing.splitlines()]
        stdlib = {name for name, standard, _ in packages if standard == "true"}
        archives = {archive: name for name, _, archive in packages
                    if name.startswith("modernc.org/") and f"-gcflags={name}=" not in policy}
        self.assertIn("modernc.org/libc", archives.values())
        symbols = subprocess.check_output(["go", "tool", "nm", *archives], cwd=ROOT, env=env, text=True, timeout=60)
        offenders = set()
        for line in symbols.splitlines():
            archive, _, entry = line.partition(":\t")
            match = re.match(r"\s*\S+ [Tt] (\S.*\[go\.shape\..*)", entry)
            if match and match[1].partition(".")[0] in stdlib - harmless:
                offenders.add((archives[archive], match[1].split("[")[0]))
        self.assertEqual([], sorted(offenders), "instrument these packages in check_go.race_flags")

    def test_sql_lane_still_detects_oberth_races_and_nested_go_inherits_flags(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "probe_test.go"
            source.write_text('''package store
import (
    "database/sql"
    "os/exec"
    "strings"
    "sync"
    "testing"
    _ "modernc.org/sqlite"
)
func TestSQLRaceProbe(t *testing.T) {
    out, err := exec.Command("go", "env", "GOFLAGS").Output()
    if err != nil || !strings.Contains(string(out), ''' + json.dumps(" ".join(SQL_RACE_FLAGS)) + ''') {
        t.Fatal("nested go lost test flags", err, string(out))
    }
    db, err := sql.Open("sqlite", ":memory:")
    if err != nil { t.Fatal(err) }; defer db.Close()
    if _, err := db.Exec("SELECT 1"); err != nil { t.Fatal(err) }
    var shared int
    var workers sync.WaitGroup
    start := make(chan struct{})
    for i := 0; i < 2; i++ {
        workers.Go(func() { <-start; for j := 0; j < 1000; j++ { shared++ } })
    }
    close(start); workers.Wait()
    t.Log(shared)
}
''')
            overlay = root / "overlay.json"
            store = ROOT / "internal/store"
            # The probe needs the production package and SQLite. Other store
            # test files never run in this command and add a separate link graph.
            files = {str(path): "" for path in store.glob("*_test.go")}
            files[str(store / "sqlrace_probe_test.go")] = str(source)
            overlay.write_text(json.dumps({"Replace": files}))
            env = check_go.lane_environment(dict(os.environ, GOTMPDIR=directory, TMPDIR=directory), "probe")
            runner = check_go.Runner(root)
            status, _, _ = runner.run("race", ["go", "test", "-race", "-json", "-count=1",
                                             "-overlay=" + str(overlay), "-run=^TestSQLRaceProbe$", "./internal/store"], env, ROOT)
            self.assertNotEqual(0, status)
            log = (root / "race.log").read_text()
            self.assertIn("WARNING: DATA RACE", log)
            self.assertIn("probe_test.go:", log)
            self.assertIn(check_go.CLI.removesuffix("cmd/oberth") + "internal/store", log)
            self.assertNotIn("nested go lost test flags", log)

    def test_local_suite_requires_migration_coverage_to_pass(self):
        for action in ("pass", "skip", "fail", "missing"):
            with self.subTest(action=action), tempfile.TemporaryDirectory() as directory:
                def probe(runner, name, args, env, cwd=None, capture=False):
                    if name == "go-list":
                        return 0, [], "\n".join((check_go.CLI, check_go.INSTALLER, check_go.STORE))
                    events = [dict(Package=check_go.STORE, Test=check_go.MIGRATION_TEST, Action=action)]
                    return 0, events if name == "go-packages" and action != "missing" else [], ""
                with patch.dict(os.environ, CHECK_ARTIFACTS=directory, GOTMPDIR=directory,
                                TMPDIR=directory, CHECK_PARALLEL="2", CHECK_SHARDS="2"), \
                        patch.object(check_go.Runner, "run", probe), patch.object(check_go.signal, "signal"), \
                        patch.object(check_go, "run_shards", return_value=0):
                    self.assertEqual(int(action != "pass"), check_go.run_stages())

    def test_go_runner_keeps_every_package_and_propagates_each_failure(self):
        names = ["TestOne", "TestTwo", "TestNested", "FuzzSeed", "Example_four"]
        failing_shard = next(f"cli-shard-{i}" for i, shard in enumerate(check_go.shard_plan(names, 4)) if shard)
        for broken in ("", "go-list", "cli-compile", "cli-list", failing_shard, "go-installer", "go-packages", "go-ordering"):
            with self.subTest(stage=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                artifacts = root / "artifacts"
                artifacts.mkdir()
                overlay = root / "overlay.json"
                overlay.write_text(json.dumps({"Replace": {}}))
                fixture_flags = "-overlay=" + str(overlay)
                calls = []

                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append((name, args, env))
                    self.assertEqual("1", env["OBERTH_REQUIRE_HOLD_NAMESPACES"])
                    if name == "go-list":
                        return (19 if broken == name else 0), [], "\n".join([check_go.CLI, check_go.INSTALLER, check_go.STORE, "probe/other"]) + "\n"
                    if name == "cli-compile":
                        return (19 if broken == name else 0), [], json.dumps({"binary": str(root / "oberth-fixture.test"), "GOFLAGS": fixture_flags})
                    if name == "cli-list":
                        self.assertEqual(str(check_go.ROOT / "cmd/oberth"), env["PWD"])
                        self.assertFalse(any(key in env for key in check_go.ci_artifacts.HANDOFF_ENV))
                        return (19 if broken == name else 0), [], "\n".join(names + ["BenchmarkNotRun"]) + "\n"
                    events = ([{"Package": check_go.STORE, "Test": check_go.MIGRATION_TEST, "Action": "pass"}]
                              if name == "go-packages" else [])
                    if name.startswith("cli-shard-"):
                        pattern = next(arg.removeprefix("-test.run=") for arg in args if arg.startswith("-test.run="))
                        selected = [test for test in names if re.fullmatch(pattern, test)]
                        events = [{"Test": test, "Action": action} for test in selected for action in ("run", "pass")]
                        self.assertEqual(" ".join([fixture_flags, *SQL_RACE_FLAGS]), env["GOFLAGS"])
                        self.assertIn("-test.parallel=12", args)
                        self.assertIn("-test.timeout=30m", args)
                    return (19 if broken == name else 0), events, ""

                with patch.dict(os.environ, CHECK_ARTIFACTS=str(artifacts), GOTMPDIR=directory,
                                TMPDIR=str(root / "tmp"), CHECK_P="3", CHECK_PARALLEL="12", CHECK_SHARDS="4", OBERTH_REQUIRE_HOLD_NAMESPACES="1"), \
                        patch.object(check_go.Runner, "run", probe), patch.object(check_go.signal, "signal"), \
                        patch.object(check_go, "test_litter", return_value=False):  # the live checkout is not under test
                    self.assertEqual(19 if broken else 0, check_go.main())
                if broken != "go-list":
                    stages = [name for name, _, _ in calls]
                    self.assertTrue({"go-packages", "go-installer", "go-ordering"}.issubset(stages))
                    normal = next(args for name, args, _ in calls if name == "go-packages")
                    self.assertIn("probe/other", normal)
                    self.assertNotIn(check_go.CLI, normal)
                    self.assertNotIn(check_go.INSTALLER, normal)
                if not broken:
                    self.assertEqual((artifacts / "cli-before.txt").read_text(), (artifacts / "cli-after.txt").read_text())


PROBE = '''import json, os, pathlib, subprocess, sys, time
args = sys.argv[1:]
root = pathlib.Path(os.environ["PROBE_ROOT"])
program = pathlib.Path(sys.argv[0]).name
if program == "go":
    if args[:2] == ["env", "GOCACHE"]:
        print(root / "cache")
        raise SystemExit(0)
    if args[:2] == ["env", "GOVERSION"]:
        print(os.environ.get("PROBE_GO_VERSION", "go1.26.10"))
        raise SystemExit(0)
    if args[:1] == ["build"]:
        pathlib.Path(args[args.index("-o") + 1]).write_text("product")
    stage = "short-clocks" if "./hack/guards" in args else "examples" if "./pkg/argoworkflow" in args else "product" if "build" in args else "store" if "test" in args else "vet"
elif program == "linter":
    if args == ["version", "--short"]:
        print(os.environ.get("PROBE_LINT_VERSION", "2.8.0"))
        raise SystemExit(0)
    stage = "lint"
elif "hack/git_fixtures.py" in args: stage = "git-inputs"
elif "git-floor" in args: stage = "git-floor"
elif "hack/hold_isolation.py" in args: stage = "isolation"
elif "parity.py" in " ".join(args): stage = "parity"
elif "hack/plans" in args: stage = "plans"
elif "test_check*.py" in args: stage = "check-tests"
elif "hack/guards/run.py" in args: stage = "guards"
elif "test_ui.py" in args: stage = "ui-units"
elif "test_docs.py" in args: stage = "docs-symbols"
elif "hack/check_go.py" in args: stage = "store" if args[-1] in ("ordering", "store-check") else "go"
elif "ui" in args: stage = "ui"
else: stage = "python"
if stage == "git-inputs": print(root / "git-fixtures")
if stage == "store": print("--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (0.01s)")
record = dict(stage=stage, args=args, pid=os.getpid(), group=os.getpgrp(), **{key:os.environ.get(key) for key in
              ("GOTMPDIR", "TMPDIR", "GOLANGCI_LINT_CACHE", "GOFLAGS", "OBERTH_UI_ARTIFACTS", "OBERTH_CLI")})
fd = os.open(root / "events", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
os.write(fd, (json.dumps(record)+"\\n").encode())
os.close(fd)
if stage in os.environ.get("PROBE_BLOCK", "").split(","):
    if stage == "go" and os.environ.get("PROBE_REAL_RUNNER"):
        os.execv(sys.executable, [sys.executable, "-I", str(root / "runner.py")])
    raise SystemExit(subprocess.call([sys.executable, "-I", str(root / "block.py"), stage]))
if stage == "python" and os.environ.get("PROBE_REQUIRE_PRODUCT"):
    assert pathlib.Path(os.environ["OBERTH_CLI"]).is_file(), "Python lane lost its fresh CLI"
if stage in ("go", "python", "ui"):
    (root / stage).touch()
    deadline = time.monotonic() + 30
    while not all((root / name).exists() for name in ("go", "python", "ui")):
        if time.monotonic() > deadline: raise SystemExit(91)
        time.sleep(0.01)
if stage == os.environ.get("PROBE_FAIL"): raise SystemExit(19)
'''


RUNNER_DELEGATE = '''import os, sys
if "hack/check_go.py" in sys.argv and sys.argv[-1] in ("ordering", "store-check"):
    os.execv(sys.executable, [sys.executable, *sys.argv[1:]])
'''

BLOCK = '''import json, os, pathlib, signal, sys, time
root = pathlib.Path(os.environ["PROBE_ROOT"])
stage = sys.argv[1]
received = False
def stop(signum, frame):
    global received
    received = True
    (root / (stage + "-signalled")).touch()
for sig in (signal.SIGTERM, signal.SIGINT):
    signal.signal(sig, signal.SIG_IGN if os.environ.get("PROBE_STUBBORN") else stop)
paths = [os.environ[key] for key in ("GOTMPDIR", "TMPDIR", "GOLANGCI_LINT_CACHE")]
ready = root / (stage + "-record")
ready.write_text(json.dumps(dict(pid=os.getpid(), group=os.getpgrp(), paths=paths)))
ready.replace(root / (stage + "-ready"))
while not received or not (root / "release").exists(): time.sleep(0.01)
time.sleep(0.25)
(root / (stage + "-exited")).write_text(json.dumps(dict(scratch_present=all(pathlib.Path(p).is_dir() for p in paths))))
'''


RUNNER = '''from concurrent.futures import ThreadPoolExecutor
import os, pathlib, signal, sys
root = pathlib.Path(os.environ["PROBE_ROOT"])
sys.path.insert(0, str(root / "hack"))
import check_go
runner = check_go.Runner(pathlib.Path(os.environ["CHECK_ARTIFACTS"]))
for sig in (signal.SIGTERM, signal.SIGINT): signal.signal(sig, runner.stop)
try:
    with ThreadPoolExecutor(max_workers=1) as pool:
        pool.submit(runner.run, "cancel-probe", [sys.executable, "-I", str(root / "block.py"), "go"], os.environ, root).result()
finally: runner.finish()
'''


LAUNCH = '''import json, os, pathlib, signal, sys, threading, time
root = pathlib.Path(os.environ["PROBE_ROOT"])
sys.path.insert(0, str(root / "hack"))
import check_go
paused = False
def trace(frame, event, arg):
    global paused
    if paused or event != "line" or frame.f_code != check_go.Runner.run.__code__:
        return trace
    child = frame.f_locals.get("child")
    if frame.f_locals.get("name") != "go-list" or child is None:
        return trace
    registered = child in frame.f_locals["self"].children
    if registered != (os.environ["PROBE_REGISTRATION"] == "after"):
        return trace
    paused = True
    record = dict(pid=child.pid, registered=registered, thread=threading.current_thread().name)
    temporary = root / "launch-record"
    temporary.write_text(json.dumps(record))
    temporary.replace(root / "launch-paused")
    while not (root / "launch-release").exists(): time.sleep(0.01)
    return trace
stop = check_go.Runner.stop
def received(self, signum, frame):
    (root / "launch-signalled").touch()
    stop(self, signum, frame)
check_go.Runner.stop = received
sys.settrace(trace)
threading.settrace(trace)
sys.exit(check_go.main())
'''


class CheckFlow(unittest.TestCase):
    def test_cpu_default_is_bounded_and_can_be_overridden(self):
        with tempfile.TemporaryDirectory() as directory:
            nproc = Path(directory) / "nproc"
            for cores, expected in ((2, "1"), (20, "6"), (64, "8")):
                nproc.write_text(f"#!/bin/sh\nprintf '{cores}\\n'\n")
                nproc.chmod(0o755)
                env = dict(os.environ, PATH=directory + os.pathsep + os.environ["PATH"], CHECK_P="", GOTMPDIR=directory)
                result = subprocess.run(["bash", "-c", 'source hack/steps.sh; printf "%s" "$CHECK_P"'],
                                        cwd=ROOT, env=env, text=True, capture_output=True, check=True)
                self.assertEqual(expected, result.stdout)

    def fixture(self, p="3", browser=True):
        directory = Path(self.enterContext(tempfile.TemporaryDirectory())) / ("checkout-" + "x" * 80)
        directory.mkdir()
        subprocess.run(["git", "init", "-q"], cwd=directory, check=True)
        (directory / "hack").mkdir()
        (directory / "bin").mkdir()
        for name in ("check.sh", "steps.sh", "check-group.sh", "check_go.py", "ci_artifacts.py", "rw_gate.py", "gate-tools.sh", "ci-inputs.sh"):
            shutil.copyfile(ROOT / "hack" / name, directory / "hack" / name)
        (directory / "hack/gate-pins").write_text("GO_VERSION=1.26.10\nLINT_VERSION=v2.8.0\n")
        (directory / "hack/git-floor.sh").write_text('#!/bin/bash\npython3 git-floor\n')
        (directory / "hack/ui-check.sh").write_text('#!/bin/bash\npython3 ui\n')
        (directory / "block.py").write_text(BLOCK)
        (directory / "runner.py").write_text(RUNNER)
        for name in ("bash", "dirname", "env", "mkdir", "mktemp", "cat", "find", "ps", "awk", "sleep", "chmod", "git"):
            (directory / "bin" / name).symlink_to(shutil.which(name))
        for name in ("go", "python3", "linter", "bao", *(["chromium"] if browser else [])):
            path = directory / "bin" / name
            path.write_text(f"#!{sys.executable}\n" + PROBE)
            path.chmod(0o755)
        env = dict(os.environ, PATH=str(directory / "bin"),
                   GOTMPDIR=str(directory), PROBE_ROOT=str(directory),
                   GOLANGCI_LINT=str(directory / "bin/linter"), CHECK_P=p, CHECK_PARALLEL="12", CHECK_SHARDS="6")
        return directory, env

    def probe(self, fail="", p="3", browser=True):
        directory, env = self.fixture(p, browser)
        env["PROBE_FAIL"] = fail
        result = subprocess.run(["bash", "hack/check.sh", "check"], cwd=directory,
                                env=env, text=True, capture_output=True, timeout=30)
        events = [json.loads(row) for row in (directory / "events").read_text().splitlines()] if (directory / "events").exists() else []
        return result, events

    def cancel_probe(self, stages, received, stubborn=False, real_runner=False):
        directory, env = self.fixture()
        env.update(PROBE_BLOCK=",".join(stages), PROBE_STUBBORN="1" if stubborn else "",
                   PROBE_REAL_RUNNER="1" if real_runner else "")
        records = {}
        with (directory / "cancel.log").open("w") as log:
            process = subprocess.Popen(["bash", "hack/check.sh", "check"], cwd=directory,
                                     env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                def await_files(suffix):
                    deadline = time.monotonic() + 30
                    while not all((directory / (stage + suffix)).exists() for stage in stages):
                        self.assertIsNone(process.poll(), "check exited before its children: " + (directory / "cancel.log").read_text())
                        self.assertLess(time.monotonic(), deadline, "children did not reach " + suffix)
                        time.sleep(0.01)

                await_files("-ready")
                records = {stage: json.loads((directory / (stage + "-ready")).read_text()) for stage in stages}
                process.send_signal(received)
                if not stubborn:
                    await_files("-signalled")
                    # Descendants deliberately outlive their immediate parents.
                    self.assertIsNone(process.poll(), "check must join children before cleanup")
                    self.assertTrue(all(Path(path).is_dir() for row in records.values() for path in row["paths"]),
                                    "scratch removed before children exited")
                    (directory / "release").touch()
                process.wait(timeout=30)
                self.assertEqual(128 + received, process.returncode, (directory / "cancel.log").read_text())
                self.assertIn(f"status={128 + received}", (directory / "cancel.log").read_text().splitlines()[-1])
                for stage, row in records.items():
                    self.assertFalse(running(row["pid"]), "check left a child alive")
                    self.assertFalse(any(Path(path).exists() for path in row["paths"]), "scratch survived cancellation")
                    self.assertFalse(Path(row["paths"][0]).parents[1].exists(), "compiler scratch root survived")
                    self.assertFalse(Path(row["paths"][1]).parent.exists(), "short scratch root survived")
                    if not stubborn:
                        self.assertTrue(json.loads((directory / (stage + "-exited")).read_text())["scratch_present"],
                                        "child observed scratch deleted before exit")
            finally:
                (directory / "release").touch()
                events = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
                for group in {process.pid, *(row["group"] for row in events), *(row["group"] for row in records.values())}:
                    try:
                        os.killpg(group, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                process.wait(timeout=30)

    def test_cancellation_joins_lane_descendants_before_removing_scratch(self):
        for received in (signal.SIGTERM, signal.SIGINT):
            for stages in (("go", "python", "ui"), ("vet",)):
                with self.subTest(signal=received, stages=stages):
                    self.cancel_probe(stages, received)

    def test_cancellation_kills_unresponsive_lane_descendants(self):
        self.cancel_probe(("go", "python", "ui"), signal.SIGTERM, stubborn=True)

    def test_cancellation_reaches_the_go_runners_separate_groups(self):
        for stubborn in (False, True):
            with self.subTest(stubborn=stubborn):
                self.cancel_probe(("go", "python", "ui"), signal.SIGTERM, stubborn=stubborn, real_runner=True)

    def launch_probe(self, received, registration):
        directory, env = self.fixture()
        env.update(PROBE_BLOCK="python,ui", PROBE_REGISTRATION=registration)
        (directory / "launch.py").write_text(LAUNCH)
        python = directory / "bin/python3"
        python.write_text(f"#!{sys.executable}\nimport os, sys\n"
                          "if sys.argv[1:] == ['-I', 'hack/check_go.py']:\n"
                          "    os.execv(sys.executable, [sys.executable, '-I', os.environ['PROBE_ROOT']+'/launch.py'])\n" + PROBE)
        go = directory / "bin/go"
        go.write_text(f"#!{sys.executable}\nimport sys\n"
                      "if sys.argv[1:] == ['list', './...']:\n"
                      "    sys.argv[1:] = ['go']\n"
                      f"    exec({BLOCK!r})\n    raise SystemExit(0)\n" + PROBE)
        records = {}
        with (directory / "launch.log").open("w") as log:
            process = subprocess.Popen(["bash", "hack/check.sh", "check"], cwd=directory,
                                      env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                def await_file(name):
                    deadline = time.monotonic() + 30
                    while not (directory / name).exists():
                        self.assertIsNone(process.poll(), (directory / "launch.log").read_text())
                        self.assertLess(time.monotonic(), deadline, "launch did not reach " + name)
                        time.sleep(0.01)

                for name in ("launch-paused", "go-ready", "python-ready", "ui-ready"):
                    await_file(name)
                records = {stage: json.loads((directory / (stage+"-ready")).read_text())
                           for stage in ("go", "python", "ui")}
                paused = json.loads((directory / "launch-paused").read_text())
                self.assertEqual(registration == "after", paused["registered"])
                self.assertEqual(records["go"]["pid"], paused["pid"])
                process.send_signal(received)
                await_file("launch-signalled")
                (directory / "launch-release").touch()
                (directory / "release").touch()
                process.wait(timeout=30)
                self.assertEqual(128+received, process.returncode, (directory / "launch.log").read_text())
                self.assertIn(f"status={128+received}", (directory / "launch.log").read_text().splitlines()[-1])
                for stage, row in records.items():
                    self.assertFalse(running(row["pid"]), "check left a child alive across registration")
                    self.assertFalse(any(Path(path).exists() for path in row["paths"]), "scratch survived cancellation")
                    self.assertTrue(json.loads((directory / (stage+"-exited")).read_text())["scratch_present"],
                                    "child observed scratch deleted across registration")
            finally:
                (directory / "launch-release").touch()
                (directory / "release").touch()
                events = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
                groups = {process.pid, *(row["group"] for row in events), *(row["group"] for row in records.values())}
                if (directory / "launch-paused").exists():
                    groups.add(json.loads((directory / "launch-paused").read_text())["pid"])
                for group in groups:
                    try:
                        os.killpg(group, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                process.wait(timeout=30)

    def test_cancellation_serializes_launch_and_registration(self):
        for received in (signal.SIGTERM, signal.SIGINT):
            for registration in ("before", "after"):
                with self.subTest(signal=received, registration=registration):
                    self.launch_probe(received, registration)

    def test_ci_shards_run_only_their_lane_and_preserve_failures(self):
        for shard, stages, failing in (
                ("installer-0", ["product", "go"], "go"),
                ("plans", ["product", "check-tests"], "check-tests"),
                ("python", ["product", "python", "python", "docs-symbols", "python", "python", "python"], "python"),
                ("vet", ["product"] + ["vet"] * 4, "vet"),
                ("workflow-0", ["product", "go"] + ["vet"] * 4 + ["store", "git-floor"], "go"),
                ("ordering", ["product", "store"], "store")):
            failures = ("", failing, "git-floor") if shard == "workflow-0" else ("", failing)
            for broken in failures:
                with self.subTest(shard=shard, broken=broken):
                    directory, env = self.fixture(p="1")
                    for name in ("go", "python", "ui"):
                        (directory / name).touch()
                    env["PROBE_FAIL"] = broken
                    env["PROBE_REQUIRE_PRODUCT"] = "1"
                    env["CI_TEST_BINARIES"] = str(directory / "prepared")
                    Path(env["CI_TEST_BINARIES"]).mkdir()
                    (Path(env["CI_TEST_BINARIES"]) / "oberth").write_text("prepared product")
                    result = subprocess.run(["bash", "hack/check.sh", "ci-shard", shard],
                                            cwd=directory, env=env, text=True, capture_output=True, timeout=30)
                    self.assertEqual(19 if broken else 0, result.returncode, result.stdout + result.stderr)
                    events = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
                    self.assertEqual(stages,
                                     [event["stage"] for event in events])
                    self.assertTrue(all(event["OBERTH_CLI"] == events[0]["OBERTH_CLI"] for event in events))
                    self.assertNotEqual(str(Path(env["CI_TEST_BINARIES"]) / "oberth"), events[0]["OBERTH_CLI"])
                    if shard == "installer-0":
                        self.assertEqual(["-I", "hack/check_go.py", "--ci-shard", shard], events[-1]["args"])
                    self.assertTrue(all("-p=1" in event["GOFLAGS"] for event in events))
                    self.assertFalse(any(Path(event["GOTMPDIR"]).exists() for event in events))

    def test_direct_race_commands_share_test_flags_without_changing_product(self):
        for args in (["store-check"], ["ci-shard", "ordering"], ["ci-shard", "workflow-0"]):
            with self.subTest(args=args):
                directory, env = self.fixture(p="2")
                for name in ("go", "python", "ui"):
                    (directory / name).touch()
                (directory / "events").touch()
                completed = '''if "test" in sys.argv and "-json" in sys.argv:
    name = "TestComposedStoreRefusesConditionedPathFromBranchPod" if any("TestComposedStore" in arg for arg in sys.argv) else "TestOrdering"
    for action in ("run", "pass"):
        print(json.dumps(dict(Package="probe", Test=name, Action=action, Elapsed=1)))
'''
                (directory / "bin/python3").write_text("#!" + sys.executable + "\n" + RUNNER_DELEGATE + PROBE)
                (directory / "bin/go").write_text("#!" + sys.executable + "\n" + PROBE + completed)
                result = subprocess.run(["bash", "hack/check.sh", *args], cwd=directory,
                                        env=env, text=True, capture_output=True, timeout=30)
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                rows = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
                race = [row for row in rows if "-race" in row["args"]]
                self.assertTrue(race)
                for row in race:
                    self.assertEqual(list(SQL_RACE_FLAGS), [flag for flag in row["GOFLAGS"].split() if flag.startswith("-gcflags=")], row)
                    if args == ["store-check"]:
                        self.assertIn("-tags=store_integration", row["GOFLAGS"])
                for row in rows:
                    if row["stage"] == "product":
                        self.assertTrue(set(SQL_RACE_FLAGS).isdisjoint(row["GOFLAGS"].split()), row)

    def test_fast_gates_precede_concurrent_complete_suites(self):
        result, events = self.probe()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        stages = [event["stage"] for event in events]
        self.assertEqual(["parity", "isolation", "plans", "check-tests", "git-inputs", "vet", "vet", "vet", "vet", "lint", "short-clocks", "guards", "examples"], stages[:13])
        self.assertCountEqual(["git-floor", "product", "store", "go", "ui", "ui-units", "docs-symbols", *(["python"] * 5)], stages[13:])
        self.assertIn(["-I", "-m", "unittest", "discover", "-s", "hack/train", "-p", "test_*.py"],
                      [event["args"] for event in events])
        self.assertIn("check-clock: total=", result.stdout)
        self.assertIn("stage=go", result.stdout)
        first = {event["stage"]: event for event in events}
        paths = [first[stage][key] for stage in ("go", "python", "ui")
                 for key in ("GOTMPDIR", "TMPDIR", "GOLANGCI_LINT_CACHE")]
        self.assertEqual(len(paths), len(set(paths)))
        self.assertFalse(any(Path(path).exists() for path in paths))
        for stage in ("go", "python", "ui"):
            self.assertLess(len(os.fsencode(first[stage]["TMPDIR"] + "/browser-" + "x" * 24 + "/SingletonSocket")), 104)
        self.assertTrue(all("-p=3" in event["GOFLAGS"] for event in events))

    def test_any_gate_or_lane_failure_fails_check(self):
        for stage in ("git-inputs", "isolation", "parity", "plans", "check-tests", "vet", "lint", "guards", "ui-units", "docs-symbols", "examples", "git-floor", "product", "go", "python", "ui"):
            with self.subTest(stage=stage):
                result, events = self.probe(stage)
                self.assertEqual(19, result.returncode, result.stdout + result.stderr)
                stages = [event["stage"] for event in events]
                if stage in ("git-inputs", "isolation", "parity", "plans", "check-tests", "vet", "lint", "guards", "examples", "git-floor", "product"):
                    self.assertNotIn("go", stages)
                    self.assertNotIn("python", stages)
                    self.assertNotIn("ui", stages)
                elif stage != "product":
                    self.assertTrue({"go", "python", "ui"}.issubset(stages))

    def test_invalid_parallelism_is_refused(self):
        result, events = self.probe(p="0")
        self.assertEqual(2, result.returncode, result.stdout + result.stderr)
        self.assertEqual([], events)

    def test_full_check_requires_the_browser_suite(self):
        with tempfile.TemporaryDirectory() as directory:
            chromium = Path(directory) / "chromium"
            chromium.write_text("#!/bin/sh\nexit 97\n")
            chromium.chmod(0o755)
            with patch.dict(os.environ, PATH=directory + os.pathsep + os.environ["PATH"]):
                result, events = self.probe(browser=False)
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertIn("check requires chromium on PATH", result.stderr)
        self.assertNotIn("go", [event["stage"] for event in events])
        self.assertNotIn("ui", [event["stage"] for event in events])

    def test_full_check_runs_the_browser_suite_when_present(self):
        result, events = self.probe(browser=True)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual(1, [event["stage"] for event in events].count("ui"))


class CheckSpeed(unittest.TestCase):
    fixture = CheckFlow.fixture

    def test_product_is_fresh_and_shared_with_command_consumers(self):
        directory, env = self.fixture()
        env["OBERTH_CLI"] = "/caller/stale-cli"
        env["CI_TEST_BINARIES"] = "/caller/stale-ci"
        result = subprocess.run(["bash", "hack/check.sh", "check"], cwd=directory,
                                env=env, text=True, capture_output=True, timeout=30)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        events = [json.loads(row) for row in (directory / "events").read_text().splitlines()]
        builds = [e for e in events if e["stage"] == "product"]
        self.assertEqual(1, len(builds))
        product = builds[0]["OBERTH_CLI"]
        self.assertNotEqual(env["OBERTH_CLI"], product)
        for event in events:
            if event["stage"] in ("store", "go", "python"):
                self.assertEqual(product, event["OBERTH_CLI"])
            if event["stage"] in ("ui-units", "docs-symbols"):
                self.assertEqual(product, event["OBERTH_CLI"], "Python owner uses the current shared CLI")
        self.assertFalse(Path(product).exists(), "product survived check cleanup")

    def test_lint_cache_tracks_checkout_and_tool_versions(self):
        directory, env = self.fixture()
        env.pop("GOLANGCI_LINT_CACHE", None)
        env["CHECK_CACHE_DIR"] = str(directory / "trusted-cache")
        def lint():
            result = subprocess.run(["bash", "hack/check.sh", "lint"], cwd=directory,
                                    env=env, text=True, capture_output=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
            return Path(json.loads((directory / "events").read_text().splitlines()[-1])["GOLANGCI_LINT_CACHE"])
        first = lint()
        marker = first / "warm"
        marker.touch()
        self.assertEqual(first, lint())
        self.assertTrue(marker.exists())
        cache_root = env["CHECK_CACHE_DIR"]
        directory, env = self.fixture()
        env.pop("GOLANGCI_LINT_CACHE", None)
        env["CHECK_CACHE_DIR"] = cache_root
        second = lint()
        self.assertNotEqual(first, second, "another checkout reused cached source paths")
        self.assertEqual(second, lint())
        self.assertTrue(marker.exists())
        env["PROBE_GO_VERSION"] = "go1.27.0"
        (directory / "hack/gate-pins").write_text("GO_VERSION=1.27.0\nLINT_VERSION=v2.8.0\n")
        newer_go = lint()
        self.assertNotEqual(second, newer_go)
        env["PROBE_LINT_VERSION"] = "2.9.0"
        (directory / "hack/gate-pins").write_text("GO_VERSION=1.27.0\nLINT_VERSION=v2.9.0\n")
        self.assertNotEqual(newer_go, lint())
        env["GOLANGCI_LINT_CACHE"] = str(directory / "caller-cache")
        self.assertEqual(Path(env["GOLANGCI_LINT_CACHE"]), lint())

    def test_warm_lint_cache_still_checks_changed_pipeline(self):
        directory, env = self.fixture()
        for changed in (False, True):
            if changed:
                (directory / "hack/check.sh").write_text(
                    (directory / "hack/check.sh").read_text() + "\n# changed pipeline\n")
            result = subprocess.run(["bash", "hack/check.sh", "lint"], cwd=directory,
                                    env=env, text=True, capture_output=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        events = [json.loads(line) for line in (directory / "events").read_text().splitlines()]
        lint = [event for event in events if event["stage"] == "lint"]
        self.assertEqual(2, len(lint), "warm analysis cache skipped a changed pipeline")

    def test_capture_keeps_build_diagnostics_out_of_structured_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            runner = check_go.Runner(root)
            program = 'import sys, json; print("build warning", file=sys.stderr); print(json.dumps({"binary": "fixture"}))'
            status, _, raw = runner.run("compile", [sys.executable, "-I", "-c", program], os.environ, capture=True)
            self.assertEqual(0, status)
            self.assertEqual({"binary": "fixture"}, json.loads(raw))
            self.assertIn("build warning", (root / "compile.log").read_text())
            self.assertEqual("build warning\n", (root / "compile.stderr.log").read_text())
