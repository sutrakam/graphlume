---
description: Set up GraphLume, a local code knowledge graph MCP server, in Cursor: one command writes ~/.cursor/mcp.json, then check that Cursor uses it.
---

# GraphLume MCP server for Cursor

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Cursor it answers who calls a symbol, what a change breaks and which tests
cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Cursor

```bash
graphlume install --client cursor --rules
```

This writes the `graphlume` entry under `mcpServers` in `~/.cursor/mcp.json`
and adds the guidance block to `.cursorrules` if the file exists; add
`--agents-md` to write it to `AGENTS.md`, which Cursor also reads. Restart
Cursor so it reloads its MCP servers. Cursor has hooks that GraphLume does not
read yet.

## Check Cursor is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Cursor's own MCP documentation: [cursor.com/docs/context/mcp](https://cursor.com/docs/context/mcp)
