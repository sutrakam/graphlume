---
description: Set up GraphLume, a local code knowledge graph MCP server, in Zed: one command adds it under context_servers, then check that Zed uses it.
---

# GraphLume MCP server for Zed

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Zed it answers who calls a symbol, what a change breaks and which tests
cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Zed

```bash
graphlume install --client zed --rules --agents-md
```

This adds the `graphlume` entry under `context_servers` in
`~/.config/zed/settings.json` (macOS and Linux) and writes the guidance block
to `AGENTS.md`, which Zed reads. Zed reloads its settings when the file
changes.

## Check Zed is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Zed's own MCP documentation: [zed.dev/docs/ai/mcp](https://zed.dev/docs/ai/mcp)
