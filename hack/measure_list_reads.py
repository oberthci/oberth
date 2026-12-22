"""Measure #2672 reads on invented stores with the review copy's cardinalities.

Usage: python3 -I hack/measure_list_reads.py <old-tree> <control-tree> <new-tree> [rounds] [--distinct-plans]
Copy cmd/oberth/list_cost_timing_test.go and internal/store/testdata/list-cost-group.sql
from new-tree into the comparison worktrees first. Judge stdout with limit97c.py.
--distinct-plans also needs testdata/list-cost-distinct-plans.sql in each tree.
"""
import json
import os
from pathlib import Path
import random
import re
import subprocess
import sys
import tempfile


def build_readers(trees, scratch, env):
    binaries = {}
    for who, tree in trees.items():
        main = tree / "cmd/oberth/binary_fixture_test.go"
        source = main.read_text()
        entry = "os.Exit(verifytest.WithKey(commandTests{m}))"
        if source.count(entry) != 1:
            raise ValueError(f"{who}: unknown command test entry")
        # These reads use no executable/signing fixture. Skip only TestMain's
        # unrelated builds, identically in all versions, as the release harness does.
        patched = scratch / f"{who}-main.go"
        patched.write_text(source.replace(entry, "os.Exit(m.Run())"))
        overlay = scratch / f"{who}.json"
        overlay.write_text(json.dumps({"Replace": {str(main): str(patched)}}))
        binary = scratch / f"{who}.test"
        subprocess.run(["go", "test", "-c", "-overlay", str(overlay), "-o", str(binary),
                        "./cmd/oberth"], cwd=tree, env=env, check=True)
        binaries[who] = binary
    return binaries


def measure(trees, rounds, scratch):
    rng = random.Random(2672)
    env = dict(os.environ, GOMAXPROCS="3", LIST_COST_TIMING="1", GOFLAGS="-p=2",
               LIST_COST_DISTINCT_PLANS="1" if "--distinct-plans" in sys.argv else "")
    required = {f"{kind}_{mode}" for kind in ("repo_list", "run_list", "run_list_failed", "issue_closed")
                for mode in ("first", "warm", "after_commit")}
    binaries = build_readers(trees, scratch, env)
    for number in range(rounds):
        order = list(trees)
        rng.shuffle(order)
        for who in order:
            result = subprocess.run(
                [str(binaries[who]), "-test.count=1", "-test.run=^TestListCostTiming$", "-test.v"],
                cwd=trees[who] / "cmd/oberth", env=env, text=True, capture_output=True, timeout=600)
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
    with tempfile.TemporaryDirectory(prefix="list-cost-", dir=os.environ["GOTMPDIR"]) as folder:
        measure(dict(zip(("old", "control", "new"),
                         (Path(p).resolve() for p in sys.argv[1:4]), strict=True)),
                int(sys.argv[4]) if len(sys.argv) > 4 and sys.argv[4] != "--distinct-plans" else 20, Path(folder))
