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
    # These cases freeze the public ref and exercise subsequent additions
    # through the real entry point, alongside the isolated tree-policy cases.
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
        self.git('branch', '-m', 'candidate')
        commit = self.removed()
        self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_delivered_default_branch_is_base_and_tags_are_not(self):
        self.write('old.txt', 'fixture-screen-name\n')
        self.commit()
        base = self.git('rev-parse', 'HEAD').strip()
        self.git('checkout', '-qb', 'candidate')
        self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
        self.git('rm', '-q', 'old.txt')
        self.commit()
        commit = self.removed(content='new fixture-screen-name\n')
        self.git('tag', 'v9.9.9')
        self.git('commit', '--allow-empty', '-qm', 'After unpublished tag')
        self.git('checkout', '--detach', '-q')
        self.assertEqual(base, test_run.GUARDS.history.names_base('HEAD'))
        self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_delivered_main_run_reports_no_unpublished_range(self):
        base = self.git('rev-parse', 'HEAD').strip()
        self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
        self.git('checkout', '--detach', '-q')
        output = io.StringIO()
        with redirect_stdout(output):
            self.assertEqual([], test_run.GUARDS.names())
        self.assertIn(f'base={base} commits=0 (already public; no unpublished range)', output.getvalue())

    def test_tags_do_not_exclude_private_history_without_a_public_ref(self):
        self.git('branch', '-m', 'candidate')
        self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
        commit = self.removed()
        self.git('tag', 'v1.2.3')
        self.git('checkout', '--detach', '-q')
        self.git('commit', '--allow-empty', '-qm', 'After tag')
        self.assertEqual([f'commit/{commit}/data.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_utf16_current_and_removed_le_be_with_and_without_bom(self):
        for encoding in ('utf-16-le', 'utf-16-be'):
            for bom in (b'', b'\xff\xfe' if encoding.endswith('le') else b'\xfe\xff'):
                with self.subTest(encoding=encoding, bom=bool(bom)):
                    term = 'fixture-screen-name-' + encoding + str(len(bom))
                    self.policy(term)
                    name = 'encoded.txt'
                    Path(name).write_bytes(bom + (term+'\n').encode(encoding))
                    self.git('add', name)
                    commit = self.commit()
                    for ref in ('', 'HEAD'):
                        self.assertIn(f'{name}:1: [NAME]', test_run.GUARDS.names(ref))
                    self.git('rm', '-q', name)
                    self.commit()
                    self.assertEqual([f'commit/{commit}/{name}:1: [NAME]'], test_run.GUARDS.names())

    def test_public_long_and_utf16_lines_are_not_new(self):
        for content in (('fixture-screen-name'+'x'*40000+'\n').encode(), 'fixture-screen-name\n'.encode('utf-16')):
            with self.subTest(utf16=b'\0' in content):
                Path('public.txt').write_bytes(content)
                self.git('add', 'public.txt')
                self.commit()
                self.publish()
                self.git('commit', '--allow-empty', '-qm', 'Unrelated work')
                self.assertEqual([], test_run.GUARDS.names())
                self.git('rm', '-q', 'public.txt')
                removed = self.commit()
                self.git('revert', '--no-edit', removed)
                self.assertEqual([], test_run.GUARDS.names())

    def test_public_symlink_text_is_not_new(self):
        Path('pointer').symlink_to('fixture-screen-name')
        self.git('add', 'pointer')
        self.commit()
        self.publish()
        for ref in ('', 'HEAD'):
            self.assertEqual([], test_run.GUARDS.names(ref))

    def test_tree_and_additions_share_one_public_scan(self):
        self.write('public.txt', 'fixture-screen-name old\nfixture-screen-name shared\n')
        base = self.commit()
        self.publish()
        self.write('new.txt', 'fixture-screen-name new\nfixture-screen-name shared\n'
                              'fixture-screen-name other\nfixture-screen-name new\n')
        commit = self.commit()
        expected = [f'{prefix}new.txt:{line}: [NAME]'
                    for prefix in ('', f'commit/{commit}/') for line in (1, 3, 4)]
        history = test_run.GUARDS.history
        for ref in ('', 'HEAD'):
            with patch.object(history, 'names_lines', wraps=history.names_lines) as scans:
                self.assertEqual(expected, test_run.GUARDS.names(ref))
            self.assertEqual(1, sum(call.args == (base, None) for call in scans.call_args_list))

    def test_public_scan_checks_the_tail_after_matching_every_line(self):
        self.write('public.txt', 'fixture-screen-name\n')
        base = self.commit()
        self.publish()
        history = test_run.GUARDS.history
        original = history.names_lines

        def truncated(head, published, **kwargs):
            yield from original(head, published, **kwargs)
            if (head, published) == (base, None):
                raise ValueError('incomplete history')

        with patch.object(history, 'names_lines', truncated):
            with self.assertRaises(test_run.GUARDS.NamesError):
                test_run.GUARDS.names('HEAD')

    def test_public_substrings_are_not_whole_lines(self):
        for size in (0, 40000):
            with self.subTest(size=size):
                term = 'fixture-screen-name-' + str(size)
                self.policy(term)
                line = term + 'x' * size
                self.write('public.txt', 'prefix ' + line + ' suffix\n')
                self.commit()
                self.publish()
                self.git('rm', '-q', 'public.txt')
                self.commit()
                self.write('new.txt', line + '\n')
                commit = self.commit()
                for ref in ('', 'HEAD'):
                    self.assertEqual(['new.txt:1: [NAME]', f'commit/{commit}/new.txt:1: [NAME]'], test_run.GUARDS.names(ref))
                self.git('rm', '-q', 'new.txt')
                self.commit()
                self.assertEqual([f'commit/{commit}/new.txt:1: [NAME]'], test_run.GUARDS.names())

    def test_public_lines_share_normalization_across_encodings(self):
        for index, (before, after) in enumerate((('utf-16-le', 'utf-8'), ('utf-16-be', 'utf-8'),
                                               ('utf-8', 'utf-16-le'), ('utf-8', 'utf-16-be'), ('invalid', 'invalid'), ('cr', 'cr'))):
            with self.subTest(before=before, after=after):
                term = 'fixture-screen-name-' + str(index)
                self.policy(term)
                def encoded(encoding):
                    if encoding == 'invalid': return term.encode() + b'\xff\n'
                    if encoding == 'cr': return ('prefix\r' + term + '\n').encode()
                    return (term + '\n').encode(encoding)
                Path('public.txt').write_bytes(encoded(before))
                self.git('add', 'public.txt')
                self.commit()
                self.publish()
                for ref in ('', 'HEAD'):
                    self.assertEqual([], test_run.GUARDS.names(ref))
                self.git('rm', '-q', 'public.txt')
                self.commit()
                Path('new.txt').write_bytes(encoded(after))
                self.git('add', 'new.txt')
                self.commit()
                for ref in ('', 'HEAD'):
                    self.assertEqual([], test_run.GUARDS.names(ref))
                self.git('rm', '-q', 'new.txt')
                self.commit()
                self.assertEqual([], test_run.GUARDS.names())

    def test_public_lightweight_tags_do_not_reintroduce_metadata(self):
        self.git('commit', '--allow-empty', '-qm', 'fixture-screen-name')
        self.git('tag', 'v1.2.3')
        self.publish()
        self.git('commit', '--allow-empty', '-qm', 'Unrelated work')
        self.assertEqual([], test_run.GUARDS.names())
        self.git('checkout', '-qb', 'side')
        self.git('commit', '--allow-empty', '-qm', 'fixture-screen-name')
        private = self.git('rev-parse', 'HEAD').strip()
        self.git('tag', 'saved')
        self.git('checkout', '-q', 'main')
        self.git('branch', '-D', 'side')
        rows = test_run.GUARDS.names()
        self.assertEqual(1, len(rows), rows)
        self.assertTrue(rows[0].startswith(f'commit/{private}:'))

    def test_public_revert_tree_and_metadata_are_not_new(self):
        self.write('public.txt', 'fixture-screen-name\n')
        self.git('commit', '-qm', 'fixture-screen-name')
        self.publish()
        self.assertEqual([], test_run.GUARDS.names())
        self.git('rm', '-q', 'public.txt')
        removed = self.commit()
        self.git('revert', '--no-edit', removed)
        self.assertEqual([], test_run.GUARDS.names())
        self.git('rm', '-q', 'public.txt')
        self.commit()
        self.assertEqual([], test_run.GUARDS.names())

    def test_unpublished_side_and_octopus_branches_are_checked(self):
        base = self.git('rev-parse', 'HEAD').strip()
        self.write('main.txt', 'ordinary text\n')
        self.commit()
        commits = []
        for branch in ('side-a', 'side-b'):
            self.git('checkout', '-qb', branch, base)
            commits.append(self.removed(branch+'.txt'))
        self.git('checkout', '-q', 'main')
        self.git('merge', '--no-ff', '-qm', 'Join sides', 'side-a', 'side-b')
        self.assertEqual({f'commit/{commit}/{branch}.txt:1: [NAME]' for commit, branch in zip(commits, ('side-a', 'side-b'))},
                         set(test_run.GUARDS.names()))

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
        self.git('checkout', '-qb', 'candidate')
        self.git('commit', '--allow-empty', '-qm', 'Empty fixture')
        self.write('clean.txt', 'ordinary text\n')
        self.commit()
        self.git('commit', '--allow-empty', '-qm', 'Another empty fixture')
        self.git('tag', 'v9.9.9')
        for mode in ('remote', 'default', 'complete'):
            with self.subTest(mode=mode):
                if mode == 'default':
                    self.git('update-ref', '-d', 'refs/remotes/origin/HEAD')
                    self.git('checkout', '--detach', '-q')
                if mode == 'complete':
                    self.git('branch', '-D', 'main')
                output = io.StringIO()
                with redirect_stdout(output):
                    self.assertEqual([], test_run.GUARDS.names())
                expected = f'base={base} commits=3' if mode != 'complete' else 'base=ROOT commits=4 (no public base; scanned all history)'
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

    def test_public_text_reintroduced_by_merge_is_not_new(self):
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
        self.assertEqual([], test_run.GUARDS.names())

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


    def test_replacements_cannot_hide_commit_messages_or_identity(self):
        for field in ('message', 'author'):
            with self.subTest(field=field):
                if field == 'message':
                    self.git('commit', '--allow-empty', '-qm', 'fixture-screen-name')
                else:
                    with patch.dict(os.environ, {'GIT_AUTHOR_NAME': 'fixture-screen-name'}):
                        self.git('commit', '--allow-empty', '-qm', 'Identity fixture')
                original = self.git('rev-parse', 'HEAD').strip()
                raw = self.git('cat-file', 'commit', original)
                safe = subprocess.check_output(
                    ['git', 'hash-object', '-w', '-t', 'commit', '--stdin'],
                    input=raw.replace('fixture-screen-name', 'safe-fixture').encode()).decode().strip()
                self.git('replace', original, safe)
                rows = test_run.GUARDS.names('HEAD')
                self.assertTrue(any(row.startswith('commit/' + original + ':') for row in rows), rows)
                self.assertTrue(all('fixture-screen-name' not in row for row in rows))

    def test_replacement_graft_cannot_hide_ancestor_metadata(self):
        base = self.git('rev-parse', 'HEAD').strip()
        self.git('commit', '--allow-empty', '-qm', 'fixture-screen-name')
        hidden = self.git('rev-parse', 'HEAD').strip()
        self.git('commit', '--allow-empty', '-qm', 'Ordinary child')
        self.git('replace', '--graft', 'HEAD', base)
        rows = test_run.GUARDS.names('HEAD')
        self.assertTrue(any(row.startswith('commit/' + hidden + ':') for row in rows), rows)
        self.assertTrue(all('fixture-screen-name' not in row for row in rows))


if __name__ == '__main__':
    unittest.main()
