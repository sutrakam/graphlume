"""Tests for analyze.py and parse_stream.py: python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'"""
import json
import os
import random
import subprocess
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import analyze  # noqa: E402
import parse_stream  # noqa: E402


def constant_rows():
    rows = []
    for i in range(20):
        cat = "shared-method" if i < 10 else "control"
        for arm, succ, cost, tok, turns in (("control", 1, 0.50, 100000, 10), ("gl-compact", 1, 0.40, 90000, 8)):
            for rep in range(5):
                rows.append({"task": f"t{i:02d}", "category": cat, "arm": arm, "repeat": rep, "success": succ,
                             "cost_usd": cost, "total_tokens": tok, "turns": turns,
                             "residual_context_tokens": tok // 2, "truncating_writes": 0})
    return rows


def varied_rows():
    r = random.Random(7)
    rows = []
    for i in range(20):
        for arm in ("control", "gl-compact"):
            for rep in range(5):
                rows.append({"task": f"t{i:02d}", "category": "shared-method" if i % 2 else "control", "arm": arm,
                             "repeat": rep, "success": r.randint(0, 1), "cost_usd": r.uniform(0.2, 1.0),
                             "total_tokens": r.randint(50000, 150000), "turns": r.randint(5, 20),
                             "residual_context_tokens": r.randint(20000, 80000),
                             "truncating_writes": 1 if (arm == "gl-compact" and i == 3 and rep == 0) else 0})
    return rows


class Analyze(unittest.TestCase):
    def test_constant_difference_has_a_point_interval(self):
        r = analyze.paired(constant_rows(), "control", "gl-compact", seed=1, resamples=1000)
        self.assertEqual(r["tasks"], 20)
        c = r["overall"]["cost_usd"]
        self.assertAlmostEqual(c["mean_diff"], -0.10, places=9)
        self.assertAlmostEqual(c["ci95"][0], -0.10, places=9)
        self.assertAlmostEqual(c["ci95"][1], -0.10, places=9)
        self.assertEqual(r["overall"]["turns"]["mean_diff"], -2)
        self.assertEqual(r["overall"]["success"]["mean_diff"], 0)
        self.assertEqual(set(r["by_category"]), {"shared-method", "control"})
        self.assertTrue(r["decision"]["promote"])

    def test_deterministic_for_a_seed(self):
        a = analyze.paired(varied_rows(), "control", "gl-compact", seed=3, resamples=500)
        b = analyze.paired(varied_rows(), "control", "gl-compact", seed=3, resamples=500)
        self.assertEqual(json.dumps(a, sort_keys=True), json.dumps(b, sort_keys=True))

    def test_interval_holds_the_mean(self):
        r = analyze.paired(varied_rows(), "control", "gl-compact", seed=1, resamples=2000)
        for m, v in r["overall"].items():
            self.assertLessEqual(v["ci95"][0], v["mean_diff"] + 1e-12, m)
            self.assertGreaterEqual(v["ci95"][1], v["mean_diff"] - 1e-12, m)

    def test_one_truncating_write_blocks_promotion(self):
        r = analyze.paired(varied_rows(), "control", "gl-compact", seed=1, resamples=500)
        self.assertEqual(r["truncating_writes"], {"control": 0, "gl-compact": 1})
        self.assertFalse(r["decision"]["promote"])


def rows_with_errors():
    rows = constant_rows()
    for r in rows:
        r.update({"errored": 0, "wall_s": 10, "read_bytes": 100, "graphlume_calls": 2 if r["arm"] == "gl-compact" else 0,
                  "blind_writes": 0, "interlock_fires": 0, "contamination": 0})
    for r in rows:
        if r["task"] == "t00" and r["arm"] == "gl-compact" and r["repeat"] < 2:
            r.update({"errored": 1, "success": 0, "cost_usd": 0.0, "total_tokens": 0, "turns": 0,
                      "residual_context_tokens": 0, "wall_s": 0, "read_bytes": 0})
    return rows


class Errored(unittest.TestCase):
    def test_errored_runs_count_as_failures_but_not_in_cost(self):
        r = analyze.paired(rows_with_errors(), "control", "gl-compact", seed=1, resamples=500)
        self.assertEqual(r["errored"], {"control": 0, "gl-compact": 2})
        # intention to treat: t00 success is 3/5 for the treatment, so the mean over 20 tasks is -0.4/20
        self.assertAlmostEqual(r["overall"]["success"]["mean_diff"], -0.4 / 20, places=9)
        # cost ignores the two zero-cost errored runs: the difference stays -0.10
        self.assertAlmostEqual(r["overall"]["cost_usd"]["mean_diff"], -0.10, places=9)
        self.assertAlmostEqual(r["overall"]["turns"]["mean_diff"], -2, places=9)

    def test_sensitivity_without_errored_runs(self):
        r = analyze.paired(rows_with_errors(), "control", "gl-compact", seed=1, resamples=500)
        self.assertAlmostEqual(r["sensitivity_without_errored"]["success"]["mean_diff"], 0, places=9)
        self.assertEqual(r["sensitivity_without_errored"]["runs_dropped"], 2)

    def test_task_with_every_run_errored_is_left_out_of_cost_only(self):
        rows = rows_with_errors()
        for x in rows:
            if x["task"] == "t01" and x["arm"] == "gl-compact":
                x.update({"errored": 1, "success": 0, "cost_usd": 0.0, "total_tokens": 0, "turns": 0,
                          "residual_context_tokens": 0})
        r = analyze.paired(rows, "control", "gl-compact", seed=1, resamples=200)
        self.assertAlmostEqual(r["overall"]["cost_usd"]["mean_diff"], -0.10, places=9)
        self.assertAlmostEqual(r["overall"]["success"]["mean_diff"], -(0.4 + 1.0) / 20, places=9)

    def test_descriptive_means_per_arm(self):
        r = analyze.paired(rows_with_errors(), "control", "gl-compact", seed=1, resamples=100)
        d = r["descriptive"]["gl-compact"]
        self.assertEqual((d["runs"], d["errored"]), (100, 2))
        self.assertAlmostEqual(d["graphlume_calls"], 2)
        self.assertAlmostEqual(d["wall_s"], 10)
        self.assertEqual(r["descriptive"]["control"]["errored"], 0)
        self.assertIn("sensitivity", analyze.markdown(r).lower())


if __name__ == "__main__":
    unittest.main()
