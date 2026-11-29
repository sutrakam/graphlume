#!/usr/bin/env python3
"""Tests tty_yes.py against a stand-in for graphlume init.

    python3 -I scripts/compat/tty_yes_test.py
"""
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DRIVER = os.path.join(HERE, "tty_yes.py")

# Asks two questions the way GraphLume does (no newline after the [Y/n]),
# the second in colour, then reports what it was told and how it was run.
ASKER = r'''
import os, sys
sys.stdout.write("Looking for the languages\n")
sys.stdout.write("  ? Install scip-typescript 0.3.14? [Y/n] "); sys.stdout.flush()
a = sys.stdin.readline().strip()
sys.stdout.write("first answer: %s\n" % a)
sys.stdout.write("\x1b[1m  ? Install rust-analyzer with rustup now?\x1b[0m [y/N] "); sys.stdout.flush()
b = sys.stdin.readline().strip()
sys.stdout.write("second answer: %s\n" % b)
sys.stdout.write("isatty=%s NO_COLOR=%s GRAPHLUME_ENRICH=%s\n" % (
    sys.stdin.isatty(), os.environ.get("NO_COLOR"), os.environ.get("GRAPHLUME_ENRICH")))
sys.stderr.write("time=now level=WARN msg=careful\n")
sys.exit(3)
'''


def read(d, name):
    with open(os.path.join(d, name), encoding="utf-8") as f:
        return f.read()


class TTYYesTest(unittest.TestCase):
    def test_answers_every_question_and_records_the_run(self):
        with tempfile.TemporaryDirectory() as raw, tempfile.TemporaryDirectory() as scripts:
            asker = os.path.join(scripts, "asker.py")
            with open(asker, "w", encoding="utf-8") as f:
                f.write(ASKER)
            p = subprocess.run([sys.executable, "-I", DRIVER, raw, "--", sys.executable, "-I", asker], timeout=60)
            self.assertEqual(p.returncode, 3)
            out = read(raw, "init.out")
            self.assertIn("first answer: y", out)
            self.assertIn("second answer: y", out)
            self.assertIn("isatty=True NO_COLOR=1 GRAPHLUME_ENRICH=foreground", out)
            self.assertNotIn("\x1b", out)
            answers = read(raw, "answers.txt").splitlines()
            self.assertEqual(len(answers), 2, answers)
            self.assertIn("[Y/n]", answers[0])
            self.assertIn("[y/N]", answers[1])
            self.assertIn("level=WARN", read(raw, "init.err"))
            self.assertRegex(read(raw, "time.txt"), r"^\d+\s+maximum resident set size")

    def test_usage(self):
        p = subprocess.run([sys.executable, "-I", DRIVER], capture_output=True, text=True, timeout=60)
        self.assertEqual(p.returncode, 2)
        self.assertIn("tty_yes.py <raw-dir> -- <command>", p.stderr)


if __name__ == "__main__":
    unittest.main()
