#!/usr/bin/env python3
"""anonymise.py RESULTS.jsonl --map PRIVATE.json > PUBLIC.jsonl

Replaces every arm that is not GraphLume's own (control, gl-*, hook-*) with
the label PRIVATE.json gives it ({"<real arm>": "tool-A", ...}). Competitors
are published as tool-A, tool-B: the rows are compared, not the vendors. An
arm with no label is an error, so nothing is published under its real name.
The map file is never committed; bench/.gitignore lists it.
"""
import argparse
import json
import sys

OWN_PREFIXES = ("control", "gl-", "hook-")


def anonymise(rows, mapping):
    out = []
    for row in rows:
        arm = row["arm"]
        if not arm.startswith(OWN_PREFIXES):
            if arm not in mapping:
                raise ValueError("arm %r has no anonymous label in the map" % arm)
            row = dict(row, arm=mapping[arm])
        out.append(row)
    return out


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("results")
    ap.add_argument("--map", required=True)
    a = ap.parse_args(argv)
    with open(a.map) as f:
        mapping = json.load(f)
    for label in mapping.values():
        if not label.startswith("tool-"):
            sys.stderr.write("labels must look like tool-A, got %r\n" % label)
            return 2
    with open(a.results) as f:
        rows = [json.loads(l) for l in f if l.strip()]
    try:
        for row in anonymise(rows, mapping):
            print(json.dumps(row, sort_keys=True))
    except ValueError as e:
        sys.stderr.write("anonymise: %s\n" % e)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
