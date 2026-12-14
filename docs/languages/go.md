---
description: GraphLume indexes Go with its built-in Go type checker, so callers, implementations and blast radius reach exact, with file:line evidence.
---

# Go call graph and code knowledge graph for AI coding agents

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
For Go, the Go type checker built into GraphLume proves each edge it can, so
callers, references and implementations reach `exact` with nothing extra to
install.

## Index a Go repository

```bash
cd your-module && graphlume init --all
graphlume impact --base main     # what the current branch's changes can break
```

## What reaches `exact`

- An edge the type checker resolved is `exact`; anything else is graded
  `high`, `medium` or `low`, and an ambiguous name is refused rather than guessed.
- Go is one of the two languages GraphLume edits: `rename`, and `move` for Go.

## Read more

- [Confidence levels](../confidence.md) and [measured accuracy](../accuracy.md)
- [Every language and its tier](../USER_GUIDE.md): `graphlume languages` prints them
