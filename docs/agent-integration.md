# Agent integration

GraphLume is a server. Wiring it up has two halves, and only one of them is the
MCP registration.

The other half is guidance. An agent with the tools connected but nothing
telling it *when* to reach for them will keep grepping, because a tool
description is only read once the agent has already decided to look at the tool
list. Nothing in a tool schema can say "before you edit a symbol, ask for its
blast radius first". That sentence has to live in project memory.

Both halves come out of one command:

```
graphlume agent
```

---

## 1. Register the MCP server

`graphlume install --rules` registers the server with every coding agent it finds
on this machine, in each agent's own format. The
[coding agents guide](guides/coding-agents.md) lists all of them, the file each
uses, and the agents that need a manual step or have no MCP.

### Claude Code, one line

```
claude mcp add graphlume -- graphlume --project /path/to/repo serve
```

`--project` is explicit on purpose. An MCP client starts the server from
whatever directory it happens to be in, and a server that quietly indexed the
wrong repository would be worse than one that failed to start.

`graphlume agent` prints this line with your project's real path substituted, so
you can paste it rather than editing it.

### Claude Code, as a plugin

The plugin is built into the `graphlume` binary. Write it into the project and
load it from there:

```
graphlume setup --plugin
claude --plugin-dir .graphlume/claude-plugin
```

`setup --plugin` writes to `.graphlume/claude-plugin`. It registers the same MCP
server *and* installs the guidance as skills, so one step delivers both halves.
Files you edited are kept; `--force` replaces them. `graphlume agent` prints the
`--plugin-dir` line with your project's real path, and `graphlume agent --check`
warns when the installed plugin is missing or older than the binary's.

The plugin's `.mcp.json` pins the project root with `${CLAUDE_PROJECT_DIR}`, which Claude
Code expands to the project you have open:

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "graphlume",
      "args": ["--project", "${CLAUDE_PROJECT_DIR}", "serve"]
    }
  }
}
```

The plugin does **not** ship the `graphlume` binary. Build or install it first
and make sure it is on `PATH`.

The plugin also ships `graphlume-explorer`, a read-only subagent (tools: `Read`
and the GraphLume tool) that answers callers, impact and test questions and
returns paths, line ranges and confidence tiers instead of file bodies. Without
the plugin, `graphlume setup --subagent` installs it into `.claude/agents/`; see
`packaging/claude-plugin/README.md`.

### Any other MCP client

GraphLume speaks MCP over stdio, and over Streamable HTTP with
`graphlume serve --http 127.0.0.1:7788` for clients that only take a URL (see the
[coding agents guide](guides/coding-agents.md#remote-mcp-over-http)). For a
stdio client, whatever config format it uses, these are the three facts it needs:

| | |
| --- | --- |
| transport | stdio |
| command | `graphlume` |
| args | `--project /path/to/repo serve` |

For a client that reads the common `mcpServers` JSON shape — including a
project-scope `.mcp.json` in the repository root:

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "graphlume",
      "args": ["--project", "/path/to/repo", "serve"]
    }
  }
}
```

`graphlume agent --json` emits the same spec as machine-readable JSON, if you
would rather generate the config than write it.

Working over SSH, in a dev container, in WSL or in a Codespace? The server runs
where the repository is; see the [remote development guide](guides/remote-development.md).

---

## 2. Give the agent the guidance

```
graphlume agent --guidance >> CLAUDE.md
```

That appends a short block, delimited by `<!-- graphlume:guidance -->` markers,
that tells the agent when to use each tool and how to read what comes back. It
is deliberately short: an agent skims project memory, and a page of prose is
ignored in exactly the same way as no prose at all.

`--guidance` prints the block and nothing else — no banner, no trailing advice —
because the output is meant to land in a file you keep.

If you would rather have it as its own file:

```
graphlume agent --write docs/graphlume-guidance.md
```

`--write` refuses to replace a file that already exists. Passing `--force`
allows it and says on stderr what it discarded. **No mode of this command
modifies your global configuration** — where the integration goes is your
decision, so the default is to print and let you place it.

### What the guidance actually says

Every rule is grounded in behaviour the server has, not in aspiration:

| Rule | Why it exists |
| --- | --- |
| Call `context` before editing | Its own description opens `Call this BEFORE EDITING`; `overview` is the one that says FIRST, for orientation. One call replaces a dozen exploratory ones. |
| Ask for a blast radius before editing | `impact` on the `standard` profile, `callers` otherwise. |
| `tests` before changing behaviour | It reports *which signal* found each test — a proven call edge outranks a filename match. |
| Treat anything below `exact` as a lead | `exact` means a compiler proved it. `high`/`medium`/`low` were inferred and may be wrong. |
| An empty result means unresolved, not absent | Relationship answers are a lower bound. An agent told "no callers" will happily delete a live method. |
| `COVERAGE TOO LOW` outranks the list under it | The server emits that literal string when under half of the repository's references are bound. |
| "No index has been built" is not a broken tool | It is a recoverable state with a one-command fix, and the server deliberately returns it as a success. |
| The index is a snapshot, not your working tree | Read files you just edited directly, or run `graphlume watch`. |

---

## 3. Check it landed

```
graphlume agent --check
```

It reports six things, reading only — it never creates what it finds missing:

- **index** — present, committed, non-empty
- **resolution** — how much of the call graph is actually bound
- **mcp tools** — which profile is active and what it exposes
- **mcp registration** — whether this repository's `.mcp.json` names `graphlume`
- **guidance** — whether `CLAUDE.md` or `AGENTS.md` carries the marker
- **plugin manifest** — whether `.graphlume/claude-plugin/.claude-plugin/plugin.json` is present and matches the version this binary ships

Nothing missing is reported as a failure, and the command exits zero unless the
index is genuinely unreadable. An un-integrated project is the normal starting
state, not a malfunction — the same judgement the MCP server makes about
`isError`. Add `--json` to consume it from a script.

Note that `--check` sees the **project scope** only. A registration you added
with `claude mcp add` at user or local scope lives outside the repository, so it
is invisible here; the check says "not visible from this repository" rather than
claiming you have not registered it.

---

## What to expect once it is wired up

### The tool surface is small on purpose

```
$ graphlume serve --list-tools
MCP profile "minimal" exposes 8 tool(s):
  overview
  search
  symbol
  definition
  explore
  references
  callers
  context
```

Every exposed schema is injected into the agent's context on *every* request, so
a wide tool surface spends the very context GraphLume exists to save — and a long
tool list measurably degrades tool selection. Eight is the default, and it is a
product decision rather than a limitation.

`impact` and `tests` need the `standard` profile. Set it in
`.graphlume.yml`:

```yaml
mcp:
  profile: standard
```

```
$ graphlume serve --list-tools
MCP profile "standard" exposes 19 tool(s):
  overview
  search
  symbol
  definition
  explore
  references
  callers
  rename
  endpoints
  tables
  config
  coverage
  outline
  diff
  context
  impact
  tests
  plan
  blindspots
```

The guidance block adds **no tools**. It is text in project memory, paid for
once, that teaches the agent an ordering over the tools already there.

### There must be an index

A server a person starts at a terminal, or with `--http`, refuses to start
without one. A server an agent launches over a pipe stays up and answers every
call with the commands to run, so the client does not report a crash; it never
indexes for you. Either way an empty index answers every question with
nothing:

```
graphlume init
graphlume index
graphlume resolve
```

`resolve` is the step people skip. `index` extracts references but cannot bind
them — that needs the complete symbol table, which does not exist until every
file is parsed. Until `resolve` runs, `callers` and `references`
return nothing, and *nothing is the answer most easily mistaken for a fact*.
`graphlume agent --check` calls this out as its own row for that reason.

### Answers carry their own caveats

GraphLume does not hand an agent a tidy list built on evidence it does not have.
A relationship answer on a poorly resolved index says so on its **first line**,
and again, with the counts, in the first note. This is `callers
name=stringify` on expressjs/express:

```
UNRELIABLE — only 33% of the JavaScript references that name something this index defines are bound. 2 caller(s) of stringify (lib/response.js:1026) are recorded.
note: COVERAGE TOO LOW — relationship lookup for JavaScript is unreliable here: 33% of the
1043 JavaScript references that name something this index defines are bound to a definition
(696 ambiguous; a further 10789 matched no definition here at all, out of 11832 JavaScript
references in total). [...] Do not present what follows as an answer to the question asked.
verdict: unreliable (high=2)
```

The first word is one of `UNKNOWN`, `UNRELIABLE`, `UNVERIFIED`, `INCOMPLETE` or
`AMBIGUOUS`, and the verdict is computed from the same judgement, so an answer
cannot say "do not use this" and "act on these" at once. Coverage is judged for
the language of the symbol asked about. The words and the verdict statuses are
listed in the [tools reference](reference/mcp-tools.md#reading-an-answer).

And a recoverable condition arrives as a **successful** call whose text says what
to do next, never as a tool error:

```
No index has been built for this project yet, so there is nothing to answer from.
Run 'graphlume index' in the project root, then ask again. This is not a tool
failure: GraphLume is working and the index is simply absent.
```

That distinction is load-bearing. A model that sees a tool fail early concludes
the toolset is broken and stops calling it for the rest of the session, so an
error is reserved for security refusals and genuine malfunction. The guidance
tells the agent to read these as instructions rather than as failures.

While the first index of a project is being built, the same mechanism answers
that the index is *still being built* (wait, and do not start a second one)
rather than "no index has been built". Once a run is committed, an answer taken
from it carries a note when a newer run is being built, because that answer may
not reflect recent edits.

---

## Keeping it current

The index describes the last committed run, not your working tree.

```
graphlume watch      # re-index on change
graphlume status     # revision, counts, resolution coverage
```

For files you edited moments ago, read them directly — the guidance says so, so
the agent will not report a stale definition as current.

With the Claude Code hook installed (`graphlume init --claude`), an edit gets a
short note when it may have broken callers. After an `Edit`, `Write` or
`MultiEdit` of an indexed file, `graphlume hook post-tool` parses that one file
and compares it with the version the index holds; a function whose parameters
changed, or that was removed or renamed, and that other files call at `high` or
`exact` confidence, is named with up to 10 of those call sites:

```
GraphLume: 2 callers of ChargeCard may now be broken (parameter count changed from 1 to 2): billing/refund.go:3, billing/settle.go:304
```

Nothing is added when nothing may be broken, and the hook never blocks or
changes the edit. The same hook leaves out of a shell command's output the lines
the agent was already shown, 20 or more in a row and unchanged, and says so in
their place; running the command again returns them. See [`hook post-tool`](CLI.md#hook-post-tool).

---

## The CLI is the same engine

Every MCP tool has a command-line counterpart, which is the fastest way to see
*why* an agent received what it received:

```
graphlume context "Add idempotency to payment callback processing"   # context, with exclusions
graphlume callers <symbol>                                           # callers
graphlume references <symbol>                                        # references
graphlume symbol <name>                                              # symbol
graphlume search <query>                                             # search
graphlume status                                                     # overview
```

`graphlume context --show-excluded` lists everything considered and left out with
the reason it was cut, which is the part an agent never shows you.
