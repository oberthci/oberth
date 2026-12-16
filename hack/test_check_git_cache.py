"""Pin persistent fixture reuse, input identity, and fresh-build controls."""
import copy
import json
import os
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import git_fixtures


class GitFixtureCache(unittest.TestCase):
    def setUp(self):
        self.prepared = git_fixtures.check(git_fixtures.location())
        # Model the prepared bundle's producer, including when the runner differs.
        producer = json.loads((self.prepared / 'manifest.json').read_text())['build']
        self.enterContext(patch.object(git_fixtures, 'build_identity', return_value=producer))
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, CHECK_CACHE_DIR=str(self.root / 'cache'),
                                     OBERTH_TEST_GIT_FIXTURES=''))
        self.cache = git_fixtures.location()
        self.output = self.root / 'stage/git-fixtures'

    def fill(self, output):
        shutil.copytree(self.prepared, output)
        manifest = output / 'manifest.json'
        manifest.chmod(manifest.stat().st_mode | 0o200)
        return output

    def test_key_covers_versions_sources_builder_toolchain_and_flags(self):
        original = git_fixtures.build_identity()
        key = git_fixtures.location()
        variants = [(['inputs', 'git', '2.51.0'], 'other checksum'),
                    (['inputs', 'zlib'], 'other checksum'),
                    (['inputs', 'builder'], 'other builder'),
                    (['inputs', 'zlib_version'], '9.9.9'),
                    (['inputs', 'zlib_flags'], ['--shared']),
                    (['inputs', 'git_flags'], ['CFLAGS=-O3']),
                    (['tools', 'CC'], {'version': 'other compiler'}),
                    (['environment', 'CFLAGS'], '-O3')]
        version = copy.deepcopy(original)
        version['inputs']['git']['2.99.0'] = version['inputs']['git'].pop('2.51.0')
        values = [version]
        for path, replacement in variants:
            value = copy.deepcopy(original)
            target = value
            for name in path[:-1]:
                target = target[name]
            target[path[-1]] = replacement
            values.append(value)
        for value in values:
            with self.subTest(value=value), patch.object(git_fixtures, 'build_identity', return_value=value):
                self.assertNotEqual(key, git_fixtures.location())

    def test_miss_fills_cache_then_warm_stage_is_offline(self):
        with patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
            git_fixtures.stage(self.output)
            build.assert_called_once_with(self.cache)
        self.assertEqual(self.cache, git_fixtures.check(self.cache))
        with patch.object(git_fixtures, 'build', side_effect=AssertionError('warm compilation')), \
             patch.object(git_fixtures.urllib.request, 'urlopen', side_effect=AssertionError('warm download')):
            git_fixtures.stage(self.root / 'second/git-fixtures')
        self.assertEqual(self.output, git_fixtures.check(self.output))
        self.assertNotEqual((self.cache / '2.51.0/bin/git').stat().st_ino,
                            (self.output / '2.51.0/bin/git').stat().st_ino)

    def test_bad_digest_rebuilds_before_any_cached_executable_runs(self):
        self.fill(self.cache)
        binary = self.cache / '2.56.0/bin/git'
        binary.chmod(0o755)
        binary.write_bytes(binary.read_bytes() + b'corrupt')
        original = git_fixtures.subprocess.check_output
        def checked(args, **kwargs):
            self.assertFalse(str(args[0]).startswith(str(self.cache)), 'corrupt cache executed')
            return original(args, **kwargs)
        with patch.object(git_fixtures.subprocess, 'check_output', side_effect=checked), \
             patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
            git_fixtures.stage(self.output)
            build.assert_called_once_with(self.cache)

    def test_wrong_build_identity_and_malformed_manifest_rebuild(self):
        for manifest in ('{}', '{bad json', '[]', 'null',
                         json.dumps({'identity': git_fixtures.identity(), 'files': []})):
            with self.subTest(manifest=manifest):
                if self.cache.exists():
                    shutil.rmtree(self.cache)
                self.fill(self.cache)
                (self.cache / 'manifest.json').chmod(0o644)
                (self.cache / 'manifest.json').write_text(manifest)
                with patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
                    git_fixtures.prepare(self.cache)
                    build.assert_called_once_with(self.cache)
        value = json.loads((self.cache / 'manifest.json').read_text())
        value['build']['tools']['CC'] = {'version': 'changed'}
        (self.cache / 'manifest.json').chmod(0o644)
        (self.cache / 'manifest.json').write_text(json.dumps(value))
        with patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
            git_fixtures.prepare(self.cache)
            build.assert_called_once_with(self.cache)

    def test_cold_forces_build_and_refills_existing_cache(self):
        self.fill(self.cache)
        with patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
            git_fixtures.stage(self.output, cold=True)
            build.assert_called_once_with(self.cache)
        self.assertEqual(self.cache, git_fixtures.check(self.cache))

    def test_consumers_check_offline_without_builder_toolchain(self):
        self.fill(self.cache)
        with patch.object(git_fixtures, 'build_identity', side_effect=AssertionError('consumer needs compiler')):
            git_fixtures.check(self.cache)

    def test_partial_cache_rebuilds(self):
        self.fill(self.cache)
        (self.cache / '2.51.0/share/git-core/templates/info/exclude').unlink()
        with patch.object(git_fixtures, 'build', side_effect=self.fill) as build:
            git_fixtures.stage(self.output)
            build.assert_called_once_with(self.cache)
        self.assertEqual(self.output, git_fixtures.check(self.output))

    def test_warm_use_refreshes_seed_entry_age(self):
        self.fill(self.cache)
        for relative in git_fixtures.paths():
            os.utime(self.cache / relative, (100, 100))
        with patch.object(git_fixtures, 'build', side_effect=AssertionError('warm compilation')):
            git_fixtures.prepare(self.cache)
        for relative in git_fixtures.paths():
            self.assertGreater((self.cache / relative).stat().st_mtime, 100)


class GitFixtureIdentity(unittest.TestCase):
    def test_make_control_flags_do_not_change_key(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        with patch.dict(os.environ, CHECK_CACHE_DIR=str(root), OBERTH_TEST_GIT_FIXTURES='', CFLAGS='-O2'):
            for name in ('MAKEFLAGS', 'MFLAGS'):
                os.environ.pop(name, None)
            original = git_fixtures.location()
            for name, values in (('MAKEFLAGS', ('', 's', '-j4 --jobserver-auth=3,4')),
                                 ('MFLAGS', ('', '-s', '-j4'))):
                for value in values:
                    with self.subTest(name=name, value=value), patch.dict(os.environ, {name: value}):
                        self.assertEqual(original, git_fixtures.location())
            with patch.dict(os.environ, CFLAGS='-O3 -g'):
                self.assertNotEqual(original, git_fixtures.location())

    def test_effective_flags_and_tool_bytes_change_key(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        tool = root / 'compiler'
        tool.write_text('#!/bin/sh\nprintf "fixture compiler\\n"\n')
        tool.chmod(0o755)
        self.enterContext(patch.dict(os.environ, CHECK_CACHE_DIR=str(root),
                                     OBERTH_TEST_GIT_FIXTURES='', CC=str(tool)))
        original = git_fixtures.location()
        with patch.dict(os.environ, CFLAGS='-O3'):
            self.assertNotEqual(original, git_fixtures.location())
        # Same version string, different compiler bytes.
        tool.write_text(tool.read_text() + '# changed toolchain\n')
        self.assertNotEqual(original, git_fixtures.location())

    def test_build_only_receives_recorded_environment(self):
        with patch.dict(os.environ, CFLAGS='-O3', UNRECORDED_BUILD_FLAG='changed',
                        MAKEFLAGS='-j4 --jobserver-auth=3,4', MFLAGS='-j4'):
            env = git_fixtures.build_environment()
            self.assertEqual('-O3', env['CFLAGS'])
            self.assertNotIn('UNRECORDED_BUILD_FLAG', env)
            self.assertNotIn('MAKEFLAGS', env)
            self.assertNotIn('MFLAGS', env)
            with patch.object(git_fixtures.subprocess, 'run') as run:
                git_fixtures.run(['make', 'git'])
            self.assertEqual(env, run.call_args.kwargs['env'])

    def test_unset_and_empty_flags_have_distinct_keys(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        with patch.dict(os.environ, CHECK_CACHE_DIR=str(root), OBERTH_TEST_GIT_FIXTURES=''):
            os.environ.pop('CFLAGS', None)
            unset = git_fixtures.location()
            with patch.dict(os.environ, CFLAGS=''):
                self.assertNotEqual(unset, git_fixtures.location())
