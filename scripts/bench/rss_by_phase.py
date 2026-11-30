#!/usr/bin/env python3
"""Which phase of a GraphLume run held its peak memory.

Usage: python3 -I scripts/bench/rss_by_phase.py TRACE.json RSS.tsv

TRACE.json is one run's --trace-file; RSS.tsv is profile-phases.sh's
<step>.rss.tsv for the same run. Prints each main-lane phase (longest first)
with the highest resident size sampled while it ran, then the run's peak and
the innermost phase it fell in. Samples are a second apart and the trace
starts with the process, so attribution is good to about a second: enough for
a phase of minutes, not for one of milliseconds.
"""
import csv
import json
import sys


def main(trace_path, rss_path):
    with open(trace_path, encoding="utf-8") as f:
        phases = [e for e in json.load(f)["traceEvents"] if e.get("ph") == "X" and e.get("tid") == 1]
    with open(rss_path, encoding="utf-8") as f:
        samples = [(int(r["second"]), int(r["rss_mb"])) for r in csv.DictReader(f, delimiter="\t")]
    if not samples:
        sys.exit("no samples in " + rss_path)
    rows = []
    for e in phases:
        lo, hi = e["ts"] / 1e6, (e["ts"] + e["dur"]) / 1e6
        inside = [mb for s, mb in samples if lo - 1 <= s <= hi + 1]
        rows.append((e["dur"] / 1e6, max(inside, default=0), e["name"], lo, hi))
    rows.sort(reverse=True)
    print("seconds\tpeak_rss_mb\tphase")
    for secs, peak, name, _, _ in rows:
        print(f"{secs:.1f}\t{peak}\t{name}")
    second, mb = max(samples, key=lambda s: s[1])
    holders = sorted((hi - lo, name) for _, _, name, lo, hi in rows if lo - 1 <= second <= hi + 1)
    print(f"\npeak {mb} MB at {second} s, in: {holders[0][1] if holders else 'no main-lane phase'}")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
