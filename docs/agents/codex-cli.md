---
description: Set up GraphLume, a local code knowledge graph MCP server, in Codex CLI: one command writes ~/.codex/config.toml, then check that Codex uses it.
---

# GraphLume MCP server for Codex CLI

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Codex CLI it answers who calls a symbol, what a change breaks and which
tests cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Codex CLI

```bash
graphlume install --client codex-cli --rules --agents-md
```

This writes a `[mcp_servers.graphlume]` table to `~/.codex/config.toml`
(the directory follows `CODEX_HOME`) and the guidance block to `AGENTS.md`,
which Codex reads. Restart Codex so it reloads its MCP servers.

## Check Codex CLI is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Codex's own MCP documentation: [learn.chatgpt.com/docs/extend/mcp](https://learn.chatgpt.com/docs/extend/mcp?surface=cli)
