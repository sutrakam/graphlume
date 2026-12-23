---
name: graphlume-debug
description: Trace a failure to its cause through the call graph. Uses the GraphLume MCP server.
---

# GraphLume debug

Trace a failure to its cause through the call graph.

## Stop conditions

Call the `graphlume` MCP tool with the actions below, in this order. Do not skip a step and do not reorder them.

If an answer's first line starts with UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS, stop. Do not act on it: read its notes, tell the user what the index could not see, and either narrow the question or ask. An empty result means nothing was found in the index, not that nothing exists. Act on exact and high confidence edges, verify medium ones, ignore low ones.

## Steps

1. `action='context'`
2. `action='search'`
3. `action='symbol'`
4. `action='callers'`
5. `action='traceback'`
6. `action='tests'`

Start with action='context' on the symptom, locate code with action='search' and action='symbol', follow action='callers', map a stack trace with action='traceback', then check action='tests'.
