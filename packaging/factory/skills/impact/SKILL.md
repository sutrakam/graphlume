---
name: graphlume-impact
description: Find what a change to a symbol would affect before editing it. Uses the GraphLume MCP server.
---

# GraphLume impact

Find what a change to a symbol would affect before editing it.

## Stop conditions

Call the `graphlume` MCP tool with the actions below, in this order. Do not skip a step and do not reorder them.

If an answer's first line starts with UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS, stop. Do not act on it: read its notes, tell the user what the index could not see, and either narrow the question or ask. An empty result means nothing was found in the index, not that nothing exists. Act on exact and high confidence edges, verify medium ones, ignore low ones.

## Steps

1. `action='symbol'`
2. `action='impact'`
3. `action='tests'`

Resolve the target with action='symbol', then run action='impact' on it, then action='tests' to list the tests that cover it.
