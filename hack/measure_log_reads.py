"""Measure TestReleaseLogReadTiming in three release test binaries.

Usage: python3 -I hack/measure_log_reads.py old.test@old-tree control.test@control-tree new.test@new-tree > samples.jsonl
Build each binary with the same cmd/oberth/release_log_timing_test.go. Run from
its cmd/oberth directory with an absolute GOTMPDIR, then judge with limit97c.py.
All histories are invented; no production database or server access is needed.
"""
import json
import os
from pathlib import Path
import subprocess
import sys


def measure(binaries):
    env = dict(os.environ, REL_LOG_TIMING="1", GOMAXPROCS="3")
    for number in range(6):
        versions = list(zip(("old", "control", "new"), binaries))
        if number % 2:
            versions.reverse()
        for who, binary in versions:
            # The binary's source tree is supplied with BINARY@WORKTREE.
            executable, tree = binary.split("@", 1)
            result = subprocess.run([str(Path(executable).resolve()),
                                     "-test.run=^TestReleaseLogReadTiming$", "-test.timeout=5m", "-test.v"],
                                    cwd=Path(tree) / "cmd/oberth", env=env,
                                    capture_output=True, text=True, check=True)
            samples = {}
            for line in result.stdout.splitlines():
                if "RELEASE_LOG_SAMPLES " in line:
                    samples.update(json.loads(line.split("RELEASE_LOG_SAMPLES ", 1)[1]))
            if len(samples) != 4:
                raise RuntimeError(f"{who}: missing run get/log samples: {sorted(samples)}")
            print(json.dumps({"round": number, "who": who, "s": samples}), flush=True)


if __name__ == "__main__":
    measure(sys.argv[1:])
