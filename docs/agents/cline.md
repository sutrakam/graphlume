---
description: Set up GraphLume, a local code knowledge graph MCP server, in Cline: one command for Cline CLI, a settings entry for the VS Code extension.
---

# GraphLume MCP server for Cline

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
In Cline it answers who calls a symbol, what a change breaks and which tests
cover it, with `file:line` evidence and a confidence level on every edge.

## Set up GraphLume in Cline CLI

```bash
graphlume install --client cline-cli --rules
```

This writes the `graphlume` entry under `mcpServers` in
`~/.cline/data/settings/cline_mcp_settings.json` and adds the guidance block
to `.clinerules` if the file exists.

## Set up GraphLume in the Cline VS Code extension

The extension keeps its servers in its own settings: open MCP Servers, then
Configure, and add this entry under `mcpServers` (`graphlume install --list`
prints it with your project path filled in):

```json
{
  "mcpServers": {
    "graphlume": { "command": "graphlume", "args": ["--project", "/absolute/path/to/repo", "serve"] }
  }
}
```

## Check Cline is using GraphLume

--8<-- "guides/coding-agents.md:check-agent"

## The guidance block

--8<-- "guides/coding-agents.md:guidance-files"

## More

- [Every supported agent](../guides/coding-agents.md) and [agent integration](../agent-integration.md)
- [The MCP tools](../reference/mcp-tools.md) and their profiles
- Cline's own MCP documentation: [docs.cline.bot/mcp/configuring-mcp-servers](https://docs.cline.bot/mcp/configuring-mcp-servers)
