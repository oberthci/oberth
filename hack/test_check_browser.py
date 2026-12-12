"""Exercise the browser task's written shell with private, explicit tool fixtures."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class BrowserExecutor(unittest.TestCase):
    def fixture(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        checkout, tools, scratch = root / 'source', root / 'bin', root / 'scratch'
        (checkout / 'hack/base-image').mkdir(parents=True)
        tools.mkdir()
        scratch.mkdir()
        source = Path(__file__).resolve().parent
        for name in ('browser-ci.sh', 'gate-tools.sh', 'gate-pins'):
            shutil.copyfile(source / name, checkout / 'hack' / name)
        (checkout / 'hack/base-image/check.sh').write_text('#!/bin/bash\nexit 0\n')
        (checkout / 'hack/ui-check.sh').write_text('#!/bin/bash\nprintf "ui %s\\n" "$OBERTH_UI_ARTIFACTS" >> "$RECEIPTS"\n')
        for name in ('bash', 'dirname', 'mkdir', 'chmod', 'mktemp', 'find'):
            (tools / name).symlink_to(shutil.which(name))
        for name, body in {
            'node': 'exit 0',
            'google-chrome-stable': 'exit 0',
            'go': '''if [[ $* == 'env GOVERSION' ]]; then echo go1.26.10; exit; fi
printf 'build %s\n' "$OBERTH_CLI" >> "$RECEIPTS"
[[ ${BROKEN:-} != compile ]] || exit 19
printf 'fresh product' > "$OBERTH_CLI"''',
            'python3': '''printf 'python %s\n' "$*" >> "$RECEIPTS"
[[ ${BROKEN:-} != tests ]] || exit 23''',
        }.items():
            executable = tools / name
            executable.write_text('#!/bin/bash\n' + body + '\n')
            executable.chmod(0o700)
        env = dict(os.environ, PATH=str(tools), GOTMPDIR=str(scratch), RECEIPTS=str(root / 'receipts'), RELEASE_BASE=str(root / 'base'))
        return root, checkout, tools, scratch, env

    def run_task(self, checkout, env):
        return subprocess.run(['/bin/bash', 'hack/browser-ci.sh'], cwd=checkout, env=env, capture_output=True, text=True, timeout=30)

    def test_missing_tool_and_failed_compile_or_test_never_pass(self):
        for broken, code in (('node', 1), ('google-chrome-stable', 1), ('compile', 19), ('tests', 23)):
            with self.subTest(broken=broken):
                root, checkout, tools, scratch, env = self.fixture()
                if broken in ('node', 'google-chrome-stable'):
                    (tools / broken).unlink()
                else:
                    env['BROKEN'] = broken
                result = self.run_task(checkout, env)
                self.assertEqual(code, result.returncode, result.stdout + result.stderr)
                self.assertFalse(list(scratch.glob('browser-tests.*')))

    def test_invocations_build_privately_and_require_the_full_ui_suite(self):
        root, checkout, tools, scratch, env = self.fixture()
        for _ in range(2):
            result = self.run_task(checkout, env)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        rows = (root / 'receipts').read_text().splitlines()
        builds = [row for row in rows if row.startswith('build ')]
        self.assertEqual(2, len(set(builds)), rows)
        self.assertEqual(2, rows.count('python -I hack/check_go.py --ci-shard browser'), rows)
        self.assertEqual(2, rows.count('python -I -m unittest discover -s hack -p test_ui.py'), rows)
        self.assertEqual(2, len([row for row in rows if row.startswith('ui ')]), rows)
        self.assertFalse(list(scratch.glob('browser-tests.*')))
