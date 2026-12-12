#!/usr/bin/env python3
"""settings.py ARM.json BENCH_DIR WORKDIR OUTDIR: write the run's Claude Code
settings (hooks) and MCP config for one arm; print their two paths."""
import json
import os
import sys

arm = json.load(open(sys.argv[1], encoding="utf-8"))
bench, work, out = sys.argv[2], sys.argv[3], sys.argv[4]
pre = [{"matcher": "Bash", "hooks": [{"type": "command", "command": f"python3 {bench}/block-cli.py", "timeout": 5}]}]
post = []
hooks = arm.get("hooks", "none")
if hooks in ("A", "A+", "B"):
    pre.append({"matcher": "Bash|Read|Grep|Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]})
if hooks in ("A+", "B"):
    post.append({"matcher": "^(Read|Edit|Write|MultiEdit|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]})
settings = {"hooks": {"PreToolUse": pre}}
if post:
    settings["hooks"]["PostToolUse"] = post
servers = {}
if arm.get("profile"):
    env = {"GRAPHLUME_MCP_ALWAYS_LOAD": "1"} if arm.get("always_load") else {}
    servers["graphlume"] = {"command": "graphlume", "args": ["--project", work, "serve", "--profile", arm["profile"]], "env": env}
sp, mp = os.path.join(out, "settings.json"), os.path.join(out, "mcp.json")
json.dump(settings, open(sp, "w", encoding="utf-8"), indent=2)
json.dump({"mcpServers": servers}, open(mp, "w", encoding="utf-8"), indent=2)
print(sp, mp)
