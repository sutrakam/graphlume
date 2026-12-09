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


STUB = """#!/bin/sh
# Stands in for the graphlume binary: init makes the index, index grows it.
case "$1" in
  version) echo "graphlume stub" ;;
  init) mkdir -p .graphlume && : > .graphlume/index.db ;;
  index) head -c 2048 /dev/zero >> .graphlume/index.db; echo "Duration: 12ms" ;;
  *) exit 3 ;;
esac
"""


class MultirepoTest(unittest.TestCase):
    SCRIPT = os.path.join(os.path.dirname(HERE), "scripts", "bench", "multirepo.sh")

    def git_repo(self, root, name):
        repo = os.path.join(root, name)
        os.makedirs(repo)
        open(os.path.join(repo, "main.go"), "w").write("package main\n\nfunc main() {}\n")
        git = ["git", "-c", "user.name=t", "-c", "user.email=t@t"]
        subprocess.run(git + ["init", "-q"], cwd=repo, check=True)
        subprocess.run(git + ["add", "."], cwd=repo, check=True)
        subprocess.run(git + ["commit", "-qm", "init"], cwd=repo, check=True)
        return repo

    def test_table_and_json_from_a_repo_list(self):
        d = tempfile.mkdtemp()
        stub = os.path.join(d, "gl")
        open(stub, "w").write(STUB)
        os.chmod(stub, 0o755)
        a, b = self.git_repo(d, "ra"), self.git_repo(d, "rb")
        lst = os.path.join(d, "repos.txt")
        open(lst, "w").write("# comment\n%s\n\n%s main.go\n" % (a, b))
        out = os.path.join(d, "out")
        p = subprocess.run(["bash", self.SCRIPT, "--bin", stub, "--edits", "4", "--out", out, lst],
                           capture_output=True, text=True)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertIn("update_p50_ms", p.stdout)
        self.assertIn("ra", p.stdout)
        files = os.listdir(out)
        self.assertEqual(len(files), 1)
        self.assertRegex(files[0], r"^bench-\d{4}-\d{2}-\d{2}\.json$")
        doc = json.load(open(os.path.join(out, files[0])))
        self.assertEqual(doc["edits"], 4)
        self.assertEqual([r["repo"] for r in doc["repos"]], ["ra", "rb"])
        for r in doc["repos"]:
            for k in ("full_index_s", "full_index_rss_mb", "update_p50_ms", "update_p95_ms", "index_db_mb"):
                self.assertIn(k, r)
            self.assertLessEqual(r["update_p50_ms"], r["update_p95_ms"])
            self.assertNotIn(d, json.dumps(r))  # no local paths in a committed result
        # The listed repositories themselves are never edited or indexed.
        self.assertFalse(os.path.exists(os.path.join(a, ".graphlume")))
        self.assertEqual(open(os.path.join(a, "main.go")).read(), "package main\n\nfunc main() {}\n")

    def test_missing_list_is_a_usage_error(self):
        p = subprocess.run(["bash", self.SCRIPT], capture_output=True, text=True)
        self.assertEqual(p.returncode, 2)


if __name__ == "__main__":
    unittest.main()
