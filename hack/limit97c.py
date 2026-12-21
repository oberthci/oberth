"""Judge release reads, including ref and since, at 10% + 0.5 ms.

Usage: python3 -I hack/limit97c.py samples.jsonl
Samples use the release measure.py format. Each round contributes one median
per read and version; new-old differences are paired within the same round.
"""
import json
import statistics as st
import sys


def judge(path):
    rows = [json.loads(line) for line in open(path)]
    by = {}
    for row in rows:
        for name, values in row["s"].items():
            by.setdefault(name, {}).setdefault(row["who"], {}).setdefault(
                row["round"], []).extend(values)
    over = []
    if not by:
        print("MISSING reads: no samples")
        return True
    print(f"{'read':30} {'old':>7} {'new':>7} {'d new':>7} {'limit':>6} "
          f"{'d ctl':>6} slower  verdict")
    for name, versions in sorted(by.items()):
        missing = [who for who in ("old", "control", "new") if who not in versions]
        if missing:
            print(f"MISSING read {name}: {', '.join(missing)}")
            over.append(name)
            continue
        common = sorted(set(versions["old"]) & set(versions["control"]) &
                        set(versions["new"]))
        if not common:
            print(f"MISSING paired rounds for read {name}: old, control, new")
            over.append(name)
            continue
        medians = {who: {n: st.median(values[n]) for n in common}
                   for who, values in versions.items()}
        old = st.median(medians["old"].values())
        new = st.median(medians["new"].values())
        delta = st.median([medians["new"][n] - medians["old"][n] for n in common])
        control = st.median([medians["control"][n] - medians["old"][n]
                             for n in common])
        limit = 0.1 * old + 0.5
        slower = sum(medians["new"][n] > medians["old"][n] for n in common)
        verdict = "OVER" if delta > limit else "ok"
        if delta > limit:
            over.append(name)
        biggest = max(x for values in versions["new"].values() for x in values)
        print(f"{name:30} {old:7.2f} {new:7.2f} {delta:+7.3f} {limit:6.3f} "
              f"{control:+6.3f} {slower:2}/{len(common)}  {verdict}  "
              f"(max new {biggest:.1f})")
    print("OVER the limit:", over or "none")
    print("readings over 100 ms:", sum(x > 100 for row in rows
                                      for values in row["s"].values() for x in values))
    return bool(over)


if __name__ == "__main__":
    sys.exit(judge(sys.argv[1]))
