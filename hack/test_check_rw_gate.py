"""Exercise the local coder gate against disposable Git repositories."""
import fnmatch
import importlib.util
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from check_go import LOCAL_RACE_TIMEOUT, race_flags
from rw_gate import packages


ROOT = Path(__file__).resolve().parents[1]
GATE = ROOT / "hack/rw-gate.sh"


def make_env(env=None):
    """Return an environment for a nested make call that ignores an outer make.

    The gate runs these tests from inside `make check`, and the outer make's
    MAKEFLAGS and MAKELEVEL would make the inner make print directory lines.
    """
    clean = dict(os.environ if env is None else env)
    for name in ("MAKEFLAGS", "MFLAGS", "MAKELEVEL", "MAKEOVERRIDES"):
        clean.pop(name, None)
    return clean
CHECK = ROOT / "hack/report-check.sh"


class CoderGate(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.tmp = temporary.name
        self.home = Path(self.tmp) / "home"
        self.home.mkdir()
        self.repo = Path(self.tmp) / "work tree"
        self.repo.mkdir()
        for name in ("hack/gate-tools.sh", "hack/gate-pins"):
            self.write(name, (ROOT / name).read_text())
        self.git("init", "-q")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.test")
        self.write("seed", "seed\n")
        self.write(".gitignore", ".cache/\n")
        self.write("go.mod", "module example.test/gate\n\ngo 1.26.10\n")
        self.commit("Base")
        self.base = self.git("rev-parse", "HEAD").strip()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, text=True)

    def write(self, name, text):
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def commit(self, message):
        self.git("add", ".")
        self.git("commit", "-qm", message)

    def gate(self, *args, env=None):
        if env is None:
            env = dict(os.environ, HOME=str(self.home))
        return subprocess.run(["bash", str(GATE), str(self.repo), self.base, *args],
                              env=env, text=True, capture_output=True, timeout=30)

    def test_changed_go_files_select_packages_once(self):
        self.write("p/a.go", "package p\n")
        self.write("p/b_test.go", "package p\n")
        self.write("root.go", "package root\n")
        self.write("docs/example.md", '"irrelevant"\n')
        self.commit("Add Go files")
        self.assertEqual([".", "./p"], packages(self.repo, self.base))

    def test_any_hold_file_adds_all_four_packages(self):
        for changed in ("argojob", "service", "store", "api"):
            with self.subTest(changed=changed):
                self.git("reset", "--hard", self.base)
                for name in ("argojob", "service", "store", "api"):
                    self.write(f"internal/{name}/a.go", f"package {name}\n")
                self.commit("Hold packages")
                base = self.git("rev-parse", "HEAD").strip()
                self.write(f"internal/{changed}/data/input.txt", "changed\n")
                self.commit("Change hold fixture")
                self.assertEqual(["./internal/api", "./internal/argojob", "./internal/service", "./internal/store"],
                                 packages(self.repo, base))

    def test_removed_literals_select_tests_as_fixed_substrings(self):
        self.write("source/a.go", 'package source\nvar msg = "old [a].* message"\n')
        self.write("observer/a_test.go", 'package observer\n// "old [a].* message"\n')
        self.write("other/a_test.go", 'package other\n// "old aZZ message"\n')
        self.commit("String fixtures")
        base = self.git("rev-parse", "HEAD").strip()
        self.write("source/a.go", 'package source\nvar msg = "new message"\n')
        self.commit("Change message")
        self.assertEqual(["./observer", "./source"], packages(self.repo, base))

    def test_empty_literals_are_ignored_without_crashing(self):
        for literal in ('""', '``'):
            with self.subTest(literal=literal):
                self.git("reset", "--hard", self.base)
                self.write("source/a.go", f"package source\nconst Message = {literal}\n")
                self.write("observer/a_test.go", "package observer\n")
                self.commit("Empty message")
                base = self.git("rev-parse", "HEAD").strip()
                self.write("source/a.go", 'package source\nconst Message = "ready"\n')
                self.commit("Set message")
                self.assertEqual(["./source"], packages(self.repo, base))
                result = self.gate("--dry-run")
                self.assertEqual(0, result.returncode, result.stderr)

    def test_raw_escaped_and_non_go_literals(self):
        self.write("messages.txt", '"say \\"hello\\""\n`raw value`\n`multi\nline`\n')
        self.write("p/a_test.go", '// say \\"hello\\"\n// raw value\n')
        self.write("q/a_test.go", '// multi\nline\n')
        self.commit("Messages")
        base = self.git("rev-parse", "HEAD").strip()
        self.write("messages.txt", "changed\n")
        self.commit("Remove messages")
        self.assertEqual(["./p", "./q"], packages(self.repo, base))

    def test_unchanged_markdown_backticks_do_not_expand_raw_selection(self):
        self.write("docs/note.md", "Keep `stable text`.\nOld prose.\n")
        self.write("observer/a_test.go", '// stable text\n')
        self.commit("Documentation fixture")
        base = self.git("rev-parse", "HEAD").strip()
        self.write("docs/note.md", "Keep `stable text`.\nNew prose.\n")
        self.commit("Edit prose only")
        self.assertEqual([], packages(self.repo, base))

    def test_partial_raw_literal_edit_selects_observer_from_merge_base(self):
        self.write("source/a.go", 'package source\nconst Message = `start\nold message\nend`\n')
        self.write("observer/a_test.go", 'package observer\n// `start\nold message\nend`\n')
        self.commit("Raw message")
        original = self.git("rev-parse", "HEAD").strip()
        self.git("checkout", "-qb", "other")
        self.write("source/a.go", 'package source\nconst Message = `different message`\n')
        self.commit("Other branch message")
        divergent = self.git("rev-parse", "HEAD").strip()
        self.git("checkout", "-q", "--detach", original)
        self.write("source/a.go", 'package source\nconst Message = `start\nnew message\nend`\n')
        self.commit("Edit middle of raw message")
        for base in (original, divergent):
            with self.subTest(base=base):
                self.assertEqual(["./observer", "./source"], packages(self.repo, base))

    def test_deleted_files_and_renames(self):
        for name in ("gone/a.go", "kept/a.go", "kept/b.go"):
            self.write(name, "package p\n")
        self.commit("Packages")
        base = self.git("rev-parse", "HEAD").strip()
        self.git("rm", "gone/a.go", "kept/a.go")
        (self.repo / "moved").mkdir()
        self.git("mv", "kept/b.go", "moved/b.go")
        self.commit("Move and delete")
        self.assertEqual(["./moved"], packages(self.repo, base))

    def test_nested_modules_and_fixture_directories_are_excluded(self):
        for name in ("p/a.go", "p/testdata/a.go", "vendor/a.go", "component/a.go"):
            self.write(name, "package p\n")
        self.write("component/go.mod", "module example.test/component\n")
        self.commit("Module fixtures")
        self.assertEqual(["./p"], packages(self.repo, self.base))

    def test_selection_uses_merge_base_diff(self):
        original = self.git("rev-parse", "HEAD").strip()
        self.git("checkout", "-qb", "other")
        self.write("other/a.go", "package other\n")
        self.commit("Other branch")
        base = self.git("rev-parse", "HEAD").strip()
        self.git("checkout", "-q", "--detach", original)
        self.write("p/a.go", "package p\n")
        self.commit("This branch")
        self.assertEqual(["./p"], packages(self.repo, base))

    def test_dry_run_prints_required_commands_without_writes(self):
        self.write("p/a.go", "package p\n")
        self.commit("Package")
        result = self.gate("--dry-run")
        self.assertEqual(0, result.returncode, result.stderr)
        lines = result.stdout.splitlines()
        flags = race_flags({"GOFLAGS": "-p=2 -buildvcs=false"})
        self.assertIn(["env", "GOFLAGS=" + flags, "python3", "-I", str(ROOT / "hack/rw_gate.py"),
                       "--test-tree", str(self.repo), "go", "test", "-race", "-count=1",
                       "-timeout=" + LOCAL_RACE_TIMEOUT, "./p"], [shlex.split(line) for line in lines])
        for fragment in ("make lint", "go test ./internal/api -run Budget",
                         "-s agent -p test_guidance.py", "-s hack -p test_docs.py",
                         "hack/plans/parity.py --check", "hack/test_names.py", "--attribution", "GOTMPDIR=", "GOLANGCI_LINT_CACHE=",
                         "export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1"):
            self.assertIn(fragment, result.stdout)
        self.assertNotIn("RESULT:", result.stdout)
        self.assertFalse((self.repo / ".cache").exists())

    def test_empty_selection_does_not_run_an_implicit_root_test(self):
        result = self.gate("--dry-run")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertTrue(any("no changed Go packages" in " ".join(shlex.split(line)) for line in result.stdout.splitlines()))
        self.assertNotIn("go test -race", result.stdout)

    def test_invalid_base_fails(self):
        self.base = "does-not-exist"
        result = self.gate()
        self.assertNotEqual(0, result.returncode)
        self.assertIn("FAIL package-selection", result.stdout)
        self.assertIn("RESULT: FAIL", result.stdout)

    def fake_environment(self, fail="", lint_version=None, probe_git=False):
        pin = (ROOT / "hack/gate-pins").read_text().split("LINT_VERSION=", 1)[1].splitlines()[0].strip().removeprefix("v")
        lint_version = pin if lint_version is None else lint_version
        for name in ("Makefile", "hack/check.sh", "hack/steps.sh", "hack/check-group.sh", "hack/gate-tools.sh", "hack/gate-pins", "go.mod"):
            self.write(name, (ROOT / name).read_text())
        self.commit("Gate command fixtures")
        binary = Path(self.tmp) / "bin"
        binary.mkdir()
        log = Path(self.tmp) / "commands.jsonl"
        probe = ("observed = [subprocess.run(['git', 'config', '--get', key], capture_output=True).returncode\n"
                 "            for key in ('rwgate.host-global', 'rwgate.host-system', 'rwgate.local')]\n"
                 f"with open({str(Path(self.tmp) / 'git-probes.jsonl')!r}, 'a') as probe_log:\n"
                 " probe_log.write(json.dumps([pathlib.Path(sys.argv[0]).name, sys.argv[1:], observed,\n"
                 "                  os.environ.get('GIT_CONFIG_GLOBAL'), os.environ.get('GIT_CONFIG_NOSYSTEM')]) + '\\n')\n"
                 "if observed != [1, 1, 0]:\n"
                 " print('host git configuration leaked or local configuration lost', file=sys.stderr); sys.exit(17)\n"
                 ) if probe_git else ""
        body = (f"#!{sys.executable}\nimport json, os, pathlib, subprocess, sys\n"
                "if pathlib.Path(sys.argv[0]).name.startswith('python3') and len(sys.argv) == 5 and sys.argv[1:3] == ['-I', '-c'] and 'sys.version_info' in sys.argv[3]:\n"
                " print(os.path.abspath(sys.argv[0])); sys.exit(0)\n"
                "if any('rw_gate.py' in a for a in sys.argv) or '-c' in sys.argv:\n"
                f" os.execv({sys.executable!r}, [{sys.executable!r}, *sys.argv[1:]])\n"
                "if pathlib.Path(sys.argv[0]).name == 'go' and sys.argv[1:2] == ['list']:\n"
                " sys.exit(0)\n"
                "if pathlib.Path(sys.argv[0]).name == 'go' and sys.argv[1:] == ['env', 'GOVERSION']:\n"
                " print('go1.26.10'); sys.exit(0)\n"
                "if pathlib.Path(sys.argv[0]).name == 'golangci-lint' and sys.argv[1:] == ['version', '--short']:\n"
                f" print({lint_version!r}); sys.exit(0)\n"
                f"{probe}"
                f"with open({str(log)!r}, 'a') as log:\n"
                " log.write(json.dumps([pathlib.Path(sys.argv[0]).name, sys.argv[1:], "
                "os.environ['GOTMPDIR'], os.environ['GOLANGCI_LINT_CACHE'], os.environ.get('GOFLAGS', '')]) + '\\n')\n"
                "if pathlib.Path(sys.argv[0]).name == 'golangci-lint':\n"
                f" if sys.argv[1:] == ['version', '--short']: print({lint_version!r}); sys.exit(0)\n"
                f" if {fail!r} == 'export-data':\n"
                "  print('export data version 5 is greater than maximum supported version 4', file=sys.stderr); sys.exit(7)\n"
                f"sys.exit(7 if {fail!r} and {fail!r} in sys.argv else 0)\n")
        for tool in ("go", "python3", "golangci-lint"):
            (binary / tool).write_text(body)
            (binary / tool).chmod(0o755)
        return dict(os.environ, PATH=str(binary) + os.pathsep + os.environ["PATH"],
                    HOME=str(self.home),
                    GOLANGCI_LINT=str(binary / "golangci-lint")), log

    def test_every_step_ignores_host_git_config_and_keeps_local_config(self):
        self.write("p/a.go", "package p\n")
        self.commit("Package")
        env, _ = self.fake_environment(probe_git=True)
        planted = Path(self.tmp) / "global.gitconfig"
        system = Path(self.tmp) / "system.gitconfig"
        for path, key in ((planted, "rwgate.host-global"), (system, "rwgate.host-system")):
            subprocess.run(["git", "config", "--file", str(path), key, "planted"], check=True)
        self.git("config", "--local", "rwgate.local", "retained")
        env.update(GIT_CONFIG_GLOBAL=str(planted), GIT_CONFIG_SYSTEM=str(system), GIT_CONFIG_NOSYSTEM="0")
        for key in ("rwgate.host-global", "rwgate.host-system"):
            control = subprocess.run(["git", "config", "--get", key], cwd=self.repo, env=env,
                                     text=True, capture_output=True, timeout=30)
            self.assertEqual("planted", control.stdout.strip(), control.stderr)
        result = self.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        probes = [json.loads(line) for line in (Path(self.tmp) / "git-probes.jsonl").read_text().splitlines()]
        self.assertEqual(10, len(probes))
        for tool, args, observed, global_path, no_system in probes:
            with self.subTest(tool=tool, args=args):
                self.assertEqual([1, 1, 0], observed)
                self.assertEqual("/dev/null", global_path)
                self.assertEqual("1", no_system)
        for path in (planted, system):
            value = subprocess.check_output(["git", "config", "--file", str(path), "--get-regexp", "^rwgate\\."], text=True)
            self.assertIn("planted", value)

    def test_steps_use_private_caches_and_continue_after_failure(self):
        self.write("p/a.go", "package p\n")
        self.commit("Package")
        env, log = self.fake_environment("Budget")
        result = subprocess.run(["bash", str(GATE), str(self.repo), self.base], env=env, text=True, capture_output=True, timeout=30)
        self.assertEqual(1, result.returncode, result.stderr)
        self.assertRegex(result.stdout, r"FAIL byte-budget \d+s")
        self.assertIn("PASS attribution", result.stdout)
        self.assertTrue(result.stdout.endswith("RESULT: FAIL\n"))
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        self.assertEqual(10, len(calls))
        self.assertEqual(["-I", str(self.repo / "hack/test_names.py"), str(self.repo), self.base, self.git("rev-parse", "HEAD").strip()], calls[0][1])
        self.assertEqual(["test", "-race", "-count=1", "-timeout=" + LOCAL_RACE_TIMEOUT, "./p"], calls[2][1])
        self.assertEqual([["run", "--config", ".golangci.yml", "./..."]],
                         [args for tool, args, *_ in calls if tool == "golangci-lint"])
        base = {"GOFLAGS": "-p=2 -buildvcs=false"}
        for _, args, scratch, lint, flags in calls:
            self.assertTrue(flags.startswith(base["GOFLAGS"]), flags)
            if "-race" in args:
                self.assertEqual(race_flags(base), flags)
            else:
                self.assertNotIn("-gcflags", flags)
            self.assertNotIn("-run", flags)
            self.assertNotIn("-skip", flags)
            branch = self.git("branch", "--show-current").strip()
            self.assertTrue(Path(lint).resolve().is_relative_to(self.home.resolve() / ".cache/rwg" / branch / "tmp"))
            self.assertFalse(Path(scratch).resolve().is_relative_to(self.repo.resolve()))
            self.assertFalse(Path(lint).exists())
            self.assertFalse(Path(scratch).exists())

    def test_lint_override_must_match_existing_version_contract(self):
        env, log = self.fake_environment(lint_version="2.8.0")
        result = self.gate(env=env)
        pin = (ROOT / "hack/gate-pins").read_text().split("LINT_VERSION=", 1)[1].splitlines()[0].strip()
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertEqual(f"install golangci-lint {pin}\n", result.stderr)
        self.assertFalse(log.exists())
        control = subprocess.run(["make", "lint"], cwd=self.repo, env=make_env(env),
                                 text=True, capture_output=True, timeout=30)
        self.assertNotEqual(0, control.returncode)
        self.assertIn(f"install golangci-lint {pin}", control.stderr)

    def check_platform_policy(self, platform, inherited, required):
        self.write("internal/argojob/a.go", "package argojob\n")
        self.write("p/a.go", "package p\n")
        self.commit("Portable and native-helper packages")
        env, log = self.fake_environment()
        binary = Path(env["GOLANGCI_LINT"]).parent
        (binary / "uname").write_text(f"#!/bin/sh\necho {platform}\n")
        (binary / "uname").chmod(0o755)
        probe = Path(self.tmp) / "namespace-policy"
        go = binary / "go"
        original = go.read_text()
        go.write_text(f"#!{sys.executable}\nimport os, pathlib, sys\n"
                      f"if '-race' in sys.argv: pathlib.Path({str(probe)!r}).write_text(os.environ.get('OBERTH_REQUIRE_HOLD_NAMESPACES', 'unset'))\n"
                      f"exec({original!r})\n")
        env["OBERTH_REQUIRE_HOLD_NAMESPACES"] = inherited
        result = self.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual(required, probe.read_text())
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        race = next(args for tool, args, *_ in calls if tool == "go" and "-race" in args)
        self.assertEqual(["test", "-race", "-count=1", "-timeout=" + LOCAL_RACE_TIMEOUT, "./internal/argojob", "./p"], race)
        note = "NOTE: macOS skips Linux-only native-helper and *_linux tests; required on Linux."
        self.assertEqual(1 if platform == "Darwin" else 0, result.stdout.count(note))
        preview = self.gate("--dry-run", env=env)
        self.assertEqual(0, preview.returncode, preview.stdout + preview.stderr)
        self.assertIn(f"export OBERTH_REQUIRE_HOLD_NAMESPACES={required}\n", preview.stdout)
        self.assertEqual(1 if platform == "Darwin" else 0, preview.stdout.count(note))

    def test_macos_skips_native_helpers_with_one_note(self):
        self.check_platform_policy("Darwin", "1", "0")

    def test_linux_keeps_native_helpers_mandatory(self):
        self.check_platform_policy("Linux", "0", "1")

    def test_lint_analysis_failure_still_continues_other_steps(self):
        env, _ = self.fake_environment(fail="export-data")
        result = self.gate(env=env)
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertIn("FAIL lint", result.stdout)
        self.assertIn("PASS attribution", result.stdout)

    def test_docs_go_guards_are_included_and_propagate_failure(self):
        pattern = "^Test(Documentation|ReleaseExample|OwnWorkflowsSubmitAdmission)"
        env, log = self.fake_environment(fail=pattern)
        preview = self.gate("--dry-run")
        command = ["go", "test", "-count=1", "-timeout=120s", "./pkg/argoworkflow", "-run", pattern]
        self.assertIn(command, [shlex.split(line) for line in preview.stdout.splitlines()])
        result = self.gate(env=env)
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertIn("FAIL docs-go", result.stdout)
        self.assertIn("PASS parity", result.stdout)
        self.assertTrue(result.stdout.endswith("RESULT: FAIL\n"))
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        self.assertIn(command[1:], [args for tool, args, *_ in calls if tool == "go"])

    def test_remedy_guard_failure_fails_gate(self):
        env, log = self.fake_environment(fail="^TestRemediesThatWork$")
        result = self.gate(env=env)
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertIn("FAIL remedies", result.stdout)
        self.assertIn("PASS attribution", result.stdout)
        self.assertTrue(result.stdout.endswith("RESULT: FAIL\n"))
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        self.assertIn(["test", "-count=1", "-timeout=120s", "./cmd/oberth", "-run", "^TestRemediesThatWork$"],
                      [args for tool, args, *_ in calls if tool == "go"])

    def test_test_tree_guard_rejects_litter_and_preserves_command_failure(self):
        helper = str(ROOT / 'hack/rw_gate.py')
        # Declared tooling caches stay ignored; ordinary new source files fail.
        self.write('.cache/existing', 'caller data')
        for code in (0, 7):
            with self.subTest(code=code):
                result = subprocess.run([sys.executable, '-I', helper, '--test-tree', str(self.repo),
                    sys.executable, '-I', '-c',
                    "from pathlib import Path; Path('result.json').write_text('receipt'); Path('.cache/check.clock').write_text('timing'); raise SystemExit(" + str(code) + ")"],
                    text=True, capture_output=True)
                self.assertEqual(code or 1, result.returncode, result.stderr)
                self.assertIn('result.json', result.stderr)
                self.assertNotIn('.cache/check.clock', result.stderr)
                self.assertNotIn('.cache/existing', result.stderr)
                (self.repo / 'result.json').unlink()

    def test_test_tree_guard_preserves_non_utf8_filenames(self):
        self.write('existing-' + chr(0xdcff), 'caller data')
        command = [sys.executable, '-I', str(ROOT / 'hack/rw_gate.py'), '--test-tree', str(self.repo),
                   sys.executable, '-I', '-c']
        result = subprocess.run(command + ['pass'], text=True, capture_output=True)
        self.assertEqual(0, result.returncode, result.stderr)
        result = subprocess.run(command + [
            "from pathlib import Path; Path('new-' + chr(0xdcff)).write_text('receipt')"],
            text=True, capture_output=True)
        self.assertEqual(1, result.returncode, result.stderr)
        self.assertIn('new-', result.stderr)
        self.assertNotIn('existing-', result.stderr)

    def test_dirty_worktree_fails(self):
        env, _ = self.fake_environment()
        self.write("seed", "uncommitted\n")
        result = self.gate(env=env)
        self.assertEqual(1, result.returncode, result.stderr)
        self.assertIn("FAIL tree-clean", result.stdout)
        self.assertIn("RESULT: FAIL", result.stdout)

    def test_empty_commit_range_reports_attribution_note(self):
        env, _ = self.fake_environment()
        self.base = self.git("rev-parse", "HEAD").strip()
        result = self.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout)
        self.assertIn("no commits over base", result.stdout)
        self.assertIn("PASS attribution", result.stdout)
        self.assertTrue(result.stdout.endswith("RESULT: PASS\n"))

    def test_success_and_attribution_failure(self):
        env, _ = self.fake_environment()
        fixture_base = self.git("rev-parse", "HEAD").strip()
        for message, status in (("Ordinary change", 0), ("Co-Authored-By: fixture", 1),
                                ("Generated with fixture", 1), ("Claude fixture", 1), ("Anthropic fixture", 1)):
            with self.subTest(message=message):
                self.git("reset", "--hard", fixture_base)
                self.git("commit", "--allow-empty", "-qm", message)
                result = subprocess.run(["bash", str(GATE), str(self.repo), self.base], env=env, text=True, capture_output=True, timeout=30)
                self.assertEqual(status, result.returncode, result.stderr)
                self.assertIn("RESULT: " + ("FAIL" if status else "PASS"), result.stdout)


class MakeTargets(unittest.TestCase):
    def test_gate_shell_messages_pass_existing_remedy_parser(self):
        path = ROOT / "cmd/oberth/testdata/remedies/check.py"
        spec = importlib.util.spec_from_file_location("gate_remedies", path)
        checker = importlib.util.module_from_spec(spec)
        with patch.object(sys, "argv", [str(path), str(ROOT)]):
            spec.loader.exec_module(checker)
        errors = [error for row in checker.quoted_texts(GATE)
                  for error in checker.inspect(row, {})[0]]
        self.assertEqual([], errors)

    def test_existing_targets_keep_dispatch(self):
        for target in ("test", "check", "lint-selftest", "lint", "guards", "store-check"):
            result = subprocess.run(["make", "-n", target], cwd=ROOT, env=make_env(), text=True, capture_output=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stderr)
            self.assertEqual("@bash hack/check.sh " + target, "@" + result.stdout.strip())

    def test_plan_lane_discovers_new_gate_tests(self):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory)
            log = binary / "calls.jsonl"
            python = binary / "python3"
            python.write_text(f"#!{sys.executable}\nimport json, sys\n"
                              f"with open({str(log)!r}, 'a') as log:\n"
                              " log.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                              "sys.exit(7 if '-s' in sys.argv and sys.argv[sys.argv.index('-s') + 1] == 'hack' else 0)\n")
            python.chmod(0o755)
            go = binary / "go"
            go.write_text('#!/bin/sh\nif [ "$*" = "env GOVERSION" ]; then echo go1.26.10; exit; fi\nexit 99\n')
            go.chmod(0o755)
            env = dict(os.environ, PATH=str(binary) + os.pathsep + os.environ['PATH'],
                       GOTMPDIR=directory, CHECK_ARTIFACTS=str(binary / 'artifacts'),
                       GOLANGCI_LINT=str(binary / "lint"))
            (binary / "lint").write_text("#!/bin/sh\necho 2.12.2\n")
            (binary / "lint").chmod(0o755)
            for target in ("test", "check"):
                log.write_text("")
                result = subprocess.run(["make", target], cwd=ROOT, env=make_env(env),
                                        text=True, capture_output=True, timeout=30)
                self.assertNotEqual(0, result.returncode, result.stdout)
                calls = [json.loads(line) for line in log.read_text().splitlines()]
                command = next(args for args in calls if '-s' in args and args[args.index('-s') + 1] == 'hack')
                self.assertTrue(fnmatch.fnmatch(Path(__file__).name, command[command.index('-p') + 1]))
                self.assertIn('FAIL (7)', result.stderr)

    def test_script_targets_forward_arguments(self):
        for target, argument, expected in (
                ("rw-gate", "BASE=abc123", 'hack/rw-gate.sh'),
                ("report-check", "REPORT=report.txt", 'hack/report-check.sh "report.txt"')):
            result = subprocess.run(["make", "-n", target, argument], cwd=ROOT, env=make_env(), text=True, capture_output=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stderr)
            self.assertIn(expected, result.stdout)


class Reports(unittest.TestCase):
    VALID = ("VERDICT: READY\nHEAD: " + "a" * 40 + " gatescript\nCOMMITS\nabcdef0 Example\n"
             "BLAST RADIUS\n- hack tooling\nCONTROLS\n- removal failed\nTRIZ\n- five questions\n"
             "GATES\nGATE: head=" + "a" * 40 + " base=" + "b" * 40 + " logs=local\n"
             "PASS race 1s\nRESULT: PASS\n")

    def check_report(self, text):
        with tempfile.TemporaryDirectory() as directory:
            report = Path(directory) / "report.txt"
            report.write_text(text)
            return subprocess.run(["bash", str(CHECK), str(report)], text=True, capture_output=True, timeout=30)

    def test_valid_report(self):
        result = self.check_report(self.VALID)
        self.assertEqual(0, result.returncode, result.stdout)

    def test_markdown_sections(self):
        result = self.check_report(self.VALID.replace("COMMITS\n", "## COMMITS:\n")
                                   .replace("BLAST RADIUS\n", "## BLAST RADIUS:\n"))
        self.assertEqual(0, result.returncode, result.stdout)

    def test_markdown_heading_normalization_is_shared(self):
        result = self.check_report(self.VALID.replace("COMMITS\n", "## Commits:\n"))
        self.assertEqual(0, result.returncode, result.stdout)

    def test_each_missing_requirement(self):
        for old, new, missing in (("VERDICT: READY\n", "", "VERDICT:"),
                                  ("COMMITS\n", "CHANGES\n", "COMMITS"),
                                  ("BLAST RADIUS\n", "SCOPE\n", "BLAST RADIUS"),
                                  ("- hack tooling\n", "", "BLAST RADIUS"),
                                  ("RESULT: PASS", "RESULT: FAIL", "RESULT: PASS")):
            with self.subTest(missing=missing):
                result = self.check_report(self.VALID.replace(old, new))
                self.assertEqual(1, result.returncode)
                self.assertIn("MISSING:", result.stdout)
                self.assertIn(missing, result.stdout)

    def test_empty_blast_radius_before_result_is_rejected(self):
        result = self.check_report("VERDICT: READY\nCOMMITS\na\nBLAST RADIUS\nRESULT: PASS\n")
        self.assertEqual(1, result.returncode, result.stdout)
        self.assertIn("BLAST RADIUS", result.stdout)

    def test_all_missing_are_reported(self):
        result = self.check_report("")
        self.assertEqual(1, result.returncode)
        self.assertGreaterEqual(result.stdout.count("MISSING:"), 4)

    def test_fix_sections_and_gate_evidence_are_required(self):
        for old, new in (("HEAD: " + "a" * 40 + " gatescript\n", ""),
                         ("abcdef0 Example\n", "no commit hash\n"),
                         ("CONTROLS\n- removal failed\n", ""),
                         ("TRIZ\n- five questions\n", ""),
                         ("PASS race 1s\n", ""),
                         ("GATE: head=" + "a" * 40, "GATE: head=" + "c" * 40),
                         ("RESULT: PASS", "RESULT: DRY-RUN"),
                         ("RESULT: PASS", "RESULT: PASS\nRESULT: FAIL"),
                         ("PASS race 1s", "FAIL race 1s"),
                         ("COMMITS\nabcdef0 Example", "COMMITS\n\nCHANGES\nabcdef0 Example")):
            with self.subTest(old=old):
                result = self.check_report(self.VALID.replace(old, new))
                self.assertEqual(1, result.returncode, result.stdout)
                self.assertIn("MISSING:", result.stdout)

    def test_gate_result_belongs_to_completed_last_run(self):
        current = "c" * 40
        header = f"GATE: head={current} base={'b' * 40} logs=local\n"
        report = self.VALID.replace("HEAD: " + "a" * 40, "HEAD: " + current)
        for tail in (header + "PASS tree-clean 0s\n",
                     header + "RESULT: PASS\n",
                     header + "FAIL race 1s\nRESULT: PASS\n",
                     "GATE: head=" + "d" * 40 + " base=local logs=local\nPASS race 1s\nRESULT: PASS\n"):
            with self.subTest(tail=tail):
                result = self.check_report(report + tail)
                self.assertEqual(1, result.returncode, result.stdout)
        result = self.check_report(report + header + "PASS race 1s\nRESULT: PASS\n")
        self.assertEqual(0, result.returncode, result.stdout)

    def test_unreadable_report(self):
        result = subprocess.run(["bash", str(CHECK), "/no/such/report"], text=True, capture_output=True, timeout=30)
        self.assertNotEqual(0, result.returncode)


if __name__ == "__main__":
    unittest.main()
