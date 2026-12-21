"""Measure TestReleaseLogReadTiming in three release trees.

Usage: python3 -I hack/measure_log_reads.py old-tree control-tree new-tree > samples.jsonl
Copy cmd/oberth/release_log_timing_test.go to each tree. Use an absolute
GOTMPDIR, then judge samples.jsonl with limit97c.py. Direct go test preserves
the signing fixture overlays required by the command package.
All histories are invented; no production database or server access is needed.
"""
import json
import os
from pathlib import Path
import subprocess
import sys


def measure(trees):
    env = dict(os.environ, REL_LOG_TIMING="1", GOMAXPROCS="3")
    for number in range(6):
        versions = list(zip(("old", "control", "new"), trees))
        if number % 2:
            versions.reverse()
        for who, tree in versions:
            result = subprocess.run(["go", "test", "-count=1",
                                     "-run=^TestReleaseLogReadTiming$", "-timeout=5m",
                                     "-v", "./cmd/oberth"],
                                    cwd=Path(tree), env=env,
                                    capture_output=True, text=True, check=False)
            if result.returncode:
                sys.stderr.write(result.stdout + result.stderr)
                raise RuntimeError(f"{who}: release log read test failed")
            samples = {}
            for line in result.stdout.splitlines():
                if "RELEASE_LOG_SAMPLES " in line:
                    samples.update(json.loads(line.split("RELEASE_LOG_SAMPLES ", 1)[1]))
            if len(samples) != 4:
                raise RuntimeError(f"{who}: missing run get/log samples: {sorted(samples)}")
            print(json.dumps({"round": number, "who": who, "s": samples}), flush=True)


if __name__ == "__main__":
    measure(sys.argv[1:])
