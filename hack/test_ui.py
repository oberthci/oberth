"""Pin the optional browser gate's explicit skip and missing-runtime outcomes."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class BrowserGate(unittest.TestCase):
    def run_gate(self, browser, commands=None, extra_env=None):
        root = Path(__file__).resolve().parents[1]
        scratch = Path(os.environ.get('GOTMPDIR', Path.home() / '.cache/go-tmp'))
        scratch.mkdir(parents=True, exist_ok=True)
        directory = Path(self.enterContext(tempfile.TemporaryDirectory(dir=scratch)))
        # The gate writes ignored output into its checkout; a pipeline step's checkout may be read-only.
        self.checkout = directory / 'checkout'
        (self.checkout / 'hack').mkdir(parents=True)
        for name in ('ui-check.sh', 'webui/suite-budget.sh', 'gate-tools.sh', 'gate-pins'):
            (self.checkout / 'hack' / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(root / 'hack' / name, self.checkout / 'hack' / name)
        (directory / 'dirname').symlink_to(shutil.which('dirname'))
        if browser:
            executable = directory / 'chromium'
            executable.write_text('#!/bin/sh\nexit 0\n')
            executable.chmod(0o755)
        for name, source in {'go': '#!/bin/sh\necho go1.26.10\n', **(commands or {})}.items():
            executable = directory / name
            executable.write_text(source)
            executable.chmod(0o755)
        environment = {**os.environ, 'PATH': str(directory)}
        environment.pop('OBERTH_UI_LIMIT', None)
        environment.update(extra_env or {})
        environment.pop('OBERTH_UI_ARTIFACTS', None)
        return subprocess.run(['/bin/bash', 'hack/ui-check.sh'], cwd=self.checkout,
                              env=environment,
                              capture_output=True, text=True, check=False)

    def test_missing_browser_is_an_explicit_skip(self):
        result = self.run_gate(False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('ui-browser: SKIPPED (chromium is not on PATH)', result.stdout)

    def test_present_browser_requires_the_checker_runtime(self):
        result = self.run_gate(True)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('node is required', result.stderr)

    def test_browser_gate_refuses_unpinned_go_before_compilation(self):
        result = self.run_gate(True, {
            'node': '#!/bin/sh\necho 22\n',
            'go': '#!/bin/sh\necho go1.27.3\n',
            'mkdir': '#!/bin/sh\nexec /bin/mkdir "$@"\n',
            'cat': '#!/bin/sh\nexec /bin/cat "$@"\n',
            'timeout': '#!/bin/sh\necho unexpected work\n',
        })
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertEqual('use go 1.26.10\n', result.stderr)
        self.assertNotIn('unexpected work', result.stdout)

    def test_hard_limit_reports_the_stalled_step_and_uses_ignored_output(self):
        result = self.run_gate(True, {
            'node': '#!/bin/sh\nprintf "22\\n"\n',
            'mkdir': '#!/bin/sh\nexec /bin/mkdir "$@"\n',
            'timeout': '''#!/bin/sh
[ "$1" = --signal=KILL ] || exit 2
[ "$2" = 600s ] && [ "$3" = go ] && exit 0
[ "$2" = 720s ] && [ "$3" = node ] || exit 2
[ "$OBERTH_UI_ARTIFACTS" = "$PWD/.cache/webui" ] || exit 3
printf 'stalled browser assertion' > "$OBERTH_UI_STEP_FILE"
exit 137
''',
        })
        self.assertEqual(result.returncode, 137, result.stdout + result.stderr)
        self.assertEqual(result.stderr,
                         'ui-browser: FAIL (720s limit: stalled browser assertion)\n')
        self.assertNotIn('ui-browser: PASS', result.stdout)
        self.assertEqual('stalled browser assertion',
                         (self.checkout / '.cache/webui/check-step').read_text())

    def test_hard_limit_keeps_earlier_lane_failures(self):
        result = self.run_gate(True, {
            'node': '#!/bin/sh\nprintf "22\\n"\n',
            'mkdir': '#!/bin/sh\nexec /bin/mkdir "$@"\n',
            'timeout': '''#!/bin/sh
[ "$3" = go ] && exit 0
echo 'ui-browser: FAIL (issueLease: earlier assertion)' >&2
printf 'runRows: stalled' > "$OBERTH_UI_STEP_FILE"
exit 137
''',
        })
        self.assertEqual(result.returncode, 137, result.stdout + result.stderr)
        self.assertEqual(result.stderr, 'ui-browser: FAIL (issueLease: earlier assertion)\n'
                         'ui-browser: FAIL (720s limit: runRows: stalled)\n')

    def test_configured_browser_limit_is_honored(self):
        result = self.run_gate(True, {
            'node': '#!/bin/sh\necho 22\n',
            'mkdir': '#!/bin/sh\nexec /bin/mkdir "$@"\n',
            'cat': '#!/bin/sh\nexec /bin/cat "$@"\n',
            'timeout': '''#!/bin/sh
[ "$2" = 600s ] && [ "$3" = go ] && exit 0
[ "$2" = 123s ] && [ "$3" = node ] || exit 2
''',
        }, {'OBERTH_UI_LIMIT': '123'})
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('ui-browser: PASS', result.stdout)

    def test_node20_enables_websocket_and_preserves_existing_options(self):
        for major in (20, 22):
            with self.subTest(major=major):
                expected = '--no-warnings' + (' --experimental-websocket' if major < 22 else '')
                result = self.run_gate(True, {
                    'node': f'#!/bin/sh\nprintf "{major}\\n"\n',
                    'mkdir': '#!/bin/sh\nexec /bin/mkdir "$@"\n',
                    'cat': '#!/bin/sh\nexec /bin/cat "$@"\n',
                    'timeout': '''#!/bin/sh
[ "$2" = 600s ] && [ "$3" = go ] && exit 0
[ "$2" = 720s ] && [ "$3" = node ] || exit 2
[ "$NODE_OPTIONS" = "$EXPECTED_NODE_OPTIONS" ] || exit 3
''',
                }, {'NODE_OPTIONS': '--no-warnings', 'EXPECTED_NODE_OPTIONS': expected})
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertRegex(result.stdout, r'ui-browser: PASS \([0-9]+s\)')


class IssueColumns(unittest.TestCase):
    @unittest.skipUnless(shutil.which('node'), 'node is not installed')
    def test_repo_agent_account_cells_and_uniform_header(self):
        root = Path(__file__).resolve().parents[1]
        result = subprocess.run(['node', 'hack/webui/issue-columns-unit.mjs'], cwd=root,
                                capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('Issue column assertions passed', result.stdout)


class BrowserCheckDispatch(unittest.TestCase):
    @unittest.skipUnless(shutil.which('node'), 'node is not installed')
    def test_browser_check_dispatch_and_independent_additions(self):
        root = Path(__file__).resolve().parents[1]
        result = subprocess.run(['node', '--test', 'hack/webui/check-unit.mjs'], cwd=root,
                                capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


class WebUIUnitGate(unittest.TestCase):
    @unittest.skipUnless(shutil.which('node'), 'node is not installed')
    def test_every_unit_file_runs(self):
        root = Path(__file__).resolve().parents[1]
        result = subprocess.run(['python3', '-I', 'hack/webui/run_units.py'], cwd=root,
                                capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        for path in (root / 'hack/webui').glob('*unit.mjs'):
            self.assertIn('RUN [webui-unit] ' + path.name, result.stdout)

    @unittest.skipUnless(shutil.which('node'), 'node is not installed')
    def test_new_unit_file_cannot_escape_the_gate(self):
        root = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            shutil.copyfile(root / 'hack/webui/run_units.py', path / 'run_units.py')
            (path / 'new-unit.mjs').write_text("throw Error('new unit must run');\n")
            result = subprocess.run(['python3', '-I', str(path / 'run_units.py')],
                                    capture_output=True, text=True, check=False)
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn('new unit must run', result.stdout + result.stderr)
