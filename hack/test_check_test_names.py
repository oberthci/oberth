"""Pin the comparison against real commit trees, including deleted files."""
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from test_names import compare


class TestNames(unittest.TestCase):
    def test_removed_tests_require_review_in_head(self):
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            def git(*args):
                return subprocess.check_output(['git', '-C', directory, *args], text=True).strip()
            def commit():
                git('add', '.')
                git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.test', 'commit', '-qm', 'fixture')
                return git('rev-parse', 'HEAD')
            git('init', '-q')
            (repo / 'pkg').mkdir()
            (repo / 'hack/webui').mkdir(parents=True)
            (repo / 'pkg/old_test.go').write_text('package example\nfunc TestKept(t *testing.T) {}\nfunc TestLost(t *testing.T) {}\n')
            (repo / 'hack/webui/lane.mjs').write_text("export async function lane(client) {}\ntest('lost assertion ',()=>{});\n")
            (repo / 'hack/webui/lane-controls.mjs').write_text("{name:'lost-control',file:'app.js'}\n")
            (repo / 'hack/webui/kept.mjs').write_text("export function keptLane() {}\ntest('kept assertion',()=>{});\nconst fixture={name:'old fixture name'};\n")
            base = commit()
            (repo / 'pkg/old_test.go').unlink()
            (repo / 'pkg/new_test.go').write_text('package example\nfunc TestKept(t *testing.T) {}\n')
            (repo / 'hack/webui/lane.mjs').unlink()
            (repo / 'hack/webui/lane-controls.mjs').unlink()
            (repo / 'hack/webui/kept.mjs').rename(repo / 'hack/webui/moved.mjs')
            moved=repo / 'hack/webui/moved.mjs'
            moved.write_text(moved.read_text().replace('old fixture name','new fixture name'))
            head = commit()
            with patch('test_names.subprocess.check_output', wraps=subprocess.check_output) as called:
                removed, unreviewed = compare(repo, base, head)
            scans = [call.args[0][3:] for call in called.call_args_list]
            self.assertEqual(2, scans.count(['cat-file', '--batch']))

            self.assertEqual(removed, unreviewed)
            self.assertEqual(removed, ['go:pkg:TestLost', 'webui:function:lane', 'webui:lane-controls.mjs:control:lost-control', 'webui:test:lost assertion '])
            command = [sys.executable, str(Path(__file__).with_name('test_names.py')), directory, base, head]
            output = subprocess.run(command, capture_output=True, text=True)
            self.assertEqual(output.returncode, 1)
            self.assertIn('hack/reviewed-test-removals.txt', output.stdout)
            self.assertIn('<name> # <reason>', output.stdout)
            (repo / 'hack/reviewed-test-removals.txt').write_text('\n'.join(name + ' # reviewed: retired fixture' for name in removed) + '\nwebui:test:kept assertion # reviewed: returned fixture\n')
            head = commit()
            self.assertEqual(compare(repo, base, head), (removed, []))
            output = subprocess.run(command[:-1] + [head], capture_output=True, text=True)
            self.assertEqual(output.returncode, 0)
            self.assertIn('UNUSED REVIEW webui:test:kept assertion', output.stdout)
            # A bare name is not a review, and a working-tree edit is not in HEAD.
            (repo / 'hack/reviewed-test-removals.txt').write_text('\n'.join(removed))
            self.assertEqual(compare(repo, base, head), (removed, []))
            head = commit()
            self.assertEqual(compare(repo, base, head), (removed, removed))
