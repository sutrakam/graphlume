#!/usr/bin/env python3
"""Where a GraphLume command's time went, from its --trace-file output.

Usage: python3 -I scripts/bench/trace_phases.py TRACE.json [TRACE.json ...]

Given one or more traces of the same command (the clean runs of
profile-phases.sh), prints one line per phase, longest first: the median over
the files of the phase's total seconds, how many times it occurred in a run,
and whether it ran on the main lane or beside others (a compiler indexer). The
command's own span comes first; "outside any main-lane phase" is the part of
the command that no main-lane phase covers (setup, writing, publishing).
"""
import json
import statistics
import sys
from collections import defaultdict


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)["traceEvents"]


def covered(spans):
    """Microseconds covered by the union of [start, stop) spans."""
    total, end = 0, None
    for start, stop in sorted(spans):
        if end is None or start >= end:
            total += stop - start
            end = stop
        elif stop > end:
            total += stop - end
            end = stop
    return total


def summarize(events):
    name, whole, main = "?", 0, []
    phases = defaultdict(lambda: [0, 0, set()])
    for e in events:
        if e.get("cat") == "command":
            name, whole = e["name"], e["dur"]
            continue
        p = phases[(e.get("cat", ""), e["name"])]
        p[0] += e["dur"]
        p[1] += 1
        p[2].add("main" if e["tid"] == 1 else "parallel")
        if e["tid"] == 1:
            main.append((e["ts"], e["ts"] + e["dur"]))
    return name, whole, phases, whole - covered(main)


def seconds(values):
    return statistics.median(values) / 1e6


def main(paths):
    runs = [summarize(load(p)) for p in paths]
    print(f"{seconds([r[1] for r in runs]):10.1f}s  command   {runs[0][0]}  (median of {len(runs)} runs)")
    keys = {k for r in runs for k in r[2]}

    def total(k):
        return [r[2][k][0] if k in r[2] else 0 for r in runs]

    for k in sorted(keys, key=lambda k: (-seconds(total(k)), k)):
        count = max(r[2][k][1] for r in runs if k in r[2])
        lanes = "/".join(sorted(set().union(*(r[2][k][2] for r in runs if k in r[2]))))
        print(f"{seconds(total(k)):10.1f}s  {k[0]:9} {k[1]}  (x{count}, {lanes})")
    print(f"{seconds([r[3] for r in runs]):10.1f}s  -         outside any main-lane phase")


if __name__ == "__main__":
    if len(sys.argv) < 2:
        print(__doc__, file=sys.stderr)
        sys.exit(2)
    main(sys.argv[1:])
