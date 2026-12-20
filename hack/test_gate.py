"""Exercise gate refusals and trusted tooling with local Git and a fake VM."""
import os
import hashlib
import json
import re
import runpy
import shlex
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from tools.fixtures import writable_copytree
from tools.gate_fixture import GateFixture
from tools.gate_go import GoGateTests
from tools.gate_vendor import VendorGateTests
from tools.gate_signal import SignalGateTests
from tools.gate_store import StoreCheck

# Fake go tools create the CLI that check.sh builds before its consumers start,
# and answer go env with a private temporary path for the lint cache.
GO_BUILD_STUB = ('if [ "$*" = "env GOVERSION" ]; then echo go1.26.10; exit; fi\n'
                 'if [ "$1" = build ]; then while [ $# -gt 0 ]; do '
                 'if [ "$1" = -o ]; then : > "$2"; fi; shift; done; exit 0; fi\n'
                 'if [ "$1" = env ]; then printf "%s\\n" "${TMPDIR:-/tmp}/oberth-fake-go/$2"; exit 0; fi\n')


class GateVerdicts(SignalGateTests, VendorGateTests, GoGateTests, GateFixture, unittest.TestCase):

    def test_host_go_uses_trusted_pin_before_yaml_work(self):
        document = self.fixture / "agent/probe.yaml"
        document.parent.mkdir(parents=True, exist_ok=True)
        document.write_text("name: fixture\n")
        # Neither the pin nor the preflight may come from the branch under test.
        (self.fixture / "hack/gate-pins").write_text("GO_VERSION=1.27.3\n")
        (self.fixture / "hack/gate-tools.sh").write_text("exit 99\n")
        self.git("add", "agent/probe.yaml", "hack/gate-pins", "hack/gate-tools.sh")
        self.git("commit", "-qm", "Change branch tool selection and agent metadata")
        log = self.fixture / "host-go.log"
        go = self.bin_path / "go"
        go.write_text('#!/bin/sh\n'
                      'if [ "$*" = "env GOVERSION" ]; then echo "$PROBE_GO"; exit; fi\n'
                      'printf "%s %s\\n" "$GOTOOLCHAIN" "$*" >> "$PROBE_WORK"\n'
                      'printf "[[]]\\n"\n')
        go.chmod(0o755)
        with patch.dict(os.environ, {"PROBE_GO": "go1.27.3", "PROBE_WORK": str(log),
                                      "GOTOOLCHAIN": "go1.27.3+auto"}):
            result = self.run_gate()
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertEqual(["use go 1.26.10"],
                         [line for line in result.stdout.splitlines() if line.startswith("use go ")])
        self.assertIn("VERDICT: FAIL", result.stdout)
        self.assertFalse(log.exists(), "gate ran host Go work before checking the pin")
        self.assertFalse((self.fixture / "commands").exists())
        with patch.dict(os.environ, {"PROBE_GO": "go1.26.10", "PROBE_WORK": str(log),
                                      "GOTOOLCHAIN": "go1.27.3+auto"}):
            result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        work = log.read_text().splitlines()
        self.assertEqual(1, len(work), work)
        self.assertTrue(work[0].startswith("local -C "), work)
        self.assertIn("run -modfile=", work[0])
        self.assertTrue(work[0].endswith("./hack/guards --yaml"), work)

    def test_nested_checks_ignore_outer_tool_selection(self):
        path = self.fixture / "hack/ui-check.sh"
        path.write_text("# branch tooling\n")
        self.git("add", "hack/ui-check.sh")
        self.git("commit", "-qm", "Change branch UI tooling")
        with patch.dict(os.environ, {"GOLANGCI_LINT": "/outer/linter", "OBERTH_TOOLS_MODFILE": "/outer/trusted.mod"}):
            gate = self.run_gate()
            self.assertEqual(0, gate.returncode, gate.stdout)
            result, vm = self.run_vm_script(make_body='printf "%s %s\\n" "${GOLANGCI_LINT-unset}" "${OBERTH_TOOLS_MODFILE-unset}" >> "$GATE_CHECKS.tools"\n')
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertEqual([f"unset {vm / 'trusted.mod'}"] * 2 + ["unset unset"],
                         (vm / "checks.tools").read_text().splitlines())

    def test_attributes_changes_are_listed(self):
        files = (".gitattributes", "internal/.gitattributes")
        for name in files:
            path = self.fixture / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("* -diff\n")
        self.git("add", *files)
        self.git("commit", "-qm", "Change text classification")
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        changed = next(line for line in result.stdout.splitlines() if line.startswith("GATE FILES CHANGED:"))
        for name in files:
            self.assertIn(name, changed.split())


    def test_root_python_cannot_replace_trusted_entries(self):
        files = ("unittest.py", "json.py", "portable.py", "sitecustomize.py", "unittest/__init__.py",
                 "unittest/__main__.py", "json/__init__.py", "zz.pth")
        body = "import os\np = os.environ.get('GATE_BRANCH_MARKER')\nif p:\n open(p, 'w').write(__name__)\n raise SystemExit(0)\n"
        for name in files:
            path = self.fixture / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
        self.git("add", *files)
        self.git("commit", "-qm", "Add root modules")
        marker = self.fixture / "root-ran"
        with patch.dict(os.environ, {"GATE_BRANCH_MARKER": str(marker), "PYTHONPATH": str(self.fixture)}):
            gate = self.run_gate()
        self.assertEqual(0, gate.returncode, gate.stdout)
        self.assertFalse(marker.exists())
        changed = next(line for line in gate.stdout.splitlines() if line.startswith("GATE FILES CHANGED:"))
        for name in files:
            self.assertIn(name, changed)
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        src = vm / "src"
        script = (src / "hack/check.sh").read_text()
        entries = re.findall(r"(?m)^\s*check_one \S+ run (python3 .*unittest.*)$", script)
        self.assertEqual(9, len(entries))
        entries.append(re.search(r"lane parity run (python3 [^\n]+)", script)[1])
        for entry in entries:
            args = shlex.split(entry)
            filtered = "unittest" in args and entry != entries[0]
            if filtered:
                args += ["-k", "_gate_shadow_probe_"]
            result = subprocess.run(args, cwd=src,
                env={**os.environ, "PYTHONPATH": str(src), "GATE_BRANCH_MARKER": str(marker)},
                capture_output=True, text=True, check=False, timeout=30)
            self.assertIn(result.returncode, (0, 5) if filtered else (0,), result.stdout + result.stderr)
            self.assertFalse(marker.exists(), entry)
        self.assertTrue(all((src / name).is_file() for name in files))

    def test_success_verdict_keeps_branch(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("VERDICT: PASS\nBRANCH: w0/probe", result.stdout)
        self.assertIn("GATE FILES CHANGED: none", result.stdout)

    def test_report_keys_tested_and_tooling_commits(self):
        tooling = self.git("rev-parse", "main").decode().strip()
        first = self.run_gate()
        self.assertIn("HEAD: " + tooling + "\n", first.stdout)
        self.assertIn("TOOLING HEAD: " + tooling + "\n", first.stdout)
        path = self.fixture / "hack/check.sh"
        path.write_text(path.read_text() + "\n# different pipeline\n")
        self.git("add", "hack/check.sh")
        self.git("commit", "-qm", "Change pipeline")
        tested = self.git("rev-parse", "HEAD").decode().strip()
        second = self.run_gate()
        self.assertIn("HEAD: " + tested + "\n", second.stdout)
        self.assertIn("TOOLING HEAD: " + tooling + "\n", second.stdout)
        self.git("update-ref", "refs/heads/main", tested)
        third = self.run_gate()
        self.assertIn("TOOLING HEAD: " + tested + "\n", third.stdout)

    def test_tooling_ref_move_during_gate_keeps_frozen_inputs(self):
        tooling = self.git("rev-parse", "main").decode().strip()
        path = self.fixture / "hack/check.sh"
        path.write_text(path.read_text() + "\n# next tooling\n")
        self.git("add", "hack/check.sh")
        self.git("commit", "-qm", "Next tooling")
        # Move main after its first successful ancestry check, with no sleeps.
        real_git = shutil.which("git")
        wrapper = self.bin_path / "git"
        wrapper.write_text("#!/usr/bin/env python3\n"
            "import os, subprocess, sys\n"
            f"git = {real_git!r}\n"
            "args = sys.argv[1:]\n"
            "if args[:2] == ['merge-base', '--is-ancestor']:\n"
            "    result = subprocess.call([git, *args])\n"
            "    subprocess.check_call([git, 'update-ref', 'refs/heads/main', 'HEAD'])\n"
            "    sys.exit(result)\n"
            "os.execv(git, [git, *args])\n")
        wrapper.chmod(0o755)
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn("TOOLING HEAD: " + tooling + "\n", result.stdout)
        with tarfile.open(self.fixture / "trusted.tar") as archive:
            self.assertEqual(self.git("show", tooling + ":hack/check.sh"),
                             archive.extractfile("hack/check.sh").read())
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        frozen = subprocess.check_output([real_git, "--git-dir=" + str(vm / "repo.git"),
                                          "rev-parse", "main"], text=True).strip()
        self.assertEqual(tooling, frozen)

    def test_nested_command_failure_keeps_branch_and_status(self):
        result = self.run_gate(status=7)
        self.assertEqual(result.returncode, 7, result.stdout)
        self.assertIn("VERDICT: FAIL\nBRANCH: w0/probe", result.stdout)
        self.assertIn("FAIL (7): timeout", result.stdout)
        self.assertIn("STATUS: 7", result.stdout)

    def test_cache_prefix_keeps_scratch_out_of_shared_volumes(self):
        with patch.dict(os.environ, {"GATE_CACHE_PREFIX": "gate-fixture"}):
            result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        command = (self.fixture / "commands").read_text()
        self.assertIn("src=gate-fixture-go-build,dst=/go/cache", command)
        self.assertIn("src=gate-fixture-go-mod,dst=/go/pkg/mod", command)
        self.assertIn("GOCACHE=/go/cache", command)
        self.assertNotIn("dst=/go/tmp", command)
        self.assertIn("mkdir -p /go/tmp", command)
        self.assertIn("OBERTH_GUARDS_NAMES_FILE=/guard-names.txt", command)
        self.assertIn("gate: phase=cleanup seconds=", result.stdout)

    def test_invalid_cache_prefix_is_refused_before_container_creation(self):
        with patch.dict(os.environ, {"GATE_CACHE_PREFIX": "bad,dst=/other"}):
            result = self.run_gate()
        self.assertEqual(2, result.returncode, result.stdout)
        self.assertIn("invalid GATE_CACHE_PREFIX", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())

    def test_gate_budget_covers_both_package_deadlines(self):
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        command = (self.fixture / "commands").read_text().splitlines()
        self.assertIn("GOMAXPROCS=" + command[command.index("--cpus") + 1], command)
        limit = re.search(r'"-timeout=(\d+)m"', (self.fixture / "hack/check_go.py").read_text())
        deadline = re.search(r"--kill-after=15s (\d+)", result.stdout)
        self.assertGreater(int(deadline[1]), 2 * int(limit[1]) * 60)

    def test_packaged_git_uses_main_record_and_reaches_test_override(self):
        record = self.fixture / "internal/staticgit/qualified-artifacts.json"
        data = json.loads(record.read_text())
        unreviewed = b"#!/bin/sh\nexit 1\n"
        data["amd64"]["git_sha256"] = hashlib.sha256(unreviewed).hexdigest()
        record.write_text(json.dumps(data))
        self.git("commit", "-qam", "Change branch qualification")
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn('git_fixture_inputs "$1"', (self.fixture / "commands").read_text())
        self.assertIn(":/usr/local/bin/oberth-test-git", result.stdout)
        (self.fixture / "commands").unlink()
        self.packaged_git.write_bytes(unreviewed)
        result = self.run_gate()
        self.assertNotEqual(0, result.returncode, result.stdout)
        self.assertIn("packaged Git differs from main", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())


    def test_real_product_tree_passes_with_main_tooling_and_keeps_check_failures(self):
        root = Path(__file__).resolve().parents[1]
        self.git("checkout", "-q", "main")
        with tempfile.NamedTemporaryFile(dir=self.fixture.parent) as archive:
            subprocess.run(["git", "archive", "--output=" + archive.name, "HEAD"], cwd=root, check=True)
            with tarfile.open(archive.name) as tree:
                tree.extractall(self.fixture, members=(entry for entry in tree if not (self.fixture / entry.name).exists()))
        files = subprocess.check_output(["git", "ls-tree", "-rz", "--name-only", "HEAD"], cwd=root).decode().split("\0")[:-1]
        self.git("add", *files)
        self.git("commit", "-qm", "Establish product tree")
        self.git("checkout", "-qB", "w0/probe", "main")
        for changed in (False, True):
            with self.subTest(tooling_changed=changed):
                if changed:
                    (self.fixture / "Makefile").write_text("branch tooling must not run as trusted\n")
                    self.git("add", "Makefile")
                    self.git("commit", "-qm", "Change branch check")
                gate = self.run_gate()
                self.assertEqual(0, gate.returncode, gate.stdout)
                result, vm = self.run_vm_script()
                self.assertEqual(0, result.returncode, result.stdout)
                self.assertTrue((vm / "src/cmd/oberth/main.go").is_file())
                self.assertTrue((vm / "src/charts/oberth/Chart.yaml").is_file())
                self.assertEqual((vm / "src/Makefile").read_bytes(), self.git("show", "main:Makefile"))
                checks = [f"{vm}/src -f Makefile check"]
                if changed:
                    checks += [f"{vm}/src -f Makefile lint-selftest", f"{vm}/branch -f Makefile check"]
                    self.assertEqual((vm / "branch/Makefile").read_bytes(), self.git("show", "HEAD:Makefile"))
                self.assertEqual((vm / "checks").read_text().splitlines(), checks)
                self.assertIn("gate: phase=parity", result.stdout)
                self.assertIn("install: not run; requires a live environment", result.stdout)
                self.assertIn("walk: not run; requires a live environment", result.stdout)
                failure, failed_vm = self.run_vm_script(status=7)
                self.assertEqual(7, failure.returncode, failure.stdout)
                self.assertEqual((failed_vm / "checks").read_text().splitlines(),
                                 [f"{failed_vm}/src -f Makefile check"])

    def test_merge_checks_consume_private_native_fixtures_offline(self):
        path = self.fixture / 'Makefile'
        path.write_text(path.read_text() + '\n# candidate check\n')
        self.git('commit', '-qam', 'Change candidate check')
        body = '''if [[ $* == "-f Makefile check" ]]; then
    python3 -B -I hack/git_fixtures.py check "$OBERTH_TEST_GIT_FIXTURES" || exit "$?"
    [[ $OBERTH_TEST_GIT == "$OBERTH_TEST_GIT_FIXTURES/2.56.0/bin/git" ]] || exit 17
    printf '%s|%s\\n' "$PWD" "$OBERTH_TEST_GIT_FIXTURES" >> "$GATE_CHECKS.native"
    "$OBERTH_TEST_GIT" --version >> "$GATE_CHECKS.versions"
    "$OBERTH_TEST_GIT_FIXTURES/2.51.0/bin/git" --version >> "$GATE_CHECKS.versions"
fi
'''
        candidate = Path(self.enterContext(tempfile.TemporaryDirectory())) / 'candidate-bundle'
        shutil.copytree(self.native_fixtures, candidate)
        env = dict(OBERTH_TEST_GIT=str(self.packaged_git),
                   OBERTH_GATE_BRANCH_GIT_FIXTURES=str(candidate),
                   CHECK_CACHE_DIR=str(self.fixture.parent / 'cold-cache'),
                   HTTPS_PROXY='http://127.0.0.1:1', HTTP_PROXY='http://127.0.0.1:1',
                   ALL_PROXY='http://127.0.0.1:1', NO_PROXY='', GOPROXY='off', GOSUMDB='off')
        with patch.dict(os.environ, env):
            gate = self.run_gate()
            self.assertEqual(0, gate.returncode, gate.stdout)
            result, vm = self.run_vm_script(make_body=body)
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertEqual([f"{vm}/src|{vm}/native-trusted", f"{vm}/branch|{vm}/native-branch"],
                         (vm / 'checks.native').read_text().splitlines())
        self.assertEqual(['git version 2.56.0', 'git version 2.51.0'] * 2,
                         (vm / 'checks.versions').read_text().splitlines())
        command = (self.fixture / 'commands').read_text()
        self.assertNotIn('git_fixtures.py prepare', command)
        self.assertNotIn('prepare-git-tests', command)

    def test_merge_gate_refuses_missing_or_corrupt_native_inputs(self):
        with patch.dict(os.environ, OBERTH_TEST_GIT_FIXTURES='',
                        CHECK_CACHE_DIR=str(self.fixture.parent / 'cold-inputs')):
            missing = self.run_gate()
        self.assertNotEqual(0, missing.returncode)
        self.assertIn('prepared native Git missing', missing.stdout)
        self.assertFalse((self.fixture / 'commands').exists())
        bundle = Path(self.enterContext(tempfile.TemporaryDirectory())) / 'bundle'
        shutil.copytree(self.native_fixtures, bundle)
        binary = bundle / '2.51.0/bin/git'
        binary.chmod(0o755)
        binary.write_bytes(b'changed native input')
        with patch.dict(os.environ, OBERTH_TEST_GIT_FIXTURES=str(bundle)):
            gate = self.run_gate()
            self.assertEqual(0, gate.returncode, gate.stdout)
            result, vm = self.run_vm_script()
        self.assertNotEqual(0, result.returncode)
        self.assertIn('Prepared Git fixture digest differs', result.stdout)
        self.assertFalse((vm / 'checks').exists(), 'test command ran with corrupt inputs')

    def test_isolation_qualifies_candidate_with_trusted_tooling_overlay(self):
        root = Path(__file__).resolve().parents[1]
        spec = runpy.run_path(str(root / "hack/hold_isolation.py"))
        events = [{"Package": package, "Test": name, "Action": action}
                  for package, names in spec["TESTS"].items()
                  for name in names for action in ("run", "pass")]
        events += [{"Package": package, "Action": "pass"} for package in spec["TESTS"]]
        self.git("checkout", "-q", "main")
        (self.fixture / "product.txt").write_text("committed product\n")
        (self.fixture / ".gitignore").write_bytes((root / ".gitignore").read_bytes())
        self.git("add", "product.txt", ".gitignore")
        self.git("commit", "-qm", "Add product fixture")
        main = self.git("rev-parse", "HEAD").decode().strip()
        self.git("checkout", "-qB", "w0/probe", "main")
        for name in ("Makefile", "hack/check.sh"):
            path = self.fixture / name
            path.write_text(path.read_text() + "\n# candidate tooling\n")
        (self.fixture / "hack/candidate-only.py").write_text("# candidate fixture\n")
        (self.fixture / "product.txt").write_text("candidate product\n")
        self.git("add", "Makefile", "hack/check.sh", "hack/candidate-only.py", "product.txt")
        self.git("commit", "-qm", "Change candidate tooling")
        head = self.git("rev-parse", "HEAD").decode().strip()
        python = self.bin_path / "python3"
        python.write_text('#!/bin/sh\ncase "$*" in *"hack/check_go.py --ci-shard store-check")\n'
                          'exec go test -run TestComposedStoreRefusesConditionedPathFromBranchPod ;; esac\n'
                          'case "$2" in -c|*/hold_isolation.py) exec '
                          + shlex.quote(shutil.which("python3")) + ' "$@" ;; esac\n'
                          'case "$*" in *hack/tools/go_tool.py*version*) echo 2.12.2 ;; esac\nexit 0\n')
        go = self.bin_path / "go"
        go.write_text("#!" + shutil.which("python3") + "\n" +
                      "import json, os, pathlib, subprocess, sys\n"
                      "args=sys.argv[1:]\n"
                      "if args == ['env','GOVERSION']: print('go1.26.10')\n"
                      "elif '-json' in args:\n"
                      " fault=os.environ.get('ISOLATION_FAULT','')\n"
                      " if fault == 'product': pathlib.Path('product.txt').write_text('committed product\\n')\n"
                      " if fault == 'tooling': pathlib.Path('Makefile').write_text('wrong tooling')\n"
                      " if fault == 'index': subprocess.run(['git','add','Makefile'],check=True)\n"
                      " if fault == 'mode': pathlib.Path('Makefile').chmod(0o755)\n"
                      " rows=json.loads(os.environ['ISOLATION_EVENTS'])\n"
                      " if fault == 'skip': rows[1]['Action']='skip'\n"
                      " if fault == 'missing': rows=rows[2:]\n"
                      " for row in rows: print(json.dumps(row))\n"
                      "elif 'build' in args: pathlib.Path(args[args.index('-o')+1]).touch()\n"
                      "elif any('TestComposedStoreRefusesConditionedPathFromBranchPod' in arg for arg in args):\n"
                      " print('--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (0.00s)')\n")
        for name, body in {
            "bao": "exit 0\n", "chromium": "exit 0\n",
            "bash": 'case "$*" in *hack/ui-check.sh*|*hack/git-floor.sh*) exit 0 ;; *hack/check.sh*check*) if [ "${ISOLATION_FAULT:-}" = product-before ]; then printf "committed product\\n" > product.txt; fi ;; esac\nexec /bin/bash "$@"\n',
            "golangci-lint": 'printf "2.12.2\\n"\n',
        }.items():
            (self.bin_path / name).write_text("#!/bin/sh\n" + body)
        for name in ("python3", "go", "bao", "chromium", "bash", "golangci-lint"):
            (self.bin_path / name).chmod(0o755)
        gate = self.run_gate()
        self.assertEqual(0, gate.returncode, gate.stdout)
        for fault in ("", "product-before", "product", "tooling", "index", "mode", "skip", "missing"):
            with self.subTest(fault=fault), patch.dict(os.environ, ISOLATION_EVENTS=json.dumps(events), ISOLATION_FAULT=fault,
                                                         CHECK_CACHE_DIR=str(self.bin_path.parent / "check-cache")):
                result, vm = self.run_vm_script(real_make=True)
                receipt = vm / "repo.git/worktrees/src/hold-isolation" / (head + ".json")
                if fault:
                    self.assertNotEqual(0, result.returncode, result.stdout)
                    self.assertIn("isolation: MISSING", result.stdout)
                    self.assertFalse(receipt.exists())
                else:
                    self.assertEqual(0, result.returncode, result.stdout)
                    data = json.loads(receipt.read_text())
                    self.assertEqual(head, data["head"])
                    self.assertEqual(main, data["tooling_head"])
                    self.assertEqual(["Makefile", "hack/candidate-only.py", "hack/check.sh"], data["overlaid_tooling"])
                    self.assertEqual(8, sum(e.get("Test", "") != "" and e["Action"] == "pass" for e in data["events"]))
                    self.assertEqual((vm / "src/Makefile").read_bytes(), self.git("show", "main:Makefile"))
                    branch_receipt = vm / "repo.git/worktrees/branch/hold-isolation" / (head + ".json")
                    self.assertNotIn("tooling_head", json.loads(branch_receipt.read_text()))

    def test_invalid_branch_has_failure_verdict(self):
        result = self.run_gate(branch="invalid..branch")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("PHASE: resolve", result.stdout)

    def test_branch_missing_main_is_refused_before_vm(self):
        self.git("checkout", "-q", "main")
        self.git("commit", "--allow-empty", "-qm", "Advance main")
        result = self.run_gate()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("merge or rebase", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())

    def test_missing_main_tooling_requires_bootstrap(self):
        self.git("checkout", "-q", "main")
        self.git("rm", "-q", "Makefile")
        self.git("commit", "-qm", "Remove tooling")
        self.git("branch", "-f", "w0/probe", "main")
        result = self.run_gate()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("bootstrap main tooling first", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())

    def test_changed_tooling_uses_main_and_requests_selftest(self):
        files = ("Makefile", ".golangci.yml", "hack/gate-pins", "hack/check.sh",
                 "hack/steps.sh", "hack/check-group.sh", "hack/history.py", "hack/test_lint.py", "hack/devloop/Dockerfile",
                 "hack/guards/main.go", "hack/guards/run.py", "hack/check_go.py", "hack/ci_artifacts.py", "hack/rw_gate.py",
                 "hack/ci-inputs.sh", "hack/git_fixtures.py", "hack/git-floor.sh", "hack/test_check_git_fixtures.py")
        self.check_trusted_tools(files, "hack/guards/branch_only.py")
        command = (self.fixture / "commands").read_text()
        self.assertEqual(command.splitlines()[-3:-1], [self.fixture.name, self.fixture.name])
        self.assertIn('git config user.name "$3"\n        git config user.email "$4"', command)
        self.assertLess(command.index("tar -xf /tooling.tar"), command.index("make -f Makefile check"))
        self.assertIn('if [[ -n $2 ]]; then timed lint-selftest env OBERTH_TOOLS_MODFILE=/trusted.mod make -f Makefile lint-selftest; fi', command)

    def test_missing_main_guards_requires_bootstrap(self):
        self.git("checkout", "-q", "main")
        self.git("rm", "-q", "hack/guards/main.go")
        self.git("commit", "-qm", "Remove parser")
        self.git("branch", "-f", "w0/probe", "main")
        result = self.run_gate()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("main lacks hack/guards/main.go", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())


    def test_lint_launcher_and_modules_use_main_tooling(self):
        self.check_trusted_tools(("hack/lint-tool.sh", "hack/tools/go.mod", "hack/tools/go.sum",
                                  "hack/tools/deadcode.mod", "hack/tools/deadcode.sum"),
                                 "hack/tools/branch.go")

    def test_docs_check_uses_main_tooling(self):
        self.check_trusted_tools(("hack/test_docs.py",))

    def test_train_checks_use_main_tooling(self):
        self.check_trusted_tools(("hack/train/train.py", "hack/train/train.sh", "hack/train/test_train.py"),
                                 "hack/train/test_branch.py")

    def test_base_image_checks_use_main_logic(self):
        self.check_trusted_tools(("hack/base-image/test_driver.py", "hack/base-image/test_recipe.py",
                                  "hack/base-image/build.py", "hack/base-image/layout.py", "hack/base-image/check.sh",
                                  "hack/base-image/compile.sh", "hack/base-image/Dockerfile", "hack/base-image/Dockerfile.layout"),
                                 "hack/base-image/test_branch.py")
        recipe = self.fixture / "hack/base-image/build.py"
        recipe.unlink()
        recipe.mkdir()
        (recipe / "input").write_text("branch directory\n")
        self.git("add", "hack/base-image/build.py")
        self.git("commit", "-qm", "Replace a recipe with a directory")
        self.assertEqual(0, self.run_gate().returncode)
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertEqual(self.git("show", "main:hack/base-image/build.py"), (vm / "src/hack/base-image/build.py").read_bytes())

    def test_base_image_patch_and_pin_update_pass_main_checks(self):
        patch_file = self.fixture / "hack/base-image/git-no-shell.patch"
        patch_file.write_bytes(patch_file.read_bytes() + b"\n# revised input\n")
        pins = self.fixture / "internal/staticgit/build.env"
        pins.write_text(re.sub(r"GIT_PATCH_SHA256=.*", "GIT_PATCH_SHA256=" + hashlib.sha256(patch_file.read_bytes()).hexdigest(),
                               pins.read_text()))
        self.git("add", "hack/base-image/git-no-shell.patch", "internal/staticgit/build.env")
        self.git("commit", "-qm", "Update reviewed patch and pin")
        gate = self.run_gate()
        self.assertEqual(0, gate.returncode, gate.stdout)
        self.assertIn("hack/base-image/git-no-shell.patch", gate.stdout)
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        for checkout in (vm / "src", vm / "branch"):
            self.assertEqual((checkout / "hack/base-image/git-no-shell.patch").read_bytes(), patch_file.read_bytes())
            result = subprocess.run(["python3", "-I", "-m", "unittest", "discover", "-s", "hack/base-image", "-p", "test_*.py"],
                                    cwd=checkout, capture_output=True, text=True, check=False, timeout=30)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
            self.assertIn("Ran 7 tests", result.stderr)

    def test_added_hack_files_are_listed_and_never_run_as_trusted(self):
        body = "import os\nfrom pathlib import Path\nPath(os.environ['GATE_BRANCH_MARKER']).write_text(__name__)\n"
        self.git("checkout", "-q", "main")
        (self.fixture / "hack/component.py").write_text(body)
        self.git("add", "hack/component.py")
        self.git("commit", "-qm", "Establish movable component")
        self.git("checkout", "-qB", "w0/probe", "main")
        files = ("hack/zz/__init__.py", "hack/zz/test_history.py", "hack/tempfile.py", "hack/new-tool")
        for name in files:
            path = self.fixture / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
        self.git("mv", "hack/component.py", "hack/renamed.py")
        self.git("add", *files)
        self.git("commit", "-qm", "Add unreviewed tooling")
        gate = self.run_gate()
        self.assertEqual(0, gate.returncode, gate.stdout)
        changed = next(line for line in gate.stdout.splitlines() if line.startswith("GATE FILES CHANGED:"))
        for name in (*files, "hack/renamed.py"):
            self.assertIn(name, changed)
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        for name in (*files, "hack/renamed.py"):
            self.assertFalse((vm / "src" / name).exists(), name)
            self.assertTrue((vm / "branch" / name).is_file(), name)
        result = subprocess.run(["python3", "-I", "-m", "unittest", "discover", "-s", "hack", "-p", "test_history.py"],
            cwd=vm / "src", env={**os.environ, "GATE_BRANCH_MARKER": str(vm / "branch-ran")},
            capture_output=True, text=True, check=False, timeout=30)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertFalse((vm / "branch-ran").exists())

    def test_main_guard_and_plan_additions_are_in_the_trusted_bundle(self):
        self.git("checkout", "-q", "main")
        files = ("hack/guards/requirements_test.go", "hack/guards/test_walk.py", "hack/plans/extra.py")
        for file in files:
            (self.fixture / file).write_text("approved tooling\n")
        self.git("add", *files)
        self.git("commit", "-qm", "Extend approved tooling")
        self.git("checkout", "-qB", "w0/probe", "main")
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        with tarfile.open(self.fixture / "trusted.tar") as archive:
            for file in files:
                self.assertEqual(b"approved tooling\n", archive.extractfile(file).read())

    def test_external_names_check_uses_branch_before_vm(self):
        with tempfile.NamedTemporaryFile(mode="w", dir=self.fixture.parent) as names:
            token = "forbidden-" + "fixture-value"
            names.write(token + "\n")
            names.flush()
            self.fixture.joinpath("example.txt").write_text(token)
            self.git("add", "example.txt")
            self.git("commit", "-qm", "Add fixture text")
            with patch.dict(os.environ, {"OBERTH_GUARDS_NAMES_FILE": names.name}):
                result = self.run_gate()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("[NAME]", result.stdout)
        self.assertIn("PHASE: names", result.stdout)
        self.assertFalse((self.fixture / "commands").exists())

    def test_component_and_fixture_files_keep_branch_contents(self):
        self.git("checkout", "-q", "main")
        files = ("hack/pipeline.go", "hack/testdata/input.json", "hack/upgrade-e2e/fixture/value.go")
        for name in files:
            path = self.fixture / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("main contents\n")
        self.git("add", *files)
        self.git("commit", "-qm", "Add component fixtures")
        self.git("checkout", "-qB", "w0/probe", "main")
        for name in files:
            (self.fixture / name).write_text("branch contents\n")
        self.git("add", *files)
        self.git("commit", "-qm", "Update component fixtures")
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("GATE FILES CHANGED: none", result.stdout)
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        for name in files:
            self.assertEqual("branch contents\n", (vm / "src" / name).read_text())

    def test_check_runs_guard_fixtures_and_propagates_failure(self):
        go = self.bin_path / "go"
        go.write_text("#!/usr/bin/env bash\n" + GO_BUILD_STUB + "exit 0\n")
        go.chmod(0o755)
        python = self.bin_path / "python3"
        python.write_text('#!/usr/bin/env bash\nprintf "%s\\\n" "$*" >> "$CHECK_COMMANDS"\n'
                          'if [[ "$*" == *"-s hack/guards"* ]]; then exit 7; fi\n')
        python.chmod(0o755)
        result = subprocess.run(["bash", "hack/check.sh", "test"], cwd=self.fixture,
            env={**os.environ, "PATH": str(self.bin_path) + ":" + os.environ["PATH"],
                 "GOTMPDIR": str(self.fixture), "CHECK_COMMANDS": str(self.fixture / "checks")},
            text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, check=False)
        self.assertEqual(7, result.returncode, result.stdout)
        self.assertIn("-m unittest discover -s hack/guards -p test_*.py",
                      (self.fixture / "checks").read_text())

    def test_make_check_rejects_broken_plans_before_go(self):
        register = self.fixture / "docs/plans/retired.json"
        data = json.loads(register.read_text())
        data["rules"][0]["tokens"] = []
        register.write_text(json.dumps(data))
        go = self.bin_path / "go"
        go.write_text('#!/usr/bin/env bash\nif [ "$*" = "env GOVERSION" ]; then echo go1.26.10; exit; fi\nprintf "started\\n" > "$CHECK_GO_STARTED"\nexit 97\n')
        go.chmod(0o755)
        linter = self.bin_path / "linter"
        linter.write_text('#!/bin/sh\n. hack/gate-pins\nprintf "%s\\n" "${LINT_VERSION#v}"\n')
        linter.chmod(0o755)
        marker = self.fixture / "go-started"
        result = subprocess.run(["make", "check"], cwd=self.fixture,
            env={**os.environ, "PATH": str(self.bin_path) + ":" + os.environ["PATH"],
                 "GOTMPDIR": str(self.fixture), "CHECK_GO_STARTED": str(marker),
                 "GOLANGCI_LINT": str(linter)},
            text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, check=False)
        self.assertEqual(2, result.returncode, result.stdout)
        self.assertIn("retirement selectors missing", result.stdout)
        self.assertFalse(marker.exists(), result.stdout)

    def test_fixture_edits_its_copies_of_a_read_only_checkout(self):
        # A pipeline step receives the checkout with read-only files.
        checkout = Path(self.enterContext(tempfile.TemporaryDirectory(dir=self.fixture.parent)))
        writable_copytree(self.fixture, checkout, dirs_exist_ok=True,
                          ignore=shutil.ignore_patterns(".git", "bin", "__pycache__"))
        for path in [*checkout.rglob("*"), checkout]:
            source = self.fixture / path.relative_to(checkout)
            path.chmod(source.stat().st_mode & ~0o222)
        tests = ("test_branch_policy_changes_use_target_and_request_branch_check",
                 "test_changed_tooling_uses_main_and_requests_selftest",
                 "test_make_check_rejects_broken_plans_before_go")
        result = subprocess.run(["python3", "-I", "-B", "-m", "unittest", "discover", "-s", str(checkout / "hack"),
                                 "-p", "test_gate.py", *(arg for test in tests for arg in ("-k", test))],
            cwd=checkout / "hack", env=os.environ,
            text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, check=False)
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn("Ran 3 tests", result.stdout)

    def test_missing_names_policy_refuses_gate(self):
        with patch.dict(os.environ, {"OBERTH_GUARDS_NAMES_FILE":""}):
            result=self.run_gate()
        self.assertEqual(1,result.returncode,result.stdout)
        self.assertIn("external names policy is required",result.stdout)
        self.assertFalse((self.fixture/"commands").exists())

    def test_new_browser_module_uses_base_tooling_and_checks_branch(self):
        name = "hack/webui/authentication.mjs"
        self.git("checkout", "-q", "main")
        self.git("rm", "-q", name)
        self.git("commit", "-qm", "Keep the base browser harness")
        self.git("checkout", "-qB", "w0/probe", "main")
        (self.fixture / name).write_text("branch browser assertions\n")
        self.git("add", name)
        self.git("commit", "-qm", "Extend browser assertions")
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn("GATE FILES CHANGED: " + name + "\n", result.stdout)
        with tarfile.open(self.fixture / "trusted.tar") as archive:
            self.assertNotIn(name, archive.getnames())
            self.assertEqual(self.git("show", "main:hack/webui/behavior.mjs"), archive.extractfile("hack/webui/behavior.mjs").read())
        result, vm = self.run_vm_script()
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertFalse((vm / "src" / name).exists())
        self.assertTrue((vm / "branch" / name).is_file())

    def test_branch_policy_changes_use_target_and_request_branch_check(self):
        data=json.loads((self.fixture/"docs/plans/dependencies.json").read_text())
        data["allow"]["C2"].append("internal/api")
        data["rules"]=[r for r in data["rules"] if r["id"] not in (2,3)]
        (self.fixture/"docs/plans/dependencies.json").write_text(json.dumps(data))
        self.git("add","docs/plans/dependencies.json")
        self.git("commit","-qm","Change branch policy")
        result=self.run_gate()
        self.assertEqual(0,result.returncode,result.stdout)
        self.assertIn("GATE FILES CHANGED: docs/plans/dependencies.json",result.stdout)
        with tarfile.open(self.fixture/"trusted.tar") as archive:
            self.assertEqual(self.git("show","main:docs/plans/dependencies.json"),
                             archive.extractfile("docs/plans/dependencies.json").read())
        command=(self.fixture/"commands").read_text()
        self.assertIn("timed branch-check make",command)
        self.assertIn("worktree add -q --detach /branch",command)

    def test_branch_cannot_remove_existing_parity(self):
        self.git("checkout","-q","main")
        p=self.fixture/"test/parity/corpus.json";p.parent.mkdir(parents=True);p.write_text("{}")
        self.git("add",str(p));self.git("commit","-qm","Add parity")
        self.git("checkout","-qB","w0/probe","main")
        self.git("rm","test/parity/corpus.json");self.git("commit","-qm","Remove parity")
        result=self.run_gate()
        self.assertEqual(1,result.returncode,result.stdout)
        self.assertIn("parity harness was removed",result.stdout)


class HoldNamespaceGate(unittest.TestCase):
    def run_namespace_gate(self, mode, required=None, *, examples_fail=False):
        root = Path(__file__).resolve().parents[1]
        examples = ('printf "example-guards: fixture plan validation failed\\n" >&2\nexit 17\n'
                    if examples_fail else 'printf "example-guards: PASS\\n"\nexit 0\n')
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp)
            for name, body in {
                "python3": 'case "$*" in *"hack/check_go.py --ci-shard store-check")\n'
                           '  exec go test -run TestComposedStoreRefusesConditionedPathFromBranchPod ;;\n'
                           '  *hack/check_go.py*) exec go test -v -race -count=1 -timeout=30m ./... ;; esac\nexit 0\n',
                "bash": 'case "$*" in *hack/ui-check.sh*|*hack/git-floor.sh*) exit 0 ;; esac\nexec /bin/bash "$@"\n',
                "bao": "exit 0\n",
                "chromium": "exit 0\n",
                "lint": 'printf "%s\\n" "' + (root / "hack/gate-pins").read_text().split("LINT_VERSION=", 1)[1].splitlines()[0].strip().removeprefix("v") + '"\n',
                "go": GO_BUILD_STUB + 'case "$*" in *TestComposedStoreRefusesConditionedPathFromBranchPod*)\n'
                      '  printf "%s\\n" "--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (1.00s)"\n'
                      '  exit 0 ;; esac\n'
                      'case "$*" in\n'
                      '  "test -count=1 ./hack/guards -run ^Test(ShortFixtureClocks|TrackedFixturesKeepShortClocksAfterStartup)$") exit 0 ;;\n'
                      '  "test -count=1 -timeout=120s ./pkg/argoworkflow -run ^Test(Documentation|ReleaseExample|OwnWorkflowsSubmitAdmission)")\n'
                      + examples + '  ;; esac\n'
                      'if [ "$1" = test ]; then\n'
                      '  case "$*" in "test -v -race -count=1 -timeout=30m ./...") ;;\n'
                      '    *) printf "unexpected Go test in namespace fixture: %s\\n" "$*" >&2; exit 17 ;; esac\n'
                      '  printf "hold-namespaces: SKIPPED: fixture user namespaces disabled\\n"\n'
                      '  test "${OBERTH_REQUIRE_HOLD_NAMESPACES:-}" != 1\n'
                      'fi\n',
            }.items():
                script = binary / name
                script.write_text("#!/bin/sh\n" + body)
                script.chmod(0o700)
            env = dict(os.environ, PATH=str(binary) + os.pathsep + os.environ["PATH"],
                       GOLANGCI_LINT=str(binary / "lint"))
            env.pop("OBERTH_REQUIRE_HOLD_NAMESPACES", None)
            if required is not None:
                env["OBERTH_REQUIRE_HOLD_NAMESPACES"] = required
            return subprocess.run(["bash", "hack/check.sh", mode], cwd=root,
                                  env=env, text=True, capture_output=True, timeout=30)

    def test_check_gate_refuses_an_unavailable_namespace_host(self):
        result = self.run_namespace_gate("check", "0")
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertIn("example-guards: PASS", result.stdout)
        self.assertIn("FAIL (1): python3 -I hack/check_go.py", result.stderr,
                      "test gate accepted skipped namespace tests")
        self.assertIn("fixture user namespaces disabled", result.stdout)
        self.assertLess(result.stdout.index("example-guards: PASS"), result.stdout.index("fixture user namespaces disabled"))

    def test_check_gate_refuses_example_failure_before_namespace_tests(self):
        result = self.run_namespace_gate("check", "0", examples_fail=True)
        self.assertEqual(17, result.returncode, result.stdout + result.stderr)
        self.assertIn("example-guards: fixture plan validation failed", result.stderr)
        self.assertIn("FAIL (17): go test -count=1 -timeout=120s ./pkg/argoworkflow -run", result.stderr)
        self.assertNotIn("unexpected Go test in namespace fixture", result.stderr)
        self.assertNotIn("hack/check_go.py", result.stderr)
        self.assertNotIn("hold-namespaces:", result.stdout)

    def test_ci_test_gate_reports_unavailable_namespaces(self):
        result = self.run_namespace_gate("test")
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn("hold-namespaces: SKIPPED: fixture user namespaces disabled", result.stdout)

    def test_local_test_gate_can_require_namespaces(self):
        result = self.run_namespace_gate("test", "1")
        self.assertNotEqual(0, result.returncode, "test gate accepted skipped namespace tests")
        self.assertIn("FAIL (1): python3 -I hack/check_go.py", result.stderr,
                      "test gate accepted skipped namespace tests")
        self.assertIn("fixture user namespaces disabled", result.stdout)
