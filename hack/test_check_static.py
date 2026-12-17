"""Own CI checks removals over the complete batch, including earlier batch commits."""
from pathlib import Path
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class StaticTestNames(unittest.TestCase):
    def test_batch_range_rejects_an_earlier_unreviewed_removal(self):
        with tempfile.TemporaryDirectory() as temporary:
            repo = Path(temporary)
            (repo / 'hack').mkdir()
            (repo / 'bin').mkdir()
            for name in ('static.sh', 'check-group.sh', 'test_names.py'):
                shutil.copyfile(ROOT / 'hack' / name, repo / 'hack' / name)
            for name, body in {
                'make': '#!/bin/sh\nexit 0\n',
                'python3': '#!/bin/sh\ncase "$*" in *hack/plans/parity.py*) exit 0;; esac\nexec '
                           + "'" + sys.executable + "'" + ' "$@"\n',
            }.items():
                path = repo / 'bin' / name
                path.write_text(body)
                path.chmod(0o700)
            env = {**os.environ, 'PATH': str(repo / 'bin') + os.pathsep + os.environ['PATH']}
            def git(*args):
                return subprocess.check_output(['git', '-C', str(repo), *args], env=env, stderr=subprocess.STDOUT).decode().strip()
            git('init', '-q')
            git('config', 'user.name', 'Example Author')
            git('config', 'user.email', 'author@example.test')
            (repo / 'sample_test.go').write_text('package sample\nfunc TestKept(t *testing.T) {}\nfunc TestRemoved(t *testing.T) {}\n')
            git('add', '.')
            git('commit', '-qm', 'Baseline tests')
            base = git('rev-parse', 'HEAD')
            (repo / 'sample_test.go').write_text('package sample\nfunc TestKept(t *testing.T) {}\n')
            git('add', '.')
            git('commit', '-qm', 'Earlier batch removal')
            git('commit', '--allow-empty', '-qm', 'Later batch change')
            env['BUILD_DEFAULT_REF'] = base
            result = subprocess.run(['bash', 'hack/static.sh'], cwd=repo, env=env, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn('UNREVIEWED go:.:TestRemoved', result.stdout)
            (repo / 'hack/reviewed-test-removals.txt').write_text('go:.:TestRemoved # Covered by the kept test.\n')
            git('add', '.')
            git('commit', '-qm', 'Review the removal')
            result = subprocess.run(['bash', 'hack/static.sh'], cwd=repo, env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn('1 disappeared, 0 unreviewed', result.stdout)


if __name__ == '__main__':
    unittest.main()
