---
name: graphlume-explore
description: Understand an unfamiliar area of the codebase before changing it. Uses the GraphLume MCP server.
---

# GraphLume explore

Understand an unfamiliar area of the codebase before changing it.

## Stop conditions

Call the `graphlume` MCP tool with the actions below, in this order. Do not skip a step and do not reorder them.

If an answer's first line starts with UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS, stop. Do not act on it: read its notes, tell the user what the index could not see, and either narrow the question or ask. An empty result means nothing was found in the index, not that nothing exists. Act on exact and high confidence edges, verify medium ones, ignore low ones.

## Steps

1. `action='context'`
2. `action='search'`
3. `action='symbol'`
4. `action='callers'`
5. `action='callees'`

Start with action='context' for the task, then action='search' for the names it mentions, action='symbol' for the definition you need, and action='callers' / action='callees' to see how it is used.
