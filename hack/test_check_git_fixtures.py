"""Exercise real prepared Git handoffs and the mandatory offline floor lane."""
import copy
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import ci_artifacts
import git_fixtures

ROOT = Path(__file__).resolve().parents[1]


class PreparedGit(unittest.TestCase):
    def setUp(self):
        # A missing preparation is a failure, never a host-specific skip.
        self.prepared = git_fixtures.check(git_fixtures.location())
        self.temporary = Path(self.enterContext(tempfile.TemporaryDirectory()))

    def copy(self):
        target = self.temporary / 'relocated'
        for relative in git_fixtures.paths():
            path = target / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(self.prepared / relative, path)
            path.chmod(0o555 if relative != 'manifest.json' else 0o444)
        return target

    def test_floor_lane_runs_real_git_offline(self):
        env = dict(os.environ, OBERTH_TEST_GIT_FIXTURES=str(self.prepared),
                   HTTPS_PROXY='http://127.0.0.1:1', https_proxy='http://127.0.0.1:1',
                   HTTP_PROXY='http://127.0.0.1:1', http_proxy='http://127.0.0.1:1',
                   ALL_PROXY='http://127.0.0.1:1', NO_PROXY='', no_proxy='',
                   GOPROXY='off', GOSUMDB='off')
        result = subprocess.run(['make', 'git-floor'], cwd=ROOT, env=env,
                                text=True, capture_output=True, timeout=360)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn('git version 2.51.0', result.stdout)
        self.assertIn('required tests passed', result.stdout)

    def test_floor_lane_refuses_missing_and_skipped_tests(self):
        tools = self.temporary / 'tools'
        tools.mkdir()
        go = tools / 'go'
        go.write_text('#!/bin/sh\nprintf \'%s\\n\' "$FLOOR_EVENT"\n')
        go.chmod(0o755)
        for action, expected in (('pass', 'did not pass'), ('skip', 'tests skipped')):
            env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ['PATH'],
                       OBERTH_TEST_GIT_FIXTURES=str(self.prepared),
                       FLOOR_EVENT=json.dumps({'Test': 'OnlyOneTest', 'Action': action}))
            result = subprocess.run(['make', 'git-floor'], cwd=ROOT, env=env,
                                    capture_output=True, text=True, timeout=30)
            self.assertNotEqual(0, result.returncode)
            self.assertIn(expected, result.stderr)

    def test_relocated_bundle_keeps_its_own_native_helpers(self):
        target = self.copy()
        with patch.object(git_fixtures.urllib.request, 'urlopen', side_effect=AssertionError('runtime fetch')):
            self.assertEqual(target, git_fixtures.check(target))
        for version in git_fixtures.VERSIONS:
            binary = target / version / 'bin/git'
            directory = self.temporary / version
            directory.mkdir()
            env = dict(os.environ, GIT_CONFIG_GLOBAL='/dev/null', GIT_CONFIG_NOSYSTEM='1',
                       GIT_AUTHOR_NAME='Fixture', GIT_AUTHOR_EMAIL='fixture@example.invalid',
                       GIT_COMMITTER_NAME='Fixture', GIT_COMMITTER_EMAIL='fixture@example.invalid',
                       PATH='/usr/bin:/bin')
            env.pop('GIT_EXEC_PATH', None)
            for args in (['init', '-b', 'main'], ['commit', '--allow-empty', '-m', 'fixture'],
                         ['clone', '--no-local', '--bare', str(directory), str(directory) + '.git']):
                result = subprocess.run([str(binary), *args], cwd=directory, env=env, capture_output=True)
                self.assertEqual(0, result.returncode, result.stderr.decode())
            self.assertTrue((directory / '.git/hooks/pre-receive.sample').is_file())
            self.assertTrue((directory / '.git/info/exclude').is_file())

    def test_missing_corrupt_or_different_inputs_refuse(self):
        target = self.copy()
        manifest_path = target / 'manifest.json'
        original = json.loads(manifest_path.read_text())
        changed = copy.deepcopy(original)
        changed['identity']['builder'] = 'changed'
        manifest_path.chmod(0o644)
        manifest_path.write_text(json.dumps(changed))
        with self.assertRaisesRegex(ValueError, 'inputs differ'):
            git_fixtures.check(target)
        manifest_path.write_text(json.dumps(original))
        binary = target / '2.51.0/bin/git'
        binary.chmod(0o755)
        binary.write_bytes(binary.read_bytes() + b'changed')
        with self.assertRaisesRegex(ValueError, 'digest differs'):
            git_fixtures.check(target)
        binary.unlink()
        with self.assertRaisesRegex(ValueError, 'digest differs'):
            git_fixtures.check(target)
        manifest_path.unlink()
        with self.assertRaisesRegex(ValueError, 'prepare-git-tests'):
            git_fixtures.check(target)

    def test_static_binary_cannot_qualify_native_fault_controls(self):
        target = self.copy()
        binary = target / '2.51.0/bin/git'
        binary.chmod(0o755)
        binary.write_bytes(b'not a dynamic ELF')
        manifest = json.loads((target / 'manifest.json').read_text())
        manifest['files']['2.51.0/bin/git'] = git_fixtures.digest(binary)
        (target / 'manifest.json').chmod(0o644)
        (target / 'manifest.json').write_text(json.dumps(manifest))
        with self.assertRaisesRegex(ValueError, 'require a dynamic Git'):
            git_fixtures.check(target)

    def test_source_checksum_is_checked_before_building(self):
        with patch.object(git_fixtures.urllib.request, 'urlopen', return_value=io.BytesIO(b'changed source')):
            with self.assertRaisesRegex(ValueError, 'source checksum differs'):
                git_fixtures.download('https://example.invalid/git.tar.gz', self.temporary / 'input', '0' * 64)

    def handoff(self):
        output = self.temporary / 'compiled'
        output.mkdir()
        (output / 'oberth').write_bytes(b'opaque qualified runtime')
        for relative in git_fixtures.paths():
            target = output / 'git-fixtures' / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(self.prepared / relative, target)
            target.chmod(0o555 if relative != 'manifest.json' else 0o444)
        files = {str(path.relative_to(output)): ci_artifacts.file_digest(path)
                 for path in output.rglob('*') if path.is_file()}
        value = {'version': 1, 'context': ci_artifacts.context(ROOT, dict(os.environ)),
                 'packages': {}, 'files': files}
        (output / 'manifest.json').write_text(json.dumps(value))
        return output

    def test_ci_handoff_consumes_prepared_git_even_after_go_context_changes(self):
        output = self.handoff()
        for changed in (False, True):
            env = dict(os.environ, CI_PREPARED=str(output), GOTMPDIR=str(self.temporary),
                       HTTPS_PROXY='http://127.0.0.1:1', https_proxy='http://127.0.0.1:1',
                       HTTP_PROXY='http://127.0.0.1:1', http_proxy='http://127.0.0.1:1',
                       ALL_PROXY='http://127.0.0.1:1', NO_PROXY='', no_proxy='',
                       GOPROXY='off', GOSUMDB='off')
            if changed:
                env['GOFLAGS'] = env.get('GOFLAGS', '') + ' -trimpath'
            # The offline floor test runs the complete battery against this
            # bundle. Here both handoff paths must select usable private Git.
            command = ('source hack/ci-inputs.sh; ci_inputs; '
                       'test "${CI_PRODUCT:+product}" = "$1"; '
                       'test "$OBERTH_TEST_GIT_FIXTURES" != "$2"; '
                       'test "$OBERTH_TEST_GIT" = "$OBERTH_TEST_GIT_FIXTURES/2.56.0/bin/git"; '
                       '"$OBERTH_TEST_GIT" --version; '
                       '"$OBERTH_TEST_GIT_FIXTURES/2.51.0/bin/git" --version')
            with self.subTest(changed=changed):
                result = subprocess.run(['bash', '-ec', command, 'handoff',
                                         '' if changed else 'product', str(self.prepared)],
                                        cwd=ROOT, env=env, capture_output=True, text=True, timeout=30)
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertIn('git version 2.56.0', result.stdout)
                self.assertIn('git version 2.51.0', result.stdout)

    def test_ci_handoff_refuses_missing_or_corrupt_native_git(self):
        output = self.handoff()
        binary = output / 'git-fixtures/2.56.0/bin/git'
        binary.chmod(0o755)
        binary.write_bytes(b'changed')
        value = json.loads((output / 'manifest.json').read_text())
        with self.assertRaisesRegex(ValueError, 'artifact digest differs'):
            ci_artifacts.copy_tools(output, value, self.temporary / 'private')
        binary.unlink()
        with self.assertRaisesRegex(ValueError, 'regular file'):
            ci_artifacts.copy_tools(output, value, self.temporary / 'private-again')
