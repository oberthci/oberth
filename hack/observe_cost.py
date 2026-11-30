#!/usr/bin/env python3
"""Compare every recorded native receipt replay against its paired baseline."""
import argparse
import json
from pathlib import Path
import re
import statistics


def spread(values):
    return {"median": statistics.median(values), "sample_sd": statistics.stdev(values),
            "min": min(values), "max": max(values)}


def compare(records, repeats):
    cells, failures = [], []
    for total, matching in ((30, 10), (30, 30), (100, 10), (100, 100)):
        cell = {"total": total, "matching": matching}
        for metric in ("read", "write"):
            samples = {source: [r[f"p95_{metric}_ms"] for r in records
                               if (r["source"], r["total"], r["matching"]) == (source, total, matching)]
                       for source in ("S1", "S2")}
            if any(len(values) != repeats for values in samples.values()):
                raise ValueError(f"incomplete replay: {total}/{matching}/{metric}")
            baseline, candidate = (spread(samples[source]) for source in ("S1", "S2"))
            ratio = candidate["median"] / baseline["median"]
            ratios = [b / a for a, b in zip(samples["S1"], samples["S2"])]
            cell[metric] = {"S1_ms": baseline, "S2_ms": candidate, "delta_percent": (ratio - 1) * 100,
                            "paired_ratio_sample_sd": statistics.stdev(ratios)}
            if ratio > 1.10 or any(v >= 100 for values in samples.values() for v in values):
                failures.append(f"{total}/{matching}/{metric}")
        cells.append(cell)
    return {"repeats": repeats, "allowance_percent": 10, "cells": cells, "failures": failures,
            "records": records}


def read_logs(directory, repeats):
    records = []
    pattern = re.compile(r"total=(\d+) matching=(\d+) p95_write_ms=([\d.]+) p95_read_ms=([\d.]+) unrelated_native_reads=0")
    for repeat in range(1, repeats + 1):
        for source in ("S1", "S2"):
            text = (directory / f"{source}-{repeat}.log").read_text()
            if "\nPASS\n" not in text or "FAIL" in text:
                raise ValueError(f"failed replay: {source}-{repeat}")
            matches = pattern.findall(text)
            if len(matches) != 4:
                raise ValueError(f"missing or duplicate cells: {source}-{repeat}")
            for total, matching, write, read in matches:
                records.append({"source": source, "repeat": repeat, "total": int(total),
                                "matching": int(matching), "p95_read_ms": float(read), "p95_write_ms": float(write)})
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", required=True, type=Path)
    parser.add_argument("--repeats", required=True, type=int)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    if args.repeats < 2:
        parser.error("variance requires at least two repeats")
    result = compare(read_logs(args.logs, args.repeats), args.repeats)
    args.output.write_text(json.dumps(result, indent=2) + "\n")
    print("G4 latency:", "FAIL " + ", ".join(result["failures"]) if result["failures"] else "PASS")
    return bool(result["failures"])


if __name__ == "__main__":
    raise SystemExit(main())
