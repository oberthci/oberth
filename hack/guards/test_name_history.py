"""Private additions cannot be laundered by cleaning a later tree."""
import os
import io
from contextlib import redirect_stdout
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

import test_name_policy
import test_run


class NameHistory(unittest.TestCase):
    # The tree-policy cases live on published snapshots; these cases freeze the
    # public ref and exercise subsequent additions through the real entry point.
    git = test_run.RepositoryFixture.git
    write = test_run.RepositoryFixture.write
    policy = test_name_policy.NameTests.policy

    def setUp(self):
        test_run.RepositoryFixture.setUp(self)
        self.policy()
        self.publish()

    def publish(self):
        self.git('update-ref', 'refs/remotes/origin/trunk', 'HEAD')
        self.git('symbolic-ref', 'refs/remotes/origin/HEAD', 'refs/remotes/origin/trunk')

    def commit(self):
        self.git('commit', '-qm', 'Capture fixture')
        return self.git('rev-parse', 'HEAD').strip()

    def removed(self, name='data.txt', content='fixture-screen-name\n'):
        self.write(name, content)
        commit = self.commit()
        self.git('rm', '-q', '--', name)
        self.commit()
        return commit

    def test_removed_private_line_has_commit_path_rule_without_source(self):
        commit = self.removed()
        for ref in ('', 'HEAD'):
            self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names(ref))

    def test_clean_range_and_public_text_removed_after_base_pass(self):
        self.write('data.txt', 'fixture-screen-name\n')
        self.commit()
        self.publish()
        self.git('rm', '-q', 'data.txt')
        self.commit()
        self.write('clean.txt', 'public content\n')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())

    def test_missing_base_scans_the_complete_history(self):
        self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
        commit = self.removed()
        self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_delivered_release_tag_is_base_but_candidate_tag_is_not(self):
        self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
        self.write('old.txt', 'fixture-screen-name\n')
        self.commit()
        self.git('tag', 'v1.2.3')
        self.git('rm', '-q', 'old.txt')
        self.commit()
        commit = self.removed()
        self.git('tag', 'v9.9.9')
        self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_binary_long_line_no_newline_and_non_utf8_path(self):
        name = b'odd-\xff:4\n.data'
        data = b'\x00' + b'x' * (2 * 1024 * 1024) + b'fixture-screen-name\xff'
        blob = subprocess.check_output(['git', 'hash-object', '-w', '--stdin'], input=data).strip()
        subprocess.run(['git', 'update-index', '-z', '--index-info'], input=b'100644 ' + blob + b'\t' + name + b'\0', check=True)
        tree = self.git('write-tree').strip()
        commit = subprocess.check_output(['git', 'commit-tree', tree, '-p', 'HEAD'], input=b'Capture fixture\n').decode().strip()
        self.git('update-ref', 'HEAD', commit)
        subprocess.run([b'git', b'update-index', b'--force-remove', b'--', name], check=True)
        self.commit()
        rows = test_run.GUARDS.names()
        self.assertEqual(1, len(rows), rows)
        self.assertIn('commit/' + commit + '/', rows[0])
        self.assertIn('\\udcff', rows[0])
        self.assertNotIn('fixture-screen-name', rows[0])

    def test_summary_resolves_both_bases_and_counts_empty_commits(self):
        base = self.git('rev-parse', 'HEAD').strip()
        self.git('tag', 'v1.2.3')
        self.git('commit', '--allow-empty', '-qm', 'Empty fixture')
        self.write('clean.txt', 'ordinary text\n')
        self.commit()
        self.git('commit', '--allow-empty', '-qm', 'Another empty fixture')
        self.git('tag', 'v9.9.9')
        for mode in ('remote', 'tag', 'complete'):
            with self.subTest(mode=mode):
                if mode == 'tag':
                    self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
                if mode == 'complete':
                    self.git('tag', '-d', 'v1.2.3')
                output = io.StringIO()
                with redirect_stdout(output):
                    self.assertEqual([], test_run.GUARDS.names())
                expected = f'base={base} commits=3' if mode != 'complete' else 'base=ROOT commits=4'
                self.assertEqual('names history: ' + expected + '\n', output.getvalue())

    def test_renamed_private_path_is_masked_and_public_rename_has_no_new_text(self):
        self.write('fixture-screen-name.txt', 'ordinary text\n')
        commit = self.commit()
        self.git('mv', 'fixture-screen-name.txt', 'safe.txt')
        self.commit()
        self.assertEqual([f'commit/{commit}/[masked]:1: [NAME]'], test_run.GUARDS.names())
        self.publish()
        self.write('safe.txt', 'fixture-screen-name\n')
        self.commit()
        self.publish()
        self.git('mv', 'safe.txt', 'renamed.txt')
        self.commit()
        self.git('rm', '-q', 'renamed.txt')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())

    def test_all_merge_parents_are_compared(self):
        first = self.git('rev-parse', 'HEAD').strip()
        self.write('data.txt', 'fixture-screen-name\n')
        self.commit()
        self.publish()
        self.git('checkout', '-qb', 'side', first)
        self.write('other.txt', 'ordinary text\n')
        self.commit()
        self.git('checkout', '-q', 'main')
        self.git('merge', '--no-ff', '-qm', 'Join fixture', 'side')
        merge = self.git('rev-parse', 'HEAD').strip()
        self.git('rm', '-q', 'data.txt')
        self.commit()
        self.assertEqual([f'commit/{merge}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_host_sections_use_unchanged_context_and_fences(self):
        self.policy('host:fixture-host\nfixture-vendor')
        self.write('README.md', '## Agent plugins\nexisting text\n## Other\n')
        self.commit()
        self.publish()
        self.write('README.md', '## Agent plugins\nfixture-host\n## Other\n')
        self.commit()
        self.write('agent/plugin.txt', 'fixture-host\n')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())
        self.write('README.md', '## Agent plugins\nfixture-host\n## Other\nfixture-host\n')
        commit = self.commit()
        self.write('README.md', '## Agent plugins\nfixture-host\n## Other\n')
        self.commit()
        self.assertEqual([f'commit/{commit}/README.md:4: [NAME]'], test_run.GUARDS.names())

    def test_one_git_stream_for_two_hundred_commits(self):
        for index in range(200):
            self.write('clean.txt', str(index) + '\n')
            self.commit()
        original = subprocess.Popen
        calls = []
        def observed(args, *a, **kw):
            calls.append(args)
            return original(args, *a, **kw)
        with patch.object(subprocess, 'Popen', observed):
            self.assertEqual([], test_run.GUARDS.names())
        scans = [args for args in calls if args[0] == 'git' and 'log' in args]
        self.assertEqual(1, len(scans), scans)
        self.assertIn('--diff-merges=separate', scans[0])

    def test_removed_multiline_and_escaped_plugin_credits_keep_the_same_rules(self):
        self.policy('host:fixture-host')
        cases = {
            'agent/plugin.json': '{"author": {\n"name":"fixture-host"\n}}\n',
            'agent/plugin.yaml': 'identity: &identity\n  name: fixture-host\nmaintainers: [*identity]\n',
            'agent/escaped.json': '{"owner":"fixture-\\u0068ost"}\n',
        }
        for path, content in cases.items():
            with self.subTest(path=path):
                self.publish()
                commit = self.removed(path, content)
                self.assertEqual([f'commit/{commit}/{path}:1: [CREDIT] Contributor credit is forbidden. Remove the authorship credit; plugin host names do not grant a credit exemption.'], test_run.GUARDS.names())

    def test_public_structured_credit_unchanged_context_is_not_new(self):
        self.policy('host:fixture-host')
        self.write('agent/plugin.json', '{"owner":"fixture-host",\n"value":1}\n')
        self.commit()
        self.publish()
        self.write('agent/plugin.json', '{"owner":"fixture-host",\n"value":2}\n')
        self.commit()
        self.git('rm', '-q', 'agent/plugin.json')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())

    def test_shallow_history_refuses_with_a_safe_clear_reason(self):
        self.removed()
        # Clone into an independently cleaned temporary directory.
        import tempfile
        destination = Path(self.enterContext(tempfile.TemporaryDirectory(dir=self.root.parent))) / 'repo'
        subprocess.run(['git', 'clone', '-q', '--depth=1', self.root.as_uri(), str(destination)], check=True)
        os.chdir(destination)
        try:
            with self.assertRaisesRegex(test_run.GUARDS.NamesError, 'complete checkout'):
                test_run.GUARDS.names()
        finally:
            os.chdir(self.root)

    def test_type_changes_and_empty_commits_are_clean(self):
        Path('link').symlink_to('ordinary-target')
        self.git('add', 'link')
        self.commit()
        Path('link').unlink()
        self.write('link', 'ordinary text\n')
        self.commit()
        self.git('commit', '--allow-empty', '-qm', 'Empty fixture')
        self.git('rm', '-q', 'link')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())

    def test_attributes_cannot_hide_historical_binary_contents(self):
        self.write('.gitattributes', '*.bin -diff\n')
        self.commit()
        Path('data.bin').write_bytes(b'\x00fixture-screen-name\x00')
        self.git('add', 'data.bin')
        commit = self.commit()
        self.git('rm', '-q', 'data.bin')
        self.commit()
        self.assertEqual([f'commit/{commit}/data.bin:1: [NAME]'], test_run.GUARDS.names())


if __name__ == '__main__':
    unittest.main()
