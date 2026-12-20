"""Gate tool mismatches stop before any test, build or analysis runs."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class GatePins(unittest.TestCase):
    def test_pins_agree_with_module_and_release_inputs(self):
        pins = dict(line.split('=', 1) for line in (ROOT / 'hack/gate-pins').read_text().splitlines())
        self.assertIn('\ngo ' + pins['GO_VERSION'] + '\n', (ROOT / 'go.mod').read_text())
        self.assertIn('github.com/golangci/golangci-lint/v2 ' + pins['LINT_VERSION'] + ' ',
                      (ROOT / 'hack/tools/go.mod').read_text())

    def fixture(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        for name in ('Makefile', 'hack/check.sh', 'hack/steps.sh', 'hack/check-group.sh', 'hack/rw-gate.sh',
                     'hack/rw_gate.py', 'hack/gate-tools.sh', 'hack/gate-pins'):
            if (ROOT / name).exists():
                target = root / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, target)
        (root / 'bin').mkdir()
        for tool, body in {
            'go': '[ "$GOTOOLCHAIN" = local ] || exit 99\nif [ "$*" = "env GOVERSION" ]; then echo "${PROBE_GO:-go1.27.3}"; exit; fi\necho work >> "$PROBE_WORK"\n',
            'lint': 'if [ "$*" = "version --short" ]; then echo "${PROBE_LINT:-2.12.2}"; exit; fi\necho work >> "$PROBE_WORK"\n',
            'python3': 'exit 0\n',
        }.items():
            path = root / 'bin' / tool
            path.write_text('#!/bin/sh\n' + body)
            path.chmod(0o755)
        for args in (('init', '-q'), ('config', 'user.name', 'Fixture'),
                     ('config', 'user.email', 'fixture@example.test'), ('add', '.'),
                     ('commit', '-qm', 'Fixture')):
            subprocess.run(['git', *args], cwd=root, check=True, capture_output=True)
        env = dict(os.environ, PATH=str(root / 'bin') + os.pathsep + os.environ['PATH'],
                   GOLANGCI_LINT=str(root / 'bin/lint'), PROBE_WORK=str(root / 'work'),
                   GOTOOLCHAIN='go1.27.3+auto')
        return root, env

    def test_check_targets_refuse_unpinned_go_before_work(self):
        root, env = self.fixture()
        for target in ('test', 'store-check', 'lint', 'lint-selftest', 'guards', 'check'):
            with self.subTest(target=target):
                result = subprocess.run(['bash', 'hack/check.sh', target], cwd=root, env=env,
                                        text=True, capture_output=True, timeout=30)
                self.assertEqual(1, result.returncode, result.stdout + result.stderr)
                self.assertEqual('use go 1.26.10\n', result.stderr)
                self.assertFalse((root / 'work').exists())

    def test_lint_and_check_refuse_unpinned_linter_before_work(self):
        root, env = self.fixture()
        env.update(PROBE_GO='go1.26.10', PROBE_LINT='2.8.0')
        for target in ('lint', 'lint-selftest', 'check'):
            with self.subTest(target=target):
                result = subprocess.run(['bash', 'hack/check.sh', target], cwd=root, env=env,
                                        text=True, capture_output=True, timeout=30)
                self.assertEqual(1, result.returncode, result.stdout + result.stderr)
                self.assertEqual('install golangci-lint v2.12.2\n', result.stderr)
                self.assertFalse((root / 'work').exists())

    def test_coder_gate_refuses_before_package_selection(self):
        root, env = self.fixture()
        head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=root, text=True).strip()
        for flags in ([], ['--dry-run']):
            with self.subTest(flags=flags):
                result = subprocess.run(['bash', 'hack/rw-gate.sh', str(root), head, *flags], cwd=root, env=env,
                                        text=True, capture_output=True, timeout=30)
                self.assertNotEqual(0, result.returncode)
                self.assertEqual('use go 1.26.10\n', result.stderr)
                self.assertFalse((root / 'work').exists())

    def test_matched_tools_disable_automatic_go_selection(self):
        root, env = self.fixture()
        env['PROBE_GO'] = 'go1.26.10'
        result = subprocess.run(['bash', 'hack/gate-tools.sh', 'check'], cwd=root, env=env,
                                text=True, capture_output=True, timeout=30)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual('', result.stdout + result.stderr)
        self.assertFalse((root / 'work').exists())

    def test_missing_linter_has_the_same_single_remedy(self):
        root, env = self.fixture()
        env.update(PROBE_GO='go1.26.10', GOLANGCI_LINT=str(root / 'missing-linter'))
        result = subprocess.run(['bash', 'hack/gate-tools.sh', 'check'], cwd=root, env=env,
                                text=True, capture_output=True, timeout=30)
        self.assertEqual(1, result.returncode)
        self.assertEqual('install golangci-lint v2.12.2\n', result.stderr)

    def test_deadcode_target_refuses_unpinned_go_before_work(self):
        root, env = self.fixture()
        result = subprocess.run(['make', '-s', 'deadcode'], cwd=root, env=env,
                                text=True, capture_output=True, timeout=30)
        self.assertNotEqual(0, result.returncode)
        self.assertIn('use go 1.26.10\n', result.stderr)
        self.assertFalse((root / 'work').exists())

    def test_selftest_runs_the_checked_default_linter(self):
        root, env = self.fixture()
        env['PROBE_GO'] = 'go1.26.10'
        env.pop('GOLANGCI_LINT')
        launcher = root / 'hack/lint-tool.sh'
        launcher.write_text('#!/bin/sh\necho 2.12.2\n')
        launcher.chmod(0o755)
        (root / 'bin/python3').write_text('#!/bin/sh\n[ "$GOLANGCI_LINT" = "$PWD/hack/lint-tool.sh" ]\n')
        result = subprocess.run(['bash', 'hack/check.sh', 'lint-selftest'], cwd=root, env=env,
                                text=True, capture_output=True, timeout=30)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)


if __name__ == '__main__':
    unittest.main()
