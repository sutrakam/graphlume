---
description: Set up GraphLume, a local code knowledge graph MCP server, in Windsurf: one command writes mcp_config.json, then check that it is used.
---

# GraphLume MCP server for Windsurf

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Windsurf it answers who calls a symbol, what a change breaks and which tests
cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Windsurf

```bash
graphlume install --client windsurf --rules
```

This writes the `graphlume` entry under `mcpServers` in
`~/.codeium/windsurf/mcp_config.json` (and in
`~/.codeium/windsurf-next/mcp_config.json` for Windsurf Next) and adds the
guidance block to `.windsurfrules` if the file exists. Restart Windsurf so it
reloads its MCP servers. Windsurf has hooks that GraphLume does not read yet.

## Check Windsurf is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Windsurf's own MCP documentation: [docs.devin.ai/windsurf/plugins/cascade/mcp](https://docs.devin.ai/windsurf/plugins/cascade/mcp.md)
