"""Pin the prepare entrypoint's environment, failure cleanup and publication."""
from hashlib import sha256
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

TOOLING = Path(__file__).resolve().parent


class PrepareLifecycle(unittest.TestCase):
    def fixture(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        hack = root / 'source/hack'
        (hack / 'base-image').mkdir(parents=True)
        (root / 'bin').mkdir()
        (root / 'base').mkdir()
        (root / 'source/.oberth/pins').mkdir(parents=True)
        index = b'fixture index\n'
        (root / 'base/index.json').write_bytes(index)
        (root / 'source/.oberth/pins/base-image.digest').write_text('sha256:' + sha256(index).hexdigest() + '\n')
        (hack / 'ci-prepare.sh').write_bytes((TOOLING / 'ci-prepare.sh').read_bytes())
        (hack / 'git_fixtures.py').write_text('from pathlib import Path\nimport sys\n(Path(sys.argv[2]) / "ready").parent.mkdir(parents=True)\n(Path(sys.argv[2]) / "ready").touch()\n(Path(sys.argv[2]) / "args").write_text(" ".join(sys.argv[1:]))\n')
        (hack / 'gate-tools.sh').write_text('gate_tools() { return 0; }\n')
        (hack / 'ci_artifacts.py').write_text('from pathlib import Path\nimport sys\n(Path(sys.argv[2])/"context.json").write_text("{}")\n')
        (hack / 'base-image/check.sh').write_text('mkdir -p "$6"\nprintf git > "$6/git"\n')
        (root / 'bin/go').write_text('#!/bin/sh\nprintf product > "$4"\n')
        (root / 'bin/go').chmod(0o755)
        (hack / 'check_go.py').write_text('''import importlib.util, os, sys
from pathlib import Path
path = Path(os.environ['REAL_CHECK_GO'])
spec = importlib.util.spec_from_file_location('real_check_go', path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
module.lane_environment(dict(os.environ), 'browser-prepare' if sys.argv[-1]=='prepare-browser' else 'prepare')
assert os.environ['TMPDIR'] == os.environ['GOTMPDIR']
out = Path(os.environ['CI_PREPARED'])
if sys.argv[-1] == 'prepare':
    assert (out/'git-fixtures/ready').is_file(), 'fixture preparation did not run first'
    assert os.environ['OBERTH_TEST_GIT'] == str(out/'git-fixtures/2.56.0/bin/git')
if os.environ.get('BROKEN_PREPARE'):
    partial = out/'partial.test'
    partial.write_bytes(b'x'*1048576)
    partial.chmod(0o444)
    raise SystemExit(17)
(out/'manifest.json').write_text('{}')
''')
        env = dict(os.environ, PATH=str(root / 'bin') + os.pathsep + os.environ['PATH'],
                   REAL_CHECK_GO=str(TOOLING / 'check_go.py'), GOTMPDIR=str(root / 'tmp'),
                   CHECK_ARTIFACTS=str(root / 'logs'), CI_PREPARED=str(root / 'work/compiled'),
                   RELEASE_BASE=str(root / 'base'))
        env.pop('TMPDIR', None)
        env.pop('BROKEN_PREPARE', None)
        return root, env

    def run_prepare(self, root, env, kind):
        return subprocess.run(['bash', str(root / 'source/hack/ci-prepare.sh'), kind],
                              env=env, capture_output=True, text=True, timeout=30)

    def test_both_producers_supply_missing_tmpdir_and_publish_once(self):
        for kind in ('go', 'browser'):
            with self.subTest(kind=kind):
                root, env = self.fixture()
                result = self.run_prepare(root, env, kind)
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertTrue((Path(env['CI_PREPARED']) / 'manifest.json').is_file())
                self.assertFalse((Path(env['CI_PREPARED']) / 'git').exists())
                self.assertEqual([], list((root / 'work').glob('.compile.*')))
                repeated = self.run_prepare(root, env, kind)
                self.assertNotEqual(0, repeated.returncode)
                self.assertIn('CI compilation output exists', repeated.stderr)
                self.assertTrue((Path(env['CI_PREPARED']) / 'manifest.json').is_file())

    def test_native_cache_stage_receives_cold_marker(self):
        for cold in (False, True):
            with self.subTest(cold=cold):
                root, env = self.fixture()
                if cold:
                    (root / 'source/.oberth/cold-cache').touch()
                result = self.run_prepare(root, env, 'go')
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                args = (Path(env['CI_PREPARED']) / 'git-fixtures/args').read_text().split()
                self.assertEqual('stage', args[0])
                self.assertEqual(cold, '--cold' in args)

    def test_native_prepare_rejects_a_mismatched_base_before_publication(self):
        root, env = self.fixture()
        (root / 'base/index.json').write_text('different fixture index\n')
        result = self.run_prepare(root, env, 'go')
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertIn('Prepared base index does not match the source pin.', result.stderr)
        self.assertFalse(Path(env['CI_PREPARED']).exists())
        self.assertEqual([], list((root / 'work').glob('.compile.*')))

    def test_failed_attempts_remove_only_their_stage_then_retry_succeeds(self):
        for kind in ('go', 'browser'):
            with self.subTest(kind=kind):
                root, env = self.fixture()
                sibling = root / 'work/.compile.other-active'
                sibling.mkdir(parents=True)
                (sibling / 'keep').write_text('another producer')
                for _ in range(3):
                    result = self.run_prepare(root, dict(env, BROKEN_PREPARE='1'), kind)
                    self.assertEqual(17, result.returncode, result.stdout + result.stderr)
                    self.assertFalse(Path(env['CI_PREPARED']).exists())
                    self.assertEqual([sibling], list((root / 'work').glob('.compile.*')))
                    self.assertEqual('another producer', (sibling / 'keep').read_text())
                result = self.run_prepare(root, env, kind)
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertTrue((Path(env['CI_PREPARED']) / 'manifest.json').is_file())
                self.assertEqual([sibling], list((root / 'work').glob('.compile.*')))


if __name__ == '__main__':
    unittest.main()
