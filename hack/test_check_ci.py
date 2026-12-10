"""Own-CI package weights partition the complete suite across bounded Pods."""
from collections import Counter
import copy
import json
import os
from pathlib import Path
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
        for group, count in (('cli', 6), ('installer', 4), ('store', 4)):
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
        for broken in ('', 'list', 'run', 'missing-event'):
            with self.subTest(broken=broken), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                calls = []
                def probe(runner, name, args, env, cwd=None, capture=False):
                    calls.append(args)
                    self.assertIsNot(threading.current_thread(), threading.main_thread())
                    if name == 'go-list':
                        return 0, [], '\n'.join(self.packages())
                    if name == 'ci-list':
                        return (9 if broken == 'list' else 0), [], '\n'.join(json.dumps({'Package': check_go.INSTALLER, 'Output': n}) for n in names)
                    self.assertIn('-parallel=2', args)
                    self.assertIn('-timeout=12m', args)
                    self.assertNotIn(check_go.CLI, args)
                    chosen = [n for n in names if check_go.INSTALLER + " " + n in check_go.shard_plan([check_go.INSTALLER + " " + n for n in names], 4)[0]]
                    events = [{'Test': n, 'Action': a} for n in chosen for a in ('run', 'pass')]
                    if broken == 'missing-event':
                        events = events[1:]
                    return (9 if broken == 'run' else 0), events, ''
                with patch.dict(os.environ, CHECK_ARTIFACTS=directory, GOTMPDIR=directory,
                                TMPDIR=str(root / 'tmp'), CHECK_PARALLEL='2'), \
                        patch.object(check_go.Runner, 'run', probe), patch.object(check_go.signal, 'signal'):
                    status = check_go.main('installer-0')
                self.assertEqual(0 if not broken else (1 if broken == 'missing-event' else 9), status)
                self.assertEqual(2 if broken == 'list' else 3, len(calls))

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
                    self.assertIn("-test.timeout=12m", args)
                    self.assertIn("-test.parallel=2", args)
                    chosen = check_go.shard_plan(names, 6)[2]
                    self.assertIn("-test.run=" + check_go.run_pattern(chosen), args)
                    events = [{"Test": n, "Action": a} for n in chosen for a in ("run", "pass")]
                    return (9 if broken == name else 0), events[1:] if broken == "missing-event" else events, ""
                base = dict(os.environ, GOTMPDIR=directory, TMPDIR=str(root / "tmp"))
                with patch.object(check_go.Runner, "run", probe):
                    result = check_go.run_shards(check_go.Runner(root), base, 6, 2, index=2)
                self.assertEqual(0 if not broken else (1 if broken == "missing-event" else 9), result)
                if not broken:
                    self.assertEqual(["cli-compile", "cli-list", "cli-shard-2"], calls)
                    self.assertEqual((root / "cli-before.txt").read_text(), (root / "cli-after.txt").read_text())

    def test_unknown_shard_is_refused_before_any_test_runs(self):
        with self.assertRaises(ValueError):
            check_go.ci_shard('cli-99', self.packages())
