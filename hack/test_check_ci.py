"""Own-CI package weights partition the complete suite across bounded Pods."""
from collections import Counter
import copy
import json
import os
from pathlib import Path
import re
import tempfile
import threading
import unittest
from unittest.mock import patch

import check_go


class CIShards(unittest.TestCase):
    def packages(self):
        weights = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())
        return [check_go.CLI.removesuffix('cmd/oberth') + p for item in weights.values() for p in item['packages']]

    def test_explicit_packages_and_test_subdivisions_are_disjoint_and_complete(self):
        packages = self.packages()
        plan = check_go.ci_package_plan(packages)
        ordinary = [p for selected, count, _ in plan.values() if count == 1 for p in selected]
        self.assertEqual(len(ordinary), len(set(ordinary)))
        self.assertEqual(len(packages), len(set(packages)))
        self.assertEqual(set(packages), {p for selected, _, _ in plan.values() for p in selected})
        self.assertEqual(plan, check_go.ci_package_plan(list(reversed(packages))))
        self.assertEqual(([check_go.CLI.removesuffix('cmd/oberth') + 'cmd/oberth-release'], 1, 0), plan['release-0'])
        for group, count in (('cli', 8), ('installer', 4), ('store', 6), ('service', 3), ('argojob', 2), ('gitcache', 1)):
            self.assertEqual(count, plan[group + '-0'][1])
            names = [plan[group + '-0'][0][0] + ' TestProbe' + str(i) for i in range(80)]
            subdivisions = check_go.shard_plan(names, count)
            self.assertEqual(Counter(names), Counter(n for chosen in subdivisions for n in chosen))

    def test_duplicate_package_ownership_is_refused(self):
        weights = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())
        duplicate = copy.deepcopy(weights)
        duplicate['support']['packages'].append(duplicate['core']['packages'][0])
        packages = self.packages()
        with patch.object(check_go.json, 'loads', return_value=duplicate):
            with self.assertRaisesRegex(ValueError, 'CI package inventory drift'):
                check_go.ci_package_plan(packages)

    def test_each_pod_runs_only_its_partition_and_requires_completion(self):
        names = [f'TestProbe{i}' for i in range(40)]
        for broken in ('', 'controller', 'list', 'run', 'missing-event'):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                calls = []
                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append(args)
                    self.assertIsNot(threading.current_thread(), threading.main_thread())
                    if name == 'go-list':
                        return 0, [], '\n'.join(self.packages())
                    if name == 'prepare-controller':
                        self.assertIn('--controller', args)
                        return (9 if broken == 'controller' else 0), [], json.dumps({'binary': str(root / 'controller.test')})
                    self.assertEqual(str(root / 'controller.test'), env['OBERTH_CONTROLLER_TEST'])
                    if name == 'ci-list':
                        return (9 if broken == 'list' else 0), [], '\n'.join(json.dumps({'Package': check_go.INSTALLER, 'Output': n}) for n in names)
                    self.assertIn('-parallel=2', args)
                    self.assertIn('-timeout=25m', args)
                    self.assertNotIn(check_go.CLI, args)
                    chosen = [n for n in names if check_go.INSTALLER + " " + n in check_go.shard_plan([check_go.INSTALLER + " " + n for n in names], 4)[0]]
                    events = [{'Test': n, 'Action': a} for n in chosen for a in ('run', 'pass')]
                    if broken == 'missing-event':
                        events = events[1:]
                    return (9 if broken == 'run' else 0), events, ''
                with patch.dict(os.environ, CHECK_ARTIFACTS=directory, GOTMPDIR=directory,
                                TMPDIR=str(root / 'tmp'), CHECK_PARALLEL='2'), \
                        patch.object(check_go.Runner, 'run', probe), patch.object(check_go.signal, 'signal'), \
                        patch.object(check_go, 'measured_seconds', return_value={}), \
                        patch.object(check_go, 'test_litter', return_value=False):  # the live checkout is not under test
                    status = check_go.main('installer-0')
                self.assertEqual(0 if not broken else (1 if broken == 'missing-event' else 9), status)
                self.assertEqual(2 if broken == 'controller' else 3 if broken == 'list' else 4, len(calls))

    def test_store_owner_requires_named_passing_migration_check(self):
        for broken in ("", "missing", "renamed", "skip", "child", "fail", "exit"):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CHECK_PARALLEL="2")
                name = check_go.MIGRATION_TEST
                listed = [] if broken == "missing" else [name + "Renamed" if broken == "renamed" else name]
                def probe(runner, stage, args, env, cwd=None, capture=False):
                    if stage == "go-list":
                        return 0, [], check_go.STORE
                    if stage == "ci-list":
                        return 0, [], "\n".join(json.dumps(dict(Package=check_go.STORE, Output=n)) for n in listed)
                    test = name + "/child" if broken == "child" else name
                    action = broken if broken in ("skip", "fail") else "pass"
                    events = [dict(Package=check_go.STORE, Test=test, Action=a) for a in ("run", action)]
                    return int(broken == "exit"), events, ""
                with patch.object(check_go.Runner, "run", probe), \
                        patch.object(check_go, "ci_shard", return_value=([check_go.STORE], 1, 0)), \
                        patch.object(check_go, "measured_seconds", return_value={}):
                    if broken in ("missing", "renamed"):
                        with self.assertRaisesRegex(ValueError, "store test inventory requires " + name):
                            check_go.run_ci_shard(check_go.Runner(root), base, "store-0")
                    else:
                        self.assertEqual(int(bool(broken)), check_go.run_ci_shard(check_go.Runner(root), base, "store-0"))

    def test_cli_pod_launches_one_shard_with_its_own_exact_inventory(self):
        names = [f"TestCommand{i}" for i in range(60)]
        for broken in ("", "cli-compile", "cli-list", "cli-shard-2", "missing-event"):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                calls = []
                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append(name)
                    if name == "cli-compile":
                        return (9 if broken == name else 0), [], json.dumps({"binary": "fixture", "GOFLAGS": "-p=1"})
                    if name == "cli-list":
                        return (9 if broken == name else 0), [], "\n".join(names)
                    self.assertEqual("cli-shard-2", name)
                    self.assertIn("-test.timeout=25m", args)
                    self.assertIn("-test.parallel=2", args)
                    chosen = check_go.shard_plan(names, 6, {names[0]: 121})[2]
                    self.assertIn("-test.run=" + check_go.run_pattern(chosen), args)
                    events = [{"Test": n, "Action": a} for n in chosen for a in ("run", "pass")]
                    return (9 if broken == name else 0), events[1:] if broken == "missing-event" else events, ""
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=str(root / "tmp"))
                with patch.object(check_go.Runner, "run", probe), patch.object(check_go, "measured_seconds", return_value={names[0]: 121}):
                    result = check_go.run_shards(check_go.Runner(root), base, 6, 2, index=2)
                self.assertEqual(0 if not broken else (1 if broken == "missing-event" else 9), result)
                if not broken:
                    self.assertEqual(["cli-compile", "cli-list", "cli-shard-2"], calls)
                    self.assertEqual((root / "cli-before.txt").read_text(), (root / "cli-after.txt").read_text())

    def test_unknown_shard_is_refused_before_any_test_runs(self):
        with self.assertRaises(ValueError):
            check_go.ci_shard('cli-99', self.packages())

class CurrentSource(unittest.TestCase):
    def test_failed_package_does_not_hide_later_package_failure(self):
        import contextlib
        import io
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "source"
            root.mkdir()
            check_go.subprocess.run(["git", "init", "-q"], cwd=root, check=True)
            (root / 'hack').mkdir()
            (root / 'go.mod').write_text('module github.com/oberthci/oberth\n\ngo 1.26.10\n')
            packages = ['internal/first', 'internal/second']
            (root / 'hack/ci-shards.json').write_text(json.dumps({'support': {'packages': packages, 'test_shards': 1}}))
            for name in ('first', 'second'):
                path = root / 'internal' / name
                path.mkdir(parents=True)
                (path / 'value_test.go').write_text('package ' + name + '\nimport ("os"; "testing")\nfunc TestFailure(t *testing.T) { if err := os.WriteFile("ran", []byte("yes"), 0600); err != nil { t.Fatal(err) }; t.Fatal("' + name + ' failure") }\n')
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CHECK_PARALLEL='2')
            class FixtureRunner(check_go.Runner):
                def run(self, name, args, env, cwd=None, capture=False):
                    return super().run(name, args, env, cwd or root, capture)
            with patch.object(check_go, 'ROOT', root), contextlib.redirect_stdout(io.StringIO()) as output:
                status = check_go.run_ci_shard(FixtureRunner(root.parent), base, 'support-0')
            self.assertEqual(1, status, output.getvalue())
            for name in ('first', 'second'):
                self.assertTrue((root / 'internal' / name / 'ran').is_file(), name + ' did not execute')
                self.assertIn(name + ' failure', output.getvalue())
            self.assertIn('Failed Go packages:', output.getvalue())

    def test_prepared_artifacts_cannot_hide_source_or_test_edits(self):
        import contextlib
        import hashlib
        import io
        import subprocess
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "source"
            root.mkdir()
            check_go.subprocess.run(["git", "init", "-q"], cwd=root, check=True)
            (root / 'internal/store').mkdir(parents=True)
            (root / 'hack').mkdir()
            (root / 'shared').mkdir()
            (root / 'go.mod').write_text('module github.com/oberthci/oberth\n\ngo 1.26.10\n')
            (root / 'hack/ci-shards.json').write_text(json.dumps({'store': {'packages': ['internal/store'], 'test_shards': 4}}))
            (root / 'hack/ci-test-weights.json').write_text(json.dumps({'internal/store': {}}))
            source, test = root / 'internal/store/value.go', root / 'internal/store/value_test.go'
            original = 'package store\nimport "testing"\nfunc TestMigrationReleaseCoverage(t *testing.T) {}\nfunc TestLiveFix(t *testing.T) { if Value()!=1 { t.Fatal("current production source executed") } }\n'
            source.write_text('package store\nfunc Value() int { return 1 }\n')
            test.write_text(original)
            (root / 'tmp').mkdir()
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=str(root / 'tmp'), CI_TEST_BINARIES=str(root / 'shared'), CHECK_PARALLEL='2')
            compiled = subprocess.run(['go', 'test', '-race', '-c', '-o', str(root / 'shared/store.test'), './internal/store'],
                           cwd=root, env=base, capture_output=True, timeout=120)
            self.assertEqual(0, compiled.returncode, compiled.stdout.decode() + compiled.stderr.decode())
            identity = check_go.CLI.removesuffix('cmd/oberth') + 'internal/store TestLiveFix'
            slot = int.from_bytes(hashlib.sha256(identity.encode()).digest()[:8], 'big') % 4
            class FixtureRunner(check_go.Runner):
                def run(self, name, args, env, cwd=None, capture=False):
                    return super().run(name, args, env, cwd or root, capture)
            runner = FixtureRunner(root.parent)
            with patch.object(check_go, 'ROOT', root):
                for changed in ('initial', 'production', 'restored', 'test', 'recovered'):
                    with self.subTest(changed=changed), contextlib.redirect_stdout(io.StringIO()) as output:
                        if changed == 'production':
                            source.write_text('package store\nfunc Value() int { return 2 }\n')
                        elif changed in ('restored', 'recovered'):
                            source.write_text('package store\nfunc Value() int { return 1 }\n')
                            test.write_text(original)
                        elif changed == 'test':
                            test.write_text(original.replace('Value()!=1', 'Value()!=99').replace('current production source executed', 'current test source executed'))
                        status = check_go.run_ci_shard(runner, base, f'store-{slot}')
                        self.assertEqual(changed in ('initial', 'restored', 'recovered'), status == 0, output.getvalue())
                        if changed in ('production', 'test'):
                            self.assertIn('current ' + changed + ' source executed', output.getvalue())

    def test_failed_cli_compilation_can_be_invoked_again(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory)
            attempts = []
            def compile_probe(runner, name, args, env, cwd=None, capture=False):
                attempts.append(name)
                if name == 'cli-compile':
                    # A failed compiler can leave partial files behind.
                    (Path(args[-1]) / 'partial').touch()
                    if len(attempts) == 1:
                        return 9, [], ''
                    return 0, [], json.dumps({'binary': 'fixture', 'GOFLAGS': env.get('GOFLAGS', '')})
                if name == 'cli-list':
                    return 0, [], 'TestRecovery\n'
                return 0, [{'Test': 'TestRecovery', 'Action': a} for a in ('run', 'pass')], ''
            with patch.object(check_go.Runner, 'run', compile_probe), patch.object(check_go, 'measured_seconds', return_value={}):
                for expected in (9, 0):
                    try:
                        status = check_go.run_shards(check_go.Runner(root), base, 1, 2, index=0)
                    except FileExistsError as error:
                        self.fail('failed compilation cannot be invoked again: ' + str(error))
                    self.assertEqual(expected, status)
            self.assertEqual(['cli-compile', 'cli-compile', 'cli-list', 'cli-shard-0'], attempts)


class BrowserPartition(unittest.TestCase):
    def test_failed_browser_package_does_not_hide_later_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'browser').mkdir()
            rows = [{'package': name, 'binary': 'fixture', 'cwd': '.', 'browser': ['TestBrowser']} for name in ('first', 'second')]
            (root / 'browser/inventory.json').write_text(json.dumps(rows))
            calls = []
            def probe(runner, name, args, env, cwd=None, capture=False):
                calls.append(args[args.index('-p') + 1])
                return 19, [{'Test': 'TestBrowser', 'Action': a} for a in ('run', 'fail')], ''
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CI_TEST_BINARIES=directory)
            with patch.object(check_go, 'prepare_browser', return_value=0), patch.object(check_go.Runner, 'run', probe):
                self.assertEqual(19, check_go.run_browser(check_go.Runner(root), base))
            self.assertEqual(['first', 'second'], calls)

    def test_required_browser_lane_preserves_failures_and_exact_completion(self):
        package = check_go.CLI.removesuffix('cmd/oberth') + 'internal/service'
        for broken in ('', 'compile', 'exit', 'missing', 'duplicate', 'skip'):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                (root / 'browser').mkdir()
                row = {'package': package, 'binary': 'fixture', 'cwd': 'internal/service', 'browser': ['TestBrowser']}
                (root / 'browser/inventory.json').write_text(json.dumps([row]))
                def probe(runner, name, args, env, cwd=None, capture=False):
                    self.assertIn('-test.timeout=25m', args)
                    self.assertIn('-test.run=^(TestBrowser)$', args)
                    events = [{'Test': 'TestBrowser', 'Action': a} for a in ('run', 'skip' if broken == 'skip' else 'pass')]
                    if broken == 'missing': events.pop()
                    if broken == 'duplicate': events.extend(events[:])
                    return 9 if broken == 'exit' else 0, events, ''
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CI_TEST_BINARIES=directory)
                with patch.object(check_go, 'prepare_browser', return_value=9 if broken == 'compile' else 0), patch.object(check_go.Runner, 'run', probe):
                    self.assertEqual(0 if not broken else (9 if broken in ('compile', 'exit') else 1), check_go.run_browser(check_go.Runner(root), base))

    def test_browser_preparation_keeps_race_both_inventories_and_every_failure(self):
        stages = [f'browser-{name}-{operation}' for name in ('cli', 'api', 'service') for operation in ('compile', 'list', 'native-list')]
        for broken in ('', *stages, 'duplicate-native', 'lost-native'):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CI_TEST_BINARIES=directory)
                def probe(runner, name, args, env, cwd=None, capture=False):
                    if name == broken: return 9, [], ''
                    if name.endswith('-compile'):
                        self.assertIn('-race', args)
                        return 0, [], json.dumps({'binary': str(root/'cli.test'), 'GOFLAGS': env.get('GOFLAGS', '')}) if name == 'browser-cli-compile' else ''
                    if name.endswith('-native-list'):
                        self.assertIn('-race', args)
                        self.assertIn('-tags=ci_go', env['GOFLAGS'])
                        return 0, [], 'TestNative\nTestNative\n' if broken == 'duplicate-native' else 'TestAlien\n' if broken == 'lost-native' else 'TestNative\n'
                    return 0, [], 'TestNative\nTestTool\n'
                with patch.object(check_go.Runner, 'run', probe), patch.object(check_go, 'audit_browser_ownership', return_value=0) as audit:
                    if broken in ('duplicate-native', 'lost-native'):
                        with self.assertRaisesRegex(ValueError, 'partition the complete binary'):
                            check_go.prepare_browser(check_go.Runner(root), base)
                    else:
                        self.assertEqual(9 if broken else 0, check_go.prepare_browser(check_go.Runner(root), base))
                        if not broken:
                            rows = json.loads((root / 'browser/inventory.json').read_text())
                            self.assertEqual(3, len(rows))
                            for row in rows:
                                self.assertEqual(Counter(row['all']), Counter(row['go'] + row['browser']))
                    audit.assert_called_once()

class MeasuredCommandWeights(unittest.TestCase):
    def test_command_leaves_are_balanced(self):
        sources = ''.join(path.read_text() for path in sorted((check_go.ROOT / 'cmd/oberth').glob('*_test.go')))
        names = re.findall(r'^func ((?:Test(?!Main\b)|Fuzz|Example)\w*)\(', sources, re.M)
        measured = check_go.measured_seconds('cmd/oberth', names)
        self.assertGreater(len(measured), 100, 'the weights no longer name the command tests')
        count = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())['cli']['test_shards']
        loads = [sum(measured.get(name, 1) for name in shard) for shard in check_go.shard_plan(names, count, measured)]
        self.assertLess(max(loads) - min(loads), 60, loads)

    def test_weight_of_a_missing_test_stops_no_shard(self):
        package = check_go.CLI.removesuffix('cmd/oberth') + 'internal/service'
        names = ['TestKept', 'TestNew', 'TestOther', 'TestLast']
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'hack').mkdir()
            (root / 'hack/ci-shards.json').write_text((check_go.ROOT / 'hack/ci-shards.json').read_text())
            (root / 'hack/ci-test-weights.json').write_text(json.dumps({'internal/service': {'TestKept': 3, 'TestRenamed': 9}}))
            ran = Counter()
            def probe(runner, name, args, env, cwd=None, capture=False):
                if name == 'go-list':
                    return 0, [], '\n'.join(CIShards().packages())
                if name == 'ci-list':
                    return 0, [], '\n'.join(json.dumps({'Package': package, 'Output': n}) for n in names)
                pattern = next(arg.removeprefix('-run=') for arg in args if arg.startswith('-run='))
                chosen = [n for n in names if re.fullmatch(pattern, n)]
                ran.update(chosen)
                return 0, [{'Test': n, 'Action': action} for n in chosen for action in ('run', 'pass')], ''
            base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CHECK_PARALLEL='8')
            with patch.object(check_go, 'ROOT', root), patch.object(check_go.Runner, 'run', probe):
                self.assertEqual({'TestKept': 3}, check_go.measured_seconds('internal/service', names))
                for index in range(3):
                    self.assertEqual(0, check_go.run_ci_shard(check_go.Runner(root), base, f'service-{index}'))
            self.assertEqual(Counter(names), ran)


class MeasuredServiceWeights(unittest.TestCase):
    def test_service_pods_use_node_weights_and_complete_the_partition(self):
        package = check_go.CLI.removesuffix('cmd/oberth') + 'internal/service'
        measured = json.loads((check_go.ROOT / 'hack/ci-test-weights.json').read_text())['internal/service']
        count = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())['service']['test_shards']
        self.assertEqual(3, count, 'service needs three leaves')
        self.assertGreater(measured['TestReviewHeldCountsHistoryCost'], 0)
        names = [*measured, *('TestSmall' + str(i) for i in range(931))]
        weights = {package + ' ' + name: seconds for name, seconds in measured.items()}
        plan = check_go.shard_plan([package + ' ' + name for name in names], count, weights)
        self.assertEqual(Counter(names), Counter(name.split(' ', 1)[1] for shard in plan for name in shard))
        self.assertEqual(plan, check_go.shard_plan([package + ' ' + name for name in reversed(names)], count, weights))
        loads = [sum(weights.get(name, 1) for name in shard) for shard in plan]
        self.assertLess(max(loads) - min(loads), 2, loads)
        for index in range(count):
            with self.subTest(index=index), tempfile.TemporaryDirectory() as directory:
                chosen = [name.split(' ', 1)[1] for name in plan[index]]
                def probe(runner, name, args, env, cwd=None, capture=False):
                    if name == 'go-list':
                        return 0, [], '\n'.join(CIShards().packages())
                    if name == 'ci-list':
                        return 0, [], '\n'.join(json.dumps({'Package': package, 'Output': n}) for n in names)
                    pattern = next(arg.removeprefix('-run=') for arg in args if arg.startswith('-run='))
                    self.assertEqual(set(chosen), {n for n in names if re.fullmatch(pattern, n)}, 'service node weights were ignored')
                    self.assertIn('-timeout=25m', args)
                    return 0, [{'Test': n, 'Action': action} for n in chosen for action in ('run', 'pass')], ''
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=directory, CHECK_PARALLEL='8')
                with patch.object(check_go.Runner, 'run', probe):
                    result = check_go.run_ci_shard(check_go.Runner(Path(directory)), base, 'service-' + str(index))
                self.assertEqual(0, result)


class MeasuredStoreWeights(unittest.TestCase):
    def test_longest_tests_spread_before_the_small_ones_fill_up(self):
        plan = check_go.shard_plan(['TestA', 'TestB', 'TestC', 'TestSlow', 'TestSlower'], 2, {'TestSlow': 3, 'TestSlower': 5})
        self.assertEqual([['TestC', 'TestSlower'], ['TestA', 'TestB', 'TestSlow']], [sorted(shard) for shard in plan])

    def test_measured_heavy_store_tests_are_balanced_without_coverage_loss(self):
        prefix = check_go.CLI.removesuffix('cmd/oberth') + 'internal/store '
        measured = json.loads((check_go.ROOT / 'hack/ci-test-weights.json').read_text())['internal/store']
        weights = {prefix + name: seconds for name, seconds in measured.items()}
        names = [*weights, *(prefix + 'TestSmall' + str(i) for i in range(80))]
        count = json.loads((check_go.ROOT / 'hack/ci-shards.json').read_text())['store']['test_shards']
        self.assertEqual(count, 6)
        plan = check_go.shard_plan(names, count, weights)
        self.assertEqual(Counter(names), Counter(name for shard in plan for name in shard))
        self.assertEqual(plan, check_go.shard_plan(list(reversed(names)), count, weights))
        loads = [sum(weights.get(name, 1) for name in shard) for shard in plan]
        self.assertLess(max(loads), 480, loads)
        for invalid in ({'TestMissing': 1}, {names[0]: 0}, {names[0]: True}, {names[0]: float('inf')}, {names[0]: float('nan')}):
            with self.assertRaisesRegex(ValueError, 'known names and finite positive seconds'):
                check_go.shard_plan(names, 4, invalid)
