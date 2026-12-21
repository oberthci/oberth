"""Measure the four #2672 reads in paired rounds on invented release-shaped stores.

Usage: python3 -I hack/measure_list_reads.py <old-tree> <control-tree> <new-tree> [rounds]
Copy cmd/oberth/list_cost_timing_test.go and internal/store/testdata/list-cost.sql
from new-tree into the comparison worktrees first. Judge stdout with limit97c.py.
"""
import json
import os
from pathlib import Path
import random
import re
import subprocess
import sys


def measure(trees, rounds):
    rng = random.Random(2672)
    env = dict(os.environ, GOMAXPROCS="3", LIST_COST_TIMING="1", GOFLAGS="-p=2")
    required = {"repo_list_after_commit", "run_list_failed_cached",
                "run_list_after_commit", "issue_closed_after_commit"}
    for number in range(rounds):
        order = list(trees)
        rng.shuffle(order)
        for who in order:
            result = subprocess.run(
                ["go", "test", "-count=1", "./cmd/oberth", "-run", "^TestListCostTiming$", "-v"],
                cwd=trees[who], env=env, text=True, capture_output=True, timeout=600)
            if result.returncode:
                raise RuntimeError(result.stdout + result.stderr)
            matches = re.findall(r"LIST_COST_SAMPLES (.+)", result.stdout)
            if len(matches) != 1:
                raise ValueError(f"{who}: missing or repeated samples")
            samples = json.loads(matches[0])
            if set(samples) != required or any(len(v) != 20 for v in samples.values()):
                raise ValueError(f"{who}: incomplete read inventory")
            print(json.dumps({"round": number, "who": who, "s": samples}), flush=True)
            print(f"round {number + 1}: {who} complete", file=sys.stderr, flush=True)


if __name__ == "__main__":
    measure(dict(zip(("old", "control", "new"), map(Path, sys.argv[1:4]), strict=True)),
            int(sys.argv[4]) if len(sys.argv) > 4 else 6)
