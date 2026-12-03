#!/usr/bin/env python3
"""validate_tasks.py DIR: check the pre-registered task set before any run.

Each task is one JSON object:
  id          unique, [a-z0-9-]+
  category    shared-method | interface-dispatch | tests-one-hop | impact | edit-mid-file | control
  kind        read | edit
  repo        a public https:// git URL (never a private repository)
  sha         40 hex characters, the pinned commit
  prompt      the question or the change, in plain English
  truth       {"source": how the answer was computed, "expect_all": [...], "expect_none": [...]}
              read tasks: expect_all is non-empty
  check       edit tasks: a shell command that exits 0 when the change is right
  allowed_rewrites  files an edit task may legitimately rewrite whole
The set must hold at least 20 non-control tasks and at least 5 controls.
"""
import glob
import json
import os
import re
import sys

CATS = {"shared-method", "interface-dispatch", "tests-one-hop", "impact", "edit-mid-file", "control"}


def check(path):
    t = json.load(open(path, encoding="utf-8"))
    errs = []
    if not re.fullmatch(r"[a-z0-9-]+", t.get("id", "")):
        errs.append("id")
    if t.get("category") not in CATS:
        errs.append("category")
    if t.get("kind") not in ("read", "edit"):
        errs.append("kind")
    if not str(t.get("repo", "")).startswith("https://"):
        errs.append("repo must be a public https URL")
    if not re.fullmatch(r"[0-9a-f]{40}", t.get("sha", "")):
        errs.append("sha")
    if not t.get("prompt"):
        errs.append("prompt")
    if t.get("kind") == "read" and not t.get("truth", {}).get("expect_all"):
        errs.append("read task without truth.expect_all")
    if t.get("kind") == "edit" and not t.get("check"):
        errs.append("edit task without check")
    if not t.get("truth", {}).get("source"):
        errs.append("truth.source")
    return t, errs


def main(d):
    tasks, bad, ids = [], 0, set()
    for p in sorted(glob.glob(os.path.join(d, "*.json"))):
        t, errs = check(p)
        if t.get("id") in ids:
            errs.append("duplicate id")
        ids.add(t.get("id"))
        for e in errs:
            print(f"{p}: {e}")
        bad += len(errs)
        tasks.append(t)
    controls = sum(1 for t in tasks if t.get("category") == "control")
    if len(tasks) - controls < 20 or controls < 5:
        print(f"need >= 20 tasks and >= 5 controls, have {len(tasks) - controls} and {controls}")
        bad += 1
    if bad:
        sys.exit(1)
    print(f"{len(tasks)} tasks OK")


if __name__ == "__main__":
    main(sys.argv[1])
