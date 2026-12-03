import json
import os
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import anonymise  # noqa: E402
import measure  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))


class MeasureTest(unittest.TestCase):
    def test_row_shape_and_exit(self):
        row = measure.measure("r", "index", [sys.executable, "-c", "pass"])
        self.assertEqual(row["exit"], 0)
        self.assertEqual(sorted(row), ["exit", "max_rss_mb", "repo", "step", "wall_s"])
        self.assertGreater(row["max_rss_mb"], 0)
        self.assertEqual(measure.measure("r", "x", [sys.executable, "-c", "raise SystemExit(3)"])["exit"], 3)

    def test_cli_prints_json(self):
        out = subprocess.run([sys.executable, os.path.join(HERE, "measure.py"), "r", "s", "--", sys.executable, "-c", "pass"],
                             capture_output=True, text=True, check=True).stdout
        self.assertEqual(json.loads(out)["step"], "s")


class AnonymiseTest(unittest.TestCase):
    def test_own_arms_kept_competitors_relabelled(self):
        rows = [{"arm": "control"}, {"arm": "gl-compact"}, {"arm": "hook-B"}, {"arm": "vendorx"}]
        got = [r["arm"] for r in anonymise.anonymise(rows, {"vendorx": "tool-A"})]
        self.assertEqual(got, ["control", "gl-compact", "hook-B", "tool-A"])

    def test_unlabelled_competitor_is_an_error(self):
        with self.assertRaises(ValueError):
            anonymise.anonymise([{"arm": "vendorx"}], {})

    def test_cli_refuses_a_real_name_as_label(self):
        d = tempfile.mkdtemp()
        res, m = os.path.join(d, "r.jsonl"), os.path.join(d, "m.json")
        open(res, "w").write('{"arm": "vendorx"}\n')
        open(m, "w").write('{"vendorx": "vendorx"}')
        p = subprocess.run([sys.executable, os.path.join(HERE, "anonymise.py"), res, "--map", m], capture_output=True, text=True)
        self.assertEqual(p.returncode, 2)


if __name__ == "__main__":
    unittest.main()
