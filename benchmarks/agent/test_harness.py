"""Harness tests: python3 -m unittest discover -s benchmarks/agent -p 'test_*.py'"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import parse_stream  # noqa: E402


class ParseStream(unittest.TestCase):
    def test_stub_transcript(self):
        env = dict(os.environ, STUB_ANSWER="cmd.go:Execute")
        out = subprocess.run([os.path.join(HERE, "stub-claude.sh"), "-p", "q"], env=env, check=True,
                             capture_output=True, text=True).stdout
        s = parse_stream.summarize(out.splitlines())
        self.assertEqual((s["turns"], s["total_tokens"], s["read_calls"], s["read_bytes"]), (3, 490, 2, 20))
        self.assertEqual((s["blind_writes"], s["interlock_fires"], s["residual_context_tokens"]), (1, 1, 320))
        self.assertEqual(s["result"], "cmd.go:Execute")
        self.assertFalse(s["is_error"])
        self.assertAlmostEqual(s["cost_usd"], 0.0123)


    def test_empty_transcript_is_errored_and_a_result_event_is_not(self):
        self.assertTrue(parse_stream.summarize([])["errored"])
        self.assertTrue(parse_stream.summarize(['{"type":"system","subtype":"init"}'])["errored"])
        ok = parse_stream.summarize(['{"type":"result","is_error":true,"num_turns":40,"subtype":"error_max_turns"}'])
        self.assertFalse(ok["errored"])  # hitting the turn limit is a real failure, not a harness failure
        self.assertTrue(ok["is_error"])


class Score(unittest.TestCase):
    def row(self, summary, exit_code=None):
        d = tempfile.mkdtemp()
        subprocess.run(["git", "init", "-q", d], check=True)
        task = os.path.join(d, "t.json")
        json.dump({"id": "x", "category": "control", "kind": "read", "sha": "0" * 40,
                   "truth": {"expect_all": ["a"]}}, open(task, "w"))
        sm = os.path.join(d, "s.json")
        json.dump(summary, open(sm, "w"))
        args = [sys.executable, os.path.join(HERE, "score.py"), task, d, sm, "control", "0"]
        if exit_code is not None:
            args.append(str(exit_code))
        return json.loads(subprocess.run(args, capture_output=True, text=True, check=True).stdout)

    def test_errored_column(self):
        good = {"is_error": False, "result": "a", "errored": False, "cost_usd": 1.0}
        r = self.row(good)
        self.assertEqual((r["success"], r["errored"]), (1, 0))
        r = self.row(dict(good, errored=True, is_error=True, cost_usd=0.0))
        self.assertEqual((r["success"], r["errored"]), (0, 1))
        r = self.row(good, exit_code=2)  # non-zero exit with a result event: still scored
        self.assertEqual((r["errored"], r["exit_code"]), (0, 2))
        r = self.row(dict(good, errored=False), exit_code=137)
        self.assertEqual(r["errored"], 0)


class Timeout(unittest.TestCase):
    def test_with_timeout_kills_the_group_and_passes_status(self):
        w = os.path.join(HERE, "with-timeout.py")
        self.assertEqual(subprocess.run([sys.executable, w, "5", "bash", "-c", "exit 3"]).returncode, 3)
        import time
        t = time.time()
        self.assertEqual(subprocess.run([sys.executable, w, "1", "bash", "-c", "sleep 30 & sleep 30"]).returncode, 124)
        self.assertLess(time.time() - t, 15)

    def test_run_sh_records_a_timed_out_run_as_errored(self):
        d = tempfile.mkdtemp()
        repo = os.path.join(d, "src")
        git = ["git", "-c", "user.name=t", "-c", "user.email=t@t"]
        subprocess.run(git + ["init", "-q", repo], check=True)
        open(os.path.join(repo, "a.go"), "w").write("package a\n")
        subprocess.run(git + ["-C", repo, "add", "."], check=True)
        subprocess.run(git + ["-C", repo, "commit", "-q", "-m", "x"], check=True)
        sha = subprocess.run(["git", "-C", repo, "rev-parse", "HEAD"], capture_output=True, text=True, check=True).stdout.strip()
        tasks = os.path.join(d, "tasks")
        os.mkdir(tasks)
        json.dump({"id": "t-01", "category": "control", "kind": "read", "repo": repo, "sha": sha, "prompt": "q",
                   "truth": {"expect_all": ["ok"]}}, open(os.path.join(tasks, "t.json"), "w"))
        rows = {}
        for sleep, timeout in (("30", "2"), ("0", "30")):
            out = os.path.join(d, "out" + sleep)
            subprocess.run([os.path.join(HERE, "run.sh"), "--tasks", tasks, "--arms", "control", "--repeats", "1",
                            "--out", out, "--timeout", timeout, "--claude", os.path.join(HERE, "stub-claude.sh")],
                           check=True, capture_output=True, text=True,
                           env=dict(os.environ, GRAPHLUME_BENCH_CONTAINER="1", STUB_ANSWER="ok", STUB_SLEEP=sleep))
            rows[sleep] = json.loads(open(os.path.join(out, "results.jsonl")).read())
        slow, fast = rows["30"], rows["0"]
        self.assertEqual((slow["exit_code"], slow["errored"], slow["success"]), (124, 1, 0))
        self.assertEqual((fast["exit_code"], fast["errored"], fast["success"]), (0, 0, 1))


class BlockCLI(unittest.TestCase):
    def run_hook(self, command, root):
        ev = json.dumps({"tool_name": "Bash", "tool_input": {"command": command}, "cwd": root})
        return subprocess.run([sys.executable, os.path.join(HERE, "block-cli.py")], input=ev, capture_output=True,
                              text=True, env=dict(os.environ, CLAUDE_PROJECT_DIR=root), check=True).stdout

    def test_blocks_and_counts_the_cli_only(self):
        root = tempfile.mkdtemp()
        for cmd in ("graphlume callers X", "cd a && graphlume --json search y", "/usr/local/bin/graphlume status"):
            self.assertIn('"deny"', self.run_hook(cmd, root), cmd)
        for cmd in ("ls", "grep -rn graphlumeX .", "echo graphlume-bench"):
            self.assertEqual(self.run_hook(cmd, root), "", cmd)
        with open(os.path.join(root, ".bench-contamination"), encoding="utf-8") as f:
            self.assertEqual(len(f.readlines()), 3)


class Settings(unittest.TestCase):
    def test_every_arm_blocks_the_cli_and_hook_b_has_the_recorder(self):
        for name in sorted(os.listdir(os.path.join(HERE, "arms"))):
            out = tempfile.mkdtemp()
            sp, mp = subprocess.run([sys.executable, os.path.join(HERE, "settings.py"), os.path.join(HERE, "arms", name),
                                     HERE, "/w", out], capture_output=True, text=True, check=True).stdout.split()
            s, m = json.load(open(sp)), json.load(open(mp))
            self.assertIn("block-cli.py", s["hooks"]["PreToolUse"][0]["hooks"][0]["command"], name)
            self.assertEqual(name == "control.json", m["mcpServers"] == {}, name)
            if name == "hook-B.json":
                self.assertEqual(s["hooks"]["PostToolUse"][0]["matcher"], "^(Read|Edit|Write|MultiEdit|mcp__graphlume__.*)$")


if __name__ == "__main__":
    unittest.main()
