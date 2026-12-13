"""A ci_go exclusion must have an explicit executor owner in every package."""
import contextlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import check_go


class BrowserOwnership(unittest.TestCase):
    def test_every_package_test_file_difference_requires_an_owner(self):
        plan = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())
        packages = [check_go.CLI.removesuffix('cmd/oberth') + p for item in plan.values() for p in item['packages']]
        owners = {p for _, p in check_go.BROWSER_PACKAGES}
        for package in packages:
            for field in ('TestGoFiles', 'XTestGoFiles'):
                with self.subTest(package=package, field=field), tempfile.TemporaryDirectory() as directory:
                    root = Path(directory)
                    def probe(runner, name, args, env, cwd=None, capture=False):
                        self.assertEqual(['go', 'list', '-race', '-json=ImportPath,TestGoFiles,XTestGoFiles', './...'], args)
                        native = name == 'browser-packages-native'
                        self.assertEqual(native, '-tags=ci_go' in env.get('GOFLAGS', ''))
                        rows = [{'ImportPath': p, 'TestGoFiles': ['ordinary_test.go']} for p in packages]
                        if not native:
                            row = rows[packages.index(package)]
                            row[field] = row.get(field, []) + ['future_test.go']
                        return 0, [], '\n'.join(json.dumps(row, indent=2) for row in rows)
                    base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory)
                    with patch.object(check_go.Runner, 'run', probe):
                        if package in owners:
                            self.assertEqual(0, check_go.audit_browser_ownership(check_go.Runner(root), base))
                            self.assertEqual(len(packages), len(json.loads((root / 'browser-ownership.json').read_text())))
                        else:
                            with self.assertRaisesRegex(ValueError, 'unowned ci_go test files: ' + package):
                                check_go.audit_browser_ownership(check_go.Runner(root), base)

    def test_listing_failures_stop_preparation_before_compilation(self):
        for broken in ('browser-packages-full', 'browser-packages-native'):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                calls = []
                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append(name)
                    return (19 if name == broken else 0), [], '{"ImportPath":"probe"}'
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CI_TEST_BINARIES=directory)
                with patch.object(check_go.Runner, 'run', probe), patch.object(check_go, 'ci_package_plan'):
                    self.assertEqual(19, check_go.prepare_browser(check_go.Runner(root), base))
                self.assertEqual(['browser-packages-full'] + (['browser-packages-native'] if broken.endswith('native') else []), calls)
                self.assertFalse((root / 'browser').exists())

    def test_duplicate_and_native_only_files_fail_closed(self):
        with self.assertRaisesRegex(ValueError, 'duplicate Go package inventory'):
            check_go.package_test_files('{"ImportPath":"probe"}\n{"ImportPath":"probe"}')
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            package = check_go.BROWSER_PACKAGES[0][1]
            def probe(runner, name, args, env, cwd=None, capture=False):
                return 0, [], json.dumps({'ImportPath': package, 'TestGoFiles': ['only_native_test.go'] if name.endswith('native') else []})
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory)
            with patch.object(check_go.Runner, 'run', probe), patch.object(check_go, 'ci_package_plan'):
                with self.assertRaisesRegex(ValueError, 'unowned ci_go test files'):
                    check_go.audit_browser_ownership(check_go.Runner(root), base)

    def test_browser_owners_cannot_repeat_a_package_or_binary(self):
        for owners in ((('first', 'probe'), ('second', 'probe')), (('same', 'first'), ('same', 'second'))):
            with self.subTest(owners=owners), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory)
                with patch.object(check_go, 'BROWSER_PACKAGES', owners), patch.object(check_go, 'ci_package_plan'), \
                        patch.object(check_go.Runner, 'run', return_value=(0, [], '{"ImportPath":"probe"}')):
                    with self.assertRaisesRegex(ValueError, 'browser package owners must be unique'):
                        check_go.audit_browser_ownership(check_go.Runner(root), base)

    def test_future_exclusion_in_existing_or_new_package_is_not_silent(self):
        for relative in ('internal/testwait', 'internal/future'):
            with self.subTest(package=relative), tempfile.TemporaryDirectory() as directory:
                root = Path(directory) / "source"
                root.mkdir()
                check_go.subprocess.run(["git", "init", "-q"], cwd=root, check=True)
                (root / 'hack').mkdir()
                package = root / relative
                package.mkdir(parents=True)
                (root / 'go.mod').write_text('module github.com/oberthci/oberth\n\ngo 1.26.10\n')
                (root / 'hack/ci-shards.json').write_text(json.dumps({'support': {'packages': [relative], 'test_shards': 1}}))
                (root / 'hack/ci-test-weights.json').write_text('{}')
                (package / 'normal_test.go').write_text('package probe\nimport "testing"\nfunc TestOrdinary(t *testing.T){}\n')
                excluded = package / 'browser_test.go'
                constraint = '!ci_go' if relative == 'internal/testwait' else 'race && !ci_go'
                excluded.write_text('//go:build ' + constraint + '\n\npackage probe\nimport "testing"\nfunc TestFutureBrowser(t *testing.T){t.Fatal("NEW_TEST_MUST_NOT_DISAPPEAR")}\n')
                class FixtureRunner(check_go.Runner):
                    def run(self, name, args, env, cwd=None, capture=False):
                        if name.endswith('-compile'):
                            return 0, [], json.dumps({'binary': str(root / 'cli.test')}) if name == 'browser-cli-compile' else ''
                        if name.endswith('-list') and name.startswith('browser-'):
                            return 0, [], 'TestOrdinary\n' if name.endswith('-native-list') else 'TestOrdinary\nTestKnownBrowser\n'
                        return super().run(name, args, env, cwd or root, capture)
                (root.parent / 'scratch').mkdir()
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=str(root.parent / 'scratch'), CI_TEST_BINARIES=directory, CHECK_PARALLEL='2')
                with patch.object(check_go, 'ROOT', root), contextlib.redirect_stdout(io.StringIO()) as output:
                    runner = FixtureRunner(root.parent)
                    self.assertEqual(0, check_go.run_ci_shard(runner, base, 'support-0'))
                    status, _, _ = runner.run('full', ['go', 'test', '-race', '-count=1', './' + relative], base)
                    self.assertEqual(1, status)
                    self.assertIn('NEW_TEST_MUST_NOT_DISAPPEAR', output.getvalue())
                    with self.assertRaisesRegex(ValueError, 'unowned ci_go test files: .*' + relative):
                        check_go.prepare_browser(runner, base)
                    # The same package, with no tag exclusion, needs no special owner.
                    excluded.unlink()
                    self.assertEqual(0, check_go.audit_browser_ownership(runner, base))
