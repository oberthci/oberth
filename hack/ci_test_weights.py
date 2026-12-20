"""Print shard weights from own-build logs, calibrated to RUN.json CPU seconds.

Capture RUN.json with `oberth run get <run> --view full --json`.
Pass its run directory first, then any additional log directories.
Use --scale SHARD_OR_TEST=FACTOR for separately measured CPU changes.
Tests below one CPU second are left out: the runner counts a test without a weight as one second.
"""

import argparse
import json
from pathlib import Path
import re
from statistics import mean


ROOT = Path(__file__).resolve().parent
RESULT = re.compile(r'^--- (?:PASS|SKIP): (\w+) \((\d+\.\d+)s\)$', re.M)


def test_seconds(path, package):
    log = path.read_text()
    rows = RESULT.findall(log)
    expected = re.search(rf'^{re.escape(package)}: tests run: (\d+)/\1 \(exact-once=true\)$', log, re.M)
    timings = {name: float(seconds) for name, seconds in rows}
    if not expected or len(timings) != len(rows) or len(timings) != int(expected[1]):
        raise ValueError(f'{path}: expected complete, exact-once top-level test results')
    return timings


def weights(runs, plan, scales):
    metadata = json.loads((runs[0] / 'RUN.json').read_text())
    steps = {step['name']: step for step in metadata['steps']}
    unused_scales = set(scales)
    result = {}
    for lane, item in plan.items():
        count = item['test_shards']
        if count == 1:
            continue
        package, = item['packages']
        samples = {}
        seen_by_run = [set() for _ in runs]
        for index in range(count):
            shard = f'{lane}-{index}'
            step = steps[shard]
            if step['status'] != 'passed' or step['attempt_count'] != 1:
                raise ValueError(f'{shard}: expected one passed reference attempt')
            containers = step['native_timing']['attempts'][0]['containers']
            cpu = sum(container['cpu']['cpu_seconds'] for container in containers)
            logs = [test_seconds(run / f'{shard}.log', f'github.com/oberthci/oberth/{package}') for run in runs]
            cpu_per_second = cpu / sum(logs[0].values())
            unused_scales.discard(shard)
            for timings, seen in zip(logs, seen_by_run, strict=True):
                if seen.intersection(timings):
                    raise ValueError(f'{shard}: test occurred in more than one shard of a run')
                seen.update(timings)
                for name, seconds in timings.items():
                    unused_scales.discard(name)
                    samples.setdefault(name, []).append(seconds * cpu_per_second * scales.get(shard, 1) * scales.get(name, 1))
        measured = {name: round(mean(values), 2) for name, values in samples.items()}
        result[package] = {name: value for name, value in measured.items() if value >= 1}
    if unused_scales:
        raise ValueError(f'unknown scale targets: {sorted(unused_scales)}')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('runs', type=Path, nargs='+')
    parser.add_argument('--scale', action='append', default=[])
    args = parser.parse_args()
    scales = {}
    try:
        for override in args.scale:
            target, factor = override.split('=', 1)
            value = float(factor)
            if target in scales or not 0 < value < float('inf'):
                raise ValueError(f'invalid scale: {override}')
            scales[target] = value
        plan = json.loads((ROOT / 'ci-shards.json').read_text())
        print(json.dumps(weights(args.runs, plan, scales), indent=2, sort_keys=True))
    except (ValueError, KeyError, OSError, ZeroDivisionError) as error:
        parser.error(str(error))


if __name__ == '__main__':
    main()
