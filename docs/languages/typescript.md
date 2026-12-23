---
description: GraphLume indexes TypeScript and JavaScript; with scip-typescript installed, callers and blast radius reach exact, with file:line evidence.
---

# TypeScript and JavaScript code graph for AI coding agents

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
TypeScript, JavaScript, TSX, JSX, Vue and Svelte reach `exact` through
`scip-typescript`; without it their edges are graded heuristics.

## Index a TypeScript repository

```bash
cd your-project && graphlume init --all
graphlume indexers list          # which compiler indexers this repository can use
graphlume indexers install       # the pinned, checksum-verified indexers, asking before each download
```

`graphlume init` offers `scip-typescript` when Node.js is present.

## What reaches `exact`

- An edge `scip-typescript` proved is `exact`; anything else is graded `high`,
  `medium` or `low`, and an ambiguous name is refused rather than guessed.

## Read more

- [Confidence levels](../confidence.md) and [measured accuracy](../accuracy.md)
- [Indexers in the CLI reference](../CLI.md)
