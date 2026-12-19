#!/usr/bin/env python3
"""score.py <oracle.tsv> <tool-edges.tsv> [--scope prefix] [--min-confidence exact|high|medium|low]

Precision, recall and F1 of a tool's call edges against a compiler oracle: the
go/types one (oracle/main.go), the TypeScript checker's (oracle-ts/oracle.mjs)
or pyright's (oracle-py/oracle.py). The three print the same rows and are
scored the same way.

An edge is (caller file, caller bare name, callee file, callee bare name).
Only edges whose caller AND callee files have an extension the oracle read,
and one of which the oracle names, are scored, so a tool is not penalised for
edges into languages or files the oracle does not cover.

The oracle's `static` edges are the ones the compiler binds to one function
with a body; recall is measured on those. Its other kinds are calls a tool is
credited for and not required to report: `interface` (a member without a
body), `new` (a constructor call, callee the class) and `dynamic` (more than
one possible callee).

False-positive rate here is FP / (FP + TP), the share of the tool's scored
edges the compiler does not confirm (1 - precision). There is no meaningful
true-negative count for call edges.

`callee_only` scores the same edges without the caller's name: (caller file,
callee file, callee name). Tools disagree about who the caller of a call in a
callback, a variable initialiser or a class body is, and that disagreement is
not about which function is called. Code outside every function has the
caller `<module>` in the TypeScript and Python oracles; bench.py writes a
tool's file-level caller the same way.

`--literal-caller enclosing` scores an edge whose caller is a symbol the tool
made for a function literal (GraphLume's route inline handlers, which carry the
named function they are written in as a sixth column) under that named
function. The go/types oracle attributes a function literal's calls to the
named function around it; GraphLume attributes them to the literal's own
symbol. That is a naming convention, not a binding difference, so it is the
default when the oracle is Go's; `--literal-caller as-is` scores the caller as
written. The other oracles keep `as-is` by default.
"""
import argparse
import json
import os

RANK = {"low": 0, "medium": 1, "high": 2, "exact": 3}

ap = argparse.ArgumentParser()
ap.add_argument("oracle")
ap.add_argument("tool")
ap.add_argument("--scope", default="")
ap.add_argument("--min-confidence")
ap.add_argument("--literal-caller", choices=["as-is", "enclosing"],
                help="score a function-literal caller under its enclosing named function (default: enclosing for a Go oracle)")
a = ap.parse_args()

static, optional, files, exts, kinds = set(), set(), set(), set(), {}
for line in open(a.oracle):
    cf, cn, df, dn, kind = line.rstrip("\n").split("\t")
    if not cf.startswith(a.scope):
        continue
    files.add(cf)
    files.add(df)
    exts.add(os.path.splitext(cf)[1])
    exts.add(os.path.splitext(df)[1])
    kinds[kind] = kinds.get(kind, 0) + 1
    (static if kind == "static" else optional).add((cf, cn, df, dn))

literal_caller = a.literal_caller or ("enclosing" if exts == {".go"} else "as-is")

tool, dropped = set(), 0
for line in open(a.tool):
    p = line.rstrip("\n").split("\t")
    if len(p) < 4:
        continue
    cf, cn, df, dn = p[:4]
    conf = p[4] if len(p) > 4 else ""
    if literal_caller == "enclosing" and len(p) > 5 and p[5]:
        cn = p[5]
    if a.min_confidence and RANK.get(conf, -1) < RANK[a.min_confidence]:
        continue
    if not cf.startswith(a.scope) or os.path.splitext(cf)[1] not in exts or os.path.splitext(df)[1] not in exts:
        dropped += 1
        continue
    if cf not in files and df not in files:
        dropped += 1
        continue
    tool.add((cf, cn, df, dn))


def prf(tool, static, optional):
    truth = static | optional
    tp = len(tool & truth)
    fp = len(tool - truth)
    prec = tp / (tp + fp) if tool else 0.0
    rec = len(tool & static) / len(static) if static else 0.0
    f1 = 2 * prec * rec / (prec + rec) if prec + rec else 0.0
    return tp, fp, prec, rec, f1


def calls(edges):
    return {(cf, df, dn) for cf, _, df, dn in edges}


tp, fp, prec, rec_static, f1 = prf(tool, static, optional)
truth = static | optional
rec_all = tp / len(truth) if truth else 0.0
ctp, cfp, cprec, crec, cf1 = prf(calls(tool), calls(static), calls(optional))
print(json.dumps({
    "oracle_static_edges": len(static), "oracle_interface_edges": len(optional),
    "oracle_edges_by_kind": kinds,
    "tool_edges_scored": len(tool), "tool_edges_out_of_scope": dropped, "literal_caller": literal_caller,
    "tp": tp, "fp": fp, "fn_static": len(static - tool),
    "precision": round(prec, 4), "recall_static": round(rec_static, 4), "recall_static_plus_interface": round(rec_all, 4),
    "f1": round(f1, 4), "false_positive_rate": round(1 - prec, 4) if tool else None,
    "callee_only": {"oracle_static": len(calls(static)), "tool_scored": len(calls(tool)), "tp": ctp, "fp": cfp,
                    "precision": round(cprec, 4), "recall_static": round(crec, 4), "f1": round(cf1, 4)},
}))
