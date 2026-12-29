# GraphLume user guide

This guide takes you from installing GraphLume to using every command in day-to-day work. Follow it in order the first time; after that, use the cheat sheet and jump to the task you need.

Every example here was run against the same sample repository, a small payments platform with Go services, a TypeScript web app, SQL migrations and Kafka events. Long outputs are trimmed, and trims are marked with `…`.

> [!TIP]
> Each command also explains itself: run `graphlume <command> --help` for every flag.

## Contents

- [Cheat sheet](#cheat-sheet)
- [1. Install](#1-install)
- [2. Set up a project](#2-set-up-a-project)
- [3. Connect your coding agent](#3-connect-your-coding-agent)
- [4. Keep the index current](#4-keep-the-index-current)
- [5. Read an answer](#5-read-an-answer)
- [6. Understand the code](#6-understand-the-code)
- [7. Change it safely](#7-change-it-safely)
- [8. Check the repository's health](#8-check-the-repositorys-health)
- [9. Give an agent less to read](#9-give-an-agent-less-to-read)
- [10. Configure a project](#10-configure-a-project)
- [11. The web portal](#11-the-web-portal)
- [12. Share one index with a team](#12-share-one-index-with-a-team)
- [13. Gate pull requests in CI](#13-gate-pull-requests-in-ci)
- [14. Scripting: JSON, global flags and exit codes](#14-scripting-json-global-flags-and-exit-codes)
- [15. Troubleshooting](#15-troubleshooting)
- [16. Remove GraphLume](#16-remove-graphlume)
- [17. Indexing in detail](#17-indexing-in-detail)
- [18. Compiler-proven edges and accuracy](#18-compiler-proven-edges-and-accuracy)
- [19. SQL analysis limits](#19-sql-analysis-limits)
- [20. Configuration and dependency reports](#20-configuration-and-dependency-reports)
- [21. Deployment manifests](#21-deployment-manifests)
- [22. Architecture governance](#22-architecture-governance)
- [23. Runtime correlation](#23-runtime-correlation)
- [24. Documentation, export and the benchmark](#24-documentation-export-and-the-benchmark)
- [25. Configuration reference](#25-configuration-reference)
- [26. Worked paths](#26-worked-paths)
- [Further reading](#further-reading)

---

## Cheat sheet

| I want to… | Run |
|---|---|
| Set up a repository and connect my agents | `graphlume init --all` |
| Check that the index is healthy | `graphlume status` · `graphlume doctor` |
| Check that my agent is wired up | `graphlume agent --check` |
| Read one function, its callers and callees | `graphlume explore <name>` |
| Find code by what it does, not what it is called | `graphlume semantic enable` (opt-in), then the MCP `search` tool (hybrid by default once it is on) |
| Find who calls something | `graphlume callers <name>` |
| See how A reaches B | `graphlume path <from> <to>` |
| Get a reading order for a new codebase | `graphlume tour` |
| Find the tests to run for a change | `graphlume tests <name>` |
| Plan a change before making it | `graphlume plan-change <name>` |
| See what a branch puts at risk | `graphlume impact --base main` |
| Rename safely (dry run first) | `graphlume rename <old> <new>` |
| Find who to ask about some code | `graphlume owners <name>` |
| List routes, tables, events and config keys | `graphlume api` · `db` · `events` · `config` |
| Find unused code and risky files | `graphlume dead-code` · `hotspots` · `blindspots` |
| Give an agent exactly the context for a task | `graphlume context "<task>"` |
| Browse it all in a browser | `graphlume ui` |
| Remove it from this project | `graphlume clean --dry-run`, then `graphlume clean` |

Where a name is ambiguous, add `--path <part of the file path>`. Add `--json` to any command for machine-readable output.

---

## 1. Install

**Requirements:** macOS (Intel or Apple silicon), Linux (x86-64 or ARM64) or Windows (x86-64). Git, for the answers that read history. Go 1.26 or later only if you install with `go install`.

GraphLume is one self-contained binary. It needs no database server, no service and no account, and it makes no network calls while it indexes or answers.

### macOS and Linux

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
```

The script downloads the release for your platform, checks it against the published checksums and installs it in `~/.local/bin`. To choose the directory or pin a version:

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh -s -- --dir /usr/local/bin --version v1.1.0
```

### Windows (PowerShell)

```powershell
irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1 | iex
```

### With Homebrew

```bash
brew install sutrakam/tap/graphlume      # macOS and Linux
```

[Installation](getting-started/installation.md#2-homebrew) says when each channel has a new release.

### With the Go toolchain

```bash
go install github.com/sutrakam/graphlume/cmd/graphlume@latest
```

### In a container

```bash
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume init --index
```

The image holds the binary and nothing else. For Go code that means no Go standard library to type-check against, so fewer relationships are compiler-proven than with a native install.

### Check the installation

```bash
graphlume version
graphlume doctor
```

`doctor` checks the runtime, the bundled SQLite and its full-text search, and the config files it found. Every line should read `ok`.

To update, run the same install command again. To verify a release's signature and provenance by hand, see [Verifying a release](operations/verifying-a-release.md). For offline and pinned installs, see the [installation guide](getting-started/installation.md).

---

## 2. Set up a project

### The one-command setup

```bash
cd your-project
graphlume init --all
```

`init --all` does seven things, and asks before anything that downloads or runs code:

1. Creates the index at `.graphlume/index.db`.
2. Offers the compiler indexers your languages can use, saying what each download is and where it comes from. When two or more are pinned indexers GraphLume installs itself (and Node.js or Go module downloads for them), they are shown as one short table and asked as one question; a toolchain, a container or a run of the repository's own build is still asked on its own. Nothing is installed without a yes.
3. Turns on [semantic search](#semantic-search-opt-in) by default in release builds (which carry the model inside the binary); other builds need `--model-dir` or `GRAPHLUME_MODEL_MIRROR`, and nothing is downloaded by default (`--no-semantic` leaves it off).
4. Indexes the repository and binds each reference to its definition.
5. Installs GraphLume's git hooks (`post-commit`, `post-merge`, `post-checkout`, `post-rewrite`) so the index stays current in the background (`--no-hooks` skips this).
6. Registers the MCP server with every coding agent it detects.
7. Adds a short guidance block to the agent instruction files you already have (`CLAUDE.md`, `.cursorrules`, ...), so the agent reaches for GraphLume before it falls back to grep. `AGENTS.md` is opt-in: add `--agents-md` to create it or write the block into it.

| Flag | What it does |
|---|---|
| `--all` | Run the full onboarding wizard (indexers, semantic search, index, resolve, git hooks, agents, rules) |
| `--index` | Run initial indexing and symbol resolution passes |
| `--indexers` | Walk through the compiler indexers detected languages need before indexing (implied by `--all`) |
| `--agents` | Auto-register the MCP server with detected coding agents |
| `--client <name>` | Register only these clients when `--agents` runs, for example `--client claude-code` (`--ide` is a deprecated alias) |
| `--rules` | Inject agent guidance into existing instruction files (`CLAUDE.md`, `.cursorrules`, ...) |
| `--agents-md` | Also create `AGENTS.md` or write the guidance block into it (opt-in; implies `--rules`) |
| `--hooks` / `--no-hooks` | Install GraphLume's git hooks (`--hooks` is implied by `--all`; `--no-hooks` skips them) |
| `--no-statusline` | With `--all`, do not install GraphLume's Claude Code status line (it is added only when Claude Code is detected and no settings file sets one) |
| `--semantic` / `--no-semantic` | Turn on semantic search without a question, or leave it out of `--all` |
| `--dry-run` | Print every file and git hook init would write, and write nothing |
| `--plan` | Report what indexing would cover (languages, indexers, exclusions, cost) and write nothing |
| `--claude` | Register GraphLume's `PreToolUse` hook in `.claude/settings.json` (not part of `--all`) |
| `--personal` | With `--claude`: write the hooks to `.claude/settings.local.json`, your own uncommitted settings, instead of the team-shared `.claude/settings.json` |
| `--hook <mode>` | With `--claude`: how the `PreToolUse` hook runs (`command` or `mcp`) |
| `--local` / `--project-scope` | Write only project-scoped agent configs (`.mcp.json`, `.cursor/mcp.json`, …), nothing in your home directory |
| `--profile <name>` | The MCP profile registered with agents (default `minimal`; see [Profiles](#choose-a-profile)) |
| `--allow-repo-build` | Allow indexers that run the repository's own build (Maven, Gradle, C/C++ compilers, cargo build scripts) |
| `--workers N` | Parse concurrency of the index step (default: half the CPUs, 4 to 8). `index` and `watch` take it too; `resolve` accepts it for symmetry |
| `--memory-limit SIZE` | Memory limit for the run, such as `1GiB`, or `off`: SQLite's share is taken from the Go heap's, and a file too large to parse within it is line-scanned instead; refused above the machine memory budget. `index`, `watch` and `resolve` take it too |
| `--yes` | Without a terminal, accept only the small pinned, checksum-verified downloads: the indexers and, with `--all`, the semantic search model; never a toolchain or a build |
| `--force` | Recreate the index if one exists |
| `--keep-nested` | Keep nested `.graphlume` indexes instead of folding or warning |
| `--workspace <name>` | Scope indexing and queries to a workspace |

### Step by step

The same setup, one step at a time:

```bash
graphlume init          # create .graphlume/ and the empty index
graphlume index         # parse every file and record what it defines and references
graphlume resolve       # bind each reference to its definition, using compilers where available
```

`index` is incremental: the next run reads only the files that changed. Use `index --full` to rebuild from scratch, then run `resolve` again.

### Read the status

```bash
graphlume status
```

```text
Project:           demo
Index:             READY
Files:             53
Symbols:           291
Relationships:     483 (exact compiler-proven: 439 [bit-exact 90.9%], heuristic: 44 [9.1%])
…
Go graph:          type-checked (go/types): 425 exact edge(s) across 34 of 34 Go file(s)
Typescript graph:  compiler-checked (scip-typescript): 14 exact edge(s) across 3 of 3 file(s)
Last indexed:      2026-11-25T00:57:15+05:30
Freshness:         stale
Changed since:     1 file has changed since the last index (internal/a.go); run 'graphlume index' to update it
Kept current:      by agents, which re-index edited files before answering; for the CLI and portal run 'graphlume hooks install' or 'graphlume watch'
Index size:        984.0 KiB
MCP profile:       minimal

Quality: 91% of relationships are compiler-proven; the rest are graded by how sure they are.
```

**Freshness** and **Changed since** say whether the index still matches the files on disk, uncommitted edits included (`current` or `stale`, with up to ten changed files named; files GraphLume does not index never count), and **Kept current** says what updates it. Agents see the same word on every answer's `freshness:` line. The line to watch for accuracy is **Relationships**: the share that is compiler-proven. To raise it, install the compiler indexers your languages need:

```bash
graphlume indexers list       # what would run for this repository, and what is missing
graphlume indexers install    # install them, asking before each download
graphlume resolve
```

`graphlume languages` lists what GraphLume can do for each language it parses.

### What is written where

| Path | What it holds | Commit it? |
|---|---|---|
| `.graphlume/` | The index, logs and the audit log | No. It carries its own `.gitignore`, so git ignores it |
| `.graphlume.yml` | Indexing settings, architecture rules and policy, shared by the team | Yes |
| `CLAUDE.md` and other instruction files when present, `AGENTS.md` with `--agents-md` | The guidance block, marked `<!-- graphlume:guidance -->` | Yes |
| `.mcp.json`, `.cursor/mcp.json`, `.vscode/mcp.json` | Project-scoped agent registrations | Your choice |
| User config directory | Machine-wide settings (`graphlume doctor` prints the path) | Not in the repository |

---

## 3. Connect your coding agent

`init --all` registers GraphLume with the agents it finds. This section covers the other ways in, and how to check the result.

### Register with detected agents

```bash
graphlume install --list        # every supported agent, whether it is detected, and manual steps for the rest
graphlume install --dry-run     # what would be written
graphlume install               # write it
```

| Flag | What it does |
|---|---|
| `--client <name>` | Only these clients, for example `--client claude-code` or `--client cursor` (`--only` is a deprecated alias) |
| `--local` | Only project-scoped configs |
| `--links` | Print one-click install links for Cursor, VS Code, Windsurf and LM Studio |
| `--create` | Write every supported client's config, even where the client is not installed |
| `--profile <name>` | The MCP profile to register |
| `--no-rules` | Do not touch `AGENTS.md` or instruction files |
| `--agents-md` | Also create `AGENTS.md` or write the guidance block into it (opt-in) |

`graphlume setup` does the setup and the registration in one pass, with the `minimal` profile by default. Add `--session-hook` to also install a Claude Code SessionStart hook that shows the agent the guidance at every session start and after compaction.

### Several projects on one machine

Run `graphlume init --all` once in each project. Each project gets its own registration in its project files (`.mcp.json`, `.cursor/mcp.json`, `.vscode/mcp.json`). The user-level configs (`~/.claude.json`, `~/.cursor/mcp.json` and the like) hold one entry, `graphlume serve`, that names no project: the server finds the index from the folder the agent is working in, so setting up a second project never redirects the first.

An app with no project folder, such as Claude Desktop, has no folder to work from. Register it for one project by hand, with `--project <path>` before `serve`.

### Register by hand

**Claude Code**

```bash
claude mcp add graphlume -- graphlume serve
```

**Cursor, Windsurf, Gemini CLI and other clients that read `mcp.json`**

```json
{
  "mcpServers": {
    "graphlume": {
      "command": "graphlume",
      "args": ["serve"]
    }
  }
}
```

**OpenAI Codex** (`~/.codex/config.toml`)

```toml
[mcp_servers.graphlume]
command = "graphlume"
args = ["serve"]
```

To serve a project other than the agent's working directory, add `"--project", "/path/to/repo"` before `"serve"`.

### Choose a profile

A profile decides how many tools, and how much tool schema, enter the agent's context. There are 55 tools in all (56 over stdio or with an estate, which adds `estate`).

| Profile | Tools | Use it when |
|---|---:|---|
| `compact` | 1 | Context is tight. A single front-door tool of about 1,470 tokens routes the common questions, `skeleton` and `handoff` included. The rest, such as `changes`, `owners`, `hotspots`, `coverage` and the reports, need `standard` or `full`; asking the front door for one names the profile that has it |
| `minimal` | 8 | You want the core reads: `context`, `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `explore` |
| `standard` | 21 | The agent also edits code: adds `impact`, `tests`, `plan`, `rename`, `blindspots`, `changes`, `implementations` and the API, database and config tools |
| `full` | 55 | You want everything, including history, architecture, policy, dependencies, events and the session tools `scope`, `prompt` and `handoff` (about 18,620 tokens of names, descriptions and input schemas) |


`graphlume serve` uses `minimal` unless told otherwise, and `init --all`, `setup` and `install` register `minimal` too. To change it, pass `--profile` in the registration, or set it for the project:

```yaml
# .graphlume.yml
mcp:
  profile: standard
```

To see what a profile exposes, and what each tool costs in tokens:

```bash
graphlume serve --profile standard --list-tools
graphlume tool list
```

### Check the wiring

```bash
graphlume agent --check
```

```text
[ok  ]  index             revision 1 — 53 files, 291 symbols, 483 relationships
[ok  ]  resolution        98% of the 122 references that name something this index defines are bound
[ok  ]  mcp tools         profile "minimal" exposes 8: overview, search, symbol, definition, explore, references, callers, context
[warn]  mcp registration  not in this repository's .mcp.json
                            do:    graphlume agent, and run the 'claude mcp add' line it prints
[warn]  guidance          not found in CLAUDE.md or AGENTS.md
                            means: the agent has the tools but no rule telling it when to use them, so it will keep grepping
                            do:    graphlume agent --guidance >> CLAUDE.md
```

Each warning says what it means and what to run. The guidance matters as much as the registration: without it, an agent has the tools but keeps grepping.

```bash
graphlume agent --guidance >> AGENTS.md
```

For each agent's details, see [Coding agents](guides/coding-agents.md).

### Available MCP Tools

| Profile | Adds these tools |
|---|---|
| `minimal` | `context` · `overview` · `search` · `symbol` · `definition` · `references` · `callers` · `explore` |
| `standard` | `impact` · `tests` · `plan` · `rename` · `blindspots` · `endpoints` · `tables` · `config` · `outline` · `diff` · `coverage` |
| `full` | `callees` · `implementations` · `trace` · `changes` · `patch` · `owners` · `hotspots` · `deadcode` · `deprecated` · `busfactor` · `communities` · `structure` · `tour` · `arch` · `adr` · `policy` · `deps` · `licenses` · `vulns` · `sbom` · `events` · `graph` · `lessons` · `stats` · `scope` · `prompt` · `handoff` · `skeleton` · `precheck` · `taint` · `stacktrace` |

With `graphlume serve --estate FILE`, the `full` profile also exposes `estate`, which answers callers and impact across several repositories. Each tool's arguments: `graphlume tool describe <tool>`, or the [MCP tools reference](reference/mcp-tools.md).

---

## 4. Keep the index current

Pick one. All of them update only the files that changed.

| Method | Command | Best for |
|---|---|---|
| Let the server do it | nothing to run | Agents: `serve` re-indexes edited files before it answers (`--check-edits`, on by default) |
| Watch the tree | `graphlume watch` | Long sessions in the terminal or the portal |
| Watch every repository | `graphlume watch --all` | One process for all repositories that `init` registered |
| Git hooks | `graphlume hooks install` | Re-indexing after every commit, merge, checkout and rebase |
| By hand | `graphlume index && graphlume resolve` | Scripts and CI |

```bash
graphlume hooks install
graphlume hooks status
```

```text
post-commit:   installed (…/.git/hooks/post-commit)
post-merge:    installed (…/.git/hooks/post-merge)
post-checkout: installed (…/.git/hooks/post-checkout)
post-rewrite:  installed (…/.git/hooks/post-rewrite)
```

Each hook runs a background re-index that never fails a git operation and logs to `.graphlume/logs/auto-index.log`. The `post-rewrite` hook runs once at the end of a rebase, so the index catches up after `git rebase` and `git commit --amend`. GraphLume writes its own marked block into each hook and leaves the rest of the file alone; `graphlume hooks uninstall` removes only that block.

**Writers and locks.** `reindex.lock` keeps several processes from writing one index at once. Commands that wait for it take it in arrival order, and background work steps aside for a waiting command; both always apply. Two settings tune this, and both are on by default: `freshness.writer_lease` (one `serve` per repository writes the index, the others read it) and `freshness.fair_lock` (writers that wait for `reindex.lock` take it in priority order instead of whoever polls first). Set either to `false` only to rule it out while troubleshooting.

**Worktrees, many agents and many repositories.** Worktrees of one repository share committed indexes through a store under `~/.graphlume/stores/`, `serve --shared` lets all your agents use one server, and `watch --all` covers every registered repository from one process. See [Worktrees, many agents and many repositories](guides/many-agents.md).

**Skip indexing on a large repository.** When CI builds the index (see [section 13](#13-gate-pull-requests-in-ci)), download it instead:

```bash
graphlume index pull --update
```

`index pull` uses your `gh` login, finds the `graphlume-index-<commit>` artifact for `HEAD` (or the nearest earlier commit that has one), installs it, and with `--update` catches up with your working tree. To share an index by hand, use `graphlume index export --out <dir>`.

---

## 5. Read an answer

Every relationship GraphLume reports carries a confidence grade and the source location that justifies it.

| Grade | Means | Act on it? |
|---|---|---|
| `exact` | Proven by a compiler or type checker | Yes |
| `high` | Strong structural evidence; measured 86.8 to 96.1% precise | Yes, and glance at the evidence |
| `medium` | Plausible; for example a call through an interface | Check before relying on it |
| `low` | A lead only; for example a name match | Treat as a hint |

Answers also say what they could not see. When a result is shorter than you expected, the note tells you why: an unresolved call, a dynamic dispatch, a depth limit. Most commands take `--min-confidence` to drop the weaker grades.

---

## 6. Understand the code

### Search and find

```bash
graphlume search idempotency -n 5     # full-text search over every indexed file
graphlume symbol Capture              # definitions with this exact name
graphlume symbol captre --fuzzy       # prefix, substring and typo matches
```

```text
services/checkout-api/internal/payments/idempotency.go
db/migrations/003_idempotency_keys.sql
services/checkout-api/internal/api/admin.go
apps/billing-web/src/clients/payments.ts
openapi/checkout-api.yaml

5 file(s) matching "idempotency".
```

### Semantic search (opt-in)

`search` and `context` find code through words: the names, doc comments and
file text the index holds. Ask "where do we charge the card" in a codebase that
says `capturePayment` and the two share no word. Semantic search closes that gap
with a small model that runs on your machine and matches meaning. It is **off**
until you turn it on, and it only helps choose where a search starts; what is
reached from there still comes from the graph, with its own confidence.

```bash
graphlume semantic enable     # fetch the model once, then embed the index you already have
graphlume semantic status     # on or off, the model, vectors against symbols, whether they are current
graphlume semantic disable    # clear the consent and delete the vectors (--purge-model also deletes the file)
```

Turning it on:

- `graphlume init --all` turns it on at the end of its setup. Release binaries carry the model (about 17 MB) inside the binary; other builds (`go install`, a source build) need `--model-dir` or `GRAPHLUME_MODEL_MIRROR`; nothing is downloaded by default (`--no-semantic` leaves it off).
- A no at that question is remembered for that model file (`semantic.declined_sha256` in your user config), so the next `init` does not ask again; `graphlume semantic enable` or `init --semantic` still turns it on.
- `graphlume init --semantic` turns it on without a question, because the flag is your yes. `--no-semantic` leaves the model out of `--all`.
- `graphlume semantic enable` turns it on at any time, in any repository that is already indexed. It does not re-index: the index run is unchanged, and running it again does nothing it has not already done.

What it does and does not do:

- Release builds need no network for it at all. A build without the model (`go install`, a source build) has no default download location: `--model-dir DIR` installs a copy you carried over, or `GRAPHLUME_MODEL_MIRROR=URL` downloads it from your own server after you said yes; either way it is checked against a SHA-256 built into GraphLume. Nothing about your code is sent. `GRAPHLUME_OFFLINE=1` forbids the download.
- Your yes lives in your user config, not in the repository. A `.graphlume.yml` that sets `semantic:` is ignored with a warning, and no agent tool can turn it on.
- Once it is on, `index`, `resolve` and `watch` keep the vectors current as they write, and search uses them. The MCP `search` tool takes `mode: lexical`, `hybrid` or `semantic`; hybrid is the default when it is on.
- `context` packs and prompt grounding stay lexical unless you also set `semantic.experimental_context: true` in your user config (or pass `graphlume context --experimental-semantic`). It is experimental because it did not pass the recall gate for context packs, where `search` did.
- A result found only by meaning is marked `discovery_mode: semantic_seed` and carries no confidence: it is a lead, not a relationship.
- If the model goes missing or fails its checksum, you get one message and ordinary lexical results; nothing stops working.
- `graphlume status` carries a `Semantic search:` line, and `semantic status` says when the vectors are behind the index (`graphlume semantic enable` brings them up to date).

How much it helps has not been measured against this tool's own recall criteria
yet, so no figure is claimed here; the details are in [`semantic`](CLI.md#semantic-enable-semantic-disable-semantic-status-semantic-embed)
and the trust model in [security](security.md#the-semantic-search-model).

### Explore one symbol

`explore` gives the definition, a source excerpt, its callers and callees, and its routes in one answer. It is the best first question about any function.

```bash
graphlume explore Capture --path payments/service.go
```

```text
Capture (method) at services/checkout-api/internal/payments/service.go:49-83
Confidence: high

--- Source Excerpt ---
   49 | func (s *PaymentService) Capture(ctx context.Context, id, key string) (core.Payment, error) {
   50 | 	if first, seen, err := s.idem.Check(ctx, key); err != nil {
   …
```

Add `--diagram mermaid` (or `dot`, `html`) to draw the callers and callees instead.

### Callers, references and callees

```bash
graphlume callers Post --path ledger/post.go
```

```text
2 caller(s) of Post (services/ledger/ledger/post.go:27) are recorded.

KIND   SYMBOL                    EVIDENCE                                               CONFIDENCE
CALLS  PaymentService.Capture    services/checkout-api/internal/payments/service.go:70  exact (compiler)
CALLS  TestPost_WritesBothSides  services/ledger/ledger/post_test.go:26                 exact (compiler)
```

| Command | Answers |
|---|---|
| `callers <name>` | What calls it |
| `references <name>` | Every use: calls, type uses, imports, reads and writes |
| `callees <name>` | What it calls |
| `implementations <type>` | What implements or extends a type, and what it implements |
| `mentions <name>` | Which documents name it |
| `outline <file>` | A file's signatures and doc comments, without bodies |

### How one thing reaches another

```bash
graphlume path CaptureHandler.Serve Exec
```

```text
Serve (services/checkout-api/internal/api/capture.go:17)  ->  Exec (services/checkout-api/internal/store/raw.go:20)

Route 1 (1 hop(s)):
  1.  Serve  -calls->  Exec  services/checkout-api/internal/api/capture.go:25  exact (compiler)

Only shortest routes are shown; longer ones may exist.
```

Use `--from-path` and `--to-path` when either end is ambiguous, and `--max-depth` to look further.

### Learn a new codebase

```bash
graphlume tour          # entry points, then what each one calls, in reading order
graphlume communities   # files grouped by how they refer to each other
```

```text
1. main  (services/risk-engine/cmd/risk-engine/main.go:14)
   -> NewScorer  [exact, called at services/risk-engine/cmd/risk-engine/main.go:21]
   -> NewFlagger  [exact, called at services/risk-engine/cmd/risk-engine/main.go:21]
   -> Score  [exact, called at services/risk-engine/cmd/risk-engine/main.go:30]
     -> recentCount  [exact, called at services/risk-engine/risk/score.go:27]
…
```

### Routes, tables, events, config and infrastructure

```bash
graphlume api
```

```text
METHOD & PATH                   HANDLER   DECLARED AT
POST /v1/payments               Serve     services/checkout-api/internal/api/routes.go:20
GET /v1/payments/{id}           Serve     services/checkout-api/internal/api/routes.go:21
POST /v1/payments/{id}/capture  Serve     services/checkout-api/internal/api/routes.go:22
…
```

```bash
graphlume db
```

```text
TABLE             READS  WRITES  DECLARED HERE
payments          4      3       yes
ledger_entries    2      2       yes
fraud_flags       1      2       yes
idempotency_keys  1      2       yes
```

```bash
graphlume events
```

```text
BROKER  TOPIC             PRODUCERS  CONSUMERS  FQN
kafka   payment.captured  1          2          event:kafka:payment.captured
kafka   payment.refunded  1          0          event:kafka:payment.refunded
```

| Command | Answers |
|---|---|
| `api` | The endpoints the code exposes (HTTP, gRPC, GraphQL, WebSocket and MCP tools), and their handlers |
| `db` · `db table <name>` | Tables, and what reads and writes each one, in SQL and through ORM models |
| `events` · `events topic <name>` | Topics on Kafka, RabbitMQ, SQS/SNS, Pub/Sub, ActiveMQ, MQTT, Redis, NATS and more, with producers and consumers |
| `config` · `config --all` | Configuration keys: where each is declared and what reads it (mismatches by default) |
| `infra` | Services, ports and config from Dockerfiles, Compose, Kubernetes, Helm and Terraform. `--key <NAME>` says what a key change restarts; values are never read |
| `deps` | Declared dependencies, and whether anything imports them |

### Follow a request across services

Outbound calls are joined to the route that answers them, so `path` can follow a request from a client in one service into the handler that serves it and on to the tables it touches:

```bash
graphlume path load get_user
```

```text
load (orders/client.py:2)  ->  get_user (users/app.py:11)

Route 1 (2 hop(s)):
  1.  load                  -consumes->  GET /api/users/{uid}  orders/client.py:3  medium (source_code)
  2.  GET /api/users/{uid}  -exposes->   get_user              users/app.py:10     high (source_code)
```

The calls are read from the HTTP clients of Python, Java, Kotlin, C#, Ruby, PHP, Rust, Go and JavaScript, from generated gRPC stubs, GraphQL operations, WebSocket connections and MCP `call_tool` calls, and from a Go gateway's prefix table. A URL built from a base and a path is matched by its path. A call that matches no route is shown as unbound, never guessed; `blindspots` lists it. Across several repositories, `graphlume system` compares the calls with the routes the members declare.

---

## 7. Change it safely

The flow for a change: **plan it, find its tests, make it, check what it reached.**

### Plan the change

```bash
graphlume plan-change Post
```

```text
GraphLume Change Plan for Post (method)
Location:      services/ledger/ledger/post.go:27
Risk Level:    MODERATE or higher (Score: 35/100; the analysis was cut at depth 3)
Blast Radius:  2 direct caller(s), 6 total reached

Execution Sequence:
  Step 1: Verify baseline: run existing 3 test file(s) before applying changes
  Step 2: Modify target declaration and implementation for Post (method) [services/ledger/ledger/post.go]
  Step 3: Update direct caller Capture in services/checkout-api/internal/payments/service.go to match new contract
  …
```

### Find the tests to run

```bash
graphlume tests Capture --path payments/service.go
```

```text
TEST                     FILE                                                     KIND  SIGNAL              CONFIDENCE
TestCapture_Happy        services/checkout-api/internal/payments/service_test.go  unit  graph               exact
TestCapture_Idempotent   services/checkout-api/internal/payments/service_test.go  unit  graph               exact
TestCaptureRoute_201     services/checkout-api/internal/api/capture_test.go       unit  graph               exact
TestRetryWorker_Backoff  services/checkout-api/internal/worker/retry_test.go      unit  interface_dispatch  medium

4 test(s) to run; 3 reached through a recorded call edge of medium confidence or better, 1 through a method Capture implements, the rest by a weaker link or by convention.
11 helper(s) in test files also reach it and are not run on their own: memStore, newMemStore, Create, Update, Get, LookupKey, InsertKey, countingDB, … 3 more.

Run:
  (cd services/checkout-api) go test -race ./internal/api -run '^(TestCaptureRoute_201)$'
    1 test(s), found by graph, confidence exact
  (cd services/checkout-api) go test -race ./internal/payments -run '^(TestCapture_Happy|TestCapture_Idempotent)$'
    2 test(s), found by graph, confidence exact
  (cd services/checkout-api) go test -race ./internal/worker -run '^(TestRetryWorker_Backoff)$'
    1 test(s), found by interface_dispatch, confidence medium
```

The `Run:` block is the smallest set of commands that runs those tests and,
as far as each runner's selection syntax allows, nothing else. Tests found by
different signals are never folded into one command, so each command carries
the signal and the weakest confidence of the tests it runs: run the proven
ones first. Go runs by package with `-run '^(A|B)$'` from the module that holds
it; pytest takes `-k`; Jest or Vitest (whichever the nearest `package.json`
names) run by file; Maven takes `-Dtest=Class#m1+m2` and Gradle `--tests`, from
the nearest build file. A test no command can be written for is named with the
reason. `--json` carries the same commands under `plan`, and the MCP `tests`
answer ends with them as `Run:` notes.

### See what a branch puts at risk

```bash
graphlume impact --base main
```

```text
Blast radius of main..HEAD

3 files changed; 27 changed symbols found in the index, 27 analysed.
22 symbols at risk through recorded references, plus 0 reachable only through dispatch.
Riskiest change: libs/payments-core/kafka/kafka.go:Message — risk high or higher (81/100; …; certainty medium).
  This is the MAXIMUM over the changed symbols, never a total: two risks of 40 do not make an 80.
…
```

`pr-impact` gives the same analysis as a review report; `--out report.md` writes it as Markdown for a pull request.

### Rename

`rename` edits only the sites it can defend, and is a dry run until you add `--apply`.

```bash
graphlume rename Post Record --path ledger/post.go
```

```text
Rename Post -> Record  (services/ledger/ledger/post.go:Ledger.Post, services/ledger/ledger/post.go:27)
DRY RUN: nothing was written. Re-run with --apply to make these edits.

SITES
  exact  services/checkout-api/internal/payments/service.go:70  CALLS
  exact  services/ledger/ledger/post.go:27                      DEFINITION
  exact  services/ledger/ledger/post_test.go:26                 CALLS

LEFTOVER OCCURRENCES (2 line(s) still name Post; showing 2)
  services/checkout-api/internal/api/capture_test.go:43  res, err := http.Post(srv.URL+"/v1/payments/pay_1/capture", …)
  services/ledger/ledger/post.go:26  // Post books a captured payment: debit receivables, credit revenue.
```

Review each leftover by hand: here one is a different `Post` and the other is a comment. `--apply` exits 3, never 0, while any leftover remains. GraphLume never compiles your code, so build and test after the apply. `graphlume move` moves a Go declaration to another file of its package.

### Give the change a contract, then verify it

`compile` turns a request into an explicit task contract: what is in scope, which tests cover it and what must not change. `verify` checks the finished change against it.

Without a contract, `graphlume verify` still checks the working tree against `HEAD` (or `--base <rev>`): callers of a changed or removed signature in files the change left alone (a fact when the compiler proved the call), changed definitions no test reaches and edited tests that reach none of them, tables newly written and configuration key names newly used (never values), and policy rules broken or credential files touched. See [`verify` in the CLI reference](CLI.md#verify).

```bash
graphlume compile "Add an idempotency check to refunds" --json > contract.json
# … make the change …
graphlume verify --contract contract.json --changed services/checkout-api/internal/payments/service.go
```

```text
VERIFY: ADVISORY

[LEAD] Refund (services/checkout-api/internal/payments/service.go) changed, and none of the tests this contract named was listed as covering it.
  evidence: contract names 7 covering test(s), none against Refund
…
```

| Exit | Verdict | Means |
|---:|---|---|
| 0 | pass | Every check ran and found nothing |
| 0 | advisory | Findings exist, and all of them are leads (`--fail-on-leads` makes this fail) |
| 1 | fail | At least one finding is a fact |
| 2 | unverified | There was nothing to check against (no change, or no check engaged it); deliberately not a pass |

### Who to ask

```bash
graphlume owners Post --path ledger/post.go
```

```text
A change here reaches 7 symbols across 6 files (2 direct, 4 indirect, 0 through dispatch).

WHO HAS CONTEXT ON THIS CODE

  SHARE  REACHED  FILES  COMMITS  LAST TOUCH  HAS TOUCHED IT
  71%    5 of 7   4      5        2026-05-06  A. Rao <ar@users.noreply.example.com>
  43%    3 of 7   3      2        2026-04-14  J. Okafor <jo@users.noreply.example.com>
…
```

`owners` reads git history across everything the change reaches. It suggests who has context; it is never a finding about who is responsible, and the report says so.

---

## 8. Check the repository's health

| Command | Finds | Useful flags |
|---|---|---|
| `arch` | Violations of the architecture declared in `.graphlume.yml` | `--crossings`, `--fail-on high` |
| `policy check` | Violations of the `policy:` rules, for a branch | `--base`, `--out` (exits 1 on an error-severity violation) |
| `blindspots` | Unresolved calls, untested critical code, unmapped endpoints, orphan tables, missing config, unparsed files | `--kind`, `--fail-on` |
| `dead-code` | Definitions nothing calls or references, graded | `--all`, `--include-exported`, `--path` |
| `hotspots` | Files that change often relative to their size | `--commits`, `--include-tests` |
| `bus-factor` | Directories where recent work rests on the fewest people | `--months`, `--min-commits`, `--files` |
| `vulns` · `sbom` · `licenses` | Advisories against declared dependencies (you supply them) · a CycloneDX SBOM · dependency licences | |

```bash
graphlume policy check
```

```text
Policy check, main..HEAD, 0 changed file(s)

ERROR   graphlume.policy.architecture
        architecture rule handlers-never-touch-the-database (high, forbidden): handlers -> store, PurgeKeys CALLS Exec
        at services/checkout-api/internal/api/admin.go:25, exact confidence
…
```

`graphlume policy explain` lists every rule type with an example.

---

## 9. Give an agent less to read

```bash
graphlume context "add a retry limit to payment capture"
```

```text
Task: add a retry limit to payment capture
Understood as: Concepts: capture, limit, payment, retry, add; action: add. Anchored on 18 symbols named by the task …

KIND           NAME                            LOCATION                                               WHY
interface      Capturer                        services/checkout-api/internal/worker/retry.go:13      named by the task (matches "capture"); …
endpoint       POST /v1/payments/{id}/capture  services/checkout-api/internal/api/routes.go:22        named by the task (matches "capture" and "payment"); …
configuration  RETRY_BACKOFF_MS                config/prod.yml:5                                      named by the task (matches "retry"); …
…
```

The task is the first argument, in quotes. `context` ranks the code the task needs within a budget and says why each item is there; `--show-excluded` lists what it left out.

| Command | Produces |
|---|---|
| `context "<task>"` | The ranked context for one task, within `--max-files`, `--max-symbols` and `--max-lines` |
| `pack --prefix <dir>` | One prompt-ready bundle of files with a directory tree, secrets redacted (`--format xml|markdown|json`) |
| `minimize-diff [patch]` | A unified diff compressed for an agent to read |
| `outline <file>` | Signatures and doc comments only |

### Scope, ground and hand off a session

Three commands bracket a coding session:

```bash
graphlume scope "add a retry limit to payment capture"     # before: entry files, tests to run, files not to read
graphlume prompt --ground "add a retry limit to payment capture"   # the context grounding would add to a prompt
graphlume handoff --goal "retry limit"                     # after: what changed, who calls it, which tests to run
```

`scope` briefs the task before any code is read: the entry files, the tests to run (strongest evidence first) and the files not to open in full. `prompt` shows what prompt grounding adds; grounding is off unless you turn it on (`--ground`, `prompt_grounding.enabled: true`, or `GRAPHLUME_PROMPT_GROUNDING=1`, which wins over both), and `prompt --hook` is the Claude Code `UserPromptSubmit` hook. `handoff` reads the working tree's diff and lists the indexed definitions it changed, their callers and the tests to run, within `--budget`; it maps lines onto definitions only when the index holds the content of the revision it diffs against, and otherwise lists files only and says so.

**Prompt grounding is opt-in.** Nothing is added to a prompt until you turn it on, in the user config (`prompt_grounding.enabled: true`), with `--ground`, or with `GRAPHLUME_PROMPT_GROUNDING=1`. The environment variable wins over the flag, and the flag over the config, so `GRAPHLUME_PROMPT_GROUNDING=0` turns it off even with `--ground`. A grounded prompt is wrapped in `<graphlume_context readonly>`, sorted so the same index gives the same bytes, and names generated, vendored, lock and oversized files under `do_not_read`. It has a time budget (`--timeout-ms`, 50 to 5000 ms) and falls back to the unmodified prompt when it runs out. To ground every prompt in Claude Code, register `graphlume prompt --hook`; [Coding agents](guides/coding-agents.md#grounding-prompts-with-a-hook-claude-code) has the settings and the hook's contract.

**Handoff is for the next session.** `handoff` lists changed definitions (deleted ones first), their callers with compiler-proven `exact` callers kept apart from inferred ones, and the tests to run, strongest evidence first. An empty section means unresolved, not absent. `--budget` (100 to 20000 estimated tokens, default 1500) bounds the text and the capsule says how many entries each section left out; `--json` carries the complete lists. On a very large index each edit makes the next call slower, because the index is refreshed first: see Known limitations in the [changelog](../CHANGELOG.md).

---

## 10. Configure a project

`.graphlume.yml` sits at the repository root and is shared through git. This is the sample repository's file, which declares three components and one rule:

```yaml
architecture:
  components:
    - name: handlers
      include: ["services/checkout-api/internal/api/**"]
      exclude: ["**/*_test.go"]
    - name: services
      include: ["services/checkout-api/internal/payments/**"]
    - name: store
      include: ["services/checkout-api/internal/store/**"]
  rules:
    - id: handlers-never-touch-the-database
      description: Handlers call services, never the database layer directly.
      from: [handlers]
      forbidden: [store]
      severity: high

policy:
  architecture:
    severity: error
    # min_confidence: high  # optional (exact, high, medium, low); requires engine.edge_correctness: true in v1.1.0
  no_new_cycles:
    level: package
```

| Section | Controls |
|---|---|
| `architecture` | Components (path globs) and the dependencies allowed between them; read by `arch`, `policy` and the CI gate |
| `policy` | Rules that fail a pull request: `architecture`, `no_new_cycles`, `max_blast_radius` and more (`graphlume policy explain`) |
| `mcp` | `profile`: the tools agents get |

> [!IMPORTANT]
> The repository's config holds indexing settings, rules and policy only. It can never enable code execution: running a repository's build (`--allow-repo-build`) or editing tools (`serve --allow-edits`) is always your choice on the command line, never the repository's.

The full key list is in the [CLI reference](CLI.md).

---

## 11. The web portal

```bash
graphlume ui
```

The command prints the portal's address, `http://127.0.0.1:7777` (`--open` opens it in your browser too): search, a page for every function, type, file, route and table, branch review, change planning, contract changes, health reports, notes, tool activity and what every command does. It is read-only over your code and your indexes, has no login and listens only on loopback; `--port 0` picks a free port. Every answer shows the `graphlume tool call …` command that returns the same data, so anything you find there can be scripted or handed to an agent.

See the [portal guide](guides/portal-guide.md).

---

## 12. Share one index with a team

Over stdio, `serve` is a private server for one agent. With `--http` it serves MCP over Streamable HTTP, plus the same tools as plain REST at `/api/v1`.

```bash
graphlume serve --http 127.0.0.1:7788
```

Every request needs a bearer token: `GRAPHLUME_MCP_TOKEN`, or the one written to `.graphlume/mcp-token` (readable only by you).

```bash
curl -H "Authorization: Bearer $TOKEN" -d '{"name":"Capture"}' \
     http://127.0.0.1:7788/api/v1/tools/callers
```

The OpenAPI document is at `/api/v1/openapi.json`. Without a server, `graphlume tool call` runs the same tools from a shell:

```bash
graphlume tool call callers name=Post path=services/ledger/ledger/post.go
```

**For a team,** give each person or service its own named, scoped token:

```bash
graphlume serve create-token --name ci-bot --role viewer --profile standard --expires 2027-01-31 --tokens-file team-tokens.jsonl
graphlume serve --http 127.0.0.1:7788 --tokens-file team-tokens.jsonl --audit-log .graphlume/audit.jsonl
```

| Setting | Effect |
|---|---|
| `--role viewer \| editor \| admin` | Read only · editing tools may write when the server allows edits · editor plus listing every project |
| `--tool <name>` | Narrow the token to named tools |
| `--audit-log` | One JSON line per call, with the token's name; records the call, never the answer. `graphlume stats` summarises it |
| `--allow-remote`, `--allowed-host` | Listen beyond loopback, or accept a tunnel's hostname |
| `--allow-edits` | Let editing tools write to disk (otherwise they are dry runs) |
| `--watch` | Keep the index current while serving |

See [HTTP, REST and team servers](guides/protocols.md).

**To hand a built index to CI or a colleague** without indexing again, pack it into one checksummed file and install it on the other side:

```bash
graphlume snapshot pack --out /tmp/index.tar.gz       # also writes /tmp/index.tar.gz.sha256
graphlume snapshot pull --from /tmp/index.tar.gz      # verified before anything is replaced
```

`pull` reads a local file only, checks its SHA-256, its contents, its schema version and the graph's integrity, and swaps it in only when every check passes; `--force` replaces an existing index. Run `graphlume index` afterwards to catch up with later commits.

---

## 13. Gate pull requests in CI

The GitHub Action indexes the pull request, posts one sticky comment with its blast radius and what `verify` found (broken callers by confidence, new table writes and configuration keys, untested changed symbols and hotspots, policy findings, and the commands that run the tests found), checks your architecture and policy rules, and uploads SARIF to code scanning. Run it on `pull_request`, never on `pull_request_target` with the pull request's head checked out; [CI/CD gates](operations/ci-cd-gates.md#3-security-of-the-workflow) says why. Save this as `.github/workflows/graphlume.yml`:

```yaml
name: GraphLume

on:
  pull_request:
    branches: [main]

permissions:
  contents: read
  pull-requests: write
  security-events: write

concurrency:
  group: graphlume-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  change-safety:
    runs-on: ubuntu-latest
    timeout-minutes: 20
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          fail-on: high
      - uses: github/codeql-action/upload-sarif@v4
        if: always() && github.event.pull_request.head.repo.full_name == github.repository
        with:
          sarif_file: graphlume-out/graphlume.sarif
          category: graphlume
```

`fetch-depth: 0` matters: the gate compares against the base branch and reads history.

| Input | Default | What it does |
|---|---|---|
| `fail-on` | `high` | Lowest severity that fails the check: `high`, `medium`, `low` or `none` |
| `version` | `v1.1.0` | The GraphLume release to run |
| `accuracy` | `auto` | `auto` imports compiler facts; `fast` uses heuristics only |
| `comment-pr` | `true` | Post or update the sticky pull request comment. It is the only step that reads `github-token` (besides `cross-pr`, when that is on), and it is skipped for a fork's pull request |
| `sarif-out` | `graphlume-out/graphlume.sarif` | Where the SARIF report is written |
| `pr-report-out` | `graphlume-out/pr-report.md` | Where the Markdown report is written |
| `upload-index` | `false` | Upload the index as `graphlume-index-<sha>` for `graphlume index pull`. Use it on `push` runs |
| `upload-scip` | `false` | Upload the compiler indexes as `graphlume-scip-<sha>` for `graphlume scip pull`. Use it on `push` runs |
| `upload-evidence` | `false` | On pull requests, write the [evidence files](CLI.md#evidence-files) of `verify` and `pr-impact`, upload them as `graphlume-evidence-<sha>` and link them in the report |
| `cross-pr` | `false` | On pull requests, name the other open pull requests that change the same symbols or their direct callers and callees ([`overlap`](CLI.md#overlap), exact and high edges only) in the report. It uploads this pull request's evidence and reads what the newest 20 other open pull requests uploaded, within 2 minutes; the workflow adds `actions: read`. A failure skips the note with one line; it never fails the job. Skipped for a fork's pull request |

**In any other CI,** run the same check with the CLI:

```bash
graphlume init && graphlume index && graphlume resolve
graphlume ci check --base origin/main --format sarif --out graphlume.sarif --fail-on-violations
```

`ci check` writes `markdown`, `sarif` or `json`, and exits 1 on an architecture violation or an error-severity policy violation. See [CI/CD gates](operations/ci-cd-gates.md).

On GitLab CI, Jenkins or Azure Pipelines, copyable pipelines install a pinned release, run `index`, `verify` and `pr-impact`, and fail on the verdict: [GitLab CI](guides/ci/gitlab.md), [Jenkins](guides/ci/jenkins.md), [Azure Pipelines](guides/ci/azure.md).

---

## 14. Scripting: JSON, global flags and exit codes

These flags work on every command:

| Flag | Effect |
|---|---|
| `--json` | Machine-readable JSON on stdout |
| `--project <dir>` | Run against another repository (default: the current directory) |
| `-q`, `--quiet` | No logging |
| `-v`, `--verbose` | Verbose logging |

```bash
graphlume callers Post --path ledger/post.go --json | jq -r '.callers[] | "\(.src_qualified) \(.evidence_file):\(.evidence_line)"'
graphlume report --help     # render SARIF or a pull-request comment from other commands' --json output
graphlume query --help      # a read-only SQL query against the index
```

| Command | Non-zero exit when |
|---|---|
| `verify` | 1 on a fact, 2 when there was nothing to check (see [section 7](#give-the-change-a-contract-then-verify-it)) |
| `rename --apply` | 3 while any occurrence of the old name is left |
| `policy check`, `ci check --fail-on-violations` | 2 on an error-severity or architecture violation |
| `arch --fail-on`, `blindspots --fail-on` | A finding at that severity or worse exists |
| `bench --fail-on-regression` | Retrieval quality dropped |

`graphlume completion bash|zsh|fish|powershell` prints shell completions.

All environment variables are optional:

| Variable | Effect |
|---|---|
| `GRAPHLUME_CONFIG_HOME` | Where machine-wide configuration lives (default: the platform's config directory, or `XDG_CONFIG_HOME`) |
| `GRAPHLUME_OFFLINE` | `1` (or `true`, `yes`, `on`) forbids every download: indexers, toolchains, the semantic model, `index pull`. The builds `scip-java` and `scip-dotnet` run are told to work offline too, so their packages must have been fetched before. `0` asks to allow them, which the OS policy file or a `restrictions:` block may still refuse |
| `GRAPHLUME_CA_FILE` | A PEM file of extra root certificates trusted for GraphLume's own downloads, on top of the system roots (a TLS-inspecting proxy's certificate). Node indexers get it as `NODE_EXTRA_CA_CERTS` unless that is already set. A file that cannot be read is an error, not a fallback |
| `GRAPHLUME_MODEL_MIRROR` | A base URL to download the semantic model from, for a build without it built in: `<mirror>/<asset name>`. There is no default; release binaries carry the model. The pinned SHA-256 and size still apply |
| `GRAPHLUME_TOOLCHAIN_DIR` | Where GraphLume installs compiler indexers and toolchains (default: under the user cache directory) |
| `GRAPHLUME_SCIP_CACHE_DIR` | Where compiler indexes are cached; an absolute path (default: under the user cache directory) |
| `GRAPHLUME_UI_PORT` | The port `graphlume ui` listens on when `--port` is not given (default 7777) |
| `GRAPHLUME_PROMPT_GROUNDING` | `1`/`0` (or `true`/`false`, `on`/`off`, `yes`/`no`) turns prompt grounding on or off for this shell or hook, whatever the flags and config say; any other value is an error |
| `GRAPHLUME_ENRICH` | `foreground` makes `resolve` run the compiler indexers before it returns; `background` lets them finish in the background where that is possible |
| `GRAPHLUME_SQLITE_OFD_LOCK`, `GRAPHLUME_SQLITE_FDATASYNC` | `1`/`0` override `storage.ofd_locking` and `storage.fdatasync` in the user config (Linux open-file-description locks; `fdatasync` instead of `fsync`) |
| `GRAPHLUME_SHARED_STORE` | `0`/`off` turns off the shared store under `~/.graphlume/stores` (`storage.shared` in the user config): `init --index` neither publishes nor seeds from it, a new worktree's post-checkout hook builds its index cold (another worktree's live index is not used either), and `index`, hook refreshes and `watch` parse every changed file instead of reading the parse cache kept there. `1`/`on` uses it whatever the config says |
| `GRAPHLUME_MCP_TOKEN` | The bearer token for `serve --http`, at least 24 characters (default: a random token per run, written to `.graphlume/mcp-token`) |
| `GRAPHLUME_MCP_ALWAYS_LOAD` | `1` asks Claude Code to load the `compact` profile's front-door tool at session start instead of deferring it behind tool search |
| `GRAPHLUME_AUDIT_LOG` | The audit log file for `serve` and `tool call`, as `--audit-log` sets it |
| `GRAPHLUME_AUDIT_EXPORT_FILE` | A JSON-lines file every audit line is also appended to (schema `graphlume.audit/v1`, values redacted); wins over `audit.export_file` in the user config. See [audit fields](audit-fields.md#sending-the-log-elsewhere) |
| `GRAPHLUME_MEMORY_LIMIT`, `GOMEMLIMIT` | The soft memory limit for indexing, as `--memory-limit` sets it (default 768MiB) |
| `CODEX_HOME`, `KIMI_CODE_HOME` | Where `graphlume install` looks for those agents' configs |
| `NO_COLOR` | Turn off coloured output |

---

## 15. Troubleshooting

Start with these three; each prints what to do next.

```bash
graphlume doctor             # environment, config and index integrity (--verify-index for a deep check)
graphlume status             # what was indexed, skipped and resolved
graphlume agent --check      # what an agent can see and use
```

| Symptom | Fix |
|---|---|
| `no symbol named "X" in the index` | Check the spelling with `graphlume symbol X --fuzzy`. A method is found by its own name: `Post`, or `Ledger.Post` |
| Several definitions match | Add `--path <part of the file path>`; `explore` also takes `--line` |
| A result looks short | Read its notes, then run `graphlume blindspots` and `graphlume status`. Unresolved calls and missing compiler indexers are the usual causes |
| Few compiler-proven edges | `graphlume indexers list`, then `indexers install` and `resolve` |
| Answers describe old code | `graphlume index`, or keep it current with `watch` or `hooks install` |
| The agent ignores GraphLume | Add the guidance: `graphlume agent --guidance >> AGENTS.md` |
| The agent cannot start the server | Use an absolute path to the binary in its config (`which graphlume`) |
| Indexing runs out of memory | `graphlume index --memory-limit 1GiB --workers 2` |
| Index schema is out of date | `graphlume migrate`, or `graphlume init --force` to start over |
| The index is damaged (`database disk image is malformed`) | `graphlume init`: it moves the damaged file aside as a backup and creates a new index; then `graphlume index` |
| `… is your home directory, not a project` | `cd` into a project first; GraphLume indexes one repository at a time |

To report a bug, attach the output of `graphlume bundle`: a sanitized diagnostic bundle with no source code. More cases are in [Troubleshooting](troubleshooting.md).

### More cases

#### Oversized files are skipped

There is one limit: **2 MiB**. A file over it is never read; it is recorded with
`too_large: N bytes, over the 2097152 byte limit (index.max_file_bytes)`, and
`graphlume index` and `graphlume status` name the largest such files.

Set a different limit for a repository in `.graphlume.yml`, between 1 KiB and
8 MiB:

```yaml
index:
  max_file_bytes: 4194304
```

The parser applies the same limit, so a file that is read is parsed; a lower
parse cap would leave out sources such as redis's `server.c`. If you are losing
symbols you care about, the right fix is almost always to exclude the generated tree rather than
raise the cap — see
[performance.md](performance.md#tuning-for-a-large-monorepo) for the memory cost
of raising it.

#### The index looks stale after a branch switch

It should not — diffing is by content hash, not mtime, precisely because `git
checkout` rewrites timestamps wholesale. If you are running `graphlume watch`,
the startup reconcile catches changes made while it was stopped. If you are not,
run `graphlume index`.

#### `This index was written by graphlume X and you are running Y`

Not an error, and the query still answers. An index is data **plus the resolution
rules that produced it**, and those rules change between builds — resolver
behaviour on this project has been changed and reverted more than once after
measurement. An index written either side of such a change holds different edges
for identical source, and nothing about querying it looks wrong: it succeeds, and
its results carry the same confidence tiers a current index would.

So each run records the build that wrote it, and a read against an index from a
different build says so on stderr. Run `graphlume index && graphlume resolve` to
refresh. The warning never appears on stdout, so it cannot contaminate `--json`
output a script is parsing.

When the index was written by a **later** build than the one you are running,
`graphlume index` takes in your edits but leaves the rest as the later build
wrote it, so a server started before an upgrade and a watcher started after it
do not keep redoing each other's work. Upgrade the older one (restart a
long-running `serve` or `watch`), or rebuild with the build you want:
`graphlume index --full`.

A variant says the index **does not record** which build wrote it. That is an
index created before the stamp existed. It is a different claim from a version
mismatch — unknown provenance rather than known staleness — and it is reported
differently for that reason. Re-indexing resolves both.

#### A file was read as the wrong language

Ask the index what it decided and how:

```
$ graphlume query "SELECT path, language, detected_by, parse_status FROM files WHERE path LIKE '%.m'"
```

`detected_by = 'extension_ambiguous'` means nothing in the first 8 KiB said what
the file is and the extension's default was kept. `content` means a rule
matched, and if the answer is still wrong the rule is: the table in
[How a file's language is decided](#how-a-files-language-is-decided) lists what
each one looks for. Either way the fix is one line of
[`index.language_overrides`](#indexlanguage_overrides) and a re-index.

---

## 16. Remove GraphLume

Every removal command takes `--dry-run`. Run it first.

```bash
graphlume clean --dry-run    # preview: this project's .graphlume/ directory
graphlume clean
```

| Command | Removes |
|---|---|
| `clean` | This project's `.graphlume/` directory |
| `clean --agents` | GraphLume's registration from every detected agent |
| `clean --hooks` | GraphLume's git hook blocks in this repository |
| `uninstall` | Everything on this machine: the login service, processes, agent registrations, `~/.graphlume` and every registered project (same as `clean --everything`) |
| `uninstall --self` | All of the above, and the binary |

`clean --explain` describes every file GraphLume creates and how to recover each one.

---

## 17. Indexing in detail

The flags, what is skipped and how a file's language is decided.

### Rebuilding from scratch

```bash
graphlume index --full
```

A full rebuild allocates a new revision, builds it invisibly, and swaps it in one
transaction. An interrupted rebuild leaves the previous revision exactly as it
was:

```
error: indexing cancelled; previous revision left in place
```

Use `--full` when you have changed exclude patterns, upgraded GraphLume, or want
to reclaim space from a long-lived incrementally-updated index.

**A full rebuild binds references before it publishes**, so the new revision
never appears with its references unbound. What the compiler indexers proved is
read back from their last indexes for every file that has not changed since;
run `graphlume resolve` afterwards to prove the rest, and for Go.

### Flags

| Flag | Effect |
|---|---|
| `--full` | Rebuild from scratch instead of updating incrementally |
| `--workers N` | Parse concurrency. **Full path only** |
| `--accuracy fast\|auto\|exact` | Override the accuracy mode recorded on the run. **Full path only** |
| `--digest` | Print the registry digest (the determinism gate) |

The two "full path only" flags are worth knowing about, because nothing warns
you:

```
$ graphlume index --accuracy nonsense
error: --accuracy "nonsense": want fast, auto or exact      # exit 2, either path
```

Both flags are VALIDATED on both paths even though they only take effect on the
full one, because a typo in CI must not look like success. Nothing warns that a
valid-but-inapplicable flag is ignored, which is the remaining gap.

Also: `--workers` defaults to half the CPUs, from 4 to 8, and fewer when the soft
memory limit cannot hold that many — peak memory scales with worker count rather
than with repository size. See
[performance.md](performance.md#parallelism-and-peak-memory).

### What gets skipped, and why it is still recorded

A skipped file is written to the index with `parse_status = 'skipped'` and a
reason. It is not silently absent — "present but not indexed" and "not present"
are different facts, and confusing them makes an index look complete when it is
not.

| Reason | Meaning |
|---|---|
| `too_large` | Over the size limit (2 MiB, or `index.max_file_bytes`), or grew past it during hashing. Stored with the size and the limit |
| `binary` | A NUL byte in the first 8000 bytes — git's own heuristic |
| `symlink` | Symlinks are never followed, even when they stay inside the root |
| `symlink_escapes_root` | The link resolved outside the repository. See [security.md](security.md) |
| `irregular` | Socket, device or FIFO. Opening a FIFO would block the indexer forever |
| `unreadable` | Permission denied, broken link, or an unreadable directory |
| `lfs_pointer` | A Git LFS pointer file (its first line is `version https://git-lfs.github.com/spec/v1`): a stand-in for content not in the checkout, so there is nothing to index |
| `control_char_in_path` | The path holds a control character (newline, tab, escape, DEL or a C1 control); the file is never opened. See [security.md](security.md) |

Additionally, a file whose language has no definition query is recorded as
skipped with `text_only: no definition query for "dockerfile"; …`. Its text is
indexed for `search`; it has no symbols. 87 of the 202 grammars are in this
group, and 115 have a definition query.

`graphlume index` and `graphlume status` print the totals: how many files
parsed cleanly, with syntax errors or incompletely, how many are text only, how
many were over the size limit (naming the ten largest), and how many were
skipped for each other reason. See [CLI.md](CLI.md#status) for what each
`parse_status` value means.

### How a file's language is decided

The grammar a file is parsed with does not follow from its name alone. When two
grammars claim one extension, choosing by name would make every `.m` file
MATLAB, so an Objective-C codebase would produce no symbols; every `.h` C, so the
classes in a C++ header would be lost; every `.fs` Forth, which has no
definition query, so F# would be skipped. Detection looks at the file. In order:

1. **An override** in `.graphlume.yml` (`index.language_overrides`, below).
2. **A file name or compound suffix**: `Makefile`, `Dockerfile` and its
   variants (`Dockerfile.dev`, `Containerfile-prod`), `CMakeLists.txt`,
   `Rakefile`, `Gemfile`, `BUILD`, `WORKSPACE`, `Jenkinsfile`, `Vagrantfile`,
   `go.work`, `requirements-prod.txt`, `requirements/base.txt`,
   `constraints.txt`, `Kconfig.debug`, `.gitignore`, `.blade.php`.
   `Makefile.inc` is a makefile, not whatever `.inc` is.
3. **For an extension several languages share**, the `#!` line, then the content
   rules in the table below, then, for `.h` only, the neighbouring files.
4. **The extension**, for the great majority of files that have an unambiguous
   one. Their content is never looked at.
5. **The `#!` line**, for a name nothing above recognises. `#!/usr/bin/env bash`
   in a file called `sbt` is a shell script; `python3.11`, `python2.7` and
   `ruby2.7` are found under `python` and `ruby`; `exec scala "$0" "$@"` under
   `#!/bin/sh` is Scala. The interpreter must match exactly: `shx` is not `sh`.
6. **Plain text**, for what is left. See below.

Content rules read the first 8 KiB of the file and nothing else. They are tried
top to bottom and the first that matches decides; each is a literal marker,
optionally followed by a regular expression on the same line. There is no
statistical classifier: the same bytes always give the same language.

| Extension | Was | Rules, in order |
|---|---|---|
| `.m` | MATLAB | Objective-C: `@interface`, `@implementation`, `@protocol`, `@property`, `@end`, `#import`, any C preprocessor line. Mercury: `:- module`, `:- pred`. Limbo: `implement X;`. MUMPS: a line starting with `;`, a label followed by `;`, an indented `set`/`write`/`new`/`kill`/`quit`. Wolfram: `(* ... *)`, `BeginPackage[`. MATLAB: `function`, `classdef`, a `%` comment; failing those, an assignment ended by `;` or a bare `end` |
| `.mm` | XML | XML: starts with `<?xml` or `<map`. Objective-C++: the Objective-C markers or any preprocessor line |
| `.h` | C | Objective-C: the markers above. C++: `class Name`, `namespace`, `template <`, `using`, `public:`/`private:`/`protected:`, `virtual`/`explicit`/`constexpr` at the start of a line, a C++-only standard header (`<string>`, `<vector>`, `<cstdint>`), `std::`, `Name::method(`, `nullptr`, `noexcept`, `static_cast<`, `operator==(`, `__has_cpp_attribute`. Text inside an `#ifdef __cplusplus` block is ignored: a header that hides part of itself from C compilers is a C header. Otherwise the neighbours: beside `.cc`/`.cpp`/`.cxx`/`.hpp` files and no `.c` file it is C++; beside `.m`/`.mm` files and nothing else it is Objective-C. Otherwise C |
| `.hh` | C++ | Hack: starts with `<?hh`. C++: the C++ markers or a preprocessor line. Hack: a `function name(` together with a `$variable` |
| `.php` | PHP | Hack: starts with `<?hh`. Otherwise PHP |
| `.fs` | Forth | Filterscript: `#pragma rs`, `#pragma version`. GLSL: `#version N`, `precision mediump`, `uniform`, `varying`, `layout(`, `void main(`. Forth: `: name` in the first column, a `\ ` comment, `variable`, `create`. F#: `namespace`, `module`, `open`, `let`, `type`, `[<Attribute>]` |
| `.pp` | Pascal | Pascal: `unit x;`, `program x;`, `uses`, `begin`, `end.`, `{$mode`. Puppet: `class name {`, `define`, `node`, `include`, ` => `, `$var =`, a resource declaration. `Name.cs.pp` (a NuGet source transform) is whatever `Name.cs` is |
| `.v` | V | Coq: `Proof.`, `Qed.`, `Require Import`, `Theorem`, `Lemma`, `Definition`, `Inductive`. Verilog: `endmodule`, `always @`, `assign`, a backtick directive. V: `fn name(`, `import x`, `struct X {`, `mut`, ` := `. Verilog: `module name(`, `input`, `output`, `wire`, `reg` |
| `.inc` | Pascal | PHP: starts with `<?php`. HTML: starts with a tag. POV-Ray: `#declare`, `#macro`. Pawn: `native`, `stock`, `forward`. NASL: `include("x.inc");`. BitBake: `inherit`, `require`, `VAR = "value"`, a task body. SQL: `select`, `insert into`, `create table`, `flush x;`. Pascal: as above. C++: the C++ markers. C: `#include`, `#define`. Assembly: `mov a, b`, `db`, `equ` |
| `.bb` | BitBake | Clojure (Babashka): `(ns `, `(def`, `(require`. BitBake: as above. BlitzBasic: `Function`, `Type`, `Local`, `Global` |
| `.gs` | JavaScript | GLSL: `#version N`, `layout(`, `EmitVertex`. Gosu: `uses java.util.*`. Genie: `[indent=4]`, `init`, `def`. JavaScript: `function name(`, `var x =` |
| `.tl` | Teal | Type Language: `---functions---`, `name#1cb5c415 `. Teal: a `--` comment, `local`, `function`, `record`, `return` |
| `.es` | JavaScript | Erlang: a `%` comment, `-module(`, `main(_) ->`. JavaScript: `import`, `export`, `const`, `function`, `//` |
| `.pl` | Perl | Raku: `use v6`. Perl: `use strict`, `package X;`, `sub name`, `my $x`. Prolog: `:- directive`, `head :- body`, `fact(x).` Perl: `$x =`, `print ` |
| `.ts`, `.tsx` | TypeScript, TSX | XML (a Qt translation file, a Tiled tileset): starts with `<?xml`, `<!DOCTYPE` or `<TS`. Otherwise TypeScript |
| `.mat` | MATLAB | YAML (a Unity material): starts with `%YAML` or `--- !u!` |
| `.rd` | R | R documentation, which is markup and not R: `\name{`, `\title{`, `% Generated by roxygen2` |
| `.re` | C++ | C++ (a re2c scanner): a preprocessor line, `template <`, `/*!re2c`. Reason: `module`, `open X;`, `let`, `type` |
| `.conf` | Hyprland | nginx: a `server`, `location`, `upstream` or `http` block or an nginx directive, with a line that ends in `;`. Hyprland: `bind = ...,`, `monitor = ...,`, `$mod =`, `exec-once =`. INI: a `[section]` line (supervisord, php-fpm). Otherwise plain text (Redis, HOCON, Apache) |
| `.ll`, `.l`, `.yy` | LLVM, Common Lisp, JSON | Plain text (a flex or bison file): `%%`, `%{`, `%option`, `%token`; for `.l` also a manual page (`.TH`). Otherwise the language on the left |
| `.x` | linker script | Linker script: `SECTIONS`, `MEMORY`, `ENTRY(`, `PROVIDE(`. Otherwise plain text (XDR, Logos, Alex) |
| `.rest` | reStructuredText | HTTP requests: a line such as `GET https://...`, or `POST /path` beside a `###`, `@name =` or header line. Otherwise reStructuredText |
| `.cl` | Common Lisp | Common Lisp: a line starting with `(` or `;;`. C (OpenCL): `__kernel`, `__global`, a preprocessor line, a C comment. Otherwise Common Lisp |
| `.cls` | Apex | Plain text: a LaTeX class (`\NeedsTeXFormat`, `\ProvidesClass`) or a Visual Basic 6 class (`VERSION 1.0 CLASS`). Otherwise Apex |
| `.d` | D | Plain text: a DTrace script (`#!/usr/sbin/dtrace`, a `provider:module:function:name` probe) or a compiler's dependency list (`x.o: x.c`). Otherwise D |
| `.vsh` | V | GLSL: `attribute`, `varying`, `gl_Position`, `#version N`, `void main(`. Otherwise V |
| `.comp`, `.mesh`, `.task`, `.vp`, `.fp`, `.vs` | nothing | GLSL: `#version N`, `layout(`, `uniform`, `void main(`. Anything else is not a shader |
| `.target`, `.path`, `.network`, `.netdev`, `.link` | nothing | A systemd unit: `[Unit]`, `[Install]`, `[Match]`, `[Network]` |
| `.lib` | nothing | Faust: `import("x.lib")`, `declare name "..."`, `library("`. Anything else stays unrecognised |

`.pkb`, `.pks`, `.plsql` and `.pgsql` had no mapping and now go to the SQL
grammar. `.cjs`, `.mjs`, `.mts` and `.cts` were already routed to JavaScript and
TypeScript by the grammar library.

GitHub Linguist's `heuristics.yml` is the public reference for telling these
languages apart, and several rules follow it; each one that does says so in
`internal/langdetect/rules.go`. They are not a copy: Linguist ranks several
hundred languages, and these choose between the grammars compiled in here.

**A small text file nothing recognises is plain text.** A licence, a
`Procfile`, `CODEOWNERS`, notes in `.txt`, a diagram in `.svg`, or a source file
in a language with no grammar has the language `text` and
`parse_error = 'text_only: plain text; ...'`: `search` finds its words, and it
has no symbols. The file must be UTF-8, at most 64 KiB, and read like
something a person wrote. Left out, and still recorded with `no grammar for
this file type`:

- lock files, checksum lists, source maps, snapshots, logs and minified files;
- content that is data: more digits than letters (a table of numbers, the path
  data of an icon), base64, one unbroken run of over 512 bytes;
- a file the root `.gitattributes` marks `linguist-generated` or
  `linguist-vendored`;
- any file whose name says it holds a credential: `.npmrc`, `id_rsa`, `*.env*`,
  or a name with `password`, `passphrase`, `pwd`, `creds`, `credential`,
  `token`, `secret`, `vault`, `history`, `api_key` or the like in it;
- any file in a folder named `secrets`, `credentials`, `creds`, `passwords`
  (also as one word of the name: `prod-secrets`), `vault`, `private`, `keys` or
  `tokens`;
- a file whose whole content is one word, which is what a stored secret looks
  like, unless its name says otherwise (`VERSION`, `.nvmrc`, `CNAME`).

What is indexed passes through the same redaction as every other file. These
rules decide only what becomes plain text: a `Dockerfile.dev` or `.gitignore` in
a `private/` folder is indexed.

`"*.txt": none` in `index.language_overrides` turns it off for the files it
matches, and `"docs/big-notes.txt": text` turns it on for a file the rules
leave out.

**A language with no grammar is recognised by name.** Coq, MUMPS,
Mercury, Type Language, Pawn and a few others are recognised so that they are
*not* parsed as V, MATLAB or Teal. A small one is plain text; a larger one has
an empty `language`, `parse_status = 'skipped'` and
`parse_error = 'no grammar for coq'`. Before, a 243 KB Coq proof was parsed as V
for 2.5 seconds to produce nothing.

**When detection cannot tell, it says so.** A file whose extension is ambiguous
and whose content matches no rule keeps the old default and is recorded with
`detected_by = 'extension_ambiguous'`. Its language is a guess. `graphlume
status` counts these files, and they can be listed:

```
$ graphlume query "SELECT path, language FROM files WHERE detected_by = 'extension_ambiguous'"
```

`detected_by` is one of `override`, `filename`, `extension`, `shebang`,
`content`, `neighbours` or `extension_ambiguous`, or empty for a file nothing
was detected in. A plain `.h`, `.ts`, `.tsx` or `.php` that matches no rule is
`extension`, not ambiguous: the plain reading of those is safe.

What still cannot be settled from content, and needs an override if it matters:

- A `.h` with no C++ or Objective-C construct in it, in a directory with no
  source file beside it. It is read as C, which parses it correctly.
- A file whose only marker lies beyond the first 8 KiB, typically after a very
  long licence or a generated table.
- Extensions with no rule here. `.sc`, `.rs`, `.gd`, `.ex`,
  `.cs`, `.sls`, `.pm`, `.t`, `.md`, `.mod` and `.sql` dialects
  are each used by more than one language and still follow the extension.
- Angular templates. The Angular grammar has no extension, and a
  `*.component.html` rule was considered and left out: the name is a
  convention shared with other frameworks, and a template declares nothing a
  definition query can extract, so routing it would only turn a file that is
  skipped today (`html` has no tags query) into one that parses to nothing and
  marks the index degraded. `"*.component.html": angular` in
  `index.language_overrides` routes them if you want them parsed.

**Accuracy.** Run over GitHub Linguist's sample tree (3,443 files, where the
folder is the true language), counting a file as right when it reaches the
grammar for its language, or no grammar when its language has none:

| Extension | Files | Right before | Right now | Left ambiguous |
|---|---|---|---|---|
| `.m` | 96 | 39 | 96 | 0 |
| `.h` | 66 | 37 | 66 | 0 |
| `.v` | 38 | 9 | 38 | 0 |
| `.inc` | 36 | 5 | 34 | 2 |
| `.hh` | 28 | 1 | 28 | 0 |
| `.pl` | 16 | 10 | 15 | 1 |
| `.php` | 14 | 12 | 13 | 0 |
| `.fs` | 13 | 1 | 12 | 1 |
| `.pp` | 10 | 4 | 10 | 0 |
| `.re` | 10 | 4 | 10 | 0 |
| `.gs` | 9 | 2 | 9 | 0 |
| `.ts` | 9 | 7 | 9 | 0 |
| `.bb` | 6 | 2 | 6 | 0 |
| `.tsx` | 5 | 4 | 5 | 0 |
| `.es` | 4 | 2 | 4 | 0 |
| `.tl` | 4 | 2 | 4 | 0 |
| `.mm` | 3 | 1 | 3 | 0 |
| `.rd` | 2 | 0 | 2 | 0 |
| `.mat` | 1 | 0 | 1 | 0 |
| `.pkb`, `.pks`, `.plsql`, `.pgsql` | 4 | 0 | 4 | 0 |
| no extension | 134 | 97 | 133 | 0 |
| every other extension | 2,935 | 2,513 | 2,513 | 0 |

Read the "now" column with one caveat: the rules were written against these
files, so it is an in-sample figure and a different corpus will score lower. The
`.h` row is content only, because in this tree a file's directory is its
language and the neighbour rule would be reading the answer. The table is
reproduced by `TestLinguistSamples` in `internal/langdetect`, which names the
files still wrong.

Three repositories the rules were not written against, headers only, since
`.h` is the extension where a wrong answer is easiest to give in both
directions:

| Repository | `.h` files | Result |
|---|---|---|
| git (C) | 346 | 346 C |
| redis (C, with vendored dependencies) | 344 | 340 C. 4 C++: two Qt adapters and one MSVC test helper that are C++, and one CRoaring header that is C and C++ in one file |
| leveldb (C++) | 56 | 52 C++. 4 C: the C API header and three headers that hold only macros |

**Cost.** Detection runs for every file. An unambiguous extension costs about
0.2 µs and reads nothing. An ambiguous one is decided from bytes the walker has
already read to hash the file; no file is opened twice. A full 8 KiB window with
no marker in it, the worst case, costs about 80 µs.

---

---

## 18. Compiler-proven edges and accuracy

```bash
graphlume scip import build/index.scip
```

`resolve` builds a call graph by inference and tops out at `high` confidence,
honestly — binding `svc.updateStatus()` to a definition needs a type for `svc`,
which needs the build graph. A SCIP index is what a compiler concluded, and it
is the only input GraphLume accepts as proof.

Use this when the index already exists. CI usually has the toolchain and the
build cache that a developer's machine may not; `graphlume indexers install`
provisions and runs those tools locally, and this is the path for an index you
already have.

Order matters — index, resolve, then import:

```bash
graphlume index
graphlume resolve
graphlume scip import index.scip
```

### What it does to the graph

Relationships the compiler proved are written with confidence `exact` and source
`compiler`. Nothing is ever downgraded, so importing a stale index cannot weaken
the graph, and importing the same index twice is a no-op.

**Expect most facts to arrive rather than upgrade.** SCIP records that one symbol
references another; it does not record that the reference is a *call*, and
GraphLume will not stamp a guess about that with `exact`. So compiler facts land
as `REFERENCES` edges and sit alongside the resolver's `CALLS` edges instead of
replacing them. Where both describe the same relationship at the same line, the
weaker edge is upgraded in place rather than duplicated — and the report says
which happened, because "the compiler found 4,000 new relationships" and "the
compiler confirmed 4,000 known ones" are different facts.

Measured on GraphLume's own source, with a 5.4 MB index from `scip-go`:

```
scip-go 0.2.7: 219 document(s), 195 matched
symbols: 3005 matched, 10277 with no counterpart in the index
edges:   11353 new, 0 upgraded from heuristic, 664 already known
         50833 reference(s) point outside the indexed repository
         2457 reference(s) the indexer attributed to a file rather than a definition were skipped
duration: 415ms
```

### Reading that report

**It never adds symbols.** A definition the compiler found that GraphLume has not
indexed is reported, not invented — writing symbols into a published index is
what the two-phase swap exists to prevent.

**A large "no counterpart" count is normal.** A compiler sees local variables,
struct fields and generated declarations that a tags-based extractor never
emits, which is why 10,277 of 13,477 above are unmatched with nothing wrong. Only
a very low match *rate* suggests the index and the working tree have diverged,
and the command says so when it does.

**References pointing outside the repository are normal too** — a call into a
third-party package has no symbol here to attach to. They are counted rather
than dropped silently, because otherwise "SCIP produced fewer edges than I
expected" is undiagnosable.

### When nothing matches

Paths are the usual failure. An index built in a container records paths like
`/build/repo/src/Main.java`. GraphLume reconciles those against its own file list
and reports how many documents matched; if that fraction is low it prints
examples. When they share a leading directory the repository does not have:

```bash
graphlume scip import index.scip --path-prefix src
```

An index that matches *nothing* is a hard error rather than an empty result,
because zero edges and no error is indistinguishable from a repository with no
relationships.

### Verifying the result

```bash
graphlume references updateStatus --min-confidence exact
graphlume doctor --verify-index
```

The first shows only compiler-proven facts. The second re-checks that every
`exact` edge in the store carries `source=compiler` — the invariant this whole
path exists to uphold, enforced in Go, in a SQL `CHECK`, and again here.

---

### `accuracy` — precision, recall and F1 on your repository

```bash
graphlume accuracy
graphlume accuracy --json
```

Once a compiler-backed index is imported, this adjudicates every heuristic
`CALLS` edge against it and reports precision, recall and F1 per language and
per confidence tier. Recall is restricted to call sites the compiler resolved
to exactly one definition, which is what makes the denominator sound: SCIP
records references, a superset of calls, and dividing by every reference would
penalise the resolver for correctly declining to emit a call edge at a type
annotation.

A language with no SCIP index imported reports `NOT MEASURED`. It is never
shown as 0% and never dropped from the table, because an unmeasured language
that reads like a measured one is the single failure a trust report cannot
survive. The numbers this project publishes, and how they were produced, are in
[accuracy.md](accuracy.md).

### `languages` — which languages resolve, and how far

`graphlume languages` prints how many languages sit in each tier and lists the
typed and resolved ones; `--format markdown` prints the full matrix, kept as the
[languages reference](reference/languages.md), with the compiler indexer that
proves each language and the route frameworks and ORMs recognised in its files.

The tiers are computed from what the parser can do at run time, so this output cannot
disagree with what the binary does. Read it before trusting an empty
relationship result: a `parsed`-tier language never produces a caller, and the
absence is a property of the tier, not of the code. `--verbose` lists the
parsed-tier grammars too.

---

## 19. SQL analysis limits

It is a recogniser, not a parser. It finds the statement's verb and the tables
it names, and stops. That is a deliberate boundary — a full multi-dialect parser
fails by silence, and a table that appears in no query looks exactly like a table
nobody uses.

- **Seen:** SQL in `.sql` files, and SQL in string literals in source, including
  multi-line forms (Go backticks, Java text blocks, Python triple quotes).
- **Reported with low confidence:** queries assembled at run time. The table is
  real and the verb is real; whether that exact statement executes as written is
  not something a static read can establish, so the edge is weakened rather than
  dropped.
- **Not seen:** queries built by an ORM's fluent API, stored procedures,
  triggers and views. `graphlume db` says so when it finds nothing.

Bound parameters (`?`, `$1`, `:id`) are **not** treated as signs of dynamic
assembly — they are how a safe query is written, and flagging them would
downgrade every correct call site in the repository.

---

---

## 20. Configuration and dependency reports

Two more commands over the same index. Both lead with the **mismatch** rather
than the inventory, because the inventory is the boring half: "you declare 47
settings" is a number, "three settings your code reads are declared nowhere" is
a deployment about to fail at start-up.

### `config` — settings, and what reads them

```bash
graphlume config          # the mismatches
graphlume config --all    # the full inventory
```

```
READ BUT NOT DECLARED (3) — a service that needs these and finds nothing fails at start-up
  API_KEY               3 reader(s)  sensitive (by name)
  DB_PASSWORD           1 reader(s)  sensitive (by name)
  PORT                  1 reader(s)

10 key(s) total: 2 declared and never read, 4 labelled sensitive by name.
```

**Values are never read.** Not masked, not truncated — never read at all. The
scanners stop at the delimiter, and no structure in the tool has a field to hold
a value; the database schema has no column for one either. That is a stronger
guarantee than redaction, because a redaction list can be wrong about a key
nobody anticipated, and a data structure with nowhere to put a value cannot leak
one. Keys are labelled sensitive from their **name**, which requires reading
nothing.

Declarations come from `.env`, YAML, JSON, TOML and `.properties`. Usage comes
from `os.Getenv`, `System.getenv`, `@Value("${...}")`, `os.environ`,
`process.env`, Viper and generic `config.Get` lookups.

One thing worth knowing: a setting declared as `database.url` in a YAML file and
read as `DATABASE_URL` from the environment is **one** key, not two. Every
twelve-factor service crosses that spelling boundary, and treating the two as
different would report the same setting as both unused and missing.

Not read: Kubernetes manifests, Helm values, Terraform and CI definitions. Each
is a schema of its own, and treating a Kubernetes manifest as flat configuration
produces keys like `spec.template.spec.containers` that no code ever looks up.

### `deps` — what is declared, and what is imported

```bash
graphlume deps            # the unimported ones
graphlume deps --all      # the full list
```

```
DECLARED BUT NOT IMPORTED (1)
  github.com/never/imported  v0.1.0  runtime  go.mod:7

  Check before removing: a package can be loaded by reflection, required by a
  build plugin, or imported under a name that differs from its distribution name.
```

Manifests, not lock files — `go.mod`, `package.json`, `pom.xml`,
`build.gradle`, `requirements.txt`, `pyproject.toml`, `Cargo.toml`. A lock file
is the resolved transitive closure, hundreds of packages most of which no line
of your code mentions; what a project depends on is a statement its authors
made.

The usage join is free: the indexer already records every import of every file,
so no second extraction pass is needed. Matching is ecosystem-aware, because the
relationship between a package name and what source writes differs per
ecosystem — `github.com/go-git/go-git/v5/plumbing` uses
`github.com/go-git/go-git/v5`, `lodash/fp` uses `lodash`, `serde_json::Value`
uses the `serde-json` crate.

Dependencies the manifest itself marks transitive — Go's `// indirect`, npm's
`peerDependencies` — are never flagged as unused. That would restate a fact the
manifest already makes.

**No vulnerability data, deliberately.** Spec §27 forbids inventing it, and a
scanner shipping an embedded advisory list is exactly that — stale the day it is
built. Versions are reported accurately so a real scanner can consume them; the
lookup belongs against a live database.

---

---

## 21. Deployment manifests

Source code cannot answer "which service does this code run in". That fact
lives in a compose file's build context or a Deployment's image, and nowhere
else.

```bash
graphlume infra                     # every deployment unit the index holds
graphlume infra --for src/api.go    # which unit does this file run in
graphlume infra --key DB_URL        # what does changing this key name restart
graphlume infra --keys              # every key name each unit sets
graphlume infra --disk              # scan the tree instead of the index
```

Read: Dockerfiles, Compose files, Kubernetes manifests, Helm charts, Terraform,
CloudFormation, GitHub workflows and GitLab CI. **Values are never printed**, and the guarantee is structural rather
than a filter: the extractor has no field a value fits in, and a Kubernetes
`Secret` is read as the key names it declares. What you get is "`DB_PASSWORD`,
from Secret `db-creds`", which is the half you can act on.

These facts are stored by `graphlume index`, so a service is a node in the same
graph as the code and a key name binds to the code that reads it. `--disk`
reads the working tree directly instead, which is right on a repository you
have just cloned and not indexed; the output says which of the two it is
reading, because they can disagree.

What could not be read is reported: a manifest that fails to parse is listed
with the reason, and Helm templates are reported as unrendered rather than
guessed at. Terraform is read as block headers only, never attribute values,
and CloudFormation as resources and the references between them.
**Not read:** systemd units, other CI systems, Pulumi and CDK programs.

```
$ graphlume infra
The index holds no deployment manifests. If you expected some, re-run 'graphlume index';
to check the working tree directly, run 'graphlume infra --disk'.
```

---

## 22. Architecture governance

```bash
graphlume arch                      # violations
graphlume arch --crossings          # every component-to-component dependency
graphlume arch --fail-on high       # non-zero exit for CI
graphlume arch adr                  # architecture decision records
```

### Why this is not a dependency linter

An import linter checks imports. This checks the **graph**, which includes
relationships no import reveals: an endpoint exposing a handler, a method
writing a table, a service reading a configuration key.

"The reporting module must not write the payments table" is an architectural
rule no import-based tool can see, because the write happens through a
repository class that reporting is perfectly entitled to call. GraphLume sees it
because M7 put the table in the graph.

### Components are declared, never inferred

```yaml
# .graphlume.yml
architecture:
  components:
    - name: controller
      include: ["src/main/java/com/pay/controller/**"]
    - name: service
      include: ["src/main/java/com/pay/service/**"]
    - name: repository
      include: ["src/main/java/com/pay/repository/**"]
  rules:
    - id: controllers-go-through-services
      description: Controllers must not reach the repository layer directly.
      from: [controller]
      allowed_to: [service]
      forbidden: [repository]
      severity: high
```

A component model GraphLume guessed would be a description of the code's current
shape, and checking code against a description of itself finds nothing by
construction. If nothing is declared, the command says so rather than reporting
zero violations — a pass mark nobody earned.

**These rules live in the repository's config even though that file is
untrusted.** That is a deliberate exception with a specific justification:
architecture rules are pure declarative data — path globs and component names,
matched by a hand-written matcher and never compiled as a regular expression, so
a hostile pattern cannot even cause catastrophic backtracking. Nothing in the
block selects a tool, a path to execute, or an argument. And it is where they
belong: a rule that lives in one contributor's home directory is a rule that is
not enforced.

### Reading the report

```
VIOLATIONS (1)
  SEVERITY  RULE                            CROSSING                                          EVIDENCE                       CONFIDENCE
  high      controllers-go-through-services  controller -> repository (handleCallback -> findById)  .../CallbackController.java:12  high
```

Every violation cites the file and line that causes it, and the **confidence of
the relationship**. That distinction matters: a violation inferred from a
`low`-confidence heuristic edge is a lead, one on a compiler-proven edge is a
fact. Presenting them identically makes the report either alarmist or
ignorable, and both end with it switched off.

Two coverage statements are printed with every run, because both silently weaken
the check:

- **Symbols in no declared component** were not checked at all. A forbidden
  dependency routed through one of them is invisible.
- **A component that matched nothing** means its include patterns are wrong, and
  every rule naming it has been silently inert.

Output is sorted deterministically — worst severity first, then location — so
this can live in CI and "did it get worse?" is answerable from a diff.

### `arch adr` — decision records

Lists ADRs from `docs/adr/`, `docs/decisions/` and the other conventional
locations, in both the Nygard and MADR formats.

An ADR is *why* a choice was made. Surfacing it is how "we deliberately use
optimistic locking here" survives contact with a refactor, instead of being
re-litigated from scratch every session.

GraphLume does not check whether an ADR is still **true**. A record saying the
system uses Postgres is evidence of a decision, not of the current state — the
graph is where you check the current state.

### Not covered

Deployment manifests, service registries and runtime traces, all listed as
sources in spec §26. Those describe a running system; this describes a
repository.

---

---

## 23. Runtime correlation

What actually ran, correlated against what could.

### `trace` — what actually ran

```bash
graphlume trace otel-export.json
```

Reads an exported OpenTelemetry or Jaeger trace and reports which indexed code it
reached. Static analysis says what *could* run; this says what *did*. An endpoint
the index knows and no span reached is either dead or untested, and both are
worth knowing before a refactor.

It reads an exported **file**, not a live collector. A service that must be
running for GraphLume to work is a service GraphLume has no business requiring, and
the export is the artefact CI already produces.

Every match reports **how** it was made, because they are not equally strong:

| Match | Evidence |
|---|---|
| `code-attribute` | OpenTelemetry `code.function` named the symbol outright |
| `route` | `http.route` matched an endpoint the index extracted |
| `table` | `db.sql.table` matched a table the index extracted |
| `name` | the span name matched a symbol name — weakest, and only when unique |

That last one is only attempted when nothing better exists, and only when the
name is unique in the index: a span called `handle` tells you nothing about which
of nine handlers ran.

Spans are **not persisted**. Runtime data ages out in hours while an index
describes a commit; storing them together would produce a graph whose edges are
true at different times, which is the most confusing thing a knowledge graph can
do. And "never reached" is always relative to the export you supplied — an
endpoint absent from one trace window is not dead code.

---

## 24. Documentation, export and the benchmark

Three ways to get the graph out, and one way to hold the context engine to a number.

### `docs` — architecture documentation derived from the graph

```bash
graphlume docs --out docs/generated
graphlume docs --check --out docs/generated   # non-zero if the committed copies drifted
```

Writes `ARCHITECTURE.md` and `CAPABILITIES.md` with Mermaid diagrams for
component dependencies, endpoint-to-table flows and inheritance. Every claim
cites the file and line it came from.

The distinction that justifies the command: this is **derived, not written**. A
component appears because the config declares it, an edge appears because an
indexer recorded it, and where the graph is silent the document says so instead
of guessing. A repository that declares no components is told that, rather than
being handed a component model invented from its directory names.

Output is deterministic — the same index regenerates byte-identical files — which
is what makes these committable and reviewable like any other artifact, and what
a model-written document, however fluent, cannot offer. `--check` is the CI form:
a change that alters the architecture without updating its documentation fails
the build rather than being noticed months later.

### `export` — the graph in a format other tools read

```bash
graphlume export --format dot | dot -Tsvg -o graph.svg
graphlume export --format graphml --out graph.graphml     # Gephi, yEd, Cytoscape
graphlume export --format json --out graph.json           # notebooks, jq, diffing
graphlume export --format csv --out edges.csv             # spreadsheets, pandas
```

Every format carries edge direction, and every format that can hold a
confidence does. A format that cannot hold something says so on stderr, so a
pipeline reading stdout is unaffected. `--min-confidence` drops facts below a
floor; the default `low` keeps everything. With `--out`, the file is written
beside its destination and renamed into place, so an interrupted export never
replaces a good artifact with a truncated one.

`graphlume licenses --check` is the one remaining command, and it is for
maintainers: it verifies `THIRD_PARTY.md` against the module graph, which CI
gates.

### `bench` — measured retrieval quality

```bash
graphlume bench fixtures/bench/payment.yml
graphlume bench fixtures/bench/payment.yml --fail-on-regression   # for CI
```

Runs hand-written cases through the context engine and scores what comes back.
This exists because every other claim about retrieval quality would otherwise be
an assertion.

```yaml
- id: idempotent-callback
  task: Add idempotency to payment callback processing
  expect: [CallbackController, TransactionService, TransactionRepository, transactions]
  forbid: [MarketingReport]
  max_tokens: 8000
```

**The `forbid` list is what makes the number mean something.** Recall alone is
trivially gamed by returning the whole repository, so a case names both what must
appear and what must not. A forbidden item retrieved is a precision failure, not
a rounding error — it is context an agent will read and act on.

`max_tokens` matters for the same reason: a pack that contains everything is not
a good pack.

What this does **not** measure: whether an agent completed the task. Only whether
the context contained what a human said it should. Conflating those would be the
most flattering possible mistake.

---

## 25. Configuration reference

GraphLume reads two files with **deliberately different trust levels**. Which file
a setting lives in is a security decision, not an organisational one — see
[security.md](security.md) and
[architecture.md](architecture.md#the-trust-domain-split-is-a-security-boundary).

### The short version

| | `.graphlume.yml` | `~/.config/graphlume/config.yml` |
|---|---|---|
| Location | Repository root, committed | User's config dir, never in a repo |
| Trust | **Untrusted** — attacker-supplied when you clone | **Trusted** — only the machine owner writes it |
| Controls | What gets **indexed** | What gets **executed** |
| Unknown keys | **Parse error** (see below) | Ignored |
| Can it weaken a default? | No. Excludes are additive; redaction is not expressible at all | Yes — it is yours |

The repository file structurally cannot express execution settings: the fields do
not exist on `config.RepoConfig`. Attempting one is loud, not silent. `status`
warns on stderr, uses the defaults and still exits 0, so you can see the state
of a project whose config is broken, and `doctor` warns the same way and fails
with exit 2; `index`, `resolve` and the query commands refuse with exit 1:

```
$ graphlume status
warning: the configuration could not be read, so the defaults are used: repo config: parse .graphlume.yml: invalid value: line 1: field accuracy not found in type config.RepoConfig
Project:          shop
...
$ graphlume index
error: repo config: parse .graphlume.yml: invalid value: line 1: field accuracy not found in type config.RepoConfig
$ echo $?
1
```

### `.graphlume.yml` — every key that exists

```yaml
project:
  name: payment-platform        # string. Defaults to the directory basename

index:
  include: ["**"]               # []string. REPLACES the default ["**"]
  exclude: ["generated/**"]     # []string. ADDED to the defaults; cannot remove them
  language_overrides:           # map glob -> language. The LAST matching entry wins
    "*.h": c                    #   every header is C ...
    "ios/**/*.h": objc          #   ... except under ios/
    "third_party/**": none      #   recorded, never parsed
  max_file_bytes: 2097152       # int. Default 2 MiB. Larger files are recorded
                                #   as skipped; must be 1 KiB..8 MiB
  auto_compact: true            # bool. Default true. false keeps writes from
                                #   giving the index file's free space back
  include_data_dumps: false     # bool. Default false. true indexes SQL that is
                                #   only rows, and data files over the size limit
  submodules: false             # bool. Default false. true walks into git submodule
                                #   checkouts; linked worktrees are never walked
  capture: [fields, io]         # []string. Default: every family. Listed families are
                                #   kept, the rest are not indexed ([] keeps none).
                                #   fields: field nodes. io: table reads and writes,
                                #   event publish/consume, outbound HTTP calls.
                                #   A change re-extracts every file on the next
                                #   update; an answer that reads a left-out family
                                #   leads INCOMPLETE
  incremental_engine: v1        # v1 | v2. v2: stable symbol ids and bounded
                                #   re-resolution on an incremental pass; off for one release
  atomic_pass_files: 200        # int. Default 200. An incremental pass over at most
                                #   this many changed files, estimated to fit
                                #   atomic_pass_budget, commits as one transaction:
                                #   readers see the index before it or after it.
                                #   Larger passes apply in slices and answers say
                                #   "index updating: N of M files". 0 turns it off.
                                #   At most 1000; a larger value reads as 1000
  atomic_pass_budget: 2s        # duration. Default 2s. A pass past twice this
                                #   commits what it has and goes on in slices.
                                #   At most 10s; a longer one reads as 10s
  go_goos: [windows]            # list, up to 8. Extra GOOS values the Go type check
                                #   also loads; a file that only builds there gets
                                #   compiler-proved edges. Default: the host only
  go_build_tags: [integration]  # list, up to 8. Extra build tags for those
                                #   variants. Files no variant accepts are listed
                                #   as unchecked in answers

engine:                         # behaviour that ships off for one release
  edge_correctness: false       # bool. Fewer exact claims, fewer test matches
  gotypes_scope: full           # full | affected. affected re-checks only the Go
                                #   packages an edit can change

languages: [java, go]           # []string. Parsed and validated; not yet consumed
capabilities: [code, impact]    # []string. Default ["code"]. Reported by `status`

context:                        # bounds every pack `query` and `compile` assemble
  max_files: 20                 # int, must be >= 1
  max_symbols: 100              # int
  max_lines: 5000               # int
  max_graph_depth: 3            # int, must be 1..10

mcp:
  profile: minimal              # minimal | standard | full | compact | frontdoor
  structured_content: false     # bool. true: compact and minimal also send structuredContent and output schemas

workspaces:                     # sparse workspaces for --workspace <name>
  - name: orders                # string, unique
    roots: [services/orders]    # []string. Repository-relative; may not leave the repository

estate: graphlume.system.yml    # estate file the MCP estate tool reads; inside the repository

deps:
  max_mb: 20                    # int. May lower the user config's deps.max_mb, never raise it

restrictions:                   # may only tighten; a relaxing value is reported and ignored
  allow_network_downloads: false
  allow_repo_build: false
  enforce_audit_redaction: true
  allowed_model_sha256: []
  allowed_model_hosts: []

semantic: {}                    # accepted and ignored with a warning: semantic search is a
                                #   decision about the machine, made in the user config
policy: {}                      # rules for policy check and ci check; see Policy
architecture: {}                # components and rules; see Architecture governance
```

There is no `storage:` key here: it is user config only, and in
`.graphlume.yml` it is a parse error like any other unknown key.

`workspaces` can only narrow what is indexed: `--workspace orders` adds the
sibling members the manifests declare to `index.exclude`. A workspace of the
same name in your user config wins over this one.

There is no `security` key, and writing one is a parse error: redaction is
unconditional and cannot be switched. See
[What is wired up](#what-is-wired-up-and-what-is-not) below.

There is also no `architecture` example here because it is a section of its own;
see [Architecture governance](#22-architecture-governance).

Defaults, from `config.Defaults()`:

| Key | Default |
|---|---|
| `index.include` | `["**"]` |
| `index.exclude` | `.git/**`, `node_modules/**`, `vendor/**`, `target/**`, `build/**`, `dist/**`, `coverage/**`, `.graphlume/**`, `**/*.min.js`, `**/*.lock`, `**/testdata/**` |
| `capabilities` | `["code"]` |
| `context.max_files` | 20 |
| `context.max_symbols` | 100 |
| `context.max_lines` | 5000 |
| `context.max_graph_depth` | 3 |
| `mcp.profile` | `minimal` |
| `mcp.structured_content` | `false` |
| `deps.max_mb` | the user config's value (50) |

One asymmetry to understand: `index.include` **replaces** the default when
non-empty; `index.exclude` **appends** to it. That is the point — a repository
can add exclusions but can never un-exclude `.git` or `node_modules`. Negated
exclude patterns (`!...`) are discarded rather than honoured. Dependency and
cache directories (`node_modules`, `venv`, `.venv`, `__pycache__`, `Pods`,
`DerivedData`) are left out at any depth even when git tracks files in them;
the build-output names (`target`, `build`, `dist`, `obj`, `out`) are left out
only where git tracks no file, since such a directory is often source.

A repository can also lower your limits but never raise them. `context.max_files`,
`max_symbols`, `max_lines` and `max_graph_depth` may also be set in your user
config; the result is the smaller of your value and the repository's, and a
repository's value is capped at 200 files, 2000 symbols and 20000 lines whether
or not you set one. `mcp.profile`, `capabilities`, `engine.gotypes_scope` and
`index.incremental_engine` in your user config win over the repository's, and a
repository can never select the `full` profile. Each value lowered or ignored is
printed as a warning by every command, `doctor` and `status` included.

#### Hidden files and directories

A name that begins with a dot is two different things. `.github/workflows/ci.yml`,
`.eslintrc.js` and `.env.example` are configuration a project commits and
reviews. `.venv/`, `.idea/`, `.DS_Store` and a `.syms.json` some tool left behind
are state an editor or a tool keeps beside the code. The second kind is not
indexed.

| | Rule | Examples |
|---|---|---|
| Hidden directory | **Not indexed**, unless it is one that holds project automation or configuration | Indexed: `.github`, `.gitlab`, `.gitea`, `.forgejo`, `.circleci`, `.buildkite`, `.azuredevops`, `.azure-pipelines`, `.woodpecker`, `.tekton`, `.devcontainer`, `.husky`, `.cargo`, `.mvn`, `.config`, `.storybook`, `.changeset`, `.well-known`. Not indexed: `.venv`, `.idea`, `.vscode`, `.cache`, `.next`, `.tox`, `.gradle`, `.terraform`, `.claude`, and any other |
| Hidden file | **Indexed**, unless it is recognisably scratch | Indexed: `.env`, `.env.production`, `.gitignore`, `.eslintrc.js`, `.eslintrc.json`, `.gitlab-ci.yml`, `.golangci.yml`, `.rustfmt.toml`, `.editorconfig`, `.mcp.json`. Not indexed: `.syms.json` and other hidden `.json`, `.jsonl`, `.log`, `.tmp`, `.bak`, `.swp`, `.pid`, `.lock`, `.db`, `.cache` files; editor leftovers `.#name`, `._name`, `.name~`; `.DS_Store`, `.coverage`, `.eslintcache` |
| `.git`, `.graphlume` | **Never indexed**, at any depth, whatever the configuration says | |

A hidden JSON file is kept when it is configuration: named like a run-control
file (`.eslintrc.json`, `.babelrc.json`, `.c8rc.json`) or one of `.mcp.json`,
`.cspell.json`, `.markdownlint.json`, `.devcontainer.json`, `.jscpd.json`,
`.luarc.json`, `.release-please-manifest.json`. The lists are in
`internal/acquire/fs/hidden.go`.

The two halves lean opposite ways on purpose. Nearly every hidden directory is
tool state, and descending one by mistake can double an index (a virtual
environment, an agent's worktrees), so directories are opt-in. Hidden files are
mostly configuration, and leaving out `.gitlab-ci.yml` or `.env.example` would
silently empty `graphlume infra` and `graphlume config`, so files are opt-out.

Both directions are yours to change in `.graphlume.yml`:

```yaml
index:
  # Keep "**": setting include replaces the default list.
  include: ["**", ".claude/**", ".syms.json", "**/.meta/*.json"]
  exclude: [".github/**", ".*.yml"]
```

- `index.exclude` removes more, hidden or not.
- `index.include` brings a hidden name back when a pattern component that
  itself begins with a dot matches it. As in a shell, `*` and `**` do not match
  a hidden name, so the default `**` does not undo the rule, and `.claude/**`
  brings back `.claude` and what is visible inside it but not the hidden entries
  further down. `.*` asks for every hidden name. Naming a hidden directory opens
  it; the visible files inside are then matched against the whole include list.

What this rule leaves out is not recorded in the index, in the same way
`node_modules` is not. `graphlume watch` applies the same rule when it decides
which directories to watch.

`max_graph_depth` outside 1..10 is rejected with an explanation, because
unbounded traversal is a denial-of-service on a large repository:

```
error: context.max_graph_depth 50: want 1..10 (unbounded traversal is a DoS on large repos)
```

#### `index.language_overrides`

For the files [language detection](#how-a-files-language-is-decided) cannot
settle, or settles wrongly. A mapping from a glob to a language:

```yaml
index:
  language_overrides:
    "*.h": cpp                      # a C++ project whose headers carry no C++ marker
    "legacy/matlab/**/*.m": matlab  # among Objective-C sources
    "*.component.html": angular     # a grammar no extension reaches
    "vendor-data/**": none          # not source: record the files, parse nothing
```

- **Globs** are the ones `index.include` and `index.exclude` take: a pattern
  with no `/` matches at any depth, one with a `/` is anchored at the repository
  root, and `**` spans directories.
- **The last matching entry wins**, as in `.gitattributes`, so write the broad
  rule first and narrow it below. Order in the file is kept.
- **A language** is a grammar name as `graphlume languages --verbose` prints it
  (`cpp`, `objc`, `fsharp`, `c_sharp`), or a common spelling of one (`C++`,
  `Objective-C`, `F#`). `none` marks the files as having no grammar: they are
  recorded as skipped and never parsed. `text` indexes them for `search`
  alone.
- An override **beats everything else**, including an unambiguous extension, and
  the file's content is not consulted. The file is recorded with
  `detected_by = 'override'`.
- A name no grammar has, or a negated glob, is an **error** when the repository
  is indexed, not a setting that is quietly ignored:

  ```
  error: walker: index.language_overrides: "objective-sea" names no language GraphLume has a grammar for (pattern "*.m"); ...
  ```

- At most 256 entries.

The file is untrusted, like the rest of `.graphlume.yml`, and this key is safe
there for the same reason architecture rules are: it is data. A glob is never
compiled as a regular expression and the value can only name a grammar already
compiled in. The worst a hostile entry does is route files to the wrong grammar,
which costs the symbols in those files.

#### What is wired up, and what is not

An honest note, kept current against the code rather than against the last time
someone wrote this paragraph.

**Consulted:**

- `project.name`, `index.include`, `index.exclude` — drive discovery.
- `index.language_overrides` — decides the grammar for the files it matches,
  ahead of every detection rule.
- `mcp.profile` — selects the tool set `graphlume serve` exposes.
- `mcp.structured_content` — `compact` and `minimal` answer an MCP client in
  text alone; `true` here (or in your user config) makes them send
  `structuredContent` and advertise output schemas as `standard` and `full` do.
- `capabilities` — validated and displayed by `graphlume status`.
- `context.max_files`, `max_symbols`, `max_lines`, `max_graph_depth` — become the
  budget for every pack `graphlume query`, `graphlume compile` and `graphlume bench`
  assemble. A test pins this (`TestContextLimitsReachTheAssemblerBudget`).
- `architecture` — components and rules, checked by `graphlume arch`.

**Not consulted:**

- `languages` is parsed, validated and stored, and no shipped code path reads it.
  A name no grammar exists for is refused by `config validate` and by `index`.
  Language selection today follows from what the parsers recognise in the files
  discovery finds, not from this list.
- The `context.*` limits do **not** reach the MCP server. `graphlume serve` builds
  its packs from the compiled-in defaults, so an agent gets `max_files: 20`
  whatever the repository configured. Use the CLI if the limits matter to you.

**Removed:** `security.redact_secrets`. It is now a parse error rather than a key
that quietly does nothing. Redaction of secrets is unconditional — every file's
text passes through `security.RedactFile` before a search row is written — and it
was never switchable: the old field honoured only `true`, which was already the
behaviour, and ignored `false` so that a cloned repository could not disable
redaction of its own secrets. If your `.graphlume.yml` sets it, delete the two
lines; nothing about your index changes.

### `~/.config/graphlume/config.yml` — every key that exists

```yaml
accuracy:
  mode: auto                    # fast | auto | exact
  enrichment: background        # background | foreground: where resolve runs compiler indexers at a terminal
  calibrated_tiers: false       # bool. Apply this release's measured tier per language and rule
  indexers:
    provision: prompt           # never | prompt | auto
    runner: native              # native | docker
    containers: [java]          # []string. Languages indexed in a container whatever runner says
    repo_builds:                # repositories whose own build you agreed to run, per language
      - path: /Users/me/src/shop
        languages: [java]
        identity:               # written by setup: the repository the yes was given for
          root_commit: 3f2a9c…  # first-parent root of HEAD's history
          origin: github.com/me/shop # origin remote, normalised
          inode: 1234567        # repository root directory's inode (0 on Windows)
    languages: [java, go]       # []string
    ci_proved:                  # repositories and languages you answered "CI only" for
      - path: /Users/me/src/shop
        languages: [java]
        identity:               # same shape as under repo_builds
          root_commit: 3f2a9c…
          origin: github.com/me/shop
          inode: 1234567
    timeout: "10m"              # Go duration string. Bounds one indexer subprocess
    mount_local_artifacts: false # bool. Give a containerised build the host's ~/.m2
    max_parallel: 2             # int. Compiler indexers run at once (default: half the CPUs, 2 to 4)
    node_heap_mb: 0             # int. Node heap for scip-typescript / scip-python (0 = tool default)
    max_fold_modules: 200       # int. Modules of one Maven, Gradle or solution build folded into its root run
    pass_env: []                # list. Extra variables passed to indexers and language servers
    container_memory: 4g        # docker --memory for every indexer container
    container_cpus: "2"         # docker --cpus for every indexer container
    jvm_cache_max: 5g           # Cap on the JVM home's Maven/Gradle/coursier caches, enforced by `workspace prune`
    npm_install: native         # native | npm | npm-ci. How npm-distributed indexers are installed
    managed_node: false         # bool. Let GraphLume download its own pinned Node for the indexers
    container_workcopy: false   # bool. Run a containerised build on a disposable copy of the repository
    java_network: false         # bool. Give the containerised Java build a network (default: --network=none)
    java_offline: false         # bool. With java_network: no network again once one build has filled the cache
    vue_mirrors: beside         # beside | shadow. Where .vue mirrors are written
    streaming_proof: false      # bool. Apply each project's proof as soon as it is imported
    declined: []                # []string. Setup offers you said no to in `graphlume init`
allow_edits: false              # bool. Let the MCP edit actions write (as serve --allow-edits)
estate: /Users/me/estate.yml    # estate file for the MCP estate tool, absolute or relative to this file
prompt_grounding:
  enabled: false                # bool. GRAPHLUME_PROMPT_GROUNDING overrides it
  mode: auto                    # off | auto | always
  max_tokens: 1200
  timeout_ms: 200               # 50..5000
  include_diff: true
semantic:                       # written by `graphlume semantic enable`; see semantic search
  enabled: false
  model: ""
  consented_sha256: ""
  max_symbols: 300000
  experimental_context: false   # bool. Let context packs seed from semantic hits
  declined_sha256: ""
serve:
  stateless: false              # bool. serve --http keeps no sessions (as --stateless)
  allow_any_root: false         # bool. a serve tool's root may name any registered repository (as --allow-any-root)
sync:
  interval: 5m                  # duration. serve --all --sync fetches and updates each repository this often (0 = only on a push webhook)
ui:
  idle_exit: 8h                 # duration. The portal hub exits after this long with no request (0 = never)
pull:
  workflow: ""                  # workflow file index pull and scip pull accept artifacts from
audit:
  max_mb: 100                   # rotate the audit log past this size
  max_backups: 0                # rotated files kept (0 keeps them all)
  retention_days: 0             # remove rotated files older than this (0 keeps them)
  compliance: false             # bool. Needs retention_days 0 or >= 365; a server answers 503 while the log cannot be written
  syslog: ""                    # udp://host:514, tcp://host:6514 or unix:///dev/log: also send each audit line as RFC 5424 (see docs/audit-fields.md)
  otlp_endpoint: ""             # http://host:4318: also send each audit line to an OTLP/HTTP collector as a log record
  export_file: ""               # also append each audit line to this JSON-lines file, schema graphlume.audit/v1; env GRAPHLUME_AUDIT_EXPORT_FILE wins
restrictions:                   # the same keys as in .graphlume.yml; may tighten the OS policy and environment, never relax them
  allow_network_downloads: true
  allow_repo_build: true
  enforce_audit_redaction: false
  allowed_model_sha256: []
  allowed_model_hosts: []
deps:
  max_mb: 50                    # size cap of .graphlume/deps.db, in MiB
storage:                        # process-wide SQLite settings; all off by default
  ofd_locking: false            # bool. Linux: OFD locks survive a stray close(2). Env GRAPHLUME_SQLITE_OFD_LOCK wins
  fdatasync: false              # bool. Linux/FreeBSD/illumos/NetBSD: commit with fdatasync. Env GRAPHLUME_SQLITE_FDATASYNC wins
  publish: atomic               # atomic | flip. flip: old revision removed after publishing, in short steps
  batch_max_age: ""             # duration, e.g. 250ms. A write batch commits when this old even if not full; unset = off
  file_text: inline             # accepted for older configs; changes nothing (text is always in file_blobs)
  allow_network_fs: false       # bool. Keep the index in the checkout even on a network file system (default: ~/.cache/graphlume/idx/<hash>/)
  shared: true                  # bool. Share committed indexes across a repository's worktrees and clones. Env GRAPHLUME_SHARED_STORE wins
freshness:                      # how processes share an index
  async_refresh: false          # bool. Answer a tool call without waiting for the edit check (may miss an edit just made)
  writer_lease: true            # bool. One serve per repository writes the index; the others read
  fair_lock: true               # bool. Writers waiting for reindex.lock take it in priority order
  max_watch_dirs: 0             # most directories watch and serve watch; 0 keeps 8192
watch:
  max_defer: 10m                # longest a refresh waits on battery below 20% or thermal pressure; 0 never waits
workspaces:                     # sparse workspaces for --workspace <name>
  - name: orders
    roots: [services/orders, libs/money]
    repo: /Users/me/src/shop    # optional: only this repository (absolute, or relative to this file)
# The keys below may also be set in .graphlume.yml. Here they are your own
# choice: a repository can lower a context budget, never raise it, and cannot
# override the other four.
context:                        # budgets every pack may spend; the smaller of yours and the repository's applies
  max_files: 20                 # int, must be >= 1
  max_symbols: 100              # int
  max_lines: 5000               # int
  max_graph_depth: 3            # int, must be 1..10
mcp:
  profile: minimal              # minimal | standard | full | compact | frontdoor. Wins over the repository's
  structured_content: false     # bool. true here or in the repository turns it on
capabilities: [code, impact]    # []string. Wins over the repository's
engine:
  gotypes_scope: full           # full | affected. Wins over the repository's
index:
  incremental_engine: v1        # v1 | v2. Wins over the repository's
  location: checkout            # checkout | user. User config only. user: a checkout shared between users (read-only, or owned by another uid) keeps its index in ~/.graphlume/stores/<key>/ and is never written
```

| Key | Default | Meaning |
|---|---|---|
| `accuracy.mode` | `auto` | `fast`: tree-sitter only. `auto`: compiler-backed where a toolchain exists. `exact`: compiler-backed everywhere, fails loudly otherwise |
| `accuracy.indexers.provision` | `prompt` | `never`: download nothing. `prompt`: ask before each download. `auto`: download without asking, checksums still verified |
| `accuracy.indexers.runner` | `native` | `native` or `docker`, for every language |
| `accuracy.indexers.repo_builds` | unset | Written by `graphlume init` when you agree to index Java by running a repository's Maven or Gradle build: asked once per repository, then `resolve` runs scip-java there, natively or in a container, without `--allow-repo-build`. The answer records the repository's identity (root commit, origin, directory inode); a different repository at the same path is asked again. User config only; a repository cannot grant itself this |
| `accuracy.indexers.containers` | unset | `java`, `typescript` or `python`: these run in a container and the rest keep `runner`. `graphlume init` adds `java` when you accept the offer. Java in a container still asks for the per-repository build consent (`repo_builds`) |
| `accuracy.indexers.languages` | unset | Restrict which languages get compiler-backed indexing |
| `accuracy.indexers.timeout` | `10m` | Bounds one indexer subprocess. Applied to the resolved config; an unparseable duration falls back to the default |
| `accuracy.indexers.java_network` | `false` | Gives the containerised Java build a network. Off, the container runs with `--network=none` and Maven or Gradle resolve offline, so a build whose dependencies, wrapper distribution or own `lsif-java.json` JVM are not already cached fails; the JDKs the image builds on are fetched once by a separate container that does not see the repository, so a build with nothing else to download needs no network. Turn it on for the runs that have to download; with `container_workcopy: true` the downloads are kept and later runs work without it. User config only |
| `accuracy.indexers.mount_local_artifacts` | `false` | Lets a containerised build read and write your `~/.m2`. Off by default: it hands an untrusted repository's build one directory of your machine |
| `accuracy.calibrated_tiers` | `false` | Gives each resolver edge the tier its rule measured against compiler truth in this release's calibration table instead of the rule's built-in tier. Compiler-proved edges never change. Turning it on can move edges between `high`, `medium` and `low`, so `--min-confidence` answers can change. User config only |
| `accuracy.indexers.max_parallel` | half the CPUs, at least 2 and at most 4 (1 on a one-CPU machine) | How many compiler indexers run at the same time during `resolve`. Above 1, installs still happen one at a time and results keep plan order. Each scip-typescript or scip-python run holds its own Node heap, so raise this only with memory to spare |
| `accuracy.indexers.node_heap_mb` | unset | Node heap size, in MB, for the Node-based indexers |
| `accuracy.indexers.max_fold_modules` | `200` | How many modules of one Maven reactor, Gradle multi-project build or .sln/.slnx solution are folded into the root's single indexer run. Modules past the cap stay separate runs |
| `accuracy.indexers.pass_env` | empty | Environment variables passed to indexers and language servers beyond the built-in allow-list (PATH, HOME, USER, locale, temporary directories, proxy and CA settings, toolchain locations). `GRAPHLUME_*`, `*_TOKEN`, `*_SECRET*`, `*_PASSWORD`, `AWS_*`, `AZURE_*` and `GOOGLE_*` are never passed, whatever this lists. User config only |
| `deps.max_mb` | `50` | Size cap, in MiB, of the signatures `.graphlume/deps.db` keeps for the dependencies a repository imports and pins directly. Past it the least recently used packages are evicted, in the same transaction that adds a new one. A repository's `.graphlume.yml` can lower it and never raise it; a larger value, 0 or a negative one there is ignored with a warning |
| `freshness.max_watch_dirs` | `0` (8192) | The most directories `watch`, and the watcher `serve` runs, will place a watch on; past it the watcher refuses to start with `watched directory limit exceeded`. Raise it only after raising the OS budget it protects (`fs.inotify.max_user_watches` on Linux, the open-file limit on macOS). 1 to 1,000,000; 0 keeps the default. User config only |
| `watch.max_defer` | `10m` | The longest `watch` (and the watcher `serve` runs) holds back an index refresh while the machine is on battery below 20% or under thermal pressure. The watcher says why it is waiting, and refreshes once the wait ends or the machine recovers. A duration such as `10m`; `0` never waits. User config only |
| `storage.ofd_locking` | `false` | Linux only. Database-file locks become Open File Description locks, which a `close(2)` of another descriptor of the file elsewhere in the process cannot drop. The `-shm` locks stay POSIX. Elsewhere it is ignored. |
| `storage.fdatasync` | `false` | Commits sync with `fdatasync(2)` instead of `fsync(2)` on Linux, FreeBSD, illumos and NetBSD: as durable, often faster. A seccomp profile that allows `fsync` but not `fdatasync` would fail every commit. |
| `storage.publish` | `flip` | Publishing a new revision only switches which one is current; the previous revision is removed afterwards in short transactions that aim at 200 ms each, so other writers never wait behind a publish for as long as the old revision takes to delete. Until removal finishes the index holds both revisions on disk; a removal that was interrupted is finished by the next command that writes. `atomic` deletes the previous revision inside the publishing transaction, which then holds the write lock for that long (10 s on an index of 1,300 files and 120,000 relationships). |
| `storage.batch_max_age` | unset | A duration such as `250ms`. An index write batch (1,000 rows) also commits once it has been open that long, so a slow parse cannot hold the write lock, or let the WAL grow, for as long as it takes to fill a batch. Unset keeps commits at 1,000 rows only. |
| `storage.file_text` | `inline` | Accepted for configs written for earlier releases, and changes nothing. Every index keeps each file's text once, zstd-compressed, in `file_blobs`; `files_fts` indexes it without keeping a copy, and `search` reads the text back from `file_blobs`. |
| `storage.allow_network_fs` | `false` | On a network file system (NFS, SMB, a Windows UNC path or mapped network drive) the index lives in `~/.cache/graphlume/idx/<hash of the project root>/index.db` on this machine's disk, because SQLite's locks and shared memory are unreliable over a network; the registry records that path. `true` keeps it in `.graphlume/` of the checkout. |
| `storage.shared` | `true` | `graphlume init --index` on a clean checkout publishes a read-only copy of its index to `~/.graphlume/stores/<key>/`, one store per repository (keyed by its `origin` URL, or its first commit without one) and one copy per commit and settings. A new worktree or clone of the same repository then starts its index from the copy for `HEAD`, or for the nearest of its last 200 ancestors, and indexes only what differs. A new worktree starts from the live index of another worktree instead when that one is nearer (fewer files differ between the two commits): a checkout with uncommitted work never publishes a copy, so its live index is often the only recent one. It must have been made under the same `.graphlume.yml`, and edits it holds that were not committed do not reach the new index. An index is used only if this machine stamped it, and a store another user owns or can write is refused. `.graphlume/store.json` names the checkout's store. Committed indexes no branch tip's newest 3 need and older than 30 days are pruned once a day. The store also holds the parse cache (`parse/`): what parsing a file yielded, keyed by its content, path and the extractors' identity, so `index`, hook refreshes and `watch` do not parse again a file whose bytes were parsed before (after a branch switch back, in another worktree). The same daily prune drops its oldest packs past 1 GiB and the caches of other GraphLume versions unused for 7 days. `false` keeps every index in its checkout only, as before, and turns off the parse cache and the post-checkout seeding of a new worktree. |
| `accuracy.indexers.declined` | unset | The guided setup in `graphlume init` writes here each offer you answered no to (`toolchain:dotnet`, `indexer:scip-python`, `repo-build:<directory>`), so it is offered again only at a terminal, with no as the default (Enter keeps it skipped). `graphlume indexers install --ask-again` empties it |

Every `storage.*` key is read from the user config's `storage:` block only; a
`.graphlume.yml` has no `storage:` key. Only `GRAPHLUME_SQLITE_OFD_LOCK`,
`GRAPHLUME_SQLITE_FDATASYNC` and `GRAPHLUME_SHARED_STORE`
(`1`/`true`/`yes`/`on` or `0`/`false`/`no`/`off`) override the file; no other
`storage.*` key has an environment variable.

**The WAL stays bounded.** Whatever these keys say, the write-ahead log
(`index.db-wal`) is watched while the index is open for writing: once it passes
16 MiB, with automatic checkpoints on, a `RESTART` checkpoint resets it, which
waits briefly for the readers (MCP server, portal, queries) that were active to
finish and never lets overlapping short reads keep the log growing. With four
readers issuing back-to-back queries against a writer committing 200 KiB at a
time the log peaks near 17 MiB (it grew to 3.7 GB before). The bound the test
suite asserts is 128 MiB.

The defaults are deliberately conservative: heuristics rather than executing
builds, prompting rather than downloading.

**Honest note on `accuracy.mode`.** The mode is a real decision under `graphlume
indexers`: `fast` plans and runs nothing, `auto` runs the indexers whose
toolchain is present and skips the rest, and `exact` refuses to start when a
detected language cannot be compiler-indexed, naming the language and the missing
tool. It is **not** consulted by `graphlume index`, which records the mode on the
run for provenance and never calls the orchestrator. So `exact` does not make an
ordinary index fail; it makes `graphlume indexers install` fail. Compiler-proven
edges enter the graph through `graphlume scip import`, which you run on the
`.scip` files `graphlume indexers install` produces.

### Where the user config lives

`os.UserConfigDir()` + `graphlume/config.yml`:

| OS | Path |
|---|---|
| Linux | `~/.config/graphlume/config.yml` |
| macOS | `~/Library/Application Support/graphlume/config.yml` |
| Windows | `%AppData%\graphlume\config.yml` |

`GRAPHLUME_CONFIG_HOME` overrides the directory:
`$GRAPHLUME_CONFIG_HOME/config.yml`. It is one of several environment
variables GraphLume reads (`GRAPHLUME_OFFLINE`, `GRAPHLUME_CA_FILE`,
`GRAPHLUME_PROMPT_GROUNDING`, `GRAPHLUME_SQLITE_OFD_LOCK` and others); the
[user guide](USER_GUIDE.md) lists them all.

`graphlume doctor` reports which one was found:

```
[ok  ]  user config   using defaults (no user config)
[ok  ]  user config   /Users/you/Library/Application Support/graphlume/config.yml
```

### Precedence

Defaults, then user config (trusted), then repository config (untrusted, and
structurally unable to reach execution settings). The resolved config is then
validated as a whole.

---

## 26. Worked paths

Four common jobs, each a numbered sequence you can stop reading when you have what you came for. Every command below has been run; the output blocks are real.

| You are | Go to |
|---|---|
| Wiring GraphLume into an AI coding agent | [Path A](#path-a--wire-it-into-an-agent) |
| Planning a refactor and you want the blast radius | [Path B](#path-b--blast-radius-before-a-refactor) |
| Enforcing architecture in CI | [Path C](#path-c--enforce-architecture-in-ci) |
| Evaluating whether the accuracy claims are real | [Path D](#path-d--check-whether-the-accuracy-is-real) |

#### The prelude every path needs

All four paths start the same way, because everything GraphLume answers is
answered from an index.

```bash
go build -tags "$(scripts/grammar-tags.sh)" -o graphlume ./cmd/graphlume   # or use an installed release
graphlume init                          # creates .graphlume/, applies the schema
graphlume index                         # walks and parses; incremental after the first run
graphlume resolve                       # binds references into a call graph
```

`resolve` is a separate step and not an oversight. Indexing extracts references
but cannot bind them: binding needs the complete symbol table, which does not
exist until every file has been parsed. Skip it and the relationship queries
have nothing to search — they will tell you so rather than return an empty
answer.

Real output, on a copy of this repository's own working tree:

```
$ graphlume index
  Files:         422 indexed, 54 skipped (476 discovered)
  Symbols:       6259
  References:    29506 (bound by `graphlume resolve`)
  Imports:       2063
  Duration:      10026ms

$ graphlume resolve
  References:  29506
  Resolved:    12062 (40.9%)
    by confidence:
      high:    9714
      medium:  133
      low:     2215
  Ambiguous:   2063
  Unresolved:  15381  (no definition of that name is indexed: code outside this
               repository, or code in it that the index did not extract)
  Edges:       11720  (one per caller and definition; references between the same pair share one)
```

40.9% is the honest number for a heuristic pass over a repository whose
dependencies live outside it, and GraphLume prints it on every empty relationship
result rather than letting you read "no callers" as "nothing calls this". If you
want that number higher, Path D is where you make the compiler do the work.

Depth: [Indexing in detail](#17-indexing-in-detail) and
[→ Read an answer](#5-read-an-answer).

---

### Path A — wire it into an agent

The point of GraphLume is that an agent asks one question instead of running a
dozen exploratory greps. This is the shortest route to that.

**1. Do the prelude above.**

**2. See what the agent will be given.**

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

Seven, not forty. Every exposed tool's schema is injected into the agent's
context on **every** request, so a large tool surface spends the very context
this tool exists to save. That is a product decision, argued in
`internal/mcp/server.go`; see [NON-GOALS.md](NON-GOALS.md#it-does-not-widen-its-mcp-tool-surface).
`mcp.profile` in `.graphlume.yml` takes `minimal` (default), `standard` or `full`.

**3. Register the server.**

```bash
claude mcp add graphlume -- graphlume --project /path/to/repo serve
```

The index is opened read-only for serving: an agent session must not be able to
mutate the index it is querying.

**4. Look at what `context` actually returns, without an agent in the
loop.** This is the fastest way to find out why an agent got a wrong answer.

```bash
graphlume context "Add secret redaction to MCP responses"
```

Every item carries the reason it earned its tokens — `named by the task`,
`1 hop from what the task names (call graph, high)`,
`regression coverage for X, matched by test naming convention`. Add
`--show-excluded` and it also prints what it considered and cut, with the reason.
An engine that cannot tell you what it left out is one you cannot debug.

**5. Keep it current while you work.**

```bash
graphlume watch          # debounced, coalesced; the index stays queryable throughout
```

**You are done when** the agent answers a question about your repository without
reading files. If it does not, `graphlume context "<the same task>"` shows you
exactly what it was handed.

Depth: [Connect your coding agent](#3-connect-your-coding-agent),
[→ Keep the index current](#4-keep-the-index-current).

---

### Path B — blast radius before a refactor

**1. Do the prelude.**

**2. Find the thing by name.** `symbol` is exact, not fuzzy — it returns the
definition, not the forty symbols whose names contain it.

```
$ graphlume symbol Assembler
KIND   NAME       LOCATION                         CONFIDENCE
class  Assembler  internal/context/assemble.go:47  high (source_code)

1 definition(s) named "Assembler".
```

If you do not know the name, `graphlume search callback` is the full-text route;
identifiers are indexed by their parts, so `callback` matches
`handlePaymentCallback`.

**3. Ask what would break.** `callers` is call edges only; `references` is
broader — imports, implementations, extensions and plain references too.

```
$ graphlume callers Redact
Redact (function) at internal/security/redact.go:67

KIND   SYMBOL                        EVIDENCE                              CONFIDENCE
CALLS  Bound                         internal/mcp/framing.go:153           high (source_code)
CALLS  RedactFile                    internal/security/redact.go:122       high (source_code)
CALLS  TestDetectsEachPatternClass   internal/security/redact_test.go:181  high (source_code)
...
17 caller(s).
```

Every edge carries the confidence that justified it and the line that evidences
it. **Read the tiers as: act on `high`, show `medium`, ignore `low`** — those
labels are measured, not asserted, and the measurements are in
[accuracy.md](accuracy.md). Filter with `--min-confidence high` when a wrong
edge costs more than a missing one.

Note what happens when there is nothing to report:

```
$ graphlume callees profileTools
profileTools (function) at internal/mcp/server.go:129

No callees found.

41% of 29506 references are bound to a definition (15381 point outside this
repository, 2063 were too ambiguous to bind). An empty result is a lower bound,
not proof that nothing uses this symbol.
```

**4. Cross the boundaries a call graph alone does not.** Before changing a
column, the question is not "does anything use this table" but "what writes it,
and where":

```
$ graphlume db table transactions
transactions (declared in this repository)

WRITTEN BY (1)
  save (…/TransactionRepository.java)      …TransactionRepository.java:20  high (UPDATE (literal SQL))

READ BY (1)
  findById (…/TransactionRepository.java)  …TransactionRepository.java:14  high (SELECT (literal SQL))
```

`graphlume api` does the same for the HTTP surface, and `graphlume config` for
settings read by code that nothing declares.

**5. Turn the ask into a contract, then check the change against it.** This is
the half no other tool in this category has.

```bash
graphlume compile "Add idempotency to payment callbacks" --json > contract.json
# ... the change gets written ...
graphlume verify --contract contract.json --changed "$(git diff --name-only | paste -sd, -)"
```

`verify` answers four questions — did the change stay in scope, break a declared
architecture rule, miss a caller the blast radius flagged, or lose the tests the
contract named — and separates **facts** from **leads**.

The example below is a different repository from the one above: GraphLume's own
source, with the architecture of [Path C](#path-c--enforce-architecture-in-ci)
declared and a `scip-go` index imported. That combination is what makes a FACT
possible at all — without compiler evidence the same finding is reported as a
LEAD, and the disposition drops from `fail` to `advisory`.

```
$ graphlume compile "open the index database from the CLI" --json > contract.json
$ graphlume verify --contract contract.json --changed internal/cli/opendb.go
VERIFY: FAIL

[FACT] internal/cli/opendb.go violates architecture rule cli-goes-through-the-registry:
       openReadOnly (cli) depends on CheckVersion (store).
  evidence: internal/cli/opendb.go:48 — openReadOnly REFERENCES CheckVersion, exact
            confidence; rule cli-goes-through-the-registry, verdict forbidden
  scip: scip-go 0.2.7
```

That finding is a FACT because the edge behind it is compiler-proven. The same
violation on a heuristic edge is reported as a LEAD, and the disposition changes
with it. Exit codes are in [CLI.md](CLI.md#verify).

**You are done when** you have the caller list, the tables, and a contract you
can hold the change to.

Depth: [Understand the code](#6-understand-the-code),
[→ Routes, tables, events and config](#routes-tables-events-config-and-infrastructure),
[→ Give the change a contract, then verify it](#give-the-change-a-contract-then-verify-it).

---

### Path C — enforce architecture in CI

GraphLume checks the **graph**, not imports. "The reporting module must not write
the payments table" is a rule no import-based linter can see, because the write
happens through a repository class reporting is entitled to call.

**1. Do the prelude.**

**2. Declare the components.** They are declared, never inferred — a component
model GraphLume guessed would be a description of the code's current shape, and
checking code against a description of itself finds nothing by construction. In
`.graphlume.yml`:

```yaml
architecture:
  components:
    - name: cli
      include: ["internal/cli/**"]
    - name: registry
      include: ["internal/registry/**"]
    - name: store
      include: ["internal/store/**"]
  rules:
    - id: cli-goes-through-the-registry
      description: The CLI must not reach past the registry into storage.
      from: [cli]
      forbidden: [store]
      severity: high
```

**3. Look at the boundary crossings before you gate on them.**

```
$ graphlume arch --crossings
...
COMPONENT DEPENDENCIES (4)
  cli -> store       113 edge(s)  weakest low  ← violates a rule
  cli -> registry    133 edge(s)  weakest low
  registry -> store  140 edge(s)  weakest low
  store -> registry  1 edge(s)    weakest exact

COMPONENTS
  cli       285 symbol(s)  31 file(s)
  registry  389 symbol(s)  25 file(s)
  store     222 symbol(s)  10 file(s)

387 relationship(s) crossed a component boundary.
3788 symbol(s) belong to no declared component and were not checked. A forbidden
dependency routed through one of them would not appear above.

Confidence is the confidence of the RELATIONSHIP, not of the rule. A violation
on a low-confidence edge is a lead; one on a compiler-proven edge is a fact.
```

Read the last two paragraphs before you read the table. Unclaimed symbols are a
hole in the check, and `arch` states the size of the hole rather than reporting a
narrow clean result as a broad one. And the confidence column is the confidence
of the *edge*, so `--min-confidence exact` is how you get the subset a compiler
proved — on the run above it cuts 113 violations to 42.

**4. Gate.** `--fail-on <severity>` is what turns the report into a build
failure:

```
$ graphlume arch --fail-on high
VIOLATIONS (113)
  SEVERITY  RULE                           CROSSING                                CONFIDENCE
  high      cli-goes-through-the-registry  cli -> store (symbolName -> symbols)    high
  ...
error: 113 architecture violation(s), worst severity "high" (--fail-on high)
$ echo $?
1
```

**5. Add the other two gates that pay for themselves.**

```bash
graphlume docs --check --out docs/generated   # exit 1 if the committed architecture docs drifted
graphlume bench cases.yml --fail-on-regression # exit 1 if retrieval quality regressed
```

`docs --check` regenerates `ARCHITECTURE.md` and `CAPABILITIES.md` in memory and
compares. Output is deterministic — the same index regenerates byte-identical
files — so a change that alters the architecture without updating its
documentation fails the build:

```
$ graphlume docs --check --out docs/generated
documentation is current (2 file(s) checked).
$ echo $?
0
```

**6. Gate the change itself, not only the tree.** In a PR check:

```bash
graphlume compile "$PR_TITLE" --json > contract.json
graphlume verify --contract contract.json --changed-from changed.txt
```

`verify` exits 0 on `pass` **and** on `advisory`, 1 on `fail`, and 2 on
`unverified`. `unverified` is deliberately not `pass`: "we looked and found
nothing" and "there was nothing to look at" must not render the same, or the
gate stops gating on the day contract generation breaks and nobody notices. Add
`--fail-on-leads` if you want advisories to block too.

**You are done when** CI fails on a rule violation you introduced on purpose.
Verify the gate that way at least once — a check only ever seen passing is not
evidence of anything.

Depth: [Architecture governance](#22-architecture-governance),
[→ Documentation, export and the benchmark](#24-documentation-export-and-the-benchmark).

---

### Path D — check whether the accuracy is real

GraphLume labels every relationship with a confidence. The claim that those
labels mean something is measurable, and it is measurable **on your repository,
not on ours**.

**1. Do the prelude.**

**2. Get compiler ground truth.** Either let GraphLume provision the indexer —

```bash
graphlume indexers list          # what applies here, and what is missing
graphlume indexers install --yes # pinned versions, verified digests, refuses on mismatch
```

— or run one you already have:

```
$ scip-go --output index.scip
Resolving module name
Loading Packages
Visiting Packages [80/80]
Indexing Implementations [1222/1222]
Visiting Project Files [80/80]
```

**3. Land it in the graph.**

```
$ graphlume scip import index.scip
scip-go 0.2.7: 313 document(s), 276 matched
symbols: 4376 matched, 14810 with no counterpart in the index
edges:   15885 new, 0 upgraded from heuristic, 1026 already known
         72729 reference(s) point outside the indexed repository
duration: 2.218s
```

`0 upgraded from heuristic` is the expected result, not a failure. SCIP records
that one symbol *references* another; it does not record that the reference is a
*call*, and GraphLume will not stamp a guess about that with `exact`. Compiler
facts therefore arrive as `REFERENCES` edges alongside the resolver's `CALLS`
edges. Likewise, `14810 with no counterpart` is normal: a compiler sees local
variables and generated declarations a tags-based extractor never emits.

**4. Adjudicate the heuristics against the compiler.**

```
$ graphlume doctor --resolution-precision
RESOLUTION PRECISION
  ! java, typescript carries heuristic edges that no compiler index in this
    run could judge. Those edges are UNMEASURED here, which is not the same as
    accurate — import a SCIP index for it before reading this report as
    covering them.

  TIER    VERDICT  JUDGED  AGREE  DISAGREE  PRECISION
  high    act on   3,393   3,332  61        98.2%
  medium  show     29      10     19        34.5%
  low     ignore   183     3      180       1.6%
  all     —        3,605   3,345  260       92.8%

COVERAGE
  Judged 3,605 of 7,944 heuristic CALLS edge(s) (45.4%); 4,339 were not adjudicated
  at all and are neither right nor wrong above.
```

Three things to notice, and they are the reason this path exists at all. It
reports **precision, never recall** — the compiler's edge set is a superset by
construction, so dividing by it would be meaningless. It reports the **coverage
the precision was computed over**, so you can see how much of the graph the
number actually speaks for. And it names the languages it **could not measure**
rather than leaving them out.

**5. Check the graph's own invariants, and the retrieval quality.**

```
$ graphlume doctor --verify-index
[ok  ]  dangling edges            none
[ok  ]  orphaned symbols          none
[ok  ]  unproven exact edges      none
...

$ graphlume bench fixtures/bench/payment.yml
CASE                              RESULT  RECALL  TOKENS  MISSING
change-transaction-status-column  pass    100%    1567    —
idempotent-callback               pass    100%    1368    —
notification-failure-handling     pass    100%    1388    —

3/3 passed, mean recall 100%.
```

`bench` scores against hand-written cases that say what a correct answer must
contain **and what it must not**; the second half is what makes the number mean
anything, since recall alone is trivially gamed by returning the whole
repository. It does not measure whether an agent completed a task — see
[NON-GOALS.md](NON-GOALS.md#it-does-not-claim-to-measure-task-completion).

**You are done when** you have a precision table for your own repository. Then
read [BENCHMARKING.md](BENCHMARKING.md) for the corpora, the pitfalls, and what
each number does and does not mean, and [accuracy.md](accuracy.md) for the
method and the one language still unmeasured.

---

---

## Further reading

| Topic | Document |
|---|---|
| Every command and flag | [CLI reference](CLI.md) |
| Every MCP tool and its arguments | [MCP tools](reference/mcp-tools.md) |
| Agents, one by one | [Coding agents](guides/coding-agents.md) |
| HTTP, REST and team servers | [Protocols](guides/protocols.md) |
| The web portal | [Portal guide](guides/portal-guide.md) |
| How accurate the answers are | [Accuracy and benchmarks](accuracy.md) |
| How it works inside | [Architecture](architecture.md) |
| Security model | [Security](security.md) |
| Common questions | [FAQ](FAQ.md) |
