"""The coder gate selects one supported Python for itself and Go children."""
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest

import test_check_rw_gate as fixtures


ROOT = Path(__file__).resolve().parents[1]


class PythonGate(unittest.TestCase):
    def fixture(self):
        case = fixtures.CoderGate()
        case.setUp()
        self.addCleanup(case.doCleanups)
        case.write("p/a.go", "package p\n")
        case.commit("Python gate probe")
        env, log = case.fake_environment()
        binary = Path(env["GOLANGCI_LINT"]).parent
        modern = (binary / "python3").read_text()
        for name in ("bash", "sh", "git", "dirname", "sed", "mkdir", "mktemp", "find", "cat", "make", "uname", "chmod", "env"):
            (binary / name).symlink_to(shutil.which(name))
        old = binary / "python3"
        old.write_text(f"#!{sys.executable}\nimport os, sys\n"
                       "if len(sys.argv) == 5 and sys.argv[1:3] == ['-I', '-c'] and 'sys.version_info' in sys.argv[3]: sys.exit(1)\n"
                       "if '-c' in sys.argv and 'import walkio' in sys.argv[sys.argv.index('-c')+1]:\n"
                       " print('Python 3.9 cannot import walkio: int | None', file=sys.stderr); sys.exit(9)\n"
                       f"exec({modern!r})\n")
        env["PATH"] = str(binary)
        probe = Path(case.tmp) / "go-child-python.json"
        source = (f"import json, pathlib, shutil, sys; sys.path.insert(0, {str(ROOT / 'test/walk')!r}); "
                  "import walkio; "
                  f"pathlib.Path({str(probe)!r}).write_text(json.dumps([pathlib.Path(shutil.which('python3')).read_text(), list(sys.version_info[:2])]))")
        go = binary / "go"
        go.write_text(f"#!{sys.executable}\nimport subprocess, sys\n"
                      f"if '-race' in sys.argv: subprocess.run(['python3', '-I', '-c', {source!r}], check=True)\n"
                      f"exec({go.read_text()!r})\n")
        return case, env, log, binary, modern, probe

    def test_python_minimum_is_declared_in_shared_pins(self):
        pins = dict(line.split("=", 1) for line in (ROOT / "hack/gate-pins").read_text().splitlines())
        self.assertGreaterEqual(tuple(map(int, pins["PYTHON_MIN_VERSION"].split("."))), (3, 10))

    def test_old_or_missing_python_refused_before_test_work(self):
        case, env, log, binary, _, probe = self.fixture()
        for missing in (False, True):
            if missing:
                (binary / "python3").unlink()
            for args in ((), ("--dry-run",)):
                with self.subTest(missing=missing, args=args):
                    result = case.gate(*args, env=env)
                    self.assertNotEqual(0, result.returncode)
                    self.assertEqual("use Python 3.10 or newer; put python3 on PATH\n", result.stderr)
                    self.assertFalse(log.exists())
                    self.assertFalse(probe.exists())
                    self.assertFalse((case.repo / ".cache").exists())

    def test_python_checked_before_default_linter_wrapper(self):
        case, env, _, _, _, _ = self.fixture()
        marker = Path(case.tmp) / "default-linter-started"
        case.write("hack/lint-tool.sh", f"#!/bin/sh\nprintf started > '{marker}'\nexit 1\n")
        (case.repo / "hack/lint-tool.sh").chmod(0o755)
        case.commit("Default linter probe")
        env.pop("GOLANGCI_LINT")
        result = case.gate(env=env)
        self.assertEqual("use Python 3.10 or newer; put python3 on PATH\n", result.stderr)
        self.assertFalse(marker.exists())

    def check_supported_python(self, versioned):
        case, env, _, binary, modern, probe = self.fixture()
        if versioned:
            selected = binary / "python3.15"
        else:
            later = Path(case.tmp) / "later python"
            later.mkdir()
            selected = later / "python3"
            env["PATH"] += os.pathsep + str(later)
        selected.write_text(modern)
        selected.chmod(0o755)
        result = case.gate(env=env)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        launcher, version = json.loads(probe.read_text())
        self.assertEqual(["exec", str(selected.absolute()), "$@"], shlex.split(launcher.splitlines()[1]))
        self.assertGreaterEqual(tuple(version), (3, 10))
        branch = case.git("branch", "--show-current").strip()
        scratch = case.home / ".cache/rwg" / branch / "tmp"
        self.assertEqual([], list(scratch.iterdir()))
        preview = case.gate("--dry-run", env=env)
        self.assertEqual(0, preview.returncode, preview.stdout + preview.stderr)
        self.assertIn("printf", preview.stdout)
        self.assertIn("export PATH=", preview.stdout)
        self.assertFalse((case.repo / ".cache/rw-gate.DRY-RUN").exists())
        self.assertEqual([], list(scratch.iterdir()))

    def test_versioned_python_pins_go_child_walk_contract(self):
        self.check_supported_python(True)

    def test_later_path_python_pins_go_child_walk_contract(self):
        self.check_supported_python(False)

    def test_selected_interpreter_survives_version_manager_change(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        changed = root / "changed"
        shim = root / "python3"
        shim.write_text(f"#!/bin/sh\n[ ! -f '{changed}' ] || exit 9\nexec '{sys.executable}' \"$@\"\n")
        shim.chmod(0o755)
        script = ('source "$1/hack/gate-tools.sh"; gate_python || exit 1; '
                  'printf changed > "$2"; "$GATE_PYTHON" -I -c "print(42)"')
        result = subprocess.run(["/bin/bash", "-c", script, "python-pin", str(ROOT), str(changed)],
                                env=dict(os.environ, PATH=str(root) + ":/usr/bin:/bin"),
                                text=True, capture_output=True, timeout=10)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual("42\n", result.stdout)
