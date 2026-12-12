# GraphLume Claude Code plugin

Ships the GraphLume skills, an MCP server entry (`graphlume --project
${CLAUDE_PROJECT_DIR} serve`, the same command `graphlume agent` prints) and the
`graphlume-explorer` subagent. The plugin does not ship the `graphlume` binary:
install it and put it on `PATH` first.

## Install

Write the plugin built into the binary to `.graphlume/claude-plugin` and load
it:

```
graphlume setup --plugin
claude --plugin-dir .graphlume/claude-plugin
```

Files you edited are kept; `--force` replaces them. `graphlume agent --check`
warns when the installed copy is missing or older than the binary's.

Or install only the subagent into a project, which writes
`.claude/agents/graphlume-explorer.md`:

```
graphlume setup --subagent
```

Setup keeps a file that is already there, so your edits survive. You can
also copy `agents/graphlume-explorer.md` into `.claude/agents/` by hand. The
MCP server must be registered either way (`graphlume setup` does it).

## The graphlume-explorer subagent

It answers questions about callers, callees, definitions, tests and the impact
of a change through GraphLume, reads only the line ranges an answer names, and
replies with paths, line ranges and confidence tiers instead of file bodies, so
the main conversation stays small. When an answer's first line starts with
UNKNOWN, UNRELIABLE, UNVERIFIED, INCOMPLETE or AMBIGUOUS it reports that the
answer is not to be acted on.

## Tool limits

Its `tools` list is `Read` and the GraphLume MCP tool only: no Edit, Write or
Bash. The MCP tool appears under two names, `mcp__graphlume__graphlume` when the
server is registered by `setup` and `mcp__plugin_graphlume_graphlume__graphlume`
when it comes from this plugin; the subagent lists both.
