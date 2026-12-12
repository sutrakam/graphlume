#!/usr/bin/env python3
"""Summarise one `claude -p --output-format stream-json --verbose` transcript.

"errored" is true when the transcript has no result event (the run crashed,
was killed, or wrote nothing): a harness failure, not an outcome. A run that
reaches the turn limit has a result event and is not errored.

Reads the JSON lines on stdin (or a path) and prints one JSON object: turns,
tokens split four ways, cost, Read calls and bytes, writes made without a full
Read of the file first (blind_writes), interlock denials, the final answer,
and the residual context (what the model saw on its last turn).

The stream format is Claude Code's; every field is read defensively, and a
missing one counts as 0 rather than failing the run.
"""
import json
import sys

INTERLOCK = "only through a Read narrowed to a range"


def _text(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "".join(c.get("text", "") for c in content if isinstance(c, dict))
    return ""


def summarize(lines):
    s = {
        "turns": 0, "input_tokens": 0, "cache_read_tokens": 0, "cache_creation_tokens": 0,
        "output_tokens": 0, "total_tokens": 0, "cost_usd": 0.0, "read_calls": 0, "read_bytes": 0,
        "blind_writes": 0, "interlock_fires": 0, "graphlume_calls": 0, "residual_context_tokens": 0,
        "is_error": True, "errored": True, "result": "", "model": "", "claude_code_version": "",
    }
    tool_uses = {}
    full_reads = set()
    for raw in lines:
        raw = raw.strip()
        if not raw:
            continue
        try:
            ev = json.loads(raw)
        except ValueError:
            continue
        t = ev.get("type")
        if t == "system" and ev.get("subtype") == "init":
            s["model"] = ev.get("model", "")
            s["claude_code_version"] = ev.get("claude_code_version", ev.get("version", ""))
        elif t == "assistant":
            msg = ev.get("message", {})
            u = msg.get("usage") or {}
            ctx = u.get("input_tokens", 0) + u.get("cache_read_input_tokens", 0) + u.get("cache_creation_input_tokens", 0)
            if ctx:
                s["residual_context_tokens"] = ctx
            for block in msg.get("content", []) or []:
                if not isinstance(block, dict) or block.get("type") != "tool_use":
                    continue
                name, inp = block.get("name", ""), block.get("input") or {}
                tool_uses[block.get("id")] = (name, inp)
                if name == "Read":
                    s["read_calls"] += 1
                    if not any(k in inp for k in ("offset", "limit", "pages")):
                        full_reads.add(inp.get("file_path"))
                elif name == "Write" and inp.get("file_path") not in full_reads:
                    s["blind_writes"] += 1
                elif name.startswith("mcp__graphlume__"):
                    s["graphlume_calls"] += 1
        elif t == "user":
            for block in (ev.get("message", {}).get("content") or []):
                if not isinstance(block, dict) or block.get("type") != "tool_result":
                    continue
                name, _ = tool_uses.get(block.get("tool_use_id"), ("", {}))
                text = _text(block.get("content"))
                if name == "Read" and not block.get("is_error"):
                    s["read_bytes"] += len(text.encode("utf-8"))
                if name == "Write" and INTERLOCK in text:
                    s["interlock_fires"] += 1
        elif t == "result":
            u = ev.get("usage") or {}
            s["turns"] = ev.get("num_turns", 0)
            s["cost_usd"] = float(ev.get("total_cost_usd", 0.0) or 0.0)
            s["input_tokens"] = u.get("input_tokens", 0)
            s["cache_read_tokens"] = u.get("cache_read_input_tokens", 0)
            s["cache_creation_tokens"] = u.get("cache_creation_input_tokens", 0)
            s["output_tokens"] = u.get("output_tokens", 0)
            s["is_error"] = bool(ev.get("is_error", False))
            s["errored"] = False
            s["result"] = ev.get("result", "") or ""
    s["total_tokens"] = s["input_tokens"] + s["cache_read_tokens"] + s["cache_creation_tokens"] + s["output_tokens"]
    return s


if __name__ == "__main__":
    src = open(sys.argv[1], encoding="utf-8") if len(sys.argv) > 1 else sys.stdin
    json.dump(summarize(src), sys.stdout)
    sys.stdout.write("\n")
