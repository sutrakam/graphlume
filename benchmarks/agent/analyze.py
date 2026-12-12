#!/usr/bin/env python3
"""Paired analysis of the agent eval: one arm against a baseline, per task.

Usage:
  analyze.py RESULTS.jsonl --baseline control --treatment gl-compact [--seed 1] [--resamples 10000] [--json]

Each line of RESULTS.jsonl is one run (run.sh writes them). For every task
both arms ran, the arm's mean over its repeats is taken; the treatment's
mean minus the baseline's is the task's paired difference. The report gives
the mean paired difference with a 95% interval from a bootstrap over TASKS
(the cluster: repeats of one task are not independent), for success, cost,
total tokens, turns and residual context, overall and per category, plus the
count of truncating writes per arm and the pre-registered decision.

Deterministic for a seed. No figure is fixed in this file.
"""
import argparse
import json
import random
import sys
from collections import defaultdict

METRICS = ["success", "cost_usd", "total_tokens", "turns", "residual_context_tokens"]
# success counts every run, an errored one as 0 (intention to treat). The rest are
# means over runs that did not error: an errored run has no cost to compare.
ITT = {"success"}
MEANS = ["wall_s", "read_bytes", "read_calls", "graphlume_calls"]  # descriptive, over runs that did not error
COUNTS = ["truncating_writes", "blind_writes", "interlock_fires", "contamination"]  # descriptive, over every run


def load(path):
    with open(path, encoding="utf-8") as f:
        return [json.loads(l) for l in f if l.strip()]


def errored(r):
    return int(r.get("errored", 0)) == 1


def task_means(rows, arm, drop_errored_everywhere=False):
    """Per task, the mean of each metric. A task with no usable run for a metric has no entry for it."""
    acc = defaultdict(lambda: defaultdict(list))
    cats = {}
    for r in rows:
        if r["arm"] != arm:
            continue
        cats[r["task"]] = r.get("category", "")
        for m in METRICS:
            if errored(r) and (m not in ITT or drop_errored_everywhere):
                continue
            acc[r["task"]][m].append(float(r.get(m, 0)))
    return {t: {m: sum(v) / len(v) for m, v in ms.items()} for t, ms in acc.items()}, cats


def bootstrap_ci(diffs, resamples, rng):
    n = len(diffs)
    if n == 0:
        return (0.0, 0.0, 0.0)
    mean = sum(diffs) / n
    means = []
    for _ in range(resamples):
        means.append(sum(diffs[rng.randrange(n)] for _ in range(n)) / n)
    means.sort()
    lo = means[int(0.025 * resamples)]
    hi = means[min(resamples - 1, int(0.975 * resamples))]
    return (mean, lo, hi)


def both(b, t, tasks, m):
    return [k for k in tasks if m in b[k] and m in t[k]]


def describe(rows, arm):
    mine = [r for r in rows if r["arm"] == arm]
    ok = [r for r in mine if not errored(r)]
    d = {"runs": len(mine), "errored": len(mine) - len(ok)}
    for m in MEANS:
        d[m] = sum(float(r.get(m, 0)) for r in ok) / len(ok) if ok else None
    for m in COUNTS:
        d[m] = sum(int(r.get(m, 0)) for r in mine)
    return d


def paired(rows, baseline, treatment, seed=1, resamples=10000):
    b, cats = task_means(rows, baseline)
    t, _ = task_means(rows, treatment)
    tasks = sorted(set(b) & set(t))
    out = {"baseline": baseline, "treatment": treatment, "tasks": len(tasks), "seed": seed, "resamples": resamples,
           "overall": {}, "by_category": {}, "per_task": [], "truncating_writes": {}, "errored": {}, "descriptive": {},
           "sensitivity_without_errored": {}}
    for arm in (baseline, treatment):
        out["descriptive"][arm] = describe(rows, arm)
        out["errored"][arm] = out["descriptive"][arm]["errored"]
    b2, _ = task_means(rows, baseline, True)
    t2, _ = task_means(rows, treatment, True)
    tasks2 = sorted(set(b2) & set(t2))
    out["sensitivity_without_errored"]["runs_dropped"] = sum(out["errored"].values())
    for m in METRICS:
        ks = both(b2, t2, tasks2, m)
        mean, lo, hi = bootstrap_ci([t2[k][m] - b2[k][m] for k in ks], resamples, random.Random(f"{seed}:s:{m}"))
        out["sensitivity_without_errored"][m] = {"mean_diff": mean, "ci95": [lo, hi], "tasks": len(ks)}
    for m in METRICS:
        ks = both(b, t, tasks, m)
        diffs = [t[k][m] - b[k][m] for k in ks]
        mean, lo, hi = bootstrap_ci(diffs, resamples, random.Random(f"{seed}:{m}"))
        out["overall"][m] = {"mean_diff": mean, "ci95": [lo, hi], "tasks": len(ks)}
    for cat in sorted({cats[k] for k in tasks}):
        out["by_category"][cat] = {}
        for m in METRICS:
            ks = [k for k in both(b, t, tasks, m) if cats[k] == cat]
            diffs = [t[k][m] - b[k][m] for k in ks]
            mean, lo, hi = bootstrap_ci(diffs, resamples, random.Random(f"{seed}:{cat}:{m}"))
            out["by_category"][cat][m] = {"mean_diff": mean, "ci95": [lo, hi], "tasks": len(ks)}
    for k in tasks:
        out["per_task"].append({"task": k, "category": cats[k],
                                **{m: {"baseline": b[k].get(m), "treatment": t[k].get(m)} for m in METRICS}})
    for arm in (baseline, treatment):
        out["truncating_writes"][arm] = sum(int(r.get("truncating_writes", 0)) for r in rows if r["arm"] == arm)
    s, c = out["overall"]["success"], out["overall"]["cost_usd"]
    out["decision"] = {
        "success_non_inferior": s["ci95"][0] >= -0.03,
        "cost_lower": c["ci95"][1] < 0,
        "zero_truncating_writes": out["truncating_writes"][treatment] == 0,
    }
    out["decision"]["promote"] = all(out["decision"].values())
    return out


def markdown(r):
    lines = [f"Paired: {r['treatment']} minus {r['baseline']}, {r['tasks']} tasks, bootstrap over tasks "
             f"({r['resamples']} resamples, seed {r['seed']}). Losing rows are kept.", "",
             "| Metric | Mean difference | 95% interval |", "|---|---:|---:|"]
    for m, v in r["overall"].items():
        lines.append(f"| {m} | {v['mean_diff']:.4g} | [{v['ci95'][0]:.4g}, {v['ci95'][1]:.4g}] |")
    sv = r["sensitivity_without_errored"]
    lines += ["", f"Errored runs (no result event; success 0, left out of the other metrics): {r['errored']}", "",
              f"Sensitivity, {sv['runs_dropped']} errored runs dropped from every metric:", "",
              "| Metric | Mean difference | 95% interval |", "|---|---:|---:|"]
    for m in METRICS:
        lines.append(f"| {m} | {sv[m]['mean_diff']:.4g} | [{sv[m]['ci95'][0]:.4g}, {sv[m]['ci95'][1]:.4g}] |")
    cols = ["runs", "errored"] + MEANS + COUNTS
    lines += ["", "Descriptive, per arm (means over runs that did not error; the counts are totals over every run). "
              "No interval, no decision rule:", "", "| Arm | " + " | ".join(cols) + " |", "|---|" + "---:|" * len(cols)]
    for arm, d in r["descriptive"].items():
        lines.append(f"| {arm} | " + " | ".join("-" if d[c] is None else f"{d[c]:.4g}" for c in cols) + " |")
    lines += ["", f"Truncating writes: {r['truncating_writes']}", f"Decision: {r['decision']}"]
    return "\n".join(lines)


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("results")
    ap.add_argument("--baseline", required=True)
    ap.add_argument("--treatment", required=True)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--resamples", type=int, default=10000)
    ap.add_argument("--json", action="store_true")
    a = ap.parse_args(argv)
    r = paired(load(a.results), a.baseline, a.treatment, a.seed, a.resamples)
    print(json.dumps(r, indent=2, sort_keys=True) if a.json else markdown(r))


if __name__ == "__main__":
    main(sys.argv[1:])
