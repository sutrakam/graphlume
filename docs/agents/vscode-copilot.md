---
description: Set up GraphLume, a local code knowledge graph MCP server, for GitHub Copilot agent mode in VS Code: one command writes mcp.json.
---

# GraphLume MCP server for VS Code (Copilot agent mode)

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Copilot agent mode it answers who calls a symbol, what a change breaks and
which tests cover it, with `file:line` evidence and a confidence level on
every edge.

## Set up GraphLume in VS Code

```bash
graphlume install --client vs-code-copilot --rules
```

This writes the `graphlume` entry (key `servers`, `type: stdio`) to
`Code/User/mcp.json` in the VS Code user settings folder and adds the guidance
block to `.github/copilot-instructions.md` if the file exists. Reload VS Code
so it picks up the server. The [GraphLume extension](../guides/editor-extension.md)
adds callers, impact and tests for the symbol under the cursor.

## Check Copilot is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- VS Code's own MCP documentation: [code.visualstudio.com/docs/agents/reference/mcp-configuration](https://code.visualstudio.com/docs/agents/reference/mcp-configuration)
