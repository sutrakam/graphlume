---
description: Set up GraphLume, a local code knowledge graph MCP server, in Claude Code: one command, hooks, guidance and a check that the agent uses it.
---

# GraphLume MCP server for Claude Code

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Claude Code it answers who calls a symbol, what a change breaks and which
tests cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Claude Code

```bash
graphlume install --client claude-code --rules
```

This writes the `graphlume` entry under `mcpServers` in `~/.claude.json` and
adds the guidance block to `CLAUDE.md` if the file exists. Restart Claude Code
so it reloads its MCP servers.

Claude Code is the agent GraphLume reads hooks from: `graphlume init --claude`
adds the pre-tool, post-tool and session hooks, and
[a prompt hook](../guides/coding-agents.md#grounding-prompts-with-a-hook-claude-code)
can ground each prompt in the graph.

## Check Claude Code is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Claude Code's own MCP documentation: [code.claude.com/docs/en/mcp](https://code.claude.com/docs/en/mcp)
