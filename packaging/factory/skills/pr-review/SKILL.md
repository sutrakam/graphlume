---
name: graphlume-pr-review
description: Review a change set for blast radius and missing tests. Uses the GraphLume MCP server.
---

# GraphLume pr-review

Review a change set for blast radius and missing tests.

## Stop conditions

Call the `graphlume` MCP tool with the actions below, in this order. Do not skip a step and do not reorder them.

If an answer's first line starts with UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS, stop. Do not act on it: read its notes, tell the user what the index could not see, and either narrow the question or ask. An empty result means nothing was found in the index, not that nothing exists. Act on exact and high confidence edges, verify medium ones, ignore low ones.

## Steps

1. `action='changes'`
2. `action='diff'`
3. `action='impact'`
4. `action='tests'`

List the changed symbols with action='changes', read action='diff', run action='impact' on each changed symbol, and action='tests' for coverage.
