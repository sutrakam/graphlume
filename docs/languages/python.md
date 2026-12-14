---
description: GraphLume indexes Python; with scip-python installed, callers and blast radius reach exact, each with file:line evidence and a confidence level.
---

# Python code graph for AI coding agents

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
Python reaches `exact` through `scip-python`; without it, Python edges are
graded heuristics that read each receiver's class from the source.

## Index a Python repository

```bash
cd your-project && graphlume init --all
graphlume indexers list          # which compiler indexers this repository can use
graphlume indexers install       # the pinned, checksum-verified indexers, asking before each download
```

`graphlume init` offers `scip-python` when Node.js is present.

## What reaches `exact`

- An edge `scip-python` proved is `exact`; anything else is graded `high`,
  `medium` or `low`, and an ambiguous name is refused rather than guessed.

## Read more

- [Confidence levels](../confidence.md) and [measured accuracy](../accuracy.md)
- [Indexers in the CLI reference](../CLI.md)
