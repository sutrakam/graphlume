---
description: GraphLume indexes Rust; with rust-analyzer, callers and blast radius reach exact, each with file:line evidence and a confidence level.
---

# Rust code graph for AI coding agents

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
Rust reaches `exact` through `rust-analyzer scip`. A `rust-analyzer` already on
your PATH (for example from rustup) is used.

## Index a Rust repository

```bash
cd your-crate && graphlume init --all
graphlume indexers list          # which compiler indexers this repository can use
```

By default `rust-analyzer` runs without the repository's cargo build scripts
and procedural macros; `--allow-repo-build` permits them for one run.

## What reaches `exact`

- An edge `rust-analyzer` proved is `exact`; anything else is graded `high`,
  `medium` or `low`, and an ambiguous name is refused rather than guessed.

## Read more

- [Confidence levels](../confidence.md) and [measured accuracy](../accuracy.md)
- [Indexers in the CLI reference](../CLI.md)
