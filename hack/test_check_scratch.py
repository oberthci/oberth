"""Gate temporary paths must stay outside the checkout, including symlinks."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import unittest

import test_check_rw_gate as fixtures


class ScratchGate(unittest.TestCase):
    def fixture(self):
        case = fixtures.CoderGate()
        case.setUp()
        self.addCleanup(case.doCleanups)
        case.write("p/a.go", "package p\n")
        case.commit("Scratch probe")
        env, log = case.fake_environment()
        inside = case.repo / "inherited scratch"
        inside.mkdir()
        case.git("add", ".")
        for key in ("GOTMPDIR", "TMPDIR", "TMP", "TEMP"):
            env[key] = str(inside)
        return case, env, log

    def test_resolved_gotmpdir_and_all_temporary_dirs_are_outside_worktree(self):
        case, env, log = self.fixture()
        case.git("switch", "--detach")
        probe = Path(case.tmp) / "temporary-paths.json"
        go = Path(env["GOLANGCI_LINT"]).parent / "go"
        go.write_text(f"#!{sys.executable}\nimport json, os, pathlib, sys, tempfile\n"
                      f"if '-race' in sys.argv:\n"
                      f" paths = {{key: os.environ[key] for key in ('GOTMPDIR', 'TMPDIR', 'TMP', 'TEMP', 'GOLANGCI_LINT_CACHE')}}\n"
                      f" paths['python-bin'] = os.environ['PATH'].split(os.pathsep)[0]\n"
                      f" with tempfile.TemporaryDirectory() as temporary: paths['python-temp'] = temporary\n"
                      f" pathlib.Path({str(probe)!r}).write_text(json.dumps(paths))\n"
                      f"exec({go.read_text()!r})\n")
        result = case.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        branch = "detached-" + case.git("rev-parse", "HEAD").strip()
        parent = case.home.resolve() / ".cache/rwg" / branch / "tmp"
        for key, value in json.loads(probe.read_text()).items():
            with self.subTest(key=key):
                path = Path(value).resolve()
                self.assertFalse(path.is_relative_to(case.repo.resolve()), value)
                if key in ("python-bin", "GOLANGCI_LINT_CACHE"):
                    self.assertTrue(path.is_relative_to(parent), value)
                else:
                    self.assertLess(len(os.fsencode(value + "/hold-4294967295/state/hold.sock")), 104)
                self.assertFalse(path.exists(), value)
        self.assertIn("PASS attribution", result.stdout)
        self.assertTrue(log.exists())
        self.assertFalse((case.repo / ".cache").exists())
        logs = list((parent.parent / "logs").glob("*/*-tree-clean.log"))
        self.assertEqual(1, len(logs), result.stdout)

    def test_symlinked_temporary_root_into_checkout_is_refused(self):
        for component in ("cache", "tmp", "logs"):
            with self.subTest(component=component):
                case, env, log = self.fixture()
                branch = case.git("branch", "--show-current").strip()
                cache = case.home / ".cache/rwg" / branch
                if component == "cache":
                    cache.parent.mkdir(parents=True)
                    cache.symlink_to(case.repo, target_is_directory=True)
                else:
                    cache.mkdir(parents=True)
                    (cache / component).symlink_to(case.repo, target_is_directory=True)
                result = case.gate(env=env)
                self.assertNotEqual(0, result.returncode)
                self.assertIn("gate cache and temporary paths must resolve outside the checkout", result.stderr)
                self.assertFalse(log.exists())

    def test_home_inside_checkout_is_refused(self):
        case, env, log = self.fixture()
        env["HOME"] = str(case.repo)
        result = case.gate(env=env)
        self.assertNotEqual(0, result.returncode)
        self.assertIn("must resolve outside the checkout", result.stderr)
        self.assertFalse(log.exists())

    def test_concurrent_invocations_have_disjoint_scratch(self):
        case, env, log = self.fixture()
        processes = [subprocess.Popen(["bash", str(fixtures.GATE), str(case.repo), case.base],
                                      env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                     for _ in range(2)]
        for process in processes:
            stdout, stderr = process.communicate(timeout=30)
            self.assertEqual(0, process.returncode, stdout + stderr)
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        scratch = [Path(row[2]) for row in calls if row[0] == "go" and "-race" in row[1]]
        self.assertEqual(2, len(set(scratch)))
        self.assertTrue(all(not path.parent.exists() for path in scratch))

    def test_real_go_tempdir_does_not_discover_checkout_git(self):
        case, env, _ = self.fixture()
        actual_go = shutil.which("go")
        env["GOCACHE"] = subprocess.check_output([actual_go, "env", "GOCACHE"], text=True).strip()
        output = Path(case.tmp) / "go-tempdir"
        env.update(PROBE_TEMP_OUT=str(output), PROBE_WORKTREE=str(case.repo.resolve()))
        case.write("p/temp_test.go", '''package p
import ("os"; "os/exec"; "path/filepath"; "strings"; "testing")
func TestGateTempDir(t *testing.T) {
    dir, err := filepath.EvalSymlinks(t.TempDir())
    if err != nil { t.Fatal(err) }
    root := os.Getenv("PROBE_WORKTREE")
    if dir == root || strings.HasPrefix(dir, root + string(filepath.Separator)) { t.Fatal("checkout-local Go TempDir", dir) }
    command := exec.Command("git", "rev-parse", "--show-toplevel")
    command.Dir = dir
    if out, err := command.CombinedOutput(); err == nil { t.Fatalf("temporary directory discovered Git checkout: %s", out) }
    if err := os.WriteFile(os.Getenv("PROBE_TEMP_OUT"), []byte(dir), 0600); err != nil { t.Fatal(err) }
}
''')
        case.commit("Real Go TempDir probe")
        go = Path(env["GOLANGCI_LINT"]).parent / "go"
        go.write_text(f"#!{sys.executable}\nimport subprocess, sys\n"
                      f"if '-race' in sys.argv: subprocess.run([{actual_go!r}, 'test', '-count=1', './p'], check=True)\n"
                      f"exec({go.read_text()!r})\n")
        result = case.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertFalse(Path(output.read_text()).exists())

    def test_dry_run_uses_external_scratch_and_cleans_metadata_temps(self):
        case, env, _ = self.fixture()
        result = case.gate("--dry-run", env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertNotIn(str(case.repo / ".cache"), result.stdout)
        for key in ("GOTMPDIR=", "TMPDIR=", "TMP=", "TEMP="):
            self.assertIn(key, result.stdout)
        branch = case.git("branch", "--show-current").strip()
        parent = case.home / ".cache/rwg" / branch / "tmp"
        self.assertEqual([], list(parent.iterdir()))
        self.assertFalse((parent.parent / "logs").exists())
