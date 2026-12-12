#!/usr/bin/env python3
"""PreToolUse hook on Bash, in EVERY arm: deny any command that runs the
graphlume CLI, so the control arm cannot reach GraphLume through the shell
(another code-graph tool's published runs found 26 of 28 control runs did without this).
Each block is counted in $CLAUDE_PROJECT_DIR/.bench-contamination."""
import json
import os
import re
import sys

try:
    ev = json.load(sys.stdin)
except ValueError:
    sys.exit(0)
cmd = (ev.get("tool_input") or {}).get("command", "")
if re.search(r"(^|[\s/;&|(`])graphlume(\s|$)", cmd):
    root = os.environ.get("CLAUDE_PROJECT_DIR") or ev.get("cwd") or "."
    with open(os.path.join(root, ".bench-contamination"), "a", encoding="utf-8") as f:
        f.write("1\n")
    json.dump({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny",
                                      "permissionDecisionReason": "The graphlume CLI is not available in this benchmark."}}, sys.stdout)
