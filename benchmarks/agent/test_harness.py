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
