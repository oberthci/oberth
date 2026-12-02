"""Deciding probes for check ordering, concurrency, isolation and shard coverage."""
from collections import Counter
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import check_go

ROOT = Path(__file__).resolve().parents[1]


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

    def test_runner_keeps_failure_and_package_wall_time(self):
        with tempfile.TemporaryDirectory() as directory:
            runner = check_go.Runner(Path(directory))
            probe = 'import json; print(json.dumps({"Action":"fail", "Package":"probe", "Elapsed":1.25})); raise SystemExit(17)'
            status, _, _ = runner.run("probe", [sys.executable, "-I", "-c", probe], os.environ)
            runner.finish()
            self.assertEqual(17, status)
            self.assertIn("package=probe wall=1.250s status=fail", (Path(directory) / "go-packages.clock").read_text())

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

    def test_go_runner_keeps_every_package_and_propagates_each_failure(self):
        names = ["TestOne", "TestTwo", "TestNested", "FuzzSeed", "Example_four"]
        failing_shard = next(f"cli-shard-{i}" for i, shard in enumerate(check_go.shard_plan(names, 4)) if shard)
        for broken in ("", "go-list", "cli-compile", "cli-list", failing_shard, "go-installer", "go-packages", "go-ordering"):
            with self.subTest(stage=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                artifacts = root / "artifacts"
                artifacts.mkdir()
                calls = []

                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append((name, args, env))
                    self.assertEqual("1", env["OBERTH_REQUIRE_HOLD_NAMESPACES"])
                    if name == "go-list":
                        return (19 if broken == name else 0), [], "\n".join([check_go.CLI, check_go.INSTALLER, "probe/other"]) + "\n"
                    if name == "cli-compile":
                        return (19 if broken == name else 0), [], json.dumps({"binary": str(root / "oberth-fixture.test"), "GOFLAGS": "-overlay=caller"})
                    if name == "cli-list":
                        return (19 if broken == name else 0), [], "\n".join(names + ["BenchmarkNotRun"]) + "\n"
                    events = []
                    if name.startswith("cli-shard-"):
                        pattern = next(arg.removeprefix("-test.run=") for arg in args if arg.startswith("-test.run="))
                        selected = [test for test in names if re.fullmatch(pattern, test)]
                        events = [{"Test": test, "Action": action} for test in selected for action in ("run", "pass")]
                        self.assertEqual("-overlay=caller", env["GOFLAGS"])
                        self.assertIn("-test.parallel=12", args)
                    return (19 if broken == name else 0), events, ""

                with patch.dict(os.environ, CHECK_ARTIFACTS=str(artifacts), GOTMPDIR=directory,
                                TMPDIR=str(root / "tmp"), CHECK_P="3", CHECK_PARALLEL="12", CHECK_SHARDS="4", OBERTH_REQUIRE_HOLD_NAMESPACES="1"), \
                        patch.object(check_go.Runner, "run", probe), patch.object(check_go.signal, "signal"):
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


PROBE = '''import json, os, pathlib, sys, time
args = sys.argv[1:]
root = pathlib.Path(os.environ["PROBE_ROOT"])
program = pathlib.Path(sys.argv[0]).name
if program == "go":
    stage = "store" if "test" in args else "vet"
    if stage == "store": print("--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (0.01s)")
elif program == "linter":
    if args == ["version", "--short"]:
        print("2.8.0")
        raise SystemExit(0)
    stage = "lint"
elif "parity.py" in " ".join(args): stage = "parity"
elif "hack/plans" in args: stage = "plans"
elif "test_check*.py" in args: stage = "check-tests"
elif "hack/guards/run.py" in args: stage = "guards"
elif "hack/check_go.py" in args: stage = "go"
elif "ui" in args: stage = "ui"
else: stage = "python"
record = dict(stage=stage, args=args, **{key:os.environ.get(key) for key in
              ("GOTMPDIR", "TMPDIR", "GOLANGCI_LINT_CACHE", "GOFLAGS", "OBERTH_UI_ARTIFACTS")})
fd = os.open(root / "events", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
os.write(fd, (json.dumps(record)+"\\n").encode())
os.close(fd)
if stage in ("go", "python", "ui"):
    (root / stage).touch()
    deadline = time.monotonic() + 10
    while not all((root / name).exists() for name in ("go", "python", "ui")):
        if time.monotonic() > deadline: raise SystemExit(91)
        time.sleep(0.01)
if stage == os.environ.get("PROBE_FAIL"): raise SystemExit(19)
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

    def probe(self, fail="", p="3", browser=True):
        directory = Path(self.enterContext(tempfile.TemporaryDirectory())) / ("checkout-" + "x" * 80)
        directory.mkdir()
        (directory / "hack").mkdir()
        (directory / "bin").mkdir()
        for name in ("check.sh", "steps.sh"):
            shutil.copyfile(ROOT / "hack" / name, directory / "hack" / name)
        (directory / "hack/lint-version").write_text("v2.8.0\n")
        (directory / "hack/ui-check.sh").write_text('#!/bin/bash\npython3 ui\n')
        for name in ("bash", "dirname", "env", "mkdir", "mktemp", "cat", "find"):
            (directory / "bin" / name).symlink_to(shutil.which(name))
        for name in ("go", "python3", "linter", "bao", *(["chromium"] if browser else [])):
            path = directory / "bin" / name
            path.write_text(f"#!{sys.executable}\n" + PROBE)
            path.chmod(0o755)
        env = dict(os.environ, PATH=str(directory / "bin"),
                   GOTMPDIR=str(directory), PROBE_ROOT=str(directory), PROBE_FAIL=fail,
                   GOLANGCI_LINT=str(directory / "bin/linter"), CHECK_P=p, CHECK_PARALLEL="12", CHECK_SHARDS="6")
        result = subprocess.run(["bash", "hack/check.sh", "check"], cwd=directory,
                                env=env, text=True, capture_output=True, timeout=30)
        events = [json.loads(row) for row in (directory / "events").read_text().splitlines()] if (directory / "events").exists() else []
        return result, events

    def test_fast_gates_precede_concurrent_complete_suites(self):
        result, events = self.probe()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        stages = [event["stage"] for event in events]
        self.assertEqual(["parity", "plans", "check-tests", "vet", "vet", "vet", "vet", "lint", "guards"], stages[:9])
        self.assertCountEqual(["store", "go", "ui", *(["python"] * 6)], stages[9:])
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
        for stage in ("parity", "plans", "check-tests", "vet", "lint", "guards", "go", "python", "ui"):
            with self.subTest(stage=stage):
                result, events = self.probe(stage)
                self.assertEqual(19, result.returncode, result.stdout + result.stderr)
                stages = [event["stage"] for event in events]
                if stage in ("parity", "plans", "check-tests", "vet", "lint", "guards"):
                    self.assertNotIn("go", stages)
                    self.assertNotIn("python", stages)
                    self.assertNotIn("ui", stages)
                else:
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
