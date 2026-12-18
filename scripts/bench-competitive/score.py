#!/usr/bin/env python3
"""score.py <oracle.tsv> <tool-edges.tsv> [--scope prefix] [--min-confidence exact|high|medium|low]

Precision, recall and F1 of a tool's call edges against the go/types oracle.

An edge is (caller file, caller bare name, callee file, callee bare name).
Only edges whose caller AND callee files are Go files the oracle type-checked
are scored, so a tool is not penalised for edges into languages or files the
oracle does not cover. The oracle's edges are the static ones (the compiler
binds the call to one function) plus, reported separately, calls through an
interface method.

False-positive rate here is FP / (FP + TP), the share of the tool's scored
edges the compiler does not confirm (1 - precision). There is no meaningful
true-negative count for call edges.
"""
import argparse
import json

RANK = {"low": 0, "medium": 1, "high": 2, "exact": 3}

ap = argparse.ArgumentParser()
ap.add_argument("oracle")
ap.add_argument("tool")
ap.add_argument("--scope", default="")
ap.add_argument("--min-confidence")
a = ap.parse_args()

static, iface, files = set(), set(), set()
for line in open(a.oracle):
    cf, cn, df, dn, kind = line.rstrip("\n").split("\t")
    if not cf.startswith(a.scope):
        continue
    files.add(cf)
    files.add(df)
    (static if kind == "static" else iface).add((cf, cn, df, dn))

tool, dropped = set(), 0
for line in open(a.tool):
    p = line.rstrip("\n").split("\t")
    if len(p) < 4:
        continue
    cf, cn, df, dn = p[:4]
    conf = p[4] if len(p) > 4 else ""
    if a.min_confidence and RANK.get(conf, -1) < RANK[a.min_confidence]:
        continue
    if not cf.startswith(a.scope) or not cf.endswith(".go") or not df.endswith(".go"):
        dropped += 1
        continue
    if cf not in files and df not in files:
        dropped += 1
        continue
    tool.add((cf, cn, df, dn))

truth = static | iface
tp = len(tool & truth)
fp = len(tool - truth)
fn_static = len(static - tool)
prec = tp / (tp + fp) if tool else 0.0
rec_static = len(tool & static) / len(static) if static else 0.0
rec_all = tp / len(truth) if truth else 0.0
f1 = 2 * prec * rec_static / (prec + rec_static) if prec + rec_static else 0.0
print(json.dumps({
    "oracle_static_edges": len(static), "oracle_interface_edges": len(iface),
    "tool_edges_scored": len(tool), "tool_edges_out_of_scope": dropped,
    "tp": tp, "fp": fp, "fn_static": fn_static,
    "precision": round(prec, 4), "recall_static": round(rec_static, 4), "recall_static_plus_interface": round(rec_all, 4),
    "f1": round(f1, 4), "false_positive_rate": round(1 - prec, 4) if tool else None,
}))
