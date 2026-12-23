---
description: Set up GraphLume, a local code knowledge graph MCP server, in Gemini CLI: one command writes ~/.gemini/settings.json, then check that it is used.
---

# GraphLume MCP server for Gemini CLI

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Gemini CLI it answers who calls a symbol, what a change breaks and which
tests cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Gemini CLI

```bash
graphlume install --client gemini-cli --rules
```

This writes the `graphlume` entry under `mcpServers` in
`~/.gemini/settings.json` and adds the guidance block to `GEMINI.md` if the
file exists. Restart Gemini CLI so it reloads its MCP servers. Gemini CLI has
hooks that GraphLume does not read yet.

## Check Gemini CLI is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Gemini CLI's own MCP documentation: [geminicli.com/docs/tools/mcp-server](https://geminicli.com/docs/tools/mcp-server/)
