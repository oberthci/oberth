"""Own-build logs yield top-level CPU weights, including measured cost changes."""

import json
from pathlib import Path
import tempfile
import unittest

import ci_test_weights


class OwnBuildWeights(unittest.TestCase):
    def test_two_runs_calibrate_and_average_by_test(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            reference, other = root / 'reference', root / 'other'
            reference.mkdir()
            other.mkdir()
            (reference / 'RUN.json').write_text(json.dumps({'steps': [
                {'name': f'test-{i}', 'status': 'passed', 'attempt_count': 1,
                 'native_timing': {'attempts': [{'containers': [{'cpu': {'cpu_seconds': cpu}}]}]}}
                for i, cpu in enumerate([8, 12])]}))
            for run, rows in [(reference, [('TestOne', 3.75), ('TestTwo', 5.75)]),
                              (other, [('TestTwo', 8), ('TestOne', 10)])]:
                for i, (name, seconds) in enumerate(rows):
                    (run / f'test-{i}.log').write_text(
                        f'--- PASS: {name} ({seconds:.2f}s)\n'
                        f'--- PASS: TestSmall{i} (0.25s)\n'
                        '    --- PASS: TestOne/child (500.00s)\n'
                        'github.com/oberthci/oberth/internal/example: tests run: 2/2 (exact-once=true)\n')
            plan = {'test': {'packages': ['internal/example'], 'test_shards': 2}}
            self.assertEqual({'internal/example': {'TestOne': 8.75, 'TestTwo': 10.88}},
                             ci_test_weights.weights([reference, other], plan, {'test-1': 0.5}))
            with self.assertRaisesRegex(ValueError, 'unknown scale targets'):
                ci_test_weights.weights([reference, other], plan, {'TestMissing': 0.5})
            with (other / 'test-0.log').open('a') as log:
                log.write('--- PASS: TestTwo (8.00s)\n')
            with self.assertRaisesRegex(ValueError, 'exact-once'):
                ci_test_weights.weights([reference, other], plan, {})
