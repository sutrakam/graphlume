---
name: graphlume-refactor
description: Rename or move code with every caller accounted for. Uses the GraphLume MCP server.
---

# GraphLume refactor

Rename or move code with every caller accounted for.

## Stop conditions

Call the `graphlume` MCP tool with the actions below, in this order. Do not skip a step and do not reorder them.

If an answer's first line starts with UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS, stop. Do not act on it: read its notes, tell the user what the index could not see, and either narrow the question or ask. An empty result means nothing was found in the index, not that nothing exists. Act on exact and high confidence edges, verify medium ones, ignore low ones.

## Steps

1. `action='symbol'`
2. `action='references'`
3. `action='impact'`
4. `action='plan'`
5. `action='rename'`
6. `action='tests'`

Resolve the target with action='symbol', list action='references' and action='impact', draft the change with action='plan', apply a rename with action='rename', then run the tests action='tests' names.
