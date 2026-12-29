# CLI reference

One entry per command: the question it answers, its flags, one example that was
actually run, and the exit code where it is load-bearing. This is a lookup table.
For "which of these do I need", start at the [user guide](../USER_GUIDE.md); for the reasoning
and the longer worked examples, its [worked paths](../USER_GUIDE.md#26-worked-paths).

Where a command's own `--help` argues its design, that argument is not repeated
here. Run `graphlume <command> --help` — the help text in this tool is written to
be read.

## Global flags

Available on every command.

| Flag | Effect |
|---|---|
| `--json` | emit machine-readable JSON on stdout |
| `--project <dir>` | project root (default: current directory) |
| `--at <rev>` | answer `search`, `symbol`, `references`, `callers`, `callees`, `implementations`, `path` and `query` at another commit, branch or tag. The shared store's kept index of that commit is used when there is one; otherwise the commit is checked out into a temporary detached worktree, indexed, and both are removed when the command ends. The answer is labelled on stderr with the commit, and with the files that index could not parse. Every other command refuses it |
| `--log-level <level>` | write log records at this level and above to stderr: `debug`, `info`, `warn` (the default) or `error`. `-v` means `debug` and `-q` means `error`; `-v` with `-q`, or a `--log-level` that contradicts either, is refused (exit 2) |
| `-q`, `--quiet` | print no progress, and log errors only (`--log-level error`) |
| `-v`, `--verbose` | verbose output and debug logging (`--log-level debug`) |
| `--exit-codes legacy` | restore the exit codes used before the convention in [Exit codes](#exit-codes), for one release |
| `--color <mode>` | colour the output: `auto` (default: on for a terminal), `always` or `never`. In `auto`, `FORCE_COLOR` or `CLICOLOR_FORCE` (any value but `0` or `false`) turns colour on for a pipe or file, and `NO_COLOR` or `TERM=dumb` turns it off. The flag wins over all of them, and `always` still needs a terminal that accepts escape sequences |
| `--allow-root` | run as root; without it every command but `version`, `help`, `completion` and bare `statusline` refuses, because it would make `~/.graphlume` and the index root-owned. Only the bare `statusline` is exempt, because it writes nothing; `statusline install` and `statusline remove` write Claude Code's settings file and refuse like any other command. The `hook` commands never fail a tool call, so as root they do not refuse: they record nothing and keep no log, and `hook wrap` still runs the command |

## Short name: `gl`

`gl` is the same binary as `graphlume`, so every command on this page also runs
as `gl` (`gl status`, `gl callers Foo`). Help, errors and shell completions name
whichever you typed; hooks and MCP configs GraphLume writes always name
`graphlume`. The installers add `gl` as a link beside `graphlume` and never
replace a `gl` that is someone else's (`install.sh --no-short-name` skips it).
On Windows it is opt-in, `install.ps1 -ShortName`, because PowerShell's built-in
`gl` alias (`Get-Location`) runs first. If your shell already has a `gl` alias
(oh-my-zsh's git plugin defines one), keep using `graphlume`; `graphlume doctor`
says what `gl` runs on your machine.

Every query command takes `--json`. That is deliberate: a git hook or a CI check
should not have to speak JSON-RPC to ask the same questions the MCP tools answer.

**A failing command with `--json` still prints JSON on stdout**, so a consumer
that parses stdout never reads empty input. The exit code stays 1 and the text
error is still printed on stderr:

```
$ graphlume --json callers nonexistent
{
  "error": {
    "message": "no symbol named \"nonexistent\" in the index; ...",
    "code": "not_found"
  }
}
```

`code` names the class of failure: `invalid_argument` for a wrong flag value
or argument, an unknown command or flag, or a wrong number of arguments;
`not_indexed` when the project has no index yet; `not_found` when the symbol
asked about is not in the index; `refused` when a restriction or safety check
forbids the request (downloads forbidden, a home directory as the project);
`port_in_use` when a server's port is taken; `error` for anything else. A
command that is one agent tool (`handoff`, `scope`, `trace-lookup`) passes on
the tool's own `error_code`, and in text mode prints the tool's refusal on
stderr. The document is printed even when the failure stops the command line
from being parsed (`graphlume nosuchcmd --json`, an unknown flag before
`--json`). A command whose report is its answer and whose exit status is a
verdict (`doctor` with a failing check, `verify`) prints the report alone,
not an error document after it.

**Lists are `[]`, maps `{}`, never `null`.** Every list or map in a `--json`
answer is written as `[]` or `{}` when it is empty. `null` is kept for a
value that is unknown (`proof_pct` with no index to read, `resolve` of a
`system index` member under `--skip-resolve`), and a field that is unknown is
sometimes left out instead; each such field says so where it is described.
A count is written as `0` when it is zero.

**Every document carries `schema_version`.** A `--json` document that is an
object starts with `"schema_version": 1`. The documents a standard fixes (the
SARIF log, the CycloneDX document) and the top-level lists do not. JSON Schemas
for the main documents (`error`, `ci-check`, `guard-diff`, `vulns`, and the
`evidence` file `verify` and `pr-impact` write) are in
`docs/reference/schemas/`; they are generated from the Go structs by
`go run ./scripts/schemas`, and `TestSchemasMatchStructs` fails when one is out
of step.

**The index database's version is `index_schema_version`.** Documents that
report it (`status`, `init`, `setup`, the `index` and `snapshot` commands) name
it `index_schema_version`, so `schema_version` is always the version of the
document's own shape.

**Change policy: additive only.** A new field may appear in any document
without a version change, so a consumer must ignore keys it does not know. A
field is never removed, renamed or given a different meaning within a
`schema_version`; that change raises the version and is listed in the release
notes.

**Keys are snake_case.** Every key GraphLume names is lower case with
underscores (`file_path`, `index_revision`). The exceptions are keys that are
data: a map keyed by a file path or language name, the column names of a
`query`, the keywords of a tool's JSON Schema (`tool list`), and documents
whose names a standard fixes (the SARIF log of `report sarif` and
`ci check --format sarif`, the CycloneDX document of `sbom`).

**One document.** Under `--json` stdout holds exactly one JSON document;
progress goes to stderr. A group of commands run without one of its
subcommands (`graphlume hooks --json`, `graphlume --json`) fails with
`invalid_argument` naming the subcommands, rather than printing its help.
A word after a group that is none of its subcommands (`graphlume hook
nosuchcmd`) is an unknown command: it exits 2 with the error on stderr and
nothing on stdout (under `--json`, the error document), so a hook that names a
subcommand an older binary lacks fails visibly instead of running as a no-op.
`graphlume --version --json` prints the same document as
`graphlume version --json`. A name that matches nothing still prints its empty list:
`symbol nonexist --json` prints `"symbols": []` on stdout and exits 1, so a
script can tell "nothing found" from a match by the exit code alone.

**Commands with text output only** refuse `--json` with `invalid_argument`
rather than print text a script cannot parse: `migrate`,
`uninstall`, `enrich wait`, `enrich stop`, `logs`, `indexers fix`,
`statusline install`, `statusline remove`, `policy explain`, `install`,
`report pr` (a Markdown comment), `bundle` (it writes a JSON file of its
own) and `hook wrap`. `clean` refuses it too, except for the two previews
`--list` and `--dry-run`. Run them without
`--json`. `ci check --json` prints the `--format json` report unless
`--format` names another.

**Limits.** Wherever a command takes `-n` / `--limit`, a given value must be a
positive number. `0` and negative values are rejected with an error (`0` does
not mean "no limit" or "the default"); leave the flag out for the command's
default. The exceptions are the paged lists `api`, `db` and `config`, where
`--limit 0` returns every row, and `impact`, where `--limit 0` prints every row
of a diff's blast radius (with `--enumerate` it is refused, since sites are
paged at most 1000 at a time).

**Other whole-number flags have a minimum too.** A count, depth, size or
budget below it is refused with `invalid_argument` rather than read as the
default or as an empty answer: a negative `--depth`, `--commits`,
`--max-depth` or `--offset` is refused everywhere, and a flag for which 0
would print or read nothing must be at least 1 (`logs -n`, `gain --days`,
`hotspots --commits`, `bus-factor --commits` and `--months`, `path
--max-depth` and `--max-paths`, `tour --depth` and `--width`, `system impact
--depth`). Where a flag's own help says 0 means the default, 0 is still
accepted. Leave a flag out for its default.

## The provenance warning

Every index run records the build that wrote it. When a query command opens an
index written by a **different** build, it says so on stderr and then answers
anyway:

```
$ graphlume callers Greet
time=… level=WARN msg="This index was written by graphlume dev and you are running
9.9.9-test. Resolution rules change between builds, so these results may come from
different rules than this binary would produce. Re-index to refresh."
Greet (function) at main.go:3

KIND   SYMBOL  EVIDENCE   CONFIDENCE
CALLS  main    main.go:5  high (source_code)

1 caller(s).
```

An index is data *plus* the resolution rules that produced it, and those rules
have already changed twice in this project's history in ways that moved real
edges. An index written either side of such a change holds different edges for
identical source, and every query against it succeeds and looks exactly as
trustworthy as a current one. There is no symptom to notice, which is why the
index has to say so itself.

A run with no stamp — one written before the column existed — reports **unknown**
provenance rather than known staleness, because the advice differs: "re-index to
be sure" is not the same as "these results came from other rules".

Neither is an error. `-q` suppresses it along with all other logging. A schema
mismatch is a different thing and *is* an error, because the reader cannot
safely interpret the rows at all:

```
$ graphlume callers Redact
error: index schema is v1 but this build of graphlume expects v2 — run 'graphlume migrate' to upgrade it in place (about a second; 'graphlume index' upgrades it too)
```

## Exit codes

Every command uses one convention:

| Code | Meaning |
|---|---|
| 0 | OK, including "nothing found" in `tool call` |
| 1 | Verdict: a gate failed, a violation was found, a symbol was not found, a name has several definitions and none was picked |
| 2 | Usage: a bad flag or argument, or a revision git does not know |
| 3 | Operational: no index, a corrupt index, I/O, a timeout, or a check that could not reach an answer |
| 4 | Refused by policy: rename or move refused, OS policy, root |

An error that is not otherwise classified is 3. The gates:

| Command | Codes |
|---|---|
| [`verify`](#verify) | 0 `pass`, 0 `advisory`, 1 `fail`, 3 `unverified` |
| [`audit verify`](#audit-verify) | 0 `ok` or `unchained`, 1 `broken` |
| [`arch --fail-on`](#arch) | 1 when a violation at or above that severity exists |
| [`bench --fail-on regression`](#bench) | 1 when any case fails |
| [`docs --check`](#docs) | 1 when the committed documents have drifted |
| [`policy check`](#policy), [`ci check --fail-on violations`](#ci-check), [`guard diff`](#guard) | 1 on a violation |
| [`doctor`](#doctor) | 0 healthy, 1 a warning under `--fail-on warn`, 3 a check failed |
| [`vulns --fail-on`](#vulns) | 1 findings, 2 usage, 3 advisory data cannot support an answer (missing_db, stale_db, incomplete_db) |
| [`rename`](#rename-old-new) | 0 would apply, or applied with `verify` passing or advisory; 1 error, `verify` `fail`, or an incomplete rollback; 4 refused (nothing written); 3 applied but not verified complete |
| [`move`](#move-symbol-from-file-to-file) | 0 would apply, or applied and the package built; 1 error or an incomplete rollback; 4 refused (nothing written, or everything restored); 3 applied but no build checked it |
| `system` reports | 3 when a member could not be read |
| [`resolve`](#resolve) | 3 when a compiler indexer was stopped at its time limit; everything else was written |
| [`index --timeout`](#index) | 3 when the time ran out (1 under `--exit-codes legacy`) |
| [`handoff`](#handoff), [`scope`](#scope) | 2 when the tool refuses an argument (`invalid_argument` under `--json`), 1 for any other refusal |

Before this convention a failed gate such as `policy check`, `ci check` and
`guard diff` exited 2, `verify` `unverified`, `vulns` data problems and
`doctor` failures exited 2, `rename` and `move` refusals exited 2, `vulns`
usage errors exited 3, and every other error exited 1. Pass
`--exit-codes legacy` (on the command line) to get those codes back for one
release.

---

## Index lifecycle

### `init`

**Answers:** initializes GraphLume for the project: creates `.graphlume/` and
applies the SQLite registry schema. When passed `--all`, it runs the end-to-end
onboarding wizard (walks you through the compiler indexers the project's
languages need, offers the optional semantic search model, indexes files,
resolves symbols, auto-registers agents, and injects code intelligence
guidance).

`--claude` sets up the Claude Code hook for this project: it adds
`graphlume hook pre-tool` to `.claude/settings.json` (every other byte of the file
is kept, and the previous file as `settings.json.graphlume.bak`), writes a default
`.graphlume/pipeline.toml` when there is none, and lists `.graphlume/tee/` in
`.gitignore` and `.claudeignore`. It changes how Claude Code's tool calls run, so
`--all` does not imply it. See [`hook pre-tool`](#hook-pre-tool); `clean --agents`
takes it out. With `--personal` the hooks go into `.claude/settings.local.json`
instead, for a developer who wants them without committing them for the team.

The indexing step of `init` also takes:

| Flag | Effect |
|---|---|
| `--workers N` | parse concurrency for the indexing `init` runs, as for [`index`](#index), and the Go packages its resolve type-checks at once, as for [`resolve`](#resolve) |
| `--memory-limit SIZE` | soft heap limit for that run, such as `1GiB`, or `off`; a limit above the machine memory budget, from the flag or `GRAPHLUME_MEMORY_LIMIT`, is refused with `ErrOverBudget` |

`--indexers` (and so `--all`) runs a guided setup before indexing, and `--index`
offers it too when a person is at the terminal. Compiler indexers prove most
relationships in a language; without one, its answers are graded, not proven.
For each language that has none, setup says what is missing, what would be
downloaded, where it comes from and about how big it is, then asks:

| Offer | Default | On yes |
|---|---|---|
| A pinned, checksum-verified indexer (`scip-python`, `scip-typescript`, when `node` is present) | `[Y/n]` | installs the pinned version, its digest checked first |
| A toolchain: the .NET SDK, Node.js, a JDK, Maven, Gradle | `[y/N]` | on macOS with Homebrew, runs the exact command shown (`brew install --cask dotnet-sdk`); otherwise prints the official download page. Then offers the indexer that needs it (such as `scip-dotnet`, installed into `~/.graphlume/dotnet` with its SHA-256 digest checked first) |
| Running the repository's own build for an indexer (Java with Maven or Gradle, asked once per repository) | `[y/N/c]` | records your yes in `accuracy.indexers.repo_builds` and installs the indexer. `c` means build it in CI only: the build never runs on this machine, the answer is kept in `accuracy.indexers.ci_proved`, and setup prints the workflow step that builds and uploads the compiler index, which `graphlume scip pull` then imports |
| C/C++: generate `compile_commands.json` | `[y/N]` | CMake: configures into `.graphlume/compdb` with `-DCMAKE_EXPORT_COMPILE_COMMANDS=ON` and copies the file beside the code; make or SCons: runs the build under `bear` (installing `bear` with Homebrew first when missing). This runs the repository's own build scripts |

`--all` ends its setup by turning on **semantic search** (see
[`semantic`](#semantic-enable-semantic-disable-semantic-status-semantic-embed)). Release builds
carry the model, so this downloads nothing and asks nothing; `--no-semantic`
leaves it off, and an earlier no at this step is kept. A build without the model
(`go install`, a source build) has no default place to get it from: it uses a
copy already in `~/.graphlume/models`, `--model-dir DIR`, or
`GRAPHLUME_MODEL_MIRROR`, and otherwise prints one line saying so and makes no
network request. With a mirror set, a terminal is asked `[Y/n]` first (the model,
its size, the mirror and its SHA-256), and without a terminal it downloads only
with `--yes`. `--semantic` is the consent and needs no question; on a build with
no source it fails and says what to do. A model that fails its
checksum is never kept and consent is not recorded: `--semantic` then exits
non-zero, while `--all` warns and carries on with everything else.

A "no" is remembered in your user config (`accuracy.indexers.declined`), never
in the repository. At a terminal the next `init` offers it again with no as the
default, so Enter keeps it skipped and only a typed yes (never `--yes`) carries
it out; without a terminal it stays skipped until `graphlume indexers install
--ask-again` forgets those answers. A declined semantic model is asked about
the same way. Without a terminal (CI) nothing is asked
and nothing is installed: setup prints the plan. `--yes` accepts only the
`[Y/n]` offers; a repository build runs only with `--allow-repo-build`, and a
toolchain is never installed without a yes typed at a terminal. Setup ends with
one line naming the languages that stay graded, which `graphlume indexers list`
shows again. A failed install is reported and that language is indexed without
the compiler; it never stops the onboarding.

| Flag | Effect |
|---|---|
| `--all` | run full onboarding wizard (guided compiler indexer setup, semantic search offer, index, resolve, register agents, inject rules); implies `--index`, `--agents`, `--rules` and `--indexers` |
| `--index` | run initial indexing and symbol resolution passes |
| `--agents` | auto-register MCP server with detected coding agents |
| `--client NAME` | register only the named clients (comma-separated or repeatable); implies `--agents`. An unknown name is refused with `invalid_argument`, naming the clients |
| `--ide all` (deprecated) | the same as `--agents`, under the name people ask for: registers the MCP server in every supported client detected on this machine (Claude Code, Cursor, VS Code, Codex CLI, Gemini CLI, Windsurf, Zed, Cline and the rest `graphlume install --list` names). A client that is not installed gets nothing, and `--local` still writes only the project's own files. `all` is the only value; for named clients use `--client <name>` |
| `--local`, `--project-scope` | write only project-scoped configs (`.mcp.json`, `.cursor/mcp.json`, ...) |
| `--rules` | inject agent guidance into the agent instruction files the project already has (`CLAUDE.md`, `.cursorrules`, ...); `AGENTS.md` only with `--agents-md` |
| `--agents-md` | also create `AGENTS.md`, or write or update the GraphLume block in it; implies `--rules`. Opt-in: without it `AGENTS.md` is not created and a block already there is left as it is, and init prints one line saying so (`agents_md` under `--json`) when the file would have been written |
| `--dry-run` | print every file init would write and every git hook it would install (with `--json`, one document with `"dry_run": true`), and write nothing: not the index, the agent configs, the guidance files nor the hooks |
| `--plan` | walk only and report what indexing would cover and cost: files per language with proof tier, compiler indexers found or missing, the largest excluded trees, and time, memory and index-size estimates from per-file rates (this project's earlier index when there is one, built-in rates otherwise); writes nothing; `--json` prints one document |
| `--claude` | register the PreToolUse hook for this project (see below); not part of `--all` |
| `--personal` | with `--claude` (refused without it): register the hooks in `.claude/settings.local.json`, the settings file Claude Code keeps out of the repository, instead of the shared `.claude/settings.json`; the content is the same, `.claude/settings.json` is not touched, and `doctor --claude` and `clean --agents` read both files |
| `--hook command\|mcp` | with `--claude` (refused without it): how the hook runs. `command` (default) starts `graphlume hook pre-tool` per tool call; `mcp` asks the running `graphlume serve` instead, which needs a Claude Code that runs `mcp_tool` PreToolUse hooks and has not yet been verified against one |
| `--workspace <name\|dir>` | with `--index` or `--all`, index one monorepo workspace; see [Sparse workspaces](#sparse-workspaces) |
| `--keep-nested` | keep the indexes of sub-folders this index covers; see [Sub-folders of an indexed project](#sub-folders-of-an-indexed-project) |

`--json` prints one of two documents, told apart by `mode`. `"mode": "full"`
(a first index or `--full`) counts `files_discovered`, `files_indexed`,
`files_skipped`, `symbols`, `references`, `references_bound` (0 when none were
bound) and `imports`. `"mode": "incremental"` (an update) counts
`files_examined`, `files_added`, `files_modified`, `files_deleted`,
`files_unchanged` and `symbols_written`. Both carry `project`, `index_run`,
`duration_ms`, `reclaimed_bytes` and `parse`.
| `--indexers` | walk through the compiler indexers detected languages need, before indexing (implied by `--all`); says what each download is and asks first |
| `--semantic` | turn on [semantic search](#semantic-enable-semantic-disable-semantic-status-semantic-embed) and embed the index, without asking (the flag is the consent); a build without the built-in model installs it from `--model-dir` or `GRAPHLUME_MODEL_MIRROR`, verified first, and fails if neither is given. On an existing repository this is `semantic enable` |
| `--no-semantic` | with `--all`, do everything except the semantic search model |
| `--hooks` | install GraphLume's git hooks (post-commit, post-merge, post-checkout, post-rewrite), which update the index in the background after commits, merges, branch switches and the end of a rebase (implied by `--all`); hooks kept in the work tree (`core.hooksPath`, shared with the team) are left for `hooks install` |
| `--no-hooks` | with `--all`, do everything except installing git hooks |
| `--no-statusline` | with `--all`, do not install GraphLume's Claude Code status line (it is installed only when Claude Code is detected and no settings file sets one; another status line is never replaced) |
| `-y`, `--yes` | without a terminal, accept the default-yes offers: the small pinned, checksum-verified indexers and, with `--all`, the semantic search model; never a toolchain or a repository build |
| `--allow-repo-build` | let setup generate `compile_commands.json` by running the repository's own build, and let resolve run indexers that execute code the repository chooses |
| `--profile PROFILE` | MCP profile written into each agent's entry: `minimal`, `standard`, `full`, `compact` or `frontdoor`. Without it, a client with a profile of its own gets that one (Cursor `standard`; Continue, Gemini CLI, Goose, LM Studio, Windsurf and Zed `compact`) and every other entry names no profile, so `serve` uses `mcp.profile` from `.graphlume.yml`, else `minimal`. `init`, `setup` and `install` write the same entry for a client. Any other name is refused with `invalid_argument` before anything is written |
| `--force` | recreate the index if it already exists. Invariants are carried into the new index, and an old index that held any is kept as `index.db.pre-force` until the next successful `index` |

At a terminal, on a C# project with no .NET SDK:

```
$ graphlume init --index

Compiler indexers prove most relationships in a language; without one, its answers are graded, not proven.
For each language below, GraphLume says what is missing and asks before it installs or runs anything.

C#: no compiler indexer can run yet.
    Missing:  the .NET SDK (dotnet), which the C# compiler indexer needs
    Download: the .NET SDK (dotnet)
    From:     Homebrew (https://dotnet.microsoft.com/download is the official download)
    Size:     about 220 MB download, about 700 MB installed
    Command:  brew install --cask dotnet-sdk
  Install the .NET SDK (dotnet) now? [y/N] n
    Remembered in ~/Library/Application Support/graphlume/config.yml; graphlume indexers install --ask-again asks again.

C# stays graded, not proven, until a compiler indexer runs for it. graphlume indexers list shows this again.
```

```
$ graphlume init --all
Initialized GraphLume for "payfix2"
Registered GraphLume MCP server in detected coding agents.
✔ Agent guidance: added to CLAUDE.md
ℹ AGENTS.md skipped: the GraphLume block there is opt-in; pass --agents-md to write it

Indexing codebase files...
Indexed payfix2
  Files:         48 indexed, 0 skipped
  Symbols:       312
...
```

### `setup`

**Answers:** set this project up in one step. It initializes `.graphlume/`,
registers the MCP server with the coding agents it detects (idempotently),
writes the agent guidance into the instruction files the project already has
(`CLAUDE.md`, `.cursorrules`, ...; `AGENTS.md` only with `--agents-md`), and
indexes and resolves the project so it is queryable at once.

| Flag | Effect |
|---|---|
| `--client <names>` | only these clients, comma-separated (e.g. `Cursor,Claude Code`). A name that matches no supported client is refused with `invalid_argument`, naming the clients |
| `--profile <p>` | MCP profile written into each agent's entry: `minimal`, `standard`, `compact`, `frontdoor`, `full`. Without it, a client with a profile of its own gets that one (Cursor `standard`; Continue, Gemini CLI, Goose, LM Studio, Windsurf and Zed `compact`) and every other entry names no profile, so `serve` uses `mcp.profile` from `.graphlume.yml`, else `minimal`. `init`, `setup` and `install` write the same entry for a client. Any other name is refused with `invalid_argument` |
| `--local`, `--project-scope` | write only project-scoped configs (`.mcp.json`, `.cursor/mcp.json`, ...) |
| `--skills` | also install the GraphLume agent skills (explore, impact, refactor, debug, pr-review) into `.claude/skills`, `.cursor/rules` and `.factory/skills` |
| `--subagent` | also install the read-only graphlume-explorer subagent into `.claude/agents` (an existing file is kept) |
| `--plugin` | also write the Claude Code plugin built into this binary to `.graphlume/claude-plugin`, for `claude --plugin-dir` (files you edited are kept) |
| `--force` | with `--plugin`, replace plugin files that differ from the built-in copy |
| `--session-hook` | also add a Claude Code SessionStart hook to `.claude/settings.json` (after a compaction it also prints a capsule of at most 1.5 KB: changed symbols, exact callers at risk, tests to run first; it reads the index, never indexes, and gives up after 2 seconds); `doctor --claude` checks it and `clean --agents` takes it out |
| `-y`, `--yes` | accepted so scripts can pass the same flag to every command; `setup` never prompts |
| `--no-index` | skip the first index and resolve |
| `--no-rules` | do not write the guidance files |
| `--agents-md` | also create `AGENTS.md`, or write or update the GraphLume block in it. Opt-in: without it `AGENTS.md` is not created and a block already there is left as it is; setup prints one line saying so (`agents_md` under `--json`) when the file would have been written. Refused with `--no-rules` |
| `--dry-run` | show what would change, change nothing |

### `index`

**Answers:** what is in this repository? Walks it, parses every supported file,
and makes the result queryable. Incremental by default: only files whose
**content hash** changed are reparsed, so a `git checkout` that rewrites
timestamps does not trigger a full reparse.

An update costs a small fraction of a rebuild, but it is not independent of
repository size: every file is stat'ed on every run. After a change, every
reference the change can rebind is resolved again, wherever it is: the changed
files, the files bound into them, the files that name a definition that was
added, removed or changed, and the files that import a changed file, whatever
each reference's previous outcome. An edit that changes only bodies selects no
names. The result is the graph `index --full` would build. On django (7,090 files) that
is 0.13 s when nothing changed and about 1 s after a two-file edit; see
[performance](../performance.md#figures-other-tools-publish-measured-here).

**Which files are read.** A file is read and hashed only when it might have
changed. It is taken as unchanged, without being opened, when all of these hold:

1. the previous run recorded it, under the same build;
2. its size is the recorded size;
3. its modification time is the recorded one, to the second;
4. that time is at least two seconds older than the moment the previous run
   began;
5. on Linux and macOS, its inode change time is that old too.

Every other file is hashed and the hash decides. A file that was touched but
not changed is hashed once, found identical, not reparsed, and its new time
recorded. A same-size edit made in the same second as the save the index
recorded is not missed, because rule 4 does not believe a time that close to
the run that read it. Rule 5 catches a same-size edit whose modification time
was put back (`cp -p`, `rsync -t`, `touch -r`): a program cannot set the change
time.

Not covered, and what `--rehash` is for: Windows offers no change time without
opening the file, so a same-size edit whose modification time was restored to
the second is not seen there; and a clock stepped backwards by more than two
seconds between runs, or a network filesystem whose clock is that far behind,
can hide a same-size edit that lands on the recorded second.

**Hidden files.** Hidden configuration is indexed (`.github/workflows/*.yml`,
`.eslintrc.js`, `.env.example`, `.gitlab-ci.yml`). Hidden editor and tool state
is not: any hidden directory other than a short list of automation directories
(`.github`, `.gitlab`, `.circleci`, `.devcontainer`, `.husky` and the like), and
hidden data or temporary files such as `.syms.json`, `.DS_Store` and `.x.swp`.
`.git` and `.graphlume` are never indexed at any depth. `index.exclude` in
`.graphlume.yml` removes more, and an `index.include` pattern that names a
hidden path with a dot of its own (`.claude/**`, `.syms.json`) brings it back.
The full rule is in the
[user guide](../USER_GUIDE.md#hidden-files-and-directories).

`status` "Last indexed", and the `provenance.age_seconds` every tool answer
carries, are the time of the latest run, full or incremental, including a run
that found nothing to change.

| Flag | Effect |
|---|---|
| `--full` | rebuild from scratch. Discards resolved edges; re-run `resolve` |
| `--rehash` | incremental, but read and hash every file instead of trusting an unchanged size and modification time |
| `--plan` | walk only and report what indexing would cover and cost: files per language with proof tier, compiler indexers found or missing, the largest excluded trees, and time, memory and index-size estimates from per-file rates (this project's earlier index when there is one, built-in rates otherwise); writes nothing; `--json` prints one document |
| `--pdg` | after indexing, build the program dependence graph (control dependence and reaching definitions) of every Go, TypeScript, JavaScript, Python and Java function from the index's copy of its text, and leave `.graphlume/pdg.json`, which turns on the `gates` and `flows_to` actions and adds guarding conditions to `taint` paths. Off by default. A function past the per-function budget is skipped whole and listed as `pdg_skipped`, never half built. The graphs are not stored; an answer rebuilds the one function it asks about |
| `--timeout DURATION` | stop the run after this long (such as `30m`) and exit 3. An incremental update keeps the steps it committed; a full rebuild publishes nothing and leaves the previous index in place. `0`, the default, sets no limit. `index.atomic_pass_budget` is a different bound: it sizes one incremental pass |
| `--accuracy fast\|auto\|exact` | override the accuracy mode (full path only) |
| `--workers N` | parse concurrency. The default is half the CPUs, from 4 to 8 (every CPU on a machine with fewer than 4), and fewer when the soft memory limit cannot hold that many: `(limit − 256 MiB) / 64 MiB`. Peak memory scales with this, not with repository size |
| `--memory-limit SIZE` | memory limit for this run, such as `1GiB`, or `off`. It is a limit of the process: the Go heap's soft limit is the size less the 96 MiB SQLite holds outside it, and a file whose parse would not fit (about 150 bytes a source byte) is not parsed whole: its text stays searchable and its definitions are line-scanned (C and C++ are parsed in pieces), with the reason recorded on the file. Without it the default is a 768 MiB soft limit of the Go heap alone, for a run that finds up to 64 MiB of source (18% less peak memory for no measured time on 561 C files; a larger run keeps none, since the limit cost 11% there), and every file within `index.max_file_bytes` is parsed. `GOMEMLIMIT` takes precedence; `GRAPHLUME_MEMORY_LIMIT` also sets it |
| `--digest` | print the registry digest — the determinism gate |
| `--workspace <name\|dir>` | index one workspace of a monorepo; see [Sparse workspaces](#sparse-workspaces) |
| `--keep-nested` | keep the indexes of sub-folders this index covers; see [Sub-folders of an indexed project](#sub-folders-of-an-indexed-project) |

`--workers` and `--accuracy` take effect only on the `--full` path, but are
validated on every path, so a typo fails immediately rather than being silently
discarded:

```
$ graphlume index --accuracy nonsense
error: --accuracy "nonsense": want fast, auto or exact
$ echo $?
1
```

A full rebuild publishes atomically: the new revision becomes visible only once
the whole run is written, so an interrupted rebuild leaves the previous revision
in place.

#### Sub-folders of an indexed project

A folder inside a project that already has an index is part of that index.
Run there without `--project`, `init`, `index`, `resolve`, `watch` and every
query use the project's index and build no second one; the project commands say
so on stderr. A folder the project's index leaves out (ignored or excluded)
is not covered and gets an index of its own. `clean` never reaches above the
folder it runs in. `--project <dir>` still indexes a sub-folder on its own.

The other way round, when a service was indexed first and its parent later:
once the parent's `index` (or `init --index`, after resolve) has published a
revision, the index of every sub-folder of the same git repository it walked
past is removed, with its compiler cache, its registry entry and its running
`serve` or `watch` processes, and each removal is printed. The index of
another project is never removed: a sub-folder that is a git repository of
its own (or inside one, as a submodule is) keeps its index, and so does every
sub-folder when the parent is not in a git repository, as a folder that only
holds several checkouts is not. The sub-folder's `.mcp.json`, `AGENTS.md` block,
`.claude` settings and git hooks stay: none of them names its index, and
`graphlume serve` started there finds the parent's. An index another run holds
is kept and removed on a later pass. `--keep-nested` on `init` or `index`
keeps them all; `--json` lists what happened under `nested_indexes`.

#### Sparse workspaces

In a monorepo, `--workspace` indexes the part you work in and the members it
depends on, and leaves every sibling member out:

```
$ graphlume index --workspace services/orders
graphlume: workspace services/orders: 2 of 4 members in scope from services/orders; 2 sibling member(s) excluded
```

The members and their dependencies come from the workspace manifests, read as
text and never run: `go.work` and each module's `go.mod` (`require`, and
`replace` with a local path), `pnpm-workspace.yaml` and each `package.json`
(every dependency block), a Maven reactor's `pom.xml` `<modules>` and
`<dependencies>`, and Bazel `BUILD`/`BUILD.bazel` labels (`//libs/money:money`)
when the root has `WORKSPACE`, `WORKSPACE.bazel` or `MODULE.bazel`. Each member
out of scope becomes an `index.exclude` entry (`services/billing/**`), so the
scope can only narrow the index: files that belong to no member, such as the
root's tooling, stay in, and a member that contains or sits inside something in
scope is never excluded.

`<name>` is a workspace from `workspaces:` in your user config or in
`.graphlume.yml` (see the [configuration reference](../USER_GUIDE.md#25-configuration-reference));
anything else is taken as a directory of the repository. A repository with no
workspace manifests is refused rather than indexed whole. `watch`, `serve` and
`init` take the same flag; the scope applies to the command it is given to, so
pass it to each. `index` without it indexes the whole repository again.

```
$ graphlume index --full --digest
  Files:         708 indexed, 15 skipped (723 discovered)
  Symbols:       10832
  References:    60185 (bound by `graphlume resolve`)
  Imports:       3829
  Parsed:         708 (702 clean, 6 with syntax errors)
  Syntax errors:  6 files read to the end with errors the parser recovered from; definitions inside the unreadable regions may be missing
  Text only:      7 files searchable by text, no definitions (no definition query for the language): yaml 3, html 2, dockerfile 1, gomod 1
  Skipped:        8 files not indexed: no_grammar 8
  Digest:        747fbf7969c177e83eeb413fa7f568e843936546d22db05c7b888354d39cb52e
  Duration:      10.9s (parsing, then writing the index)
```

*This output was captured before YAML, JSON, HTML and Markdown gained definition queries. On a current build those languages are parsed and yield symbols, so a `Text only` row lists fewer of them (for example Dockerfile, `go.mod` and diffs).*

The rows after `Imports` say what happened to every file, and they are read from
the index, so `status` and `doctor` print the same ones. A row that would say
zero is left out.

| Row | Meaning |
|---|---|
| `Parsed` | files a syntax tree was built for: read cleanly, read with syntax errors, or stopped early |
| `Syntax errors` | the parser reached the end of the file and reported error or missing nodes. The file is indexed; a definition inside a region the parser could not read may be absent |
| `Incomplete` | the parse was stopped before the end of the file. What was read is indexed, the rest is missing, and each file is named with the byte and line it stopped at and the limit that stopped it |
| `Parse failures` | nothing was extracted. Each file is named with its error |
| `Text only` | the language's grammar has no definition query, so no symbols exist for it. The file's text is indexed, so `search` finds a name that appears in it |
| `Too large` | over the size limit: not parsed, not searchable. The largest ten are named with their sizes |
| `Skipped` | everything else that was not indexed, by reason: `no_grammar`, `binary`, `symlink` and so on |

Only `Incomplete` and `Parse failures` make the index `DEGRADED`. A file that
parses cleanly and declares nothing (a package comment, a header of constants) is
`clean` and is not a problem.

**The size limit.** A file over 2 MiB (2,097,152 bytes) is not read. Set a
different limit for a repository in `.graphlume.yml`:

```yaml
index:
  max_file_bytes: 4194304     # 1024 to 8388608
  exclude:
    - "**/generated/**"       # generated and vendored trees are better left out
```

A value outside the range is an error, not a silent default. The limit is
bounded because parsing costs memory in proportion to file size (about 150 bytes
of process memory per source byte) and `.graphlume.yml` arrives with the
repository. An unchanged tree still names what is left out:

```
$ graphlume index
nj is up to date (1176 files, revision 3, 993ms)
  Too large: 1 file over the size limit, not parsed and not searchable (raise index.max_file_bytes in .graphlume.yml to include them)
      Src/Newtonsoft.Json.Tests/large.json (6.6 MiB)
```

`Symbols`, and the `Partial parses` and `Parse failures` lines printed when there
are any, are counted from the rows the run published, so they are the numbers
`graphlume status` prints next and the two parse figures add up to the run's
stored `parse_failures`. `Symbols` is everything the index holds a definition
for: what the parsers extracted, plus the endpoints, tables, configuration keys
and deployment units the analysers found. A partial parse is a file the parser
recovered from or got nothing out of; a parse failure is a file with no symbols
at all. The JSON form carries them as `symbols`, `partial_parses` and
`parse_failures`.

### `index compact`

**Answers:** can the index give back disk space? Optimizes the full-text index
and runs SQLite `VACUUM`, which returns free pages to the file system. `VACUUM`
writes a full copy of the database next to the original, so the command first
checks that the disk has room for the index and its write-ahead log, and
refuses, touching nothing, when it does not. `graphlume doctor --vacuum` is an
alias for it. An index this build creates reclaims its own free space after
each write, so this is for an older index or after a large deletion.

### `index export`, `index pull`, `index import`

**Answers:** can I skip indexing locally? CI builds the index once per commit
and stores it as a GitHub Actions artifact named `graphlume-index-<full sha>`;
a developer or an agent downloads it with their own `gh` login. There is no
registry and no object store, only the artifacts GitHub already keeps for the
repository.

```
graphlume index export --out DIR [--allow-dirty]
graphlume index pull [--commit SHA] [--repo OWNER/NAME] [--force] [--update] [--lookback N] [--workflow FILE] [--attestation auto|required|off] [--from URL|gitlab:GROUP/PROJECT[@REF] --digest sha256:HEX [--job NAME]]
graphlume index import DIR [--force] [--update]
```

**`index import`** installs a directory written by `index export` without any
network: it holds only `index.db` and `manifest.json`, `index.db` must match the
manifest, and it passes the same schema, integrity and graph checks as `index
pull` before it is swapped in under the index lock. Invariants already in this
project are carried into the imported index. An existing index needs `--force`
(kept as `index.db.bak`); `--update` then runs an incremental `graphlume index`.

**`index export`** writes `DIR/index.db`, a consistent snapshot of the committed
index, and `DIR/manifest.json`:

```json
{
  "format": "graphlume-index-artifact/v1",
  "schema_version": 2,
  "commit": "<git HEAD, 40 hex>",
  "committed_run_id": 3,
  "registry_digest": "…",
  "graphlume_version": "v1.0.0",
  "created_at": "2026-11-21T10:00:00Z",
  "files": 412, "symbols": 5120, "edges": 9034,
  "sha256": "<of index.db>",
  "size": 18350080
}
```

The snapshot is taken with SQLite's `VACUUM INTO`, so an indexer writing at the
same moment cannot tear it and the live `-wal` file is never copied. The export
refuses a working tree with uncommitted changes, and an index that was last
built at a commit other than HEAD, since an artifact named for a commit its
contents do not match is worse than none. `--allow-dirty` overrides both and
adds `"dirty": true`.

**`index pull`** finds the artifact for the commit (default HEAD) in the
repository's Actions artifacts (default: the `origin` remote), downloads it with
`gh api`, verifies it, and installs it as the project's index.

- It uses your `gh` login (`gh auth login` once). graphlume never reads or
  prints the token. Without `gh`, or when it is not logged in, the command says
  so and names `gh auth login`.
- An existing index is not replaced without `--force`, and that refusal comes
  before any network call. With `--force` the old index's invariants are
  carried into the new one, and the old index is kept as `index.db.bak`: put
  back if installing fails, and otherwise kept until the next successful
  `graphlume index`. Only an install cut off between its renames (it leaves
  `index.db.installing`) is undone by the next command; a kept `index.db.bak`
  is never put back on its own if `index.db` later goes missing.
- When the commit has no artifact (CI has not finished, or it expired) the
  newest artifact among the previous first-parent commits is used, up to
  `--lookback` (default 50), and the command prints how many commits behind it
  is. It then runs nothing: `graphlume index` brings it up to date
  incrementally, or pass `--update` to do that straight away. An expired
  artifact is reported as expired.
- **Which runs are trusted.** An artifact is used only when GitHub records that
  the run which uploaded it built exactly that commit, in this repository (not a
  fork), from a `push`, `schedule` or `workflow_dispatch` event on the default
  branch, and finished successfully. The downloaded zip must match the digest
  GitHub recorded at upload (artifacts from `actions/upload-artifact` v4 or
  later). `--workflow FILE`, or `pull: {workflow: FILE}` in user config (never
  `.graphlume.yml`), also pins the workflow file. A refused artifact is named
  with the reason, and an older commit's artifact is tried next. The report's
  `run` field names the run that was used.
- **Other sources.** `--from` takes the artifact zip from an `https://` URL (a
  presigned S3 URL works; `s3://` itself is refused because no SDK is built in)
  or from `gitlab:GROUP/PROJECT[@REF]` (a job artifact, from `--job`, default
  `graphlume-index`; no `gh` is needed, and a private project is read with the
  token in `GRAPHLUME_GITLAB_TOKEN`, sent to the GitLab instance only and never
  to a host a redirect leads to). Those sources record no digest, so
  `--digest sha256:HEX` is required and a zip that differs is not installed.
  The index passes the same checks as any pulled index, is recorded as not
  attested, and every request is a line in the network ledger.
- **Attestation.** `--attestation auto` (the default) also checks the
  artifact's build-provenance attestation when `gh` 2.67 or later and GitHub
  support it (public repositories, GitHub Enterprise Cloud): it must name this
  repository's workflow run. `required` refuses an artifact with no
  attestation; `off` skips the check.
- Paths in the index are relative to the repository root and no checkout path
  is stored, so an index built in CI works from any directory it is pulled into.
  Every file is re-hashed on the first local `index`, because modification times
  differ between checkouts.

**What is verified.** The download is untrusted input, and none of it is
installed until all of this holds:

1. The zip holds exactly `index.db` and `manifest.json`: no other entry, no
   `..` or absolute path, no subdirectory, symlink or duplicate. `index.db` may
   expand to at most 4 GiB and the manifest to 1 MiB, counted on the bytes
   actually read, not on the sizes the zip declares.
2. The SHA-256 and size of `index.db` equal the manifest's.
3. The manifest's commit is the commit that was looked up, and the Actions run
   that produced the artifact reports that same head commit.
4. The database opens **read-only** at exactly this build's schema version. A
   different version is refused with `ErrSchemaNewer` (upgrade graphlume) or
   `ErrSchemaOutdated` (re-run CI with this version, or index locally).
5. Its schema has no table, index, trigger or view this build does not create,
   and its triggers, views and virtual tables match this build's text. The file
   is later opened for writing, and a planted trigger would run then.
6. `PRAGMA integrity_check` returns `ok`, and the manifest's file, symbol and
   edge counts equal the database's.
7. The graph invariants of `doctor --verify-index` pass.

The checksum catches a corrupt or truncated download. It does not make a
malicious artifact safe on its own, because the manifest travels in the same
zip: the trust anchor is that only people who can write to the repository's
Actions can create the artifact, and that checks 4 to 7 inspect the content
itself. Treat the index as you treat the repository that produced it.

**In CI.** The GraphLume action uploads the index when asked:

```yaml
- uses: actions/checkout@v4
- uses: sutrakam/graphlume@v1
  with:
    upload-index: 'true'        # artifact: graphlume-index-<github.sha>
    index-retention-days: '30'  # 1-90; 0 keeps the repository default
```

Use it on `push` events. On a `pull_request` run the commit is a merge commit
that no developer has checked out, so nothing would pull it. Without the
action, the same steps are `graphlume init && graphlume index && graphlume
resolve && graphlume index export --out out`, then `actions/upload-artifact`
with `name: graphlume-index-${{ github.sha }}` and `path: out`. Workflows that
check out with `actions/checkout` need nothing more; the artifact is readable
by anyone who can read the repository's Actions.

### `statusline`

Shows the session's prompt cache in Claude Code's status line. Claude Code runs
it and sends a JSON object on standard input; it prints one line:

```text
TTL 41s | Hit 91.00% | Ctx 62% | 5h 23% | ⚠ Miss: tools_changed (session +310.2kt) | → handoff before cold rebuild (~45.0kt)
```

| Part | Meaning |
|---|---|
| `TTL` | how long the cached prefix stays warm; `COLD` once it is not, `--` when Claude Code has not said, `Cache off` when no response reported cache tokens. Amber under 90 s and red under 30 s for a 5-minute cache, under 10 and 3 minutes for a 1-hour one |
| `Hit` | cache-read tokens as a share of all input tokens this session, cut to two decimals, never rounded up |
| `Ctx`, `5h` | context window used; the 5-hour limit used, when the account has one |
| `⚠ Miss` | for two minutes after a cache miss, its likely cause. The token count is the session's total for all misses |
| `→ handoff` | a 5-minute cache has under 60 s left and the context is at least half full: the `handoff` tool (or `/compact`) carries the work over for less than rebuilding the cache |

| Command | What it does |
|---|---|
| `statusline install [--scope user\|local] [--replace]` | Adds `statusLine` to `~/.claude/settings.json`, or to this project's `.claude/settings.local.json` with `--scope local`. Every other byte of the file is kept, and the previous file is kept as `<name>.graphlume.bak`. Another status line is left alone unless `--replace` is given |
| `statusline remove [--scope user\|local]` | Takes it out again; a status line GraphLume did not write is left |
| `statusline --json` | Prints the state as JSON (`schema_version` 1) instead of the line |

It reads standard input only, stores nothing and sends nothing. Cache figures
need Claude Code 2.1.251 or later (miss causes 2.1.260), cover the main
conversation and not its subagents, and appear once the folder is trusted.
`graphlume doctor --claude` checks the set-up.

### `hook pre-tool`

What Claude Code's PreToolUse hook runs, for `Bash`, `Read`, `Grep` and `Write`. It reads
the event as JSON on standard input, and prints nothing (a passthrough) or one
JSON object. It always exits 0: an error, a timeout or a file it cannot read lets
the call through.

| Call | Answer |
|---|---|
| `Bash`, a noisy command | `updatedInput.command` runs it under `graphlume hook wrap --`; every other key of the input is kept. Noisy is `wrap_commands` in `.graphlume/pipeline.toml`, and `git diff` unless it prints a summary (`--stat`, `--name-only`, …). A program that only starts another is seen through: `python -m pytest`, `uv run pytest` and `poetry run pytest` are `pytest`, `npx jest` and `yarn jest` are `jest`, `./gradlew :app:test` is `gradle test`, `mvn -q test` is `mvn test`. A command that watches files (`vitest` without `run`, `--watch`), reads its standard input (`docker build -`) or prints a file (`git show HEAD:a.go`) is left alone |
| `Read` of a whole indexed file over `read_guard_min_lines` (250) | narrowed (`updatedInput`) to the lines before the first definition, at most 40, with the file's outline added as context: each definition's kind, signature and line range, under one line saying the Read was shortened and that `offset=1 limit=<lines>` reads all of it. The Read runs, so Claude Code counts the file as read and a later `Edit` of it is accepted; a whole-file `Write` is refused once, until the file has been read in full; the same `Write` asked a second time goes through with a note that the file was only read in part. The file is the same file whether a call names it by a relative or an absolute path. When the session's last GraphLume answer named a place in that file, the outline opens with that definition's range as `offset` and `limit`. A second whole-file `Read` of the same file in the same session goes through. Any other `Read` with `offset`, `limit` or `pages` goes through, and so does every `Read` of Markdown (AGENTS.md, CLAUDE.md, skills), JSON, YAML, TOML, text, a notebook, a PDF or a picture |
| `Read` of 8 KB or more that the same conversation made in the last 30 minutes, with the same `offset` and `limit`, of lines that have not changed | narrowed (`updatedInput`) to its first line, with a note that the agent has the text already. Made once more, the same `Read` goes through whole, and it also does after a compaction. A helper agent has a conversation of its own, so what its parent read does not count. Not done in `hook_mode = "enrich"` |
| `Grep` of the whole project for one exact indexed identifier | runs as asked, with its definitions and callers as `file:line` and confidence added as context. It is never denied: a deny cost a second tool call whenever the agent wanted the text itself. Nothing is added for a regular expression, `-i`, `multiline`, a `glob` or `type` filter, a `count`, or a search of part of the project |
| `Bash`, a `grep` or `rg` for one exact indexed identifier, inside the project | runs as written, with the identifier's definitions, callers count and callers as `file:line` added as context in either `hook_mode`. Nothing is added for a regular expression, more than one pattern or a pattern file, `-i` or `-v`, a path outside the project, a pipe or list, or past the decision bound. The first answer added in a conversation explains how to read it; later ones, until a compaction or 12 hours later, do so in one short line |

With `read_rewrite = "targeted"` in `.graphlume/pipeline.toml` (experimental, off by
default), a whole-file `Read` of a long file in which the session's last
GraphLume answer named a definition is narrowed to that definition plus 10 lines
either side, instead of the first lines and the outline. The hook decides no
permission for the narrowed Read, so Claude Code asks what it would have asked.
In `auto` mode Claude Code may deny the changed call; the agent's next
whole-file `Read` then goes through. Until the file has been read in full, a
whole-file `Write` of it is refused, so a file seen only in part is not
overwritten.

The hook denies two things only, in either `hook_mode`, and neither is an
answer from the index: a whole-file `Write` of a file the session read only in
part (once), and a `Read` under `.graphlume/tee` of anything but a redacted log.

With `hook_mode = "enrich"` in `.graphlume/pipeline.toml` (default `"deny"`, a
name kept from when a `Grep` was answered with a deny), a whole-file `Read` of a
long indexed file is not narrowed either: it runs as asked with the outline
added, and a `Glob` whose last part starts with an indexed name gets that
name's definitions. Context is added under a SOURCE EVIDENCE heading. Added context is cut at 4 KB, and the decision has a 2 s deadline, past
which the call goes through untouched. On the 3rd, 6th, 12th, 24th ... search
(`Grep`, `Glob`, or a read-only `grep`, `rg` or `find` in `Bash`) since the
session's last GraphLume call, the added context opens with a reminder; a
reminder is never sent alone. A `Read` of a file the index parsed only in part
gets a PostToolUse note saying so. Reinstall the hook (`graphlume init --claude`)
for the `Glob` matcher; an older entry keeps `Bash|Read|Grep|Write`.

It decides no permission for a command it rewrites. Claude Code matches your
permission rules against the *rewritten* command, so the hook reads the same
rules and leaves a command alone whenever wrapping it would change what they
say: a deny or ask rule names it, an allow rule covers one form and not the
other, the sandbox would treat it differently, a settings file or managed policy
exists that the hook cannot read, or the session is in `auto` or `plan` mode. It
cannot see rules given on the command line (`--disallowedTools`). To have a command you allow
wrapped, allow both forms, for example `Bash(go test *)` and
`Bash(graphlume hook wrap -- go test *)`.

It also leaves alone a command that is compound (`a; b`, `a | b`, `$(a)`; only a
leading `cd DIR &&` and a `2>&1` are understood), runs in the background, waits for a person
or for changes (`--watch`, `npm run dev`), or prints for a program (`-json`,
`--porcelain`). A file that has changed since it was indexed, or that holds
credentials, is never answered for; a Grep answer also needs every calling file it
names to be unchanged.

Whatever `pipeline.toml` says, which a checkout can bring, the hook never wraps a
program that runs another (`timeout`, `env`, `xargs`, shells, `sudo`), removes or
changes files, fetches, or shows a file, and not behind a runner either
(`uv run curl`): Claude Code checks those by name. Nor a
`git` command after a `cd`, after an assignment, in a bare repository or with
`--no-index` or `--output`, nor a command after an assignment a shell reads
(`PATH`, `HOME`, `LD_*`, …).

Each decision adds a row to `.graphlume/hooks.db`: a SHA-256, a label and byte
counts, never the command, the prompt or file contents. A row that cannot be
written in a few milliseconds is dropped. Nothing is sent anywhere.

### `hook freshness`

What Claude Code's SessionStart hook runs, and its PostToolUse hook for `Bash`.
It reads the event as JSON on standard input. At the start of a session, and
after a `Bash` command with a `git commit`, `git merge` or `git rebase` in it, it
prints one line when the index was built at a commit that is behind HEAD, or is
not in HEAD's history (diverged), and nothing otherwise. It only reads the
commit the index recorded and asks Git about it: it never starts an index,
resolve or watch. After a compaction or `/clear` it also drops the record of what
the session was shown, so the next `Read` of a file is sent in full, and leaves a
mark in `~/.graphlume/forgets` (a hash of the session's id and a time, removed
after 30 days). `hook caller` passes the mark on, so that GraphLume's server
sends source and explanations again; a resumed session is marked too. It always exits 0. `init --claude` registers
it; `clean --agents` takes it out.

### `hook caller`

What Claude Code's PreToolUse hook runs for `mcp__graphlume__*` tools.
GraphLume's server sends a conversation each explanation once, and points back to
source it already sent. A helper agent shares its parent's connection but starts
with an empty context, and a conversation that was compacted or cleared has lost
what it was sent; the call the server receives says neither. For a helper's call,
and for a call of a conversation `hook freshness` marked, this keeps a note in
`~/.graphlume/callers` for a few minutes: a hash of the call's id, with a hash of
the agent's id or the time of the mark. For any other call it keeps nothing. It prints nothing, decides nothing about the call
and always exits 0. `init --claude` registers it; run that again in a project set
up by an earlier version. `clean --agents` takes it out.

### `hook post-tool`

What Claude Code's PostToolUse hook runs, for `mcp__graphlume__*` tools,
`Bash`, `Read`, `Edit`, `Write` and `MultiEdit`. It reads the event as JSON on standard
input and always exits 0.

- For a GraphLume answer it keeps the files and lines the answer named, per
  session, so the Read guard can point at the part of a file the agent just
  asked about.
- For a `Read` it keeps the size of what the Read returned, and whether the Read
  named a range, and a SHA-256 of the file as it was, so `gain` can subtract the
  reads of the same text that followed an outline. Of a
  `Read` of 8 KB or more it also keeps a SHA-256 of the lines, so `hook pre-tool`
  can tell the same `Read` of unchanged lines.
- For a `Bash` result, of any command, pipe or script, it leaves out the lines the
  same agent was already shown by a `Bash` command or a `Read` in the last 30
  minutes: blocks of 20 lines and 1 KB or more, exactly the same and in the same
  order. The first and last line of a block stay, with a note between them, so a
  changed line is always shown, and so is a line that tells of a failure. The same command run again is answered whole. A
  compaction or `/clear` clears what counts as shown. The hook needs Claude Code
  2.1.355 or later (an earlier one may ignore a changed result, so nothing is
  changed or counted), and does nothing with `repeat_guard_enabled = false` or
  `hook_mode = "enrich"`. A failed command, and an output too long for Claude Code
  to show, are left as they are. What was shown is kept as salted hashes of its
  lines in `~/.graphlume/shown`, for a day at most.
- For an `Edit`, `Write` or `MultiEdit` of an indexed file it parses that one
  file, as it is now, and compares its definitions with the ones the index
  recorded for it, with the check `verify` uses for broken callers. A function
  or method whose parameter count or signature changed, or that is gone
  (removed or renamed), and that another file calls at `high` or `exact`
  confidence, is named with those call sites, up to 10 per definition and a
  count of the rest, as context added to the call:

  ```
  GraphLume: 2 callers of ChargeCard may now be broken (parameter count changed from 1 to 2): billing/refund.go:3, billing/settle.go:304
  ```

  It prints nothing when nothing may be broken, for a file the index does not
  hold, for one that did not parse cleanly, for a call site in a file changed
  since it was indexed, on any error, and past its 1 s bound. It never blocks or changes the
  edit and never re-indexes. The comparison is with the indexed version, so
  edits made since the last index count too.

  The same note names the approved [invariants](#invariant) about the file or a
  definition the edit changed (up to 3), and the [locks](#lock) agents in other
  worktrees hold on the file (up to 3).

It keeps path hashes, line numbers, byte counts and the session id in
`.graphlume/hooks.db`: never a path, a name or file contents; the edit check
records nothing. `init --claude` registers it, and adds the edit tools to an
install made before the edit check.

### `hook wrap`

`graphlume hook wrap [--always-tee] [--keep-raw] [--max-tokens N] -- <command> [args...]` runs
a command with `sh`, prints its output shortened, and exits with its code
(128 and the signal, when one ended it). One quoted argument is a whole command
line: `graphlume hook wrap -- 'make check | tee log'`.

1. **Filter**: colour, spinners, progress bars, download lines, passing and skipped tests (TAP's `ok N` among them), runs of blank lines. What is dropped is counted at the end: `[not shown: 80 passing tests, 121 status lines]`.
2. **Group**: neighbouring diagnostics under their file, each with the definition the index says it is in; an index of failing places first when there are several. Nothing else is moved.
3. **Deduplicate**: identical neighbours, and identical log, warning and stack lines anywhere, become one `<line> [repeated Nx]`.
4. **Budget**: `max_output_tokens` (bytes / 4), keeping the beginning, the end, and from the middle up to 24 lines: first those that tell of a failure (`not ok 12`, `ValueError:`, `npm ERR!`, `CONFLICT`, `panicked at`, `3 errors`; not `0 errors` or a file called `error_test.go`), then those that may, then warnings. Each gap is counted, `[... N lines omitted ...]`, and failures that did not fit are too: `[N of the lines left out tell of a failure]`.

Credentials become `[REDACTED_SECRET]` (a token of 20 characters or more with at
least 4.75 bits of entropy that a key prefix, a JWT's shape or the text before it
marks as one) or the index's own `[REDACTED:kind]`. Unbroken runs over 2 KB become
`[COLLAPSED_BLOB: NKB]`. A `git diff`, `show` or `log` keeps every line up to the
budget, and past it names the files whose changes were left out:
`[changes left out of 3 files: a.go, b.go, c.go]`.

When the command fails, when a part of its output is not shown, or with
`--always-tee`, everything it printed is saved to
`.graphlume/tee/<YYYYMMDD-HHMMSS>-<hash>.log` (`-ok.log` for a command that
succeeded; mode 0600), with credentials
redacted as it is written by the same redactor as the output shown. So a command
need not be run a second time, which a build or a migration may not allow, to see
what was left out. After a failure the code of the first failing definitions
follows (3 at most, 35 lines together), and the last line names the log (by its full path when the command did not run in the
project's root), opening with `shortened;` when lines were left out. `--keep-raw` also keeps an unredacted copy, of a
failure or with `--always-tee`, under `.graphlume/tee/raw/` for a person: the output never names it, and the Read
guard denies an agent's Read of anything under `.graphlume/tee/` except a log
with nothing left for the redactor to find. Logs are kept 7 days, 50 and 512 MB at most (the
latest is kept whatever its size). Output that cannot be saved is shown whole and
the last line says why, as it is outside a project, where nothing is created; of
more than 4 MB only the beginning, the end and the failures between them are, and
that line says the rest is lost. A command that succeeds and is shown whole
leaves no file.

`sh` reads no startup file, so a `.zshenv` cannot change what runs; shell functions
and aliases are not seen. If the wrapper itself is killed, what was printed until
then is left in `.graphlume/tee` (`*.partial`, for a day) once that directory
exists, and before that in the system's temporary files.

### `exec`

`graphlume exec [--always-tee] [--keep-raw] [--max-tokens N] -- <command> [args...]` is
[`hook wrap`](#hook-wrap) under a shorter name, for a person or for an agent that has no hook:

```bash
graphlume exec -- cargo test
graphlume exec --max-tokens 400 -- golangci-lint run ./...
```

It exits with the command's code, needs no index and works outside a project. Test
and build output of any tool is shortened; passing tests are dropped by name for Go,
pytest, vitest, Cargo and Maven.

### `discover`

`graphlume discover [--since 7d] [--repo .] [--json]` reads Claude Code's
transcripts of the project on this machine (`~/.claude/projects/<path>/*.jsonl`,
and those of the agents each session started), line by line, and reports:

1. **Already Optimized via GraphLume Hooks**: calls the hook wrapped or answered, matched to `.graphlume/hooks.db` by session and the command's SHA-256, so a command that was rewritten is not reported as missed.
2. **Missed Shell Compression Opportunities**: noisy commands that ran unwrapped, by program and subcommand, with the `wrap_commands` entry to add. A command already listed there ran without the hook, or a permission rule or mode kept it from being wrapped.
3. **Missed AST Navigation Opportunities**: whole-file Reads of long indexed files, and one indexed name searched for more than once in a session. Needs an index.

A missed saving is an estimate: the hook's own code, run on the result the
transcript holds. A line that is not JSON, or is over 16 MB, is skipped and
counted. The report names programs, files and identifiers, never arguments,
prompts or contents. Nothing is stored or sent.

The last part says where the text came from: every Bash, Read and Grep result by
how it was asked for (source files printed by a shell command, chains and
pipes, single commands, Read, Grep), and how much of it the same agent had
already been shown. The hook shortens single commands and Reads, so a project
whose agents work through `cat`, `sed` and pipes saves little, and this shows it.

### `gain`

`graphlume gain [--days 7] [--json]` adds up `.graphlume/hooks.db`. Wrapped
commands are measured: what they printed, up to the 30,000 bytes Claude Code shows
of one output by default (of a longer one it shows a preview), and what was
shown. The Read guard's
figure is what the Read would have returned (at most a file's first 2,000 lines,
and nothing of a file Claude Code refuses for its size) less the lines read and
the outline; with the PostToolUse recorder registered it is net of what the
session read of that file afterwards while it was unchanged, up to what was kept
out of that file, and an upper bound otherwise. A Read after an edit is of new
text, so it is not subtracted. The Grep guard adds its answer to a search that runs,
so it keeps nothing out and its line is the size of what it added, as a cost. A
row from an earlier build, which denied the search, is an estimate of what the
search would have printed (the matching files, or the lines when it asked for
them), and nothing when the same session followed it with the search as text
(`searched_anyway`). What `sandbox_query` then read back of a wrapped command's kept output was
shown after all, so it is a cost line. The definitions `read_symbol` returned
are set beside the most that reading their files would have cost, each file
once a day, and are not added. The server records those two as sizes, a label,
a time and a hash of the path (`telemetry_events` in `hooks.db`); nothing leaves
the machine, and a server started with `--read-only` records nothing. Each
line carries its basis. A source can be negative: a short failure
shown with its code is longer than it was. Rows are kept 90 days. GraphLume's MCP
answers are listed, from `.graphlume/audit.jsonl`, and not added.

Shell output is counted less the lines the same agent already had. When the agent
runs the command again and gets them after all, they come off the figure. When the
command was a wrapped one, the total counts what it printed once, and the day one
call. The days add up to the total: a day with nothing but a cost, such as a kept
log read back, is listed with that cost.

`Held back` lines name what keeps the figure low in this project, each with what
to do: no hook registered, no index, no PostToolUse recorder, another program's
hook on the same commands, or nearly every call passing through unchanged. The
**Savings** page of `graphlume ui` shows the same report every 5 seconds, every
minute or on demand; it is served only by the hub, on this machine.

### `snapshot pack`, `snapshot pull`

**Answers:** how do I hand a built index to CI or another workstation without
indexing again? A snapshot is the artifact `index export` writes (`index.db`
and `manifest.json`) in one gzip-compressed tar, with its SHA-256 beside it in
`FILE.sha256`. Nothing is downloaded: `pull` reads a local file only.

```
graphlume snapshot pack --out /tmp/index.tar.gz
graphlume snapshot pull --from /tmp/index.tar.gz [--update]
```

`pack` copies the database with SQLite's `VACUUM INTO` under the index lock, so
a running indexer cannot tear it. Like `index export`, it refuses a working tree
with uncommitted changes or an index built at another commit.

| Flag (`pack`) | Effect |
|---|---|
| `--out <file>` | file to write (default `.graphlume/snapshot.tar.gz`) |
| `--allow-dirty` | pack anyway, recorded as `"dirty": true` in the manifest |

`pull` treats the file as untrusted. Before anything is installed its SHA-256
must match `--sha` (or `FILE.sha256`; there is no way to skip this), it may hold
only `index.db` and `manifest.json` within the size caps, `index.db` must match
the manifest, open read-only at exactly this build's schema version with nothing
this build does not create, and pass `PRAGMA integrity_check` and the graph
invariants `doctor --verify-index` runs. It is unpacked into a staging directory
and swapped in under the index lock only when every check passes.

| Flag (`pull`) | Effect |
|---|---|
| `--from <file>` | snapshot file to install (required) |
| `--sha <hex>` | expected SHA-256 (default: read from `FILE.sha256`) |
| `--force` | replace an existing index; its invariants are carried into the new one, and it is kept as `index.db.bak` until the next successful `index` |
| `--update` | after installing, run an incremental `graphlume index` |

Run `graphlume index` afterwards (or pass `--update`) to catch up with later commits; only changed
files are indexed again.

### `resolve`

**Answers:** which definition does each reference point at? Builds the call
graph. Separate from `index` because binding needs the complete symbol table,
which does not exist until every file has been parsed.

| Flag | Effect |
|---|---|
| `--min-confidence high\|medium\|low` | drop bindings weaker than this instead of recording them |
| `--no-scip` | skip the check for an `index.scip` in the project root or `.graphlume/` (one found there is reported, never imported) |
| `--re-resolve` | reset every binding that is not compiler-proved and resolve all references again; `--json` adds `heuristic_references_reset` and `heuristic_edges_dropped` |
| `--lsp` | also run the language servers configured for the project to resolve references the heuristics left ambiguous |
| `--foreground` | run the compiler indexers before returning, even at a terminal, instead of leaving them to a background [`enrich`](#enrich) |
| `--timeout DURATION` | bound on each indexer subprocess, over `accuracy.indexers.timeout` (default `10m`) |
| `--workers N` | Go packages type-checked at once (default `GRAPHLUME_GOTYPES_WORKERS`, else the CPUs); the machine memory budget may hold it lower |
| `--memory-limit SIZE` | memory limit for this run, such as `1GiB`, or `off`, as for `index`; a limit above the machine memory budget, from the flag or `GRAPHLUME_MEMORY_LIMIT`, is refused with `ErrOverBudget` |
| `--accuracy fast\|auto\|exact` | override the configured accuracy mode for this run; `fast` skips the Go type check and the compiler indexers below |
| `--allow-repo-build` | let the compiler pass run indexers that execute code the repository chooses: `scip-java` (Maven, Gradle, natively or in a container; `graphlume init` asks once per repository instead), `scip-clang` (the compilers and flags in `compile_commands.json`) and `rust-analyzer` (cargo build scripts and procedural macros). Refused by default; only your command line sets it, `resolve` never does. Java in a container needs it as well, since Maven or Gradle still runs the repository's build inside the container, and a policy with `allow_repo_build: false` refuses it whatever the flag says |

Resolution itself never produces `exact`; that is reserved for compiler-backed
data and is enforced in Go, in a SQL `CHECK`, and again at commit time.

**Go is type-checked by default.** In `auto` and `exact` mode, when the index
holds Go and a `go.mod` covers it, `resolve` runs the standard library's own
type checker (`go/types`, no tool to install, no child process, no network)
after the heuristic pass and lands what it proves as `exact` edges whose detail
says `go/types (built in)`: every call, construction and reference to a
repository function, method, type, variable or constant, and which repository
types implement which repository interfaces. Heuristic edges the compiler
confirms are raised, calls the heuristic could not bind are added, edges a
previous pass proved and this one does not are retracted, and heuristic call
edges the compiler resolved to something else are withdrawn. The standard
library is read from `GOROOT/src` (found from `GOROOT`, else `go` on `PATH`,
without running it) and dependencies from `vendor/` or the module cache at the
version `go.mod` requires; an import that cannot be found becomes an empty
stub, and anything that depends on a stub is withheld, not guessed. Only the
host platform's view of build constraints is checked: files another platform
would build keep their heuristic edges. The block is printed as `Go types:`;
`status` reports whether the Go graph is type-checked. A per-run cost is the
type check itself: a few seconds for a repository of this size.

**A compiler proof older than the code is not `exact`.** `exact` means a compiler proved the edge for the code as it is. When an incremental update (`index`, `watch`, the hooks, `serve`'s own check) changes a file and no compiler checks the change in that pass, every `exact` edge into or out of that file is lowered to `high`, keeps source `compiler`, and its detail says why: `go/types (built in); compiler proof predates the edit to p/p.go; run graphlume resolve to re-prove`. Edges between files the update did not change stay `exact`. The built-in Go type check runs inside the update and re-proves the Go files it covers, so for Go this happens when the check did not run (`index` without resolution, a resolve queue left for a later pass) and when a package stops parsing. A syntax error (an edit in progress) makes the type check skip the package, so it can prove nothing about calls into or within it; those edges keep the relationship the last build that could parse the package proved, at `high`, with the detail `go/types (built in); compiler proof predates the edit to package p, which does not parse; run graphlume resolve to re-prove once it does`. `index`, `watch` and `index --full` over an existing index all do this, so they hold as many `exact` edges as a first index of the same tree. For other languages the edge a cached compiler index restores into an edited file is lowered the same way. The next compiler pass that proves an edge (`resolve`, or the update's type check once the package parses) raises it back to `exact`; one that no longer proves it retracts it. The proof is dropped when the package, the file or the symbol it points at is gone and when the line of the call was rewritten; files the check never reads (other platforms' build constraints, `vendor`, `testdata`) carry nothing. `callers`, `callees` and each row's detail give the reason, `symbol` says how many of a definition's relationships await re-proof, and `status` counts them (`Awaiting re-proof:`, `edges_awaiting_reproof` in `--json`). Under the default incremental engine, an edge evidenced in the very file you edit in that pass is not kept (engine v2 keeps it, lowered).

**Other languages use the compiler indexer you already have.** In `auto` and
`exact` mode, after the Go type check, `resolve` builds the plan that
[`indexers list`](#indexers) shows and runs the compiler indexer of each project
whose indexer is already installed: `scip-typescript` for TypeScript and
JavaScript, `scip-python` for Python, `scip-clang` for C and C++, `rust-analyzer
scip` for Rust and `scip-java` for Java where the plan allows it. The trust rules are the planner's, unchanged. Which indexers may run comes
from your user configuration and never from the repository; `resolve` installs
and downloads nothing, so an indexer that is not installed is reported as not
run; a step the plan marks blocked (Java without an allowed build) does not run;
Go is left to the type check, which is why a `scip-go` index is never produced
here, and if you import one with `scip import` and the type check disagrees about a
call, the type check's answer is kept and the other edge is withdrawn. A Python
project nested in another is read by the run of the one above it. Each tool's
output is kept in the user cache directory (`<cache>/graphlume/scip/<repository key>/`, or `GRAPHLUME_SCIP_CACHE_DIR` when set; `graphlume clean` removes it; one `.scip` file per project) and every
file there is imported through the same importer `scip import` uses. A step that
fails is reported on one line with the tool's own first lines and does not fail
`resolve`. One that runs past its limit (`--timeout`, else
`accuracy.indexers.timeout`, default `10m`) is stopped, and what it had done is
lost: an indexer writes its index at the end. The rest of `resolve` is kept and
reported, and the command then exits 3. Run it again with a longer `--timeout`.

**C and C++ (`scip-clang`), Rust (`rust-analyzer scip`), and C# (`scip-dotnet`).** `scip-clang` and `rust-analyzer` are
pinned standalone releases where the project publishes an asset for the
platform: `indexers install` fetches them and checks their SHA-256, and
`indexers pins` lists them. On a platform with no asset they are the user's
own installs, which GraphLume never fetches (`indexers install` skips them,
saying they are user-installed). A `rust-analyzer` from rustup or on PATH is
used before the pinned copy. `scip-clang` runs only with `--allow-repo-build`: `scip-clang` runs the compilers and flags
named in the repository's own `compile_commands.json`. A C or C++ project
runs only with a `compile_commands.json` beside its `CMakeLists.txt`,
`meson.build` or `Makefile` (a `Makefile` marks a C project only where C or
C++ source lies beneath it that no CMake or Meson project claims); without one
it is reported as "cannot run, because there is no compile_commands.json",
with the command that makes one, and nothing is run. For Rust,
`rust-analyzer` runs safely by default without running the repository's build scripts or procedural
macros (and keeping cargo offline); re-running with `--allow-repo-build` runs them. The safe run
reads a private copy of the `.rs` files and Cargo manifests, so a `.cargo/config.toml` (compiler
wrappers, environment), a `rust-project.json`, a `rust-analyzer.toml` or a toolchain directory in the
repository has no effect on it, and it writes nothing into the repository. A Cargo
workspace is indexed in a single run from its workspace root covering every member crate. `scip-dotnet`
is pinned by version and checksum from NuGet, installed into `~/.graphlume/dotnet`; indexing C# projects
requires `--allow-repo-build` because scip-dotnet evaluates projects through MSBuild and restores packages.

**A missing indexer is said, not silent.** After `resolve`, and in `status`, a
language with at least 10 files that have definitions, whose indexer is not
installed, gets one `Suggested:` line: the language, what the indexer would add,
and the command to run (`graphlume indexers install` for the pinned ones, the
tool's own install line for the rest). It installs nothing. It is not printed
with `--quiet` or `--accuracy fast`, and the same entries are under
`suggested_indexers` in `--json` output of both commands.

A language no compiler pass can read is said too. `resolve` prints one line for
the languages GraphLume has no indexer for (PHP, Swift and Dart among them), and
one for a language whose indexer found no project to read, such as Java with no
Maven, Gradle, sbt or Bazel build file. Their edges are graded `high` at most.
The same entries are under `no_compiler_pass` in `--json`.

An index is reused, and the tool not run again, while nothing it reads has
changed. The key beside each file (`<project>.key` in that directory) is a digest of
the indexer's name, version and runner; the content hash of every indexed source
file of its languages under the project and of the projects beside it that it
uses; the content of the project's
configuration and lock files (`package.json`, `tsconfig*.json`, `pyproject.toml`,
`requirements*.txt`, `pom.xml`, the lock files); and the modification time of
`node_modules`, `.venv` and `venv`, which the indexers read dependencies from. A
dependency changed in place, without touching the directory, is a change the key
does not see. A reused index is still imported into the current index
run, which is what makes `index` followed by `resolve` correct after a change:
the files whose hash moved re-run their project's indexer, and the rest are
re-imported from disk. Every import first checks the `.scip` file's SHA-256
against the one recorded when it was written; a file that does not match is
discarded and its indexer runs again.

A declaration changed in one project can move a call inside another to a
different definition, so an edit runs the indexer again on each project that uses
the edited one, directly or through others, and on no other. What a project uses
is read from:

| Language | Source |
|---|---|
| TypeScript, JavaScript | the packages its `package.json` declares, its files import (by name, by a relative path, or through a tsconfig's `paths` and `baseUrl`) and its `tsconfig.json` names in `references`, `include` or `files` |
| Python | the modules its files import, wherever in the repository a module of that name lies, unless the project has one itself |
| Rust | the crates of the repository its `Cargo.toml` depends on |
| C# | the projects and files outside it that its project files, solution and `Directory.Build` files name |
| Java, Kotlin with Gradle | the projects its scripts name; the whole build when a name is not written out, or is a typed accessor (`projects.core`) |
| Java with Maven | the installed artifact (`~/.m2/repository`, or the `localRepository` of `~/.m2/settings.xml`) of each module of the repository it depends on. A module indexed on its own is compiled against what was last installed, so `mvn install` makes its index stale and an edit does not |

Projects one build covers (a Cargo workspace, a solution, a Maven or Gradle build
that lists its modules) are indexed together and need none of this. In a
TypeScript workspace of 17 packages, one edited package ran the indexer on 5.9
projects on average where 3 ran before, and `resolve` took 26.5 s instead of
25.2 s; the package that nearly all the others use ran it on 16.

Some changes are still not seen, and `resolve` can then keep an outdated `exact`
edge: in a TypeScript package that is not declared and is only reached by
`import("x")`, `import x = require("x")` or a type written as `import("x").T`; in
build output the index leaves out, such as `dist/*.d.ts`; in a Rust file taken in
by `#[path]` or `include!`; in a Maven repository named on the command line or in
`MAVEN_OPTS`; and in a C, C++, Ruby, sbt or Bazel project beside this one.
`graphlume clean --only cache`
removes the cached indexes, and the next `resolve` runs every indexer again.

What an import proves is written beside the edges. The files the indexer read
are recorded (`compiler_coverage`; a file the indexer skipped is not in it), and
an unbound reference is marked as ruled out when the indexer resolved an
occurrence spelled the same, on the same line, to a symbol outside this
repository, and there are at least as many such occurrences as references. A
position the indexer resolved to nothing (a receiver of unknown type) is never
ruled out. Answers such as `callers` stop counting a ruled-out reference as
a possible caller of a definition in a file the indexer read, and say how many
they set aside ("shown by the compiler to be uses of something else"). Heuristic
call edges the indexer resolved the same way are withdrawn. One block per
indexer is printed as `Compiler:`: whether it ran or was reused, the files it
covered, the calls it proved, the edges it raised to `exact` and added, and the
time; `status` prints one line per language saying whether its graph is
compiler-checked and by what.

If
an `index.scip` sits in the project root or `.graphlume/`, `resolve` does not
import it. A file inside the repository comes from whoever wrote the
repository: nothing shows which tool produced it or which source it describes,
so it cannot stand as compiler proof. `resolve` prints a `SCIP:` line saying the
file was `found but NOT imported: unverified`, changes no edge and does not
fail; JSON output carries `found`, `path`, `imported: false` and
`reason: "unverified"` under `scip`. `--no-scip` skips the look. The indexes
`resolve` does import are the ones its own indexer runs keep in the user cache
directory, each checked against its recorded SHA-256. To import an index you
built yourself, name it: `graphlume scip import index.scip`.

```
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
  Data access: 476 statement(s), 458 bound to a declared table, 450 edges
  Config:      32 read(s), 2 bound to a declared key, 2 edges
  Duration:    1.26s
```

The summary counts two different things and keeps them apart. The tiers under
`Resolved` are **references**: how many of the bound references were bound at
each confidence. `Edges` is **edge rows** in the graph, counted from the table,
with their own tiers beneath (omitted from the older sample above). There are
fewer edges than resolved references because references between the same two
definitions share one edge. On sinatra:

```
  Resolved:    2932 (35.9% of the 8178 that name something this index defines)
    by confidence:
      high:    2564
      medium:  367
      low:     1
  Ambiguous:   5246
  Unresolved:  6437  (no definition of that name is indexed: code outside this
               repository, or code in it that the index did not extract)
  Edges:       2342  (one per caller and definition; references between the same pair share one)
    high:    2073
    medium:  269
```

The one low-confidence reference has no edge of its own: a stronger reference
between the same two definitions already made it. A second `resolve` with
nothing new to bind prints no tiers under `Resolved`, because a reference's tier
is known only to the pass that binds it, and still prints the edges that are in
the graph ("this pass found nothing new to bind"). `Edges` counts every kind
this pass writes: `CALLS`, `INSTANTIATES` (a call that constructs a type; the
`Constructs:` line above says how many), `REFERENCES`, `EXTENDS` and
`IMPLEMENTS`.

An event topic declared in several files is one symbol per file until
resolution folds them into one node. When that happens an `Events:` line says
how many were merged, and `status` then counts that many fewer symbols than
`index` printed. `--json` carries it as `events_merged`.

**Unresolved** means no definition with that name is in the index. That is
every call into a library, and it is equally every call to code in this
repository that the index holds no definition for: a language whose definitions
are not extracted, a macro, a file that failed to parse. It is not a count of
external calls. `--json` carries `by_confidence` (references bound by this pass),
`edges` (edges written by this pass), and `edges_total` with
`edges_by_confidence` (the graph).

### `watch`

**Answers:** keeps the index current as you edit. Runs until interrupted.

| Flag | Effect |
|---|---|
| `--debounce <duration>` | quiet period before reacting to a burst of edits (default 300ms) |
| `--workspace <name\|dir>` | keep only one monorepo workspace current; see [Sparse workspaces](#sparse-workspaces) |
| `--all` | watch every repository `init` registered (`~/.graphlume/registry.json`) from this one process, the most recently used first |
| `--max <n>` | with `--all`, how many repositories to watch at once (default 8); a registry entry with `watch_policy: always` is watched beyond it, and `watch_policy: disabled` keeps one out |
| `--workers N` | parse concurrency for each update; same meaning as for [`index`](#index) |
| `--memory-limit SIZE` | soft heap limit for the watcher, such as `1GiB`, or `off`; a limit above the machine memory budget is refused with `ErrOverBudget` (from `GRAPHLUME_MEMORY_LIMIT`, the watcher warns and takes the budget instead) |

Editors emit bursts of events for one save, so changes are debounced and
coalesced. Each file updates in its own transaction, so an agent querying
concurrently always sees a file either entirely before or entirely after a
change.

**One watcher per repository.** `watch`, `serve --watch` and `watch --all`
take a lease beside the index (`.graphlume/watch.lock`); a second one on the
same repository says it is already watched and leaves it to the first. A git
hook in a watched repository leaves `reindex.pending` for the watcher, which
reads it within a second, instead of starting a second background pass.

**Many repositories.** `watch --all` is one process for every repository
`init` registered: the `--max` most recently used, following the registry
every minute as you initialise or use others. Their updates share the
machine's background slots, so a `git pull` in ten repositories is applied a
few at a time. The rest stay current through their git hooks and an agent's
edit check. A repository that fails to start or stops with an error is
retried after 1 minute, then 5, then every 30, not on every rescan. The
repositories share the process's open-file limit, less 256 kept back: each is
given an equal share as its watched-directory cap, and one for which nothing is
left is refused with a message.

**Updates in slices.** An update applies at most 100 changed files and
30 seconds of work, commits it, and lets go of the index lock before the next
slice, so an agent's edit check or a hook waiting for the lock gets in. It
uses your configuration (`incremental_engine`, `gotypes_scope`) and starts no
external compiler; `resolve` and `enrich` run those.

**A rebase.** While git has a rebase under way the watcher notes that files
changed and waits; it updates once when the rebase ends.

**A branch switch.** When a change touches at least 300 files and one in 20
of the index (a checkout, a large pull), `watch` rebuilds the index instead of
updating it file by file, as `graphlume index` does. It builds in place, as `graphlume index --full` does: a new
run under the index's write lock, committed only at the end, so a failed or
interrupted pass leaves the current run answering. There is no temporary
database and no file swap, which would separate a live database from its
write-ahead log. If another writer (a git hook, the server's edit check) holds
the lock for more than two minutes, the pass is skipped and the next one picks
the changes up.

**Sharing the index lock with commands.** `watch`, the server's edit check, a
git hook's background pass and embeddings take the index lock in short passes.
None of them takes it while an explicit command (`index`, `resolve`,
`migrate`, `enrich`'s import, `doctor --vacuum`, ...) waits for it: they step
aside until it has run, with `freshness.fair_lock` on or off. Waiting commands
take it in the order they arrived. A command gives up with "another index is
running" only when one holder keeps the lock for 30 seconds without letting
go; while the lock changes hands it keeps waiting, up to ten times that.

**Start-up.** `watch` registers every directory, then reconciles the index with
the tree, then prints its banner:

```
$ graphlume watch
Watching django: 3273 directories (revision 2), ready in 1.59s. Press Ctrl-C to stop.
```

When registration takes longer than two seconds, a `watching N directories...`
line goes to standard error every two seconds until it is done, so a slow start
says it is still starting. (It took 1.6 s on django, so none was printed there.)
Ctrl-C during start-up stops it at the next directory. The reconcile runs after
registration and not before, so an edit saved while `watch` was starting is
picked up before the banner and not lost between the two.

**What a watch costs, and what it can see.** One watch per directory, and none
per file, on every platform:

| Platform | Mechanism | A file rewritten in place | A file created, deleted or renamed (how most editors save) | Limit |
|---|---|---|---|---|
| Linux | inotify, through fsnotify | reported at once | reported at once | `fs.inotify.max_user_watches`, one per directory |
| Windows | ReadDirectoryChangesW, through fsnotify | reported at once | reported at once | one handle per directory |
| macOS | kqueue on each directory, plus a sweep | found by the next sweep | reported at once | one file descriptor per directory |

macOS is the one with a trade in it. kqueue reports a write to a file only to a
process holding that file open, so the usual approach (and fsnotify's) opens
every file: 10,400 descriptors and as many `open` calls for django's 7,100 files
and 3,273 directories, which is what made start-up take 17 s to over a minute
and put a ceiling on the size of repository that could be watched at all.
GraphLume holds a descriptor per directory instead (3,298 on django). The
kernel then reports every change to a directory's listing at once, and a file
rewritten where it lies is found by a sweep that compares each file's size and
modification time with what was last seen. The sweep runs every two seconds, or
less often on a tree that takes long to sweep, so that it costs at most about a
twentieth of one core; an in-place write is therefore noticed within one sweep
interval and not instantly. On the BSDs fsnotify's kqueue backend is still
used, with a descriptor per file.

What the descriptor limit implies on macOS: the number of directories that can
be watched is bounded by the process's open-file limit (`ulimit -n`; the
per-process maximum is `sysctl kern.maxfilesperproc`, 10,240 by default on older
systems). `watch` refuses more than 8,192 directories with a named error before
that is reached. Hidden tool directories (`.venv`, `.idea`, `.claude` and the
like) are not watched; see [index](#index).

### `watch stop`

**Answers:** stop the watcher for this project. `graphlume watch stop [repo]`
asks the `graphlume watch` process for this project, or for the repository
path given, to finish. Servers and other commands are left alone; use
[`ps stop`](#ps-and-reload) for those.

### `service install`, `service uninstall`, `service status`

**Answers:** how do I keep every repository current without leaving a terminal
open? `service install` registers a per-user login service that runs
`graphlume watch --all`: a launchd LaunchAgent on macOS, a `systemd --user`
unit on Linux, a Task Scheduler logon task on Windows. It needs no
administrator rights. The service runs this binary by its resolved path, so
reinstall after moving or upgrading it to a new location. `service status`
says whether it is installed and running; `service uninstall` stops and
removes it, as `uninstall` does.

### `status`

**Answers:** what state is the index in, and how much is in it? All figures are
read from the registry; nothing is estimated.

`--fail-if-stale[=DURATION]` makes `status` a gate: after printing the report it
exits 1 when the index is behind `HEAD`, is absent, empty or on another schema,
when files on disk differ from it (uncommitted edits included; up to ten are
named), or, when a DURATION such as `24h` is given, was last indexed longer ago
than that. A DURATION that does not parse exits 2.

`Freshness:` is the word an MCP answer from this index would carry: `current`
when the files on disk match the index, uncommitted edits included, `stale`
when they do not (`Changed since:` counts them and names up to ten), `unknown`
when the comparison ran past its 1.5 s budget. Files GraphLume does not index
(excluded, binary, or of no language it reads) never count. `--json` has
`freshness`, `changed_since_index` (-1 when not measured) and `changed_files`.

`--metrics` prints the call, latency, error and watch figures (calls, errors and
latency per tool, watch updates and lag) that local `graphlume serve` and
`graphlume watch` processes recorded. It is the same text a shared server serves
on `/metrics`; it prints a note instead when nothing has been recorded yet.

```
$ graphlume status
Project:        nj
Index:          READY
Schema:         v1
Revision:       52fa3aef1f2cadcd3a3f874251eddc98d3efbbaa
Files:          1176
Symbols:        10534
Relationships:  0
Parsed:         956 (895 clean, 61 with syntax errors)
Syntax errors:  61 files read to the end with errors the parser recovered from; definitions inside the unreadable regions may be missing
Text only:      42 files searchable by text, no definitions (no definition query for the language): json 24, xml 11, markdown 5, yaml 2
Too large:      1 file over the size limit, not parsed and not searchable (raise index.max_file_bytes in .graphlume.yml to include them)
                  Src/Newtonsoft.Json.Tests/large.json (6.6 MiB)
Skipped:        177 files not indexed: no_grammar 168, binary 9
Last indexed:   2026-11-12T20:19:35+05:30
Index size:     22.0 MiB
Accuracy mode:  auto
MCP profile:    minimal
Capabilities:   code
```

`Free space` is the part of the index file that holds nothing, and
`Auto-vacuum` the file's mode. An index this build creates is `incremental`:
`index`, `resolve` and `watch` give its free pages back to the file system after
a write once there are at least 64 MiB of them and they are at least 20% of the
file, so the line reads `(reclaimed automatically)` and there is nothing to run.
`index.auto_compact: false` in `.graphlume.yml` turns that off; an index made
without auto-vacuum is left as it is, and `graphlume doctor --vacuum` compacts
either kind. See [performance.md](../performance.md#automatic-compaction).

`Semantic search` is one line: `off (opt-in: graphlume semantic enable)`, or, when
it is on, the model, how many of the eligible symbols have vectors, the bytes
they take, and whether they are current with the index (`STALE` with the reason
when they are not). `--json` carries it under `semantic`; [`semantic
status`](#semantic-enable-semantic-disable-semantic-status-semantic-embed) has the detail.

Below `Relationships`, one `<Language> graph:` line per language with
definitions says whether a compiler stands behind it: `Go graph:` for the
built-in type check, `Typescript graph:` or `Python graph:` when `resolve` ran
the compiler indexer (`compiler-checked (scip-typescript): 998 exact edge(s)
across 517 of 541 file(s)`), and `heuristic only` otherwise, with what would
change that. `--json` carries the same under `compiler_checked`.

*This output was captured before YAML, JSON, HTML and Markdown gained definition queries. On a current build those languages are parsed and yield symbols, so a `Text only` row lists fewer of them (for example Dockerfile, `go.mod` and diffs).*

The rows from `Parsed` to `Skipped` are the ones [`index`](#index) prints, read
live from the `files` table. `--json` carries them under `parse`, with
`largest_too_large`, `incomplete_files` and `failed_files` as lists of paths
with sizes; `too_large` counts every file over the size limit and
`line_scanned` how many of those are still searchable by text with
definitions found by a line scan (or, for C and C++, parsed in pieces); `parse_failures` is the files whose indexing was abandoned (failed plus
incomplete, the number that makes an index degraded) and `partial_parses` is the
files with `parse_status = 'partial'` (syntax errors plus incomplete).

`Index: DEGRADED` means at least one file's parse failed or was stopped early.
Syntax errors, text-only files and files over the size limit do not degrade an
index: nothing was abandoned in them.

**What `parse_status` means.** It describes what the parser did with the file,
not what was extracted from it. Whenever it is not `ok`, `parse_error` starts
with a reason token:

| `parse_status` | `parse_error` starts with | Meaning |
|---|---|---|
| `ok` | (empty) | read to the end, no syntax error |
| `partial` | `syntax_errors:` | read to the end; the text gives the number of error nodes and missing tokens and the line of the first |
| `partial` | `budget_exceeded:` | stopped on a parse limit; the text gives the byte and line and names the limit |
| `partial` | `stopped_early:` | the parser gave up before the end for a reason of its own |
| `failed` | (the error) | no usable syntax tree |
| `skipped` | `text_only:` | no definition query for the language; text indexed for search |
| `skipped` | `too_large:` | over the size limit; the text gives the size and the limit |
| `skipped` | `oversized:` | over the size limit, under the line-scan bound: not parsed whole, text searchable, definitions found by a line scan at medium confidence; a C or C++ file is instead parsed in pieces cut at top-level boundaries, so its definitions and calls are read |
| `skipped` | `no grammar …`, `binary`, `symlink`, `empty`, … | not indexed |

An index written by an older version used `partial` for "no symbol or reference
was recorded" and never gave it a reason. Such a row is shown as `recorded by an
older version`; it says nothing about the parse. `graphlume index` with a new
version re-parses every file and rewrites them.

### `doctor`

**Answers:** is the environment sane, and is the graph structurally sound?

| Flag | Effect |
|---|---|
| `--claude` | check only how Claude Code is set up to use GraphLume: the status line, the MCP registration, the tool list's digest, enabled plugins that keep the prompt cache warm, and the PreToolUse hook: its registration, its ledger's health (SQLite quick check, WAL), the ignore rules for raw logs, an allow rule that covers the wrapper for any command, and another hook on Bash that could rewrite the same call; and the SessionStart hook `setup --session-hook` adds, when there is one. Plain `doctor` checks the hooks too. It reads files and sends nothing |
| `--verify-index` | run the graph invariant gate: dangling edges, orphaned symbols, edges claiming compiler certainty without compiler evidence |
| `--resolution-precision` | adjudicate the heuristic resolver against compiler facts already imported into this index |
| `--vacuum` | reclaim freelist pages and defragment index database. Not needed for an index this build creates, which reclaims its own free space after each write |
| `--size` | where the space under `.graphlume` goes: each table with its indexes and row count, the write-ahead log, free pages, and compiler indexes beside the database. `--json` for scripts |
| `--baseline` | measure the index into a baseline (JSON): bytes per table and index from dbstat, rows per table, the write-ahead log's size and checkpoint sequence; with `--trace-in`, `--txstats`, `--rss-pid` and the enrichment log, phase times, write-transaction latency (p50, p99, by site), memory and lock waits. Reads only. `--baseline-out` writes it to a file, `--baseline-label` names it, `--baseline-sections` picks what is measured |
| `--compare-to` | compare a baseline (`--current`, repeatable, compared by median; or the one `--baseline` takes now) with this one, and exit 1 when a measurement grew more than `--tolerance` (default 0.10) and more than its noise floor (1 MiB of disk or WAL, 16 MiB of memory, 5 ms of p99, 50 ms of a phase). For CI |
| `--verify-toolchains` | re-hash every file of the full edition's `share/graphlume/toolchains` against the SHA-256 recorded when the edition was built. At run time GraphLume only checks that each file is there at its recorded size. Reads files, sends nothing |
| `--fail-on warn\|none` | `warn`: exit 1 when any check warns, for CI gates; without it, or with `none`, warnings alone exit 0. `--strict` is its deprecated alias |
| `--locks` | who holds the index and enrichment locks, and the write-ahead log's size: the first thing to look at when something seems stuck |
| `--engine` | run the v1 and v2 incremental engines (`index.incremental_engine`) on copies of the index and compare them |
| `--suspect-edges` | list the low-confidence edges that cross languages or communities, each with its reasons, most suspect first; a review aid that reads the index and changes nothing |
| `--secrets` | rescan the stored text with the current redaction rules and list the files that would change (paths only, never the text); exits 1 when there are any |
| `--fix` | with `--secrets`, redact that stored text in place |
| `--drift` | copy the working tree (uncommitted edits included) to a temporary directory, build it clean, and compare its distinct (source, target, kind) edges with the live index; reports missing and stale edges per kind and exits 1 on drift. Reads the index only; the release checklist runs it on dogfood repositories |
| `--enrich-log FILE` | with `--baseline`, the enrichment log to count lock waits in (default: `.graphlume/logs/enrich.log` when present) |
| `-b`, `--bundle` | write the sanitized diagnostic bundle [`bundle`](#bundle) writes; `--out FILE` (`-o`) names the file |
| `--offline` | can this machine index this repository with full compiler proof and no network? `yes`, or `no` with each missing indexer, toolchain or dependency set and how to bring it (a pack from `indexers bundle --platform`, or the full edition). A forbidden download does not make the answer yes. Reads files, sends nothing |

`--resolution-precision` needs a run holding both heuristic and compiler edges,
so import a SCIP index first. It reports precision, never recall, and it reports
the coverage the precision was computed over. `doctor`'s exit status is **not**
affected by the measurement — add `--json` to gate on it yourself; the report
lands under `resolution_precision`.

**Exit status.** `0` when every check is ok or only warns (a `[warn]` line,
which says what to do; the run ends by saying warnings do not fail it), `3`
when one is blocking (a `[FAIL]` line). With `--fail-on warn` a warning exits `1`,
for a CI gate that should fail on a degraded environment too. A CI step that
should fail only on a broken index runs plain `graphlume doctor --verify-index`.
`--json` carries the same value as `exit_code`, with the counts as `failed` and
`degraded`; the report is the only document on stdout, and a failing check is
said on stderr, not as an error document after it.

**Policy and restrictions.** Every run also reports:

| Check | What it says |
|---|---|
| `os policy` | the administrator's policy file (`/etc/graphlume/policy.json`, or `%ProgramData%\GraphLume\policy.json` on Windows) and whether it is active. A file anyone but an administrator can write, or one that does not parse, is refused as a whole and fails this check (exit 3) |
| `restrictions` | each restriction in force and the layer that set it: the policy, `GRAPHLUME_OFFLINE`, your user config or `.graphlume.yml` |
| `rejected overrides` | settings a weaker layer wrote that tried to relax a restriction, and so had no effect (a warning) |
| `semantic model` | the cached model checked offline against its pinned SHA-256 and the policy's `allowed_model_sha256`. A file that is not the pinned asset fails; one the policy does not allow, or a consented model missing from the cache, is a warning |
| `audit redaction` | only under `enforce_audit_redaction`: fails when the project's audit log still holds the arguments of calls recorded before 1.1.0 |
| `audit export` | only when `audit.syslog`, `audit.otlp_endpoint`, `audit.export_file` or `GRAPHLUME_AUDIT_EXPORT_FILE` is set: the outputs in force (the file with its schema id, `graphlume.audit/v1`). Fails on an address or file a server would refuse to start with, warns when `GRAPHLUME_OFFLINE` forbids a network output; it sends nothing and creates nothing. See [audit fields](../audit-fields.md#sending-the-log-elsewhere) |
| `instruction file` | only when a `CLAUDE.md` (with the files it imports), `.claude/CLAUDE.md`, `CLAUDE.local.md` or `AGENTS.md` of the project is over 16 KB, about 4,000 tokens: an agent that loads it is sent all of it with every request |

doctor never makes a network request. See [security](../security.md#the-os-policy-lock)
for the policy file and the layers.

```
$ graphlume doctor --verify-index
[ok  ]  go runtime                go1.25.13 darwin/amd64
[ok  ]  sqlite                    3.53.3
[ok  ]  fts5                      ENABLE_FTS5 present
[ok  ]  parse status              723 files: 702 clean, 6 with syntax errors, 0 incomplete, 0 failed, 9 text only
[ok  ]  dangling edges            none
[ok  ]  orphaned symbols          none
[ok  ]  unproven exact edges      none
...
```

On a repository with a file over the size limit:

```
[ok  ]  parse status  1176 files: 895 clean, 61 with syntax errors, 0 incomplete, 0 failed, 45 text only
[warn]  size limit    1 file over the size limit is not in the index
                        at Src/Newtonsoft.Json.Tests/large.json (6.6 MiB)
                        means: nothing in these files can be found, by name or by text
                        do:    raise index.max_file_bytes in .graphlume.yml, or leave generated files out
```

`parse status` is always printed when an index exists. It becomes a warning when
a parse failed or was stopped early, and then lists those files with the reason
stored for each. Two more checks appear only when they have something to say:
`size limit`, naming the largest files left out for their size, and `parse status
age`, when rows written by an older version are still in the index.

### `migrate`

**Answers:** bring an existing index's schema up to date with this build. It
applies any unapplied migrations, is idempotent, and neither rebuilds nor clears
indexed data. Every command opens the index through the same door and migrates
it too; this runs that step alone.

When migrations are pending, `migrate` first checks that the disk has room for
twice the index plus its write-ahead log and refuses, touching nothing, when it
does not. It then keeps a copy of the index as it was, `index.db.pre-vN` (N is
the schema version before the upgrade) beside the index. The copy stays until
the next successful `migrate` run removes it.

`migrate --check` changes nothing: it lists the pending migrations and exits 1
when there are any (0 when the index is current), so a deploy script can gate
on it. `--fail-on pending` is the same check; `--fail-on none` also only checks,
and reports pending migrations with exit 0. No `--fail-on` value applies
migrations: `--check` is the read-only mode, `--fail-on` only the gate on it.
The same holds for `docs --check` and `licenses --check` (`--fail-on drift`).

`migrate --down --to N` steps the schema back to version N, undoing the newest
migrations first, each in its own transaction. Only migrations that ship a down
step can be crossed; if one on the way has none, the command changes nothing
and names it. An index newer than the build is refused, never stepped down. See
[compatibility](../compatibility.md).

### `blindspots`

**Answers:** where is this index blind? It lists unresolved calls, untested
entry points with high fan-in, endpoints with no handler, tables declared but
unused (or used but undeclared), configuration read but never declared, and
files that failed to parse.

| Flag | Effect |
|---|---|
| `--kind <k>` | one kind: `unresolved_call`, `untested_critical`, `unmapped_endpoint`, `orphan_table`, `missing_config`, `unparsed_file` |
| `--limit N` | most per kind (default 50) |
| `--fail-on <sev>` | exit 1 when a blindspot of this severity or worse exists (`high`, `medium`, `low`) |

MCP equivalent: `blindspots`. There is no `graphlume missed` command; this is it.

### `bundle`

**Answers:** what do I attach to a bug report? It writes one sanitized JSON
file holding every check `doctor` runs (with the graph's invariants verified),
the index's state, the last 200 lines of each `.graphlume/logs/*.log` and of
`~/.graphlume/hub.log`, the GraphLume processes running on this project (`ps`),
the indexer plan (`indexers list`), the Git hooks (`hooks status`), the
effective configuration, the open-file limit, free disk and the file system
type. It holds no source code, secrets or tokens: credential-named settings
are removed and every log line and setting is redacted. It names no path on
this machine either: the home folder reads `~`, the repository `<repo>`, the
user configuration folder `<config>`, and the project name is a hash.

| Flag | Effect |
|---|---|
| `-o`, `--out <file>` | where to write it (default `graphlume-issue-bundle-<timestamp>.json`) |

### `accuracy`

**Answers:** how accurate is GraphLume on THIS repository, adjudicated against the compiler index you imported? Reports precision, recall and F1 per confidence tier and per language.

Recall is restricted to call sites: lines where the parser recorded a call AND the compiler resolved that line to exactly one definition. There, the correct target is known, and a caller GraphLume did not produce is a caller it missed.

| Flag | Effect |
|---|---|
| `--compare FILE` | path to a CSV of call predictions (`caller_file,caller_line,callee_name[,callee_file]`) from another tool to compare against the same compiler ground truth |
| `--label NAME` | label for the external tool in the comparison report (default `"Other tool"`) |
| `--json` | emit machine-readable JSON including coverage, miss causes and optional `comparison` |

```
$ graphlume accuracy
```

To compare against another tool's predictions:

```
$ graphlume accuracy --compare predictions.csv --label "External Indexer"
```

### `version`

**Answers:** which build is this? A source build reports `dev` and `unknown`,
which is correct rather than broken: the real values are injected with
`-ldflags` at release time. Its commit is the one Go recorded, with `-dirty`
when files were changed since, or `none` when Go recorded none.

```
$ graphlume version
graphlume dev (commit none, built unknown, darwin/amd64)
```

A binary built with build tags names them at the end of the line, as in
`graphlume v1.1.0 (commit abc1234, built 2026-12-12, linux/amd64, tags cgo_parser,embedmodel)`,
so two builds of one commit with different features (the C parser backend, the
built-in semantic model, OTLP export) print different lines; `--version` adds
the commit and the tags the same way: `(commit abc1234, tags ...)`.

`--json` (also `graphlume --version --json`) prints `version`, `commit`,
`build_time`, `go_os`, `go_arch`, `build_tags` (comma separated, empty for a
build with none). `grammar_set` is `release` for a binary built with the grammar tags and `development` for one built without them (a bare `go build` or `go install`); the text form adds a `grammar set: development` line for the latter, and such a binary must not be redistributed.

`--check` also looks up the latest release (one request, recorded in the
network ledger) and says whether `graphlume upgrade`, or the package manager
that installed this binary, has a newer one. `GRAPHLUME_OFFLINE=1` or a
restriction that forbids downloads skips the lookup, says what skipped it, and
exits 0. Under `--json` the answer gains an `update` object (`current`,
`latest`, `skipped`, `package_manager`, `command`, `up_to_date`).

```
$ graphlume version --check
graphlume v1.1.0 (commit 1a2b3c4, built 2026-12-07T10:00:00Z, darwin/arm64)
latest release v1.2.0; run 'graphlume upgrade'
```

---

### `upgrade`

**Answers:** replace this binary with the latest release, checked the way
`install.sh` checks it.

The latest release is read from the redirect the release page answers for
`releases/latest` (no API call, so no API rate limit). The archive for this OS
and CPU (`.tar.xz`, a `.tar.gz` for releases before 1.1.0, `.zip` on Windows)
must match its line in the release's `SHA256SUMS`. When `cosign` is on `PATH`
the signature on `SHA256SUMS` is verified against the release workflow's
identity for the tag, and one that does not verify stops the upgrade. The new
binary is written beside the old one and renamed over it, so an interrupted
upgrade leaves the old one working; on Windows the running binary is renamed to
`graphlume.exe.old` first (removed by the next upgrade).

A binary a package manager installed is not replaced: `upgrade` prints the
manager's command (`brew upgrade graphlume`, `scoop update graphlume`,
`winget upgrade graphlume`) and sends no request. `GRAPHLUME_OFFLINE=1` or a
restriction that forbids downloads refuses the upgrade before any request
(`refused`). Every request is recorded in `~/.graphlume/network.jsonl`.

| Flag | Effect |
|---|---|
| `--version TAG` | install this release (such as `v1.1.0`) instead of the latest, including an older one |
| `--require-signature` | refuse unless the signature on `SHA256SUMS` was verified (needs `cosign`) |

```
$ graphlume upgrade
graphlume v1.1.0 → v1.2.0 at /usr/local/bin/graphlume
  graphlume_v1.2.0_darwin_arm64.tar.xz: sha256 9f2c… matches SHA256SUMS
  signature on SHA256SUMS: verified with cosign (…/release.yml@refs/tags/v1.2.0)
```

`--json` prints the report: `current`, `latest`, `binary`, `archive`,
`sha256`, `signature`, `up_to_date`, `upgraded`, and `package_manager` and
`command` for a package manager's install.

---

### `languages`

**Answers:** which languages does this binary actually resolve, and to what
depth? `--verbose` lists the parsed-tier and text-only grammars too.
`--format markdown` prints the full capability matrix: every language with its
tier, the compiler indexer that proves it, and the route frameworks and ORMs
recognised in its files. That output is the
[languages reference](../reference/languages.md), so the counts are never typed by
hand; `--json` prints the tiers as a document.

The tiers are computed from what the parser can do at run time, not read from a
list, so this output cannot disagree with what the binary does. A language is
`typed` when it has definition, import and receiver queries and something that
tells candidates of one name apart — an arity query (Go, Java, TypeScript, C#, C++,
Kotlin, Scala) or a scope analysis that states the receiver's class (Python); `resolved` when it has
definitions and imports; `parsed` when it has a definition query and nothing more. A grammar that is
bundled without a definition query is not in a tier at all: it is listed as
`text only`: files in that language are indexed for full-text search and yield
no symbols. How much each language
actually yields was checked by hand; see
[verification](../../BENCHMARKS.md) (and the [first record](../../BENCHMARKS.md)).

```
$ graphlume languages
TIER              COUNT  WHAT YOU GET
typed             …      definitions, imports, receiver discrimination by arity or class — references can reach 'high'
…
```

The counts, and every language in each tier, are in the
[languages reference](../reference/languages.md).

Read the tiers as a coverage statement before trusting an empty relationship
result: a `parsed`-tier language will never produce a caller, and the absence is
a property of the tier, not of the code.

A file in a `text only` language is found by `search` and never by `symbol`;
the index records it as skipped with reason `text_only`. `--verbose`, `--json`
(`text_only`) and the languages reference list those languages.


### `hooks install`, `hooks status`, `hooks uninstall`

**Answers:** keep the index current on every commit, without a daemon.

| Flag | Effect |
|---|---|
| `--binary PATH` | (`install`) the `graphlume` the hook should call; default is this executable |

`install` writes Git `post-commit`, `post-merge`, `post-checkout` (branch
switches only) and `post-rewrite` (once at the end of a rebase) hooks that
re-index in the background, so the portal and any connected agent describe the
code you just committed, pulled or switched to. `init --all` installs them.
Mid-rebase, and in a repository a watcher already follows, the hook leaves the
update to the end of the rebase or to the watcher. The block
is written inside marked delimiters: an existing hook is appended to, never
replaced, and `uninstall` removes exactly the marked block. The hook runs
detached and swallows every failure — a hook that can fail a commit is a hook
people delete.

```
$ graphlume hooks status
post-commit: not installed
The index is only as current as the last 'graphlume index'.
Install it with: graphlume hooks install
```

`hooks status --json` prints `post_commit`, `post_merge` and `post_checkout`,
each with `path`, `installed` and, when they apply, `auxiliary_path`,
`needs_wiring`, `appended` and `already_current`; it exits 0 like the text form.
`hooks install --json` prints `binary`, `result` (the post-commit hook's state)
and `hooks` (the three states); `hooks uninstall --json` prints `removed`.

Prefer `watch` when you want the index to follow edits rather than commits, and
the hook when you want nothing running in the background.

## Compiler-backed accuracy

### `enrich`

**Answers:** is compiler proof still being added, and how did it end? At a
terminal, `resolve` (and `init`) finishes once the graph is usable and leaves
the compiler indexers to a background `graphlume enrich`. It runs them with no
lock held, so `watch`, git hooks and agent edits keep the index current
meanwhile, and writes what they prove under the index lock only while it
imports. A file changed while its indexer ran is left out, and its project runs
again. Agents' answers say, while it runs, which projects are not proven yet.

```
graphlume enrich status            # progress, and how each indexer ended (with a code)
graphlume enrich wait --timeout 10m   # exit 0 finished, 1 failed or stopped, 3 timed out or replaced
graphlume enrich stop              # what it already wrote stays
graphlume enrich                   # run it now, in this terminal
```

`graphlume enrich` takes `--timeout` (each indexer subprocess, default `10m`)
and `--allow-repo-build`, which means what it means for
[`resolve`](#resolve).

`enrich wait` waits for the enrichment running when it starts, not for any
that replaces it. When a newer one has started by the time the first ends, it
says how the first ended (exit 0 or 1, as above) and names the newer one's pid;
exit 3 means it was replaced and how it ended was not recorded. `graphlume
--json enrich` prints one document when the run ends: what `enrich status
--json` prints (`present`, `running`, `interrupted`, and `state` with the phase
and each indexer's outcome), plus `summary` and `already_running`.

It runs in the foreground instead (inside `resolve`, as before) without a
terminal, in CI (`CI` set), in a container, on a network file system, with
`resolve --foreground`, with `GRAPHLUME_ENRICH=foreground`, or with
`accuracy.enrichment: foreground` in the user config. Its output goes to
`.graphlume/logs/enrich.log`. Step codes: `toolchain_missing`,
`version_mismatch`, `missing_deps`, `compile_error`, `timeout`, `killed`,
`build_consent`, `android`, `busy`, `stopped`, `no_sources`, `excluded`.

### `why` and `logs`

`graphlume why <from> <to>` lists every edge from a symbol named `<from>` to one
named `<to>`: its kind, its confidence, its source (compiler or heuristic, with
the rule) and the `file:line` that justifies it. No edge means unresolved, not
proof of no call.

`graphlume logs [enrich|auto-index|hub|network] [-n N] [--follow]` prints the end
of a log under `.graphlume/logs`; `hub` is the portal's `~/.graphlume/hub.log`
and `network` the network ledger `~/.graphlume/network.jsonl`. `-n`, `--limit`
is how many lines from the end (default 50), and `-f`, `--follow` keeps printing
new lines until Ctrl-C; when the log does not exist yet, it waits for it to
appear.

### `--trace-file`

Any command takes `--trace-file <path>`: when it ends, successful or not, it
writes where its time went as a Chrome trace. Open the file in
`chrome://tracing` or [ui.perfetto.dev](https://ui.perfetto.dev). The command is
the outer span; inside it sit the index lock wait, parsing, binding, the Go type
check, each compiler indexer on a lane of its own, the imports, the final
edge count and, with semantic search on, the embedding pass. The file stays on your machine; nothing is sent anywhere.

```bash
graphlume resolve --foreground --trace-file resolve.json
```

### `--pprof`

`--pprof cpu|heap|heap-peak|block|mutex` writes a Go profile of the command when it ends,
to `--pprof-out` (default `graphlume-<kind>.pprof`). Attach it to a report of a
slow or memory-hungry run; read it with `go tool pprof <file>`. `heap` is the
live heap at the end; `heap-peak` is the heap profile taken when the live heap
was largest, for a run whose memory peaks mid-way (type checking during
`index` or `resolve`) and has fallen back by the end.

### `ps` and `reload`

`graphlume ps` lists the GraphLume servers (`serve`), watchers, portals (`ui`)
and background enrichers this user is running for the project (`--all` for
every project): pid, address, uptime and version. Each process records itself
in `run/` beside the user config while it runs; an entry whose process is gone,
or is not a GraphLume process, is dropped.

`graphlume ps stop <pid|repo>` asks a listed process (or every one running for
that repository) to finish, and `graphlume watch stop [repo]` does the same for
a repository's watcher. Only processes this user started and `ps` still lists
are touched, and the command never stops itself.

`graphlume reload [pid]` makes a running `serve --tokens-file` server read its
tokens file again without dropping a connection (SIGHUP on Unix; a Windows server reads the file again within 5 seconds of a change).
Nothing else needs a reload: a server reads the index afresh for each answer.

`graphlume ps profile <pid> --kind heap|goroutine|cpu [--seconds N]` takes a Go
profile of one of those processes (`cpu` samples for `--seconds`, default 30).
The request goes through a control file beside the registry entry, which only
this user can write, so no network listener is opened and another user's
process is refused. The target writes the profile to its project's
`.graphlume/profiles/`; read it with `go tool pprof`.

### `indexers`

**Answers:** which compiler-backed indexers apply here, and can this machine run
them? `indexers list` and `indexers install` are the two used most; `pins`,
`fix`, `bundle` and `stage` are below.

`indexers list` is pure inspection — it changes nothing and installs nothing.
With `--fail-on not-ready` (`--strict` is its deprecated alias) it exits 1
when any detected language's indexer is not ready,
for a CI step that should fail then.

`--json` prints the plan with snake_case keys and `rows` beside it: `rows` is
the table (`language`, `indexer`, `status`, `dir`, `files`, `checked_files`,
`proof_pct`, left out when there is no index to read, and `fix`). The plan has
`repo_root`, `accuracy`, `provision_policy`, `restrictions`, `runner`,
`containers`, `timeout_ms` (each indexer's time limit in milliseconds),
`projects` (`language`, `dir`, `markers`), `toolchain` (one entry per tool:
`tool`, `present`, `path`, `version`, `probe_error`, `timed_out`, `off_path`),
`steps` (per indexer: `language`, `dir`, `indexer`, `pin_version`, `installed`
and the `installed_*` fields, `needs_provision`, `provision_refused`,
`needs_build_consent`, `needs_managed_node`, `missing_tools`, `blocked`,
`reason`, `advisory`, `notes`, `excluded`), `unplanned` (languages with source
files and no project), `sources`, `build_consent`, `ci_proved`, the
`node_heap_mb`, `max_parallel`, `allow_repo_build`, `npm_install`,
`managed_node`, `container_workcopy`, `java_offline`, `java_network`,
`mount_local_artifacts`
and `managed_node_bin` settings, and `note`. Empty lists are `[]`.

```
$ graphlume indexers list
Accuracy mode: auto
Toolchain:     go: go version go1.25.13 darwin/amd64

LANGUAGE  INDEXER   STATUS    PATH
go        go/types  built in  .
```

The `Toolchain:` line names the tools the detected projects need, and is left
out when they need none. A language whose source files have no project is
listed rather than hidden: Python scripts with no `pyproject.toml`,
`setup.py`, `requirements.txt` or `Pipfile` show as `not planned`, with the file
count and what to add. A Python marker with no `.py`, `.pyi` or `.ipynb` file
beneath it (a `docs/requirements.txt`) plans nothing. C and C++ code gets a `scip-clang` row and a note: the
indexer needs a `compile_commands.json` from a working build and runs only with
`--allow-repo-build`, and the note gives the command for the build system found
(CMake, Meson, SCons or make). A C# project without the .NET SDK shows
`blocked: needs dotnet`, and says the SDK comes before `scip-dotnet`. Setup
offers you declined are listed at the end.

A ready indexer's STATUS says where its copy came from: `ready (installed by
GraphLume)` for one in GraphLume's own toolchains folder (shared by every
project on the machine, so a second project does not download it again),
`ready (full edition)` for one shipped beside the binary, and `ready (found on
PATH)` for one you installed yourself.

```
$ graphlume indexers list        # a C++ engine built with SCons, plus a few Python scripts
Accuracy mode: auto

LANGUAGE  INDEXER      STATUS                                         PATH
cpp       scip-clang   blocked: 1387 files, no compile_commands.json  neo
python    scip-python  not planned: 10 files, no project              .
...
```

The ten-file threshold in `status` and `resolve` (see `resolve`) decides only
whether a missing indexer earns a hint there; `indexers list` shows every
language it finds.

`indexers install` provisions them. Every download is pinned to an exact version
and verified against a recorded digest; a mismatch refuses rather than
installing, and an indexer with no recorded digest is never fetched at all.

| Flag | Effect |
|---|---|
| `-y`, `--yes` | install without prompting (still verifies digests) |
| `--managed-node` | when no usable Node.js is installed, let GraphLume download its own pinned, SHA-256-checked Node for the Node-based indexers. It is kept off your `PATH` and the choice is remembered in your user config (`accuracy.indexers.managed_node`) |
| `--from FILE` | install from a toolchain pack written by `indexers bundle`, for a machine with no network (see below) |
| `--ask-again` | forget the setup offers you declined during `init` (`accuracy.indexers.declined` in your user config), so `init` asks again; installs nothing |
| `--out-dir DIR` | write the `.scip` files into `DIR` (created if absent, must be empty) instead of a temporary directory, so a script knows where to find them |
| `--allow-repo-build` | permit running code the repository chooses (Java's Maven or Gradle build, C/C++ via `compile_commands.json`, Rust's cargo build scripts and macros). Refused by default. Running Java in a container (`accuracy.indexers.containers: [java]`, which `graphlume init` offers) keeps the build off this machine and still needs this yes. A policy with `allow_repo_build: false` refuses the container build as well |

`indexers pins` prints one tab-separated line per indexer this build may
install, with five fields: name, version, channel, the reference it installs,
and the digest it verifies (`-` where the channel verifies itself, as
`go install` does against the checksum database). Pinned peer packages follow
the digest as `,package@version=sha256`, and a pin whose whole npm closure is
pinned by SHA-512 ends with `,closure=sha256:<hex>`, one hash of every package
in that closure.

```
$ graphlume indexers pins          # on macOS arm64
rust-analyzer	2026-11-16	standalone-release	rust-analyzer@2026-11-16 (standalone release)	sha256:608b7c7d...
scip-clang	0.4.1	standalone-release	scip-clang@0.4.1 (standalone release)	sha256:34a2eb7a...
scip-dotnet	0.2.16	nuget-tool	scip-dotnet@0.2.16 (NuGet)	-
scip-go	v0.2.10	go-install	github.com/scip-code/scip-go/cmd/scip-go@v0.2.10	-
scip-java	0.14.1	standalone-release	scip-java@0.14.1 (standalone release)	sha256:06be799e...
scip-python	0.6.8	npm	@sourcegraph/scip-python@0.6.8	2fbf424f...,closure=sha256:64b26298...
scip-ruby	0.5.1	standalone-release	scip-ruby@0.5.1 (standalone release)	sha256:af0c8be1...
scip-typescript	0.3.14	npm	@sourcegraph/scip-typescript@0.3.14 (with typescript@5.9.3)	92a88678...,typescript@5.9.3=10e108c9...,closure=sha256:1115d860...
svelte2tsx	0.7.63	npm	svelte2tsx@0.7.63 (with svelte@5.57.3, typescript@5.9.3)	f7232c6b...,closure=sha256:81bf1c41...
```

The table is this platform's: `scip-clang`, `rust-analyzer` and `scip-ruby` are
pinned standalone releases only where the project publishes an asset for the
platform. Elsewhere they are absent from it, installed by you, not by
GraphLume, and `indexers list` says, when they are missing, that GraphLume does
not install them here and gives the tool's own install line. A `rust-analyzer`
from rustup or on your PATH is used before the pinned copy.

`indexers pins --json` prints a list with one object per pin: `indexer`,
`language`, `version`, `channel`, `ref`, `binary`, `version_args`, `peers`
(each `package`, `version`, `tarball_sha256`), `library`, `docker_entry`, and,
where the channel has them, `module`, `npm_package`, `tarball_sha256`,
`image`, `image_digest`, `release_url`, `release_sha256`, `release_archive`,
`release_entry`, `nuget_package` and `install_hint`.

`indexers install --json` prints one document: `indexes` (each run's
`project` with `language`, `dir` and `markers`, `indexer`, `index_path`,
`bytes`, `argv`, `exit_code`, `duration_ms`, `peak_rss_bytes`, `timed_out`
and, for a failed run, `diagnostic`), `output_dir`, `provisioned` (`indexer`,
`version`, `path` or `image`, `preexisting`, `shipped`, `probe_timed_out`),
`skipped` (`project`, `indexer`, `reason`, `missing_tools`, `not_installed`,
and `error` and `diagnostic` when there are any) and, when an install
failed, `error`.

(Digests abbreviated here.) The output depends on nothing but the binary: no
repository, config or network is read. That makes it a sound CI cache key: the
key changes exactly when a pin changes, which is how the change-safety workflow
caches `scip-go`.

`indexers uninstall NAME` removes every installed version of one indexer or toolchain (`scip-go`, `node`, ...) from GraphLume's own toolchain folder, and a 1.0 install of it from `~/.graphlume/bin`. NAME is matched exactly; a tool on `PATH`, the full edition's shipped toolchains and every other indexer are left alone. An unknown name is a usage error (exit 2); a pinned indexer that is not installed says so and exits 0. `indexers install` fetches it again.

`indexers bundle --out <file> [--platform os/arch]` writes a **toolchain pack**:
every pinned indexer file and the managed Node for one platform, each checked
against its pin as it is downloaded, with a manifest naming the platform and a
licence notice. `--platform` builds one for another machine (`darwin/amd64`,
`darwin/arm64`, `linux/amd64`, `linux/arm64`, `linux-musl/amd64`,
`windows/amd64`); the release publishes one per platform as
`graphlume-toolchains_<tag>_<os>_<arch>.tar.gz`. On the offline machine
`indexers install --from <file>` installs it, checking every file against that
binary's pins again, and refuses a pack built for another platform. The **full edition** (`graphlume-full`) is the binary with a pack already installed beside it, read-only, in `share/graphlume/toolchains` (`indexers stage --from <pack> --into <dir>` lays it out). GraphLume looks for a toolchain in `GRAPHLUME_TOOLCHAIN_DIR`, then that folder, then your cache, and installs only ever go to the cache, so `init` asks nothing about the indexers the edition carries.

`indexers fix` lists a remedy for every indexer that is not ready. `--safe`
applies only the remedies on a fixed allowlist: installing a pinned,
checksum-verified indexer that runs nothing of the repository (`scip-typescript`,
`scip-python`, a standalone release, the managed Node when `managed_node` is on),
moving a verified 1.0 install into the toolchains directory, and removing
interrupted installs and files an interrupted compiler pass left in the
repository. `-y`, `--yes` consents to the installs `--safe` makes, as
`indexers install --yes` does. Everything else (a JDK, Docker images, rustup
components, a repository's own npm install or build) is printed for you to run.

Which indexers may be installed, and whether installation may happen without
prompting, is controlled by your **user** config (`~/.config/graphlume/config.yml`)
and never by the repository. A cloned repo must not be able to decide what runs
on your machine.

### `semantic enable`, `semantic disable`, `semantic status`, `semantic embed`

**Answers:** can I find code by what it does, when no name in the question
matches a name in the code? Semantic search embeds each function, method, type,
class, interface and route handler (its split name, its container, its signature
and the first line of its doc) with a small static model that runs on this
machine, and uses the closest matches only to choose where a search or a context
pack starts. Every eligible symbol is embedded, test files' included; the
semantic ranking hybrid search fuses leaves test files out unless the query
names tests (`test`, `tests`, `spec`, also inside an identifier), while
search's `mode semantic` and context packs rank them too. A semantic hit is a
*discovery mode* (`semantic_seed`), never a confidence: everything reached from it still comes from the graph with its own
edge confidence, and a semantic hit is never `exact`.

It is **off until you turn it on**, and it never uses the network:

- The model is one pinned file, converted by GraphLume from the upstream weights
  and verified against a SHA-256 compiled into the binary. Release builds carry
  it inside the binary, so turning it on downloads nothing; `semantic status`
  names the model, its source and whether it is built in.
- It is turned on by `semantic enable`, `init --semantic` or `init --all`. A
  build without the model (`go install`, a source build) has no default
  download location: it installs the file from `--model-dir DIR`, or fetches it
  from `GRAPHLUME_MODEL_MIRROR` into `~/.graphlume/models`, only after you say yes: `semantic enable`,
  `init --semantic`, `init --all --yes`, or a yes at the `init --all` prompt. The yes is recorded in your **user** config
  (`semantic:`), never in the repository. A repository's `.graphlume.yml` cannot
  enable it (a `semantic:` key there is ignored with a warning), and no MCP tool
  can enable it or download anything.
- `GRAPHLUME_OFFLINE=1` forbids the download (the cache or `--model-dir` only).
  `GRAPHLUME_MODEL_MIRROR=URL` downloads from `URL/<file name>` instead of the
  release; the checksum still applies. `--model-dir DIR` installs a file you
  copied there, for an air-gapped machine.
- A missing, corrupt or mismatched model never blocks `index`, `context` or
  `search`: one diagnostic is printed and results are lexical.
- The vectors never hold up the graph. `init --index` (and `init --all`)
  publishes the graph first, then writes the vectors as a resumable job: in
  the background at a terminal, otherwise right after. The job commits in
  steps and records its progress in `.graphlume/embed-job.json`; until it
  finishes, a search by meaning carries `degraded: embeddings N% done` and
  `semantic status` shows the job. `semantic embed` resumes a job that stopped.

| Command | What it does |
|---|---|
| `semantic enable [-y|--yes] [--model-dir DIR]` | Fetch and verify the model if it is not cached, record consent, then embed the **existing** index in place. The index run is unchanged; nothing is re-indexed. Safe to run again: only symbols whose text changed are embedded again. `--yes` accepts a changed pinned model without a question (a new GraphLume that pins a different file asks again; without a terminal and without `--yes` it stops) |
| `semantic disable [--purge-model]` | Clear the consent and delete this repository's vectors. `--purge-model` also removes the cached model and its licence. Other repositories keep their unused vectors until you run it in each |
| `semantic status [--json]` | Whether it is on, the model and its source, vectors against eligible symbols, bytes, the `max_symbols` cap when it leaves symbols out, and whether the vectors are current with the index run |
| `semantic embed [--json]` | Run or resume the embedding job: write the vectors the committed index is missing, in committed steps, recording progress in `.graphlume/embed-job.json`. Does nothing when the vectors are complete |

```
$ graphlume semantic status        # fixtures/payment-platform, after `semantic enable`
Semantic search: on
  Model:    blink-code-16m-int8
  Source:   minishlab/blink-code-16M@2ffade466e57c827b49480cdb20aa69569467f6d (MIT license), built into this binary
  Vectors:  29 of 29 eligible symbols, 9.3 KiB (328 bytes each)
  Current:  yes, written for index run 1
```

A vector costs 328 bytes: 256 bytes of int8 values, 32 bytes of sign bits for the
shortlist, a 32-byte hash of the embedded text and an 8-byte scale. A build
without the model says `not built into this binary` (or names the mirror) and
adds a `Cached:` line; `--model-dir` or `GRAPHLUME_MODEL_MIRROR` is how the file
reaches such a build, and `scripts/release/build-model.sh` builds it from the
pinned upstream weights.

Vectors are written under the same index lock as every other write, on every
write path: a full index, an incremental update, `resolve` and `watch`. A
symbol keeps its vector while its file path, qualified name and embedded text
are unchanged, even when a rebuild or an update gives it a new id, and a pass
over vectors that are already current reads only the symbols that have none;
[performance](../performance.md#semantic-search) has the measured cost. The cap,
`semantic.max_symbols` in your user config (default 300000), keeps exported and
top-level symbols first when a repository has more; `status` names the number
left out. It must be a positive number: 0 or a negative value turns semantic
search off with one diagnostic (`enable` refuses it) while every other command
carries on lexically. `semantic.experimental_context: true` also lets
`context` packs and prompt grounding seed from semantic hits (`context
--experimental-semantic` does so for one command); it is off by default because
that use did not pass the recall gate. See [security](../security.md#the-semantic-search-model) for the trust
model.

### `scip import`

**Answers:** takes a `.scip` index that already exists — usually from CI — and
writes its relationships in as `exact`/`compiler` facts. Nothing is ever
downgraded, so importing a stale index cannot weaken the graph, and importing
the same index twice is a no-op.

The index is taken on your word. `scip import` does not check that the file
describes the source on disk; naming the file is your statement that it does,
and its relationships are marked `exact` on that basis. The one producer it
refuses is GraphLume's own `export --format scip`: its references are
GraphLume's heuristic edges, not a compiler's.
The text output ends with a note saying so and `--json` carries
`"verified": false`. Import only an index you or your CI built from this
commit. `resolve` never imports an `index.scip` it finds in the repository, and
[`scip pull`](#scip-pull) checks where a CI artifact came from.

| Flag | Effect |
|---|---|
| `--path-prefix <dir>` | repo-relative directory the index's documents hang off, when the index records absolute build-container paths |
| `--max-bytes N` | cap the index size in bytes (default 8 GiB; `0` or `off` = no cap; a negative number is refused) |

Order matters: index, resolve, then import.

```
$ graphlume scip import index.scip
scip-go 0.2.7: 313 document(s), 276 matched
symbols: 4376 matched, 14810 with no counterpart in the index
edges:   15885 new, 0 upgraded from heuristic, 1026 already known
         72729 reference(s) point outside the indexed repository
         3173 reference(s) the indexer attributed to a file rather than a definition were skipped
duration: 2.218s

37 of 313 document(s) matched no indexed file (88% matched).
```

Paths are the usual failure. If the matched-document count is zero, pass
`--path-prefix`. `0 upgraded from heuristic` is expected, not a failure — see
[FAQ.md](../FAQ.md#why-does-scip-import-say-0-upgraded-from-heuristic).

### `scip pull`

**Answers:** can I use the compiler indexes CI built instead of running the
indexers here? Downloads the artifact `graphlume-scip-<sha>` (the Action's
`upload-scip` input) with your own `gh` login and imports each index's documents
whose source file has, in this index, the content hash CI recorded. Edited files
are left out; an index with no unchanged file reports `stale_artifact`. When all
of a project's files match and the indexer version is the same, the next
`resolve` uses CI's index instead of running the indexer.

```bash
graphlume scip pull [--commit SHA] [--repo OWNER/NAME] [--lookback N] [--workflow FILE] [--from DIR]
```

`--attestation auto|required|off` checks the artifact's build-provenance
attestation, as for [`index pull`](#index-export-index-pull-index-import) (default `auto`).
`--from DIR` imports an artifact already downloaded and unpacked, with no
network. The download is checked like `index pull`'s: only flat `.scip` and
`.key` files, in pairs, within a 4 GiB cap. An index whose SHA-256 is not the one
its sidecar records is removed, not imported, and reported as `digest_mismatch`.
`--json` reports `commits_behind`, how many first-parent commits before `HEAD`
the artifact's commit is (`0` for `HEAD` itself); with `--from` there is no
commit, and `commit`, `commits_behind` and `artifact_id` are left out.

---

## Asking the index questions

All five of these answer the same questions as the MCP tools, against the same
index.

### `search`

**Answers:** which files contain this text? Full-text over the index's FTS5
tables. Identifiers are indexed by their parts, so `callback` matches
`handlePaymentCallback`. This searches **text**; to find a definition by name,
use `symbol`.

| Flag | Effect |
|---|---|
| `-n`, `--limit N` | maximum files to report (default 20; must be at least 1) |
| `--expand a,b,c` | identifier names you believe the code uses, at most 12; searched below the query's own words |

The query is built as the MCP `search` tool builds it: punctuation
separates words, so `a.go`, `main()`, `hello-world` and `x:y` search for those
words side by side and never reach the full-text parser as syntax. `AND`, `OR`
and `NOT` between two terms, a trailing `*` and a quoted phrase keep their
meaning. `--json` keys are `file_id`, `path` and `score`.

Words that must all match may be anywhere in a file, and `NOT` leaves a file
out when the word is anywhere in it, whatever the file's size. A file over
1 MiB is indexed in pieces cut at line ends, so a quoted phrase that runs
across such a cut is the one thing a search of it can miss.

`--expand` is the MCP `search` tool's `expand`: the files the names find are
fused with the query's by reciprocal rank at 0.6 of its weight, a file only
they find is listed when it matches two of them and tagged
`discovery_mode=agent_expansion`, and what was dropped is logged. With it the
`--json` keys are `query`, `expand`, `index_revision`, `matches` (each with
`path`, `why`, `discovery_mode` and `expand_terms`), `truncated` and `notes`.

```
$ graphlume search callback -n 5
internal/search/tokenize_test.go
internal/compile/compile_test.go
fixtures/payment-platform/src/main/java/com/pay/controller/CallbackController.java
internal/context/task_test.go
internal/cli/final_test.go

5 file(s) matching "callback".
```

Coverage is indexed files only: binary, generated and oversized files are
recorded in the index but carry no searchable text, and secrets are redacted
before storage.

### `symbol`

**Answers:** where is this defined? Exact by default — asking for
`TransactionService` returns that type, not the forty symbols whose names
contain it. When nothing matches exactly, the nearest names are suggested
("did you mean").

| Flag | Effect |
|---|---|
| `--kind <kind>` | restrict to one kind (class, interface, method, function, …) |
| `-n`, `--limit N` | maximum definitions to report (default 50) |
| `--fuzzy` | rank names that resemble the query (prefix, substring, a typo or two) instead of requiring an exact name |

```
$ graphlume symbol Server --kind class
KIND   NAME    LOCATION                   CONFIDENCE
class  Server  internal/mcp/server.go:41  high (source_code)

1 definition(s) named "Server".
```

The confidence shown is the confidence of the **extraction**, so a
compiler-proven definition is distinguishable from a parsed one.

When a definition is in a generated file, the answer ends with the file to
edit instead, read from the generator's header when the file was indexed:

```
Generated files (edit the source, then regenerate):
  gen/user/v1/user.pb.go (generated by protoc-gen-go): source proto/user/v1/user.proto [high, path_suffix]
```

A source several indexed files match is listed with its candidates and none is
chosen; one no indexed file matches is reported as not in the index. `--json`
carries the same as `redirects`.

### `explore <name>`

**Answers:** everything about one symbol in one call: its source with line
numbers, its callers (exact and inferred kept apart), its callees and any HTTP
routes bound to it.

| Flag | Effect |
|---|---|
| `--path <file>`, `--line N` | choose between definitions that share the name |
| `--limit N` | most callers and callees to list (default 15) |
| `--min-confidence <c>` | lowest confidence to report: `exact`, `high`, `medium`, `low` |
| `--diagram <fmt>` | print the callers and callees as `mermaid`, `dot` or `html` instead |

### `references`, `callers`, `callees`

**Answer:** what points at this symbol, what calls it, and what does it call.
`references` is broadest — calls, imports, implementations, extensions and plain
references. `callers` is call edges only. `callees` points away from the symbol.
All three share the same flags.

| Flag | Effect |
|---|---|
| `-n`, `--limit N` | maximum relationships to report (default 100) |
| `--min-confidence exact\|high\|medium\|low` | drop edges below this confidence |
| `--path <substring>` | disambiguate by file path substring |

```
$ graphlume callers Redact
Redact (function) at internal/security/redact.go:67

KIND   SYMBOL       EVIDENCE                          CONFIDENCE
CALLS  Bound        internal/mcp/framing.go:153       high (source_code)
CALLS  RedactFile   internal/security/redact.go:122   high (source_code)
...
17 caller(s).
```

**An empty result is never presented as proof of absence.** It reports the
index's measured resolution coverage instead:

```
$ graphlume callees profileTools
profileTools (function) at internal/mcp/server.go:129

No callees found.

41% of 29506 references are bound to a definition (15381 point outside this
repository, 2063 were too ambiguous to bind). An empty result is a lower bound,
not proof that nothing uses this symbol.
```

**A name with several definitions.** `callers` and `callees` answer for a
function or method when the name also names a type (a class and its
constructor), as the agent tools do, and otherwise for the definition with
the most recorded relationships; the first line says which, and the others
are listed after the answer. `--json` carries `"ambiguous": true` and
`candidates`, every definition of the name with `id`, `name`, `fqn`, `kind`,
`path` and `line`, the one answered for first (`[]` when the name is
unambiguous); `target` and `summary` name the same definition. `explore` and
`implementations` (which prefers a type) do the same.

### `edge`, `edge dispute`

**Answers:** how do I tell the index about an edge no parser can see, or that
one it found is wrong? Relationships a person knows are declared in
`.graphlume/links.yml` (`links:` entries with `from`, `to`, `kind` and
`reason`). They are stored as `source=declared` at high confidence, labelled
`declared` in answers, and go stale (reported, not written) when an endpoint
disappears. A declared edge whose pair also has an indexed edge of another kind
is reported as a conflict.

`graphlume edge dispute <from> <to> --reason <text>` records an edge as wrong:
the dispute is written to `links.yml` (under `disputed:`), so it survives
reindexing, and every edge from `<from>` to `<to>` is hidden from answers,
which say the edge was disputed. Endpoints are matched by exact qualified
name, else by a bare name unique in the index.

| Flag | Effect |
|---|---|
| `--reason <text>` | why the edge is wrong (required) |

`edge dispute` is text-only: `--json` is refused.

### `context`

**Answers:** what would an agent be handed for this task? This is what
`context` serves over MCP, printed for a human, and it is the fastest
way to see *why* an agent received what it received.

| Flag | Effect |
|---|---|
| `--max-files N` | override the file budget |
| `--max-lines N` | override the excerpt line budget |
| `--experimental-semantic` | also seed the pack from semantic search, where it is enabled (experimental: it did not pass the recall gate for context packs) |
| `--max-symbols N` | override the symbol budget |
| `--show-excluded` | list everything considered and left out, with the reason |
| `--expand a,b,c` | identifier names you believe the code uses, at most 12; each counts as half a task word, and an item only they admit is tagged `discovery_mode=agent_expansion` with no confidence |

```
$ graphlume context "Add secret redaction to MCP responses"
Task: Add secret redaction to MCP responses
Understood as: Concepts: mcp, redaction, responses, secret, add; action: add.
Anchored on 20 symbols named by the task (MCPProfile, MCPMinimal, …); expanded
to 1462 reachable symbols in the call graph

KIND      NAME        LOCATION                        WHY
class     MCPProfile  internal/config/config.go:90    named by the task (matches "mcp"); text also matches …
...
```

Every item carries a non-empty reason it earned its tokens, and `--show-excluded`
prints the rejections with theirs.

### `scope`

**Answers:** where do I start on this task, which tests do I run, and what
should I not read? It is the MCP `scope` tool printed for a person.

The task is read the way `context` reads it (the same parser and graph walk).
It lists the entry files, most relevant first; the tests to run, found by the
tests capability and ordered strongest evidence first (a test reached by a
proven call before one matched by its file name); and a stable block naming the
files not to open in full (generated, vendored, lock or oversized) and the
entry files that rank among the repository's change hotspots. The stable block
is the same bytes, with the same `prefix_sha256`, on every run against the same
index. An empty test list is unresolved, not absent.

| Flag | Effect |
|---|---|
| `--max-files N` | most entry files to list, 1 to 50 (default 10) |

`--json` prints the structured answer, with the stable block under
`stable_context`.

### `trace-lookup [file]`

**Answers:** where in this repository did this crash happen, and what do I run
to test it? It reads a stack trace from a file, or from standard input when no
file (or `-`) is given, and ties each frame to the index. It is the MCP
`stacktrace` tool printed for a person.

```
graphlume trace-lookup < crash.txt
graphlume trace-lookup panic.log
pbpaste | graphlume trace-lookup --json
```

It reads Go panics and goroutine dumps, Java and Kotlin exceptions (`Caused
by:`, `Suppressed:`, `... N more`), Python tracebacks (chained, exception
groups) and V8 stacks (Node.js, Chrome, `[cause]:`). Each frame is one of:

- **owned:** tied to one indexed file, with the definition its line falls in,
  that definition's declaration and up to five tests that reach it;
- **ambiguous:** several indexed files match equally well. It is left
  unresolved with its candidates, and no definition is chosen;
- **external:** the runtime's own layout puts it in the standard library or a
  dependency (GOROOT, the Go module cache, `site-packages`, `node_modules`,
  `node:`, the JDK), and no indexed path matches it whole;
- **unmatched:** no indexed file matches. That is not proof it is
  third-party: generated, oversized and excluded files are not indexed.

Container and CI prefixes (`/app/`, `/go/src/<module>/`,
`/home/runner/work/<repo>/<repo>/`, `C:\a\`) are not read from a list: a
Go, Python or JavaScript frame matches the indexed file sharing the longest
run of trailing path components with it. A Java or Kotlin frame names only
its file (`OrderService.java`), so it resolves through its package and class
instead (`com/shop/orders/OrderService.java`). The innermost owned frame of
the root cause (the last `Caused by:` in Java, the first traceback in a Python
chain, the panicking goroutine in Go) is the primary suspect.

Confidence is `high` at most and never `exact`: a whole-path or package match
whose line falls in a definition of the frame's own name is `high`; a partial
path, a closure or lambda, or a frame with no line is `medium`; a match on the
file name alone is `low`. Lines are matched against the indexed text, so a
trace from another revision can point at lines that have moved.

The trace is read up to 256 KB; a longer one is refused, exit 2. `--json`
carries every frame under `stack_trace`.

### `prompt [task]`

**Answers:** what would grounding add to this prompt? It matches the prompt
against the index and adds the candidate symbols, the tests that reach them and
the files the uncommitted diff touches, within a token and time budget.

Grounding is **off by default**. Turn it on with `prompt_grounding.enabled:
true` in the user config, with `--ground`, or with
`GRAPHLUME_PROMPT_GROUNDING=1`. The environment wins over the flag, and the
flag over the config, so `GRAPHLUME_PROMPT_GROUNDING=0` turns it off even with
`--ground`. When grounding is off the prompt is printed unchanged.

```
graphlume prompt --ground "fix payment callback timeout"
echo '{"hook_event_name":"UserPromptSubmit","prompt":"fix it"}' | graphlume prompt --hook
```

| Flag | Effect |
|---|---|
| `--ground`, `--no-ground` | turn grounding on or off for this prompt (the environment still wins) |
| `--mode <m>` | `off`, `auto` or `always` |
| `--max-tokens N` | estimated token budget (bytes/4) |
| `--timeout-ms N` | grounding budget, 50 to 5000 ms (default: the user config, else 200) |
| `--scope <dir>` | only candidate symbols under this directory |
| `--no-diff` | leave out the uncommitted diff's files |
| `--hook` | act as a Claude Code `UserPromptSubmit` hook |
| `--expand a,b,c` | identifier names you believe the code uses, at most 12; a file only they find is a candidate when it matches two of them |

HEAD, for the stale-index banner, is read from the git directory. The
changed files come from `git status` (tracked files only), which runs beside
the index lookup with at most half the budget, so a slow status costs the
answer its changed files and never the lookup's time. Under `serve`, a status
that outlasts its call is kept for the next one, which lists those files and
says how old the list is.

With `--hook` it reads the hook's JSON from standard input (at most 1 MiB,
within 3 seconds, never from a terminal) and writes one line of JSON:
`hookSpecificOutput.additionalContext` when the prompt was grounded, `{}` when
it was not. Unreadable input exits 1; Claude Code then sends the prompt without
added context.

---

## Structural surfaces

### `api`

**Answers:** what endpoints does this service expose, and what handles each?
HTTP routes, gRPC methods, GraphQL resolvers, WebSocket endpoints and the tools
an MCP server registers are all listed, the last four with their own verb
(`RPC`, `QUERY` or `MUTATION`, `WS`, `TOOL`).

`api`, `db` and `config` page their lists: `--limit N` rows (default 50;
`--limit 0` returns every row) from `--offset N` (default 0), and the output
names the next page's offset.

Routes are discovered from the framework's own spelling — a Spring annotation, a
Go router registration, a FastAPI or Flask decorator, a Django `path()` in a
urlconf, an Express member call, a NestJS controller decorator, a Sinatra or
Grape verb block, a line of Play's `conf/routes`, a Koa router call, a hapi
`server.route` object, a Vapor `app.get` — never from strings that merely look
like paths, and only in a file that imports the framework (or, for Play, is
its routes file). Django routes are reported at `medium` confidence, since the
`include()` mount prefix is not visible from the file; so are a modular
Sinatra app's, every Grape API's, a Play sub-router file's, a Koa router's
with no `new Koa()` in its file, a hapi plugin's and a Vapor route
collection's, for the same reason. A route whose prefix, path or method could
not be read, or whose router no code was found to mount, is at `medium` at most
and says so in its note; the part not read is shown as `…`.
A `.proto` service's methods, GraphQL resolvers (NestJS, Spring, gqlgen,
Strawberry, Graphene, Ariadne, Apollo-style maps), WebSocket endpoints and MCP
tools are read the same way and bound to the function that runs them. Outbound
calls are never listed here: they are joined to these routes (`consumes`, then
`exposes`), so `path` follows a client function into the handler it reaches and
`system` compares them across repositories. A Go gateway's prefix table links the gateway to the
routes under that prefix that the named service declares; a prefix whose service
declares none is reported as unbound.

An OpenAPI or Swagger document (`openapi.yaml`, `.yml` or `.json`, or
`swagger.*`, in any directory) is read as the contract, not as a route source.
When the repository has one, `api` ends with an *OpenAPI drift* section: the
operations no route serves (`no route serves:`) and the routes the spec does not
declare (`not in the spec:`). A route matches an operation by method and path
with parameters folded (`{id}`, `:id` and `<int:id>` are one), with or without
the spec's `basePath` or server path in front. `--json` carries the same under
`spec_drift` (`operations`, `spec_only`, `undocumented`); with no spec, `operations` is 0 and both lists are empty.
A spec judges only the routes in its scope: under its base path when it
declares one, else in its service directory (the nearest directory above the
spec that holds a route, or the whole repository), so in a monorepo each
service's spec judges that service alone and a route no spec covers is not
reported.
**Not covered:** API-gateway configuration files.

```
$ graphlume api
METHOD & PATH           HANDLER         DECLARED AT
POST /payment/callback  handleCallback  …/controller/CallbackController.java:21

1 endpoint(s). Discovery covers spring, go-http, go-router, fastapi, flask, django, express, nest, nextjs, sveltekit, nuxt, remix, trpc, csharp-minimal, rust-actix, rust-rocket, rust-axum, aspnet-mvc, rails, laravel, symfony, phoenix, jax-rs, micronaut, ktor, fastify, node-http, hono, expo, sinatra, play, koa, vapor, hapi, grape, grpc, graphql, websocket, mcp, vue-router, angular-router, react-router, react-navigation.
5 further route(s) are declared in test files and are not counted above — they
are fixtures, not this service's API.
```

### `db`, `db table`

**Answer:** which tables does this repository declare or query, and what reads
or writes each. `READ`, `WRITE`, `READ_WRITE`, `DDL` and `UNKNOWN` are kept
distinct — "what touches this table" is a mildly useful question, "what *writes*
it" is the one asked before changing a column. `db` pages its list with
`--limit` and `--offset`, as [`api`](#api) does.

Reads and writes are found in SQL text (including SQL held in a constant or
written in pieces), in MyBatis XML mappers and sqlc query files, and through ORM models and query builders: SQLAlchemy, GORM, JPA, Prisma, Django, EF Core, TypeORM, ActiveRecord, Eloquent, Sequelize, Drizzle, Mongoose, Ent, Knex, Kysely, Doctrine, Diesel, SeaORM, Ecto and Exposed.
A query builder's table is read only when it is a string literal; a table passed in a variable is not guessed.
A SQLAlchemy model imported from another file reaches its table through its
import path, and a model that two files map to different tables is left
unbound, not guessed.

Tables nothing here declares are still reported: that is the normal shape of a
service reading a database another service owns.

`db table` also lists the table's columns as each schema source states them,
one line per statement: column, type, confidence, what the statement does
(`declare`, `add`, `alter`, `drop`, `rename_from`, `rename_to`), the kind of
source, and where. A schema snapshot (`schema.sql`, `structure.sql`), a Prisma
model and an ORM entity (GORM struct, JPA entity, SQLAlchemy class) state the
schema as it is, so their columns are `high`. A migration states one step: a
column it creates or adds is `medium`, one it alters, drops or renames away is
`low`, and both carry `incremental_migrations_not_replayed`, because each
migration is read on its own and never replayed in order. No column is ever
`exact`. `--json` gives the same rows as `columns`.

```
$ graphlume db table transactions
transactions (declared in this repository)

WRITTEN BY (1)
  save (…/TransactionRepository.java)      …TransactionRepository.java:20  high (UPDATE (literal SQL))

READ BY (1)
  findById (…/TransactionRepository.java)  …TransactionRepository.java:14  high (SELECT (literal SQL))

COLUMNS (6 statement(s))
  amount       bigint       medium  declare  migration  …/V1__create_transactions.sql:1  incremental_migrations_not_replayed
  created_at   timestamp    medium  declare  migration  …/V1__create_transactions.sql:1  incremental_migrations_not_replayed
  id           varchar(64)  medium  declare  migration  …/V1__create_transactions.sql:1  incremental_migrations_not_replayed
  …
```

### `config`

**Answers:** every configuration key the repository declares or reads, and — the
two findings worth acting on — the mismatches between them. A key read by code
that nothing declares is how a service fails at start-up; a key declared and
never read is either dead configuration or a lookup this scan cannot see.

| Flag | Effect |
|---|---|
| `--all` | list every key, not only the mismatches |
| `--limit N`, `--offset N` | page the list, as for [`api`](#api) (default 50 rows; `--limit 0` returns every row) |

**Values are never read.** Not masked, not truncated — never read at all. Keys
whose *name* indicates a credential are labelled sensitive, which requires
reading nothing. Declarations come from `.env`, YAML, JSON, TOML,
`.properties`, container environments, Terraform variables and Helm values.
Reads come from environment and config lookups in Go, Java, Kotlin, Python,
JavaScript, TypeScript, Ruby, PHP, Elixir, C#, Rust and Prisma schemas
(including a same-file wrapper such as `mustMapEnv(&x, "NAME")`, pydantic
`BaseSettings` fields and zod schemas parsed from `process.env`), from
Terraform `var.`, `local.` and `module.` references, and from Helm
`.Values` references. A key declared in several files is one key: every
declaration and every reader is listed.

```
$ graphlume config
READ BUT NOT DECLARED (16) — a service that needs these and finds nothing fails at start-up
  API_KEY                5 reader(s)  sensitive (by name)
  DATABASE_URL           5 reader(s)
  ...
179 key(s) total: 161 declared and never read, 4 labelled sensitive by name.
Pass --all for the full inventory.
```

#### `config validate`

Checks `.graphlume.yml` against the JSON Schema generated from the configuration
structs ([`graphlume.schema.json`](../reference/graphlume.schema.json)) and reports every
unknown key and wrong-typed value with its line. `graphlume init` adds a
`yaml-language-server` comment naming the schema to an existing `.graphlume.yml`, so
editors complete and check it too. A project with no `.graphlume.yml` is valid.

### `deps`

**Answers:** what does this project declare it depends on, and does anything
import it? Aliased as `dependencies`.

| Flag | Effect |
|---|---|
| `--all` | list every dependency, not only the unused ones |

Manifests, not lock files — `go.mod`, `package.json`, `pom.xml`, `build.gradle`,
`requirements.txt`, `pyproject.toml`, `Cargo.toml`. **No vulnerability data**:
versions are reported accurately so a real scanner can consume them, but a
scanner shipping an embedded advisory list is stale the day it is built. An
unused dependency is a prompt, not a verdict.

```
$ graphlume deps
DECLARED BUT NOT IMPORTED (1)
  github.com/never/used  v0.1.0  runtime  go.mod:7

  Check before removing: a package can be loaded by reflection, required by a
  build plugin, or imported under a name that differs from its distribution name.

2 dependency(ies) declared. Pass --all for the full list.
```

`deps` itself carries no advisory data. [`sbom`](#sbom) writes the same
declarations for a scanner, and [`vulns`](#vulns) checks them against advisories
you supply.

### `deps lookup`, `deps warm`, `deps status`, `deps prune`

**Answers:** does a dependency this project imports declare a symbol, and what
does it take, in the version the project pins?

They keep `.graphlume/deps.db`: the exported declarations (the declaration
line, never a body) and first doc lines of each package the repository both
imports and pins directly, read from the pinned version:

| Ecosystem | Pinned by | Read from |
|---|---|---|
| Go | a `go.mod` require without `// indirect` | the module cache, located with `go list -m -json` run offline (`GOPROXY=off`, `GOTOOLCHAIN=local`, `GOFLAGS=-mod=mod`) against a scratch copy of `go.mod` |
| npm | `dependencies` or `devDependencies` of the root `package.json`, at its exact version or the one `package-lock.json`, `npm-shrinkwrap.json` or `yarn.lock` resolves | `node_modules/<package>`, its `.d.ts` files first, else its entry point's exports |
| Python | the root `pyproject.toml` or a root `requirements*.txt`, at an `==` pin or the `poetry.lock` or `uv.lock` version | the active virtualenv's `site-packages` (`$VIRTUAL_ENV`, else `.venv` or `venv`), `.pyi` stubs first |

Nothing is downloaded, and npm, pip and python are never run: a pinned package
that is not on disk at that version is reported as not available locally.
Secret-bearing and generated files are skipped and counted, as in the index.
Every signature is `high` confidence: read from the pinned source, not proof
that a call binds to it.

| Command | Effect |
|---|---|
| `deps lookup <package> [symbol]` | Read-only. `package` as code imports it (`lodash/fp` is `lodash`'s, `requests.adapters` is `requests`'); `symbol` is a name or `Type.method`. `--ecosystem go\|npm\|pypi`, `--detail names\|signatures\|full`. A package not filled yet is "not indexed", which is not absence. |
| `deps warm` | Fills deps.db with every selected package, replacing those stored at a version no longer pinned and evicting the least recently used to keep `deps.max_mb`. Lists what is not available locally and which imports are not direct pins. `--timeout` (default 5m) bounds it and lists what it did not reach. |
| `deps status` | What deps.db holds, each package's size and last use, and the total against `deps.max_mb`. |
| `deps prune` | Drops packages no longer selected (not imported, not a direct pin, or pinned at another version), then evicts the least recently used until deps.db fits `deps.max_mb`. `--all` empties it. |

```
$ graphlume deps warm
deps.db: 1 package(s), 453 B of the 50.0 MiB cap.
1 indexed, 0 already current, 0 replaced or dropped for a moved pin, 0 evicted to keep the cap.

INDEXED (1)
  npm  @acme/payments  2.3.1  3 declarations  0 files skipped

NOT AVAILABLE LOCALLY (never fetched) (1)
  npm  lodash  4.17.21  not available locally: node_modules/lodash is not installed, and GraphLume never runs npm

$ graphlume deps lookup @acme/payments createClient
@acme/payments 2.3.1 (npm, module @acme/payments)

  function createClient  [high]
    export declare function createClient(apiKey: string): Payments
    // createClient makes a client.
```

Under `graphlume serve`, the [`dependency`](../reference/mcp-tools.md#dependency)
tool answers the same lookups, and a lookup of a package deps.db does not hold
yet fills that package in the background after answering; `context` attaches
the signatures of the dependency calls its cited code makes. `doctor` reports
deps.db's size against the cap.

### `sbom`

**Answers:** what does this project declare it depends on, in a form another
tool reads? Writes a CycloneDX 1.5 JSON document, and nothing else, on stdout.

| Flag | Effect |
|---|---|
| `--timestamp <RFC 3339>` | write this time as `metadata.timestamp` (default: none) |
| `--name <name>` | name of the project described (default: the root manifest's own module or package name) |
| `--format <format>` | `cyclonedx-json` (default) or `spdx-json`: the same components as an SPDX 2.3 document, with `NOASSERTION` where no licence was found and the Unix epoch as creation time unless `--timestamp` is given |

```
$ graphlume sbom > sbom.cdx.json
$ graphlume sbom -q | head -5
{
  "$schema": "http://cyclonedx.org/schema/bom-1.5.schema.json",
  "bomFormat": "CycloneDX",
  "specVersion": "1.5",
  "version": 1,
```

Each component carries the licence found for it on this machine, read as
`graphlume licenses --json` reads it: the SPDX id or expression in the
CycloneDX `licenses` field, and where it was read in the properties
`graphlume:licenseSource`, `graphlume:licensePath` and
`graphlume:licenseConfidence`. A licence not found is left out of `licenses`,
and `graphlume:licenseReason` says why.

Each component has a package URL for its ecosystem and the version exactly as
the manifest or a lockfile states it. The property `graphlume:versionState`
says how much is known:

| State | Meaning | `version` | `purl` |
|---|---|---|---|
| `pinned` | the manifest states one exact version | that version | with version |
| `locked` | the manifest gives a range; a lockfile beside it states the version | the lockfile's version | with version |
| `range` | declared as a range, and no lockfile pins it | the range as written | no version |
| `unpinned` | no constraint, or one managed elsewhere (a parent POM, a BOM) | as written, or absent | no version |
| `unresolved` | a property placeholder, a Git or path source, a local `replace` | as written | no version |

A range is never written into a package URL: `pkg:npm/lodash@^4.17.20` names a
release that does not exist. The other properties are `graphlume:declaredVersion`,
`graphlume:versionSource` (the manifest line or the lockfile), `graphlume:declaredIn`,
`graphlume:ecosystem`, `graphlume:scope`, `graphlume:indirect`,
`graphlume:declaredName` (under a Go `replace` or a Cargo rename) and
`graphlume:note`.

| Ecosystem | Manifest | Lockfile read for the version | Package URL |
|---|---|---|---|
| Go | `go.mod` (with `replace`) | none needed | `pkg:golang/<module>@<version>` |
| npm | `package.json` | `package-lock.json`, `npm-shrinkwrap.json`, `yarn.lock` | `pkg:npm/<name>@<version>` |
| PyPI | `requirements.txt`, `requirements-dev.txt`, `pyproject.toml` (`[project] dependencies`) | `poetry.lock`, `uv.lock` | `pkg:pypi/<name>@<version>` |
| Cargo | `Cargo.toml` | `Cargo.lock` | `pkg:cargo/<name>@<version>` |
| Maven | `pom.xml` (properties of the same POM resolved) | none | `pkg:maven/<group>/<artifact>@<version>` |
| Gradle | `build.gradle`, `build.gradle.kts` | `gradle.lockfile` | `pkg:maven/<group>/<artifact>@<version>` |

The output is deterministic — sorted, no serial number, no timestamp unless
`--timestamp` sets one, no tool version — so the file can be committed and its
diff is a diff of the dependencies.

**Declared dependencies only.** A package that appears only in a lockfile (the
transitive closure) is not listed, and the document says so itself
(`compositions: incomplete`). `pnpm-lock.yaml`, `Pipfile.lock` and Poetry's
`[tool.poetry.dependencies]` table are not read. Lockfiles are read from the
working tree; the declarations come from the index. A summary, and a warning
when components have no single version, go to the log on stderr.

### `vulns`

**Answers:** given advisories I supply, which declared dependencies are in an
affected range, and does the indexed code use them?

| Flag | Effect |
|---|---|
| `--advisories <path>` | OSV JSON file, or directory of them (repeatable) |
| `--fail-on <level>` | exit 1 when a finding at this reachability or stronger exists: `referenced`, `imported`, `affected` |
| `--ignore <id>` | leave out an advisory by id or alias (repeatable); the report lists what was ignored |
| `--all` | list the not-affected comparisons and every importing file |
| `-n`, `--limit <n>` | importing files and symbol references shown per finding (default 5) |
| `--max-age <age>` | advisory data older than this is `stale_db`: `Nd` (days) or a Go duration such as `36h` (default `7d`). Stale data fails `--fail-on`, never passes it |

**No network, no built-in advisories.** The command never downloads a
vulnerability database and ships none. Advisories are
[OSV](https://ossf.github.io/osv-schema/) records in local files: one record, a
JSON array of records, an OSV API response, or `osv-scanner`'s JSON report.
Without `--advisories` it checks nothing, says where advisories come from, and
exits 0.

```
$ graphlume vulns --advisories used-cobra.json --advisories unused-gin.json
2 advisory record(s) from 2 file(s) checked against 75 declared dependency(ies)

AFFECTED (1)
  github.com/spf13/cobra v1.10.2  [go]  go.mod:13  HAND-2026-0001 (CVE-0000-0001)
    Hand-written test advisory: cobra argument validation (not a real vulnerability)
    version: v1.10.2 is in a range affected from the first release and before the fix 1.11.0
    fixed in: 1.11.0
    use: REFERENCED — 16 qualified reference(s) to a symbol the advisory names; 1 named method(s) were not checked (Command.ExecuteContext)
      internal/cli/apidb.go:241  cobra.ExactArgs in a file that imports github.com/spf13/cobra
      internal/cli/bench.go:49  cobra.ExactArgs in a file that imports github.com/spf13/cobra
      internal/cli/events.go:78  cobra.ExactArgs in a file that imports github.com/spf13/cobra
      internal/cli/planchange.go:33  cobra.ExactArgs in a file that imports github.com/spf13/cobra
      internal/cli/prune.go:26  cobra.ExactArgs in a file that imports github.com/spf13/cobra
      ... and 11 more (--all, or --json)
    imported by 52 file(s):
      internal/cli/accuracy.go:10  github.com/spf13/cobra
      internal/cli/accuracy_test.go:12  github.com/spf13/cobra
      internal/cli/agentsetup.go:14  github.com/spf13/cobra
      internal/cli/agentsetup_test.go:19  github.com/spf13/cobra
      internal/cli/apidb.go:15  github.com/spf13/cobra
      ... and 47 more (--all, or --json)

1 of 2 advisory record(s) name no DECLARED dependency. That is not the same as not present: a lockfile-only package is not examined.

What this report covers
  go: 75 declared, 75 with a concrete version; ordering: semver 2.0.0
    "not imported" is claimed: yes: a Go file must import a package to use it, and the import path names the module
    symbols: package-level functions called as pkg.Func, where the advisory lists symbols (the Go vulnerability database does); methods are not bound
    go: 698 file(s), imports recorded, 0 not fully parsed

Advisories: 2 record(s) used; skipped 0 withdrawn, 0 duplicate, 0 JSON file(s) with no OSV record
```

The report closes with three standing caveats, omitted above: only declared
dependencies were checked; imports and references are those of first-party
indexed code; and "imported, symbol use unknown" is not a finding that the
vulnerable code is unused.

**Version status.** `affected`: compared, and inside an affected range.
`could_not_compare`: the comparison could not be made, and this is never
reported as unaffected — a range with no lockfile, a placeholder, a Git commit
range, a version the ecosystem's ordering cannot read. `not_affected`: every
range was compared and the version is outside all of them (counted; `--all` and
`--json` list each comparison).

| Ecosystem | Ordering |
|---|---|
| npm, Go, Cargo | semver 2.0.0 |
| PyPI | PEP 440 |
| Maven, Gradle | Maven `ComparableVersion`; a dotted qualifier against a hyphenated one on the same release (`1.0.0.RC1` vs `1.0.0-RC2`) is refused, because Maven 3.9 reversed it |

**Reachability**, for each affected or uncompared dependency:

| State | Meaning |
|---|---|
| `referenced` | a file that imports the package references a symbol the advisory names |
| `imported_symbol_use_unknown` | imported; the advisory names no symbol, or the index could not bind one. Not a clearance |
| `not_imported` | no indexed file imports it |
| `import_use_unknown` | no import matched, where that shows nothing: an ecosystem whose package names do not determine import paths, or an index holding no source file in a language that could import the package |

`not_imported` is said only where a package name determines its import path:

| Ecosystem | Import evidence | `not_imported` claimed | Symbols bound |
|---|---|---|---|
| Go | import statements; an import belongs to the longest declared module path | yes | `pkg.Func` calls, from `ecosystem_specific.imports` or `affected_functions`; an advisory narrowed to packages is checked per package. Methods are not bound |
| npm | static `import` / `export … from`, and `require("x")` read from the indexed line. Dynamic `import()` is not recorded | yes | none |
| PyPI | import statements, by module name | only for about 50 well-known distributions whose module names are built in (`PyYAML` → `yaml`) | module-level functions from `affected_functions`. Methods are not bound |
| Cargo | `use` declarations | no: a crate can be used by path without `use` | a `use` of the affected function itself |
| Maven, Gradle | imports under the `groupId`, plus a few known package prefixes | no: a coordinate does not name its Java packages | none |

Every report ends with its coverage: per ecosystem, the languages whose imports
the index records, the source files that were not fully parsed, and the
standing limits. **Only declared dependencies are checked** — a vulnerable
package that appears only in a lockfile is not examined, and Go standard-library
advisories are counted and not evaluated (`govulncheck` covers both for Go;
`osv-scanner` reads lockfiles). One exception is reported rather than dropped:
a Go or npm package an advisory names that no manifest declares but the indexed
code imports anyway (a transitive dependency used directly). It has no declared
version, so it is always `could_not_compare`, shown as `NOT DECLARED in any
manifest`.

**`--fail-on`** follows [`blindspots --fail-on`](#blindspots). A dependency whose
version could not be compared fails the gate exactly as an affected one does,
`import_use_unknown` counts as imported, and an advisory file that could not be
read fails every level. `--fail-on` without `--advisories` is an error: a gate
with nothing to check must not pass.

### `arch`

**Answers:** does the code match the architecture you declared? Compares the
dependency **graph** against components and rules in `.graphlume.yml`. Components
are declared, never inferred.

| Flag | Effect |
|---|---|
| `--crossings` | list every component-to-component dependency, not only violations |
| `--fail-on high\|medium\|low` | **exit 1** when a violation of this severity or worse exists |
| `--min-confidence exact\|high\|medium\|low` | ignore relationships below this confidence |

```
$ graphlume arch --fail-on high
VIOLATIONS (113)
  SEVERITY  RULE                           CROSSING                              CONFIDENCE
  high      cli-goes-through-the-registry  cli -> store (symbolName -> symbols)  high
  ...
error: 113 architecture violation(s), worst severity "high" (--fail-on high)
$ echo $?
1
```

The report always states how many symbols belong to no declared component and
were therefore not checked. The confidence column is the confidence of the
*edge*, not of the rule: `--min-confidence exact` narrows the same run above
from 113 violations to 42.

### `arch adr`

**Answers:** what decisions are on record, and why? Reads `docs/adr/`,
`docs/decisions/` and the other conventional locations, in both the Nygard and
MADR formats. Takes an optional number or substring; no flags beyond the global
ones.

GraphLume does not check whether an ADR is still **true**. A record saying the
system uses Postgres is evidence of a decision, not of the current state — the
graph is where you check the current state.

### `policy`

**Answers:** does this change break the rules the repository set for itself?
Policy-as-code: the rules are YAML in a `policy:` block of the repository's
`.graphlume.yml`, next to `architecture:` (not under `.graphlume/`, which
`init` gitignores, because a policy has to be committed to bind anyone). A rule
that is absent is not checked. Nothing in the block runs a command or writes a
file: it can only add checks.

```yaml
policy:
  max_blast_radius:
    symbols: 200
    files: 40
    min_confidence: medium     # high | medium | low (default medium)
  no_new_cycles:
    level: package             # package (a directory) | file (default package)
  architecture:
    severity: error            # violations of the architecture: block
  contracts:
    estate: ci/estate.yml      # inside the repository
    fail_on: [method_mismatch, path_variable_mismatch]
    severity: warning
  max_out_degree:
    scope: internal/service    # a directory, or a glob
    limit: 40
  forbid_edge:
    - name: handlers do not touch the store
      from: internal/api/**
      to: internal/store/**
      except_from: internal/store/**  # optional: sources exempt from the rule
      kinds: [CALLS, IMPORTS]  # default: every dependency kind
      min_confidence: high     # exact | high | medium | low (default medium)
  acyclic_packages:
    scope: internal/**         # default: every package
    severity: warning
```

Every rule takes `severity: error` (the default) or `warning`; warnings are
printed and never fail the check. The whole block is validated when the config
is read and every problem is reported at once: an unknown rule, a bad level, a
negative bound, an unknown contract kind, or an estate path that is absolute or
leaves the repository.

| Rule | Fails when |
|---|---|
| `max_blast_radius` | the diff puts more `symbols` or `files` at risk than the bound, counting only dependants reached at or above `min_confidence`. A bound of `0` is strict; an omitted bound is not checked. |
| `no_new_cycles` | a dependency cycle contains a dependency **written in a changed file**. See below. |
| `architecture` | the `architecture:` block has violations; they count at this rule's severity instead of their own. Needs an `architecture:` block. A violation, or a sensitive-data path, that rests on a `low` edge is reported as a warning and never fails the check. |
| `max_out_degree` | a definition under `scope` depends on more distinct definitions than `limit`, counting dependency edges (calls, imports, references, instantiations, extends, implements) at or above `min_confidence` (default `medium`). A directory scope matches whole path segments: `internal/api` never covers `internal/apikeys`. |
| `forbid_edge` | a dependency runs from a file matching `from` to a file matching `to`: one violation per dependency, at the `file:line` that writes it, except for sources matching the optional `except_from`, counting `kinds` (default every dependency kind) at or above `min_confidence` (`exact`, `high`, `medium` or `low`; default `medium`). A list of up to 64 entries. Globs: `**` spans directories, `*` and `?` stay inside one. |
| `acyclic_packages` | the index holds a dependency cycle between packages (directories), wherever it is: unlike `no_new_cycles`, no diff is needed. Tarjan's strongly connected components over edges at or above `min_confidence` (default `medium`); one violation per cycle, naming a shortest cycle through its alphabetically first package, at the `file:line` of its first dependency, with the weakest edge's confidence. The same index always gives the same cycles in the same order. |
| `no_new_deprecated_callers` | a changed file holds a dependency on a definition its author marked deprecated (`Deprecated:`, `@Deprecated`, `@deprecated`, `[Obsolete]`, `#[deprecated]`, `warnings.deprecated`): one violation per dependency, at the `file:line` of the call, counting edges at or above `min_confidence` (default `medium`) from files under `scope`. File granularity, like `no_new_cycles`: a deprecated call already in a changed file is reported too. |
| `contracts` | the estate's HTTP calls and routes disagree in one of the `fail_on` kinds (`method_mismatch`, `path_variable_mismatch`, `no_matching_route`, `base_path_unverified`; default the first two). The estate path must stay inside the repository, symlinks included; the members' index paths come from the estate file and must also be relative and stay inside the repository, symlinks included, unless `estate:` in your user config names the same file. A member that cannot be read is a printed note, not a violation. A finding below `medium` confidence is reported as a warning and never fails the check. |

**What `no_new_cycles` can and cannot claim.** GraphLume has one index, built
at the head, so it cannot say whether a cycle also existed at the base, and it
never calls a cycle new. It reports every cycle that contains a dependency whose
evidence line is in a changed file. That is a superset of the cycles the change
creates (a new cycle needs a new dependency, and a new dependency is written in
a changed file) and ignores cycles elsewhere in the repository, which is what
keeps the rule usable on a codebase that already has some. A cycle that
predates the change and runs through a line it touched is reported too, with a
sentence saying so. Cycles are found over edges of `medium` confidence or
better. `level: package` treats each directory as a node (a Go package exactly);
`level: file` treats each file as one.

| Subcommand and flag | Effect |
|---|---|
| `policy check` | evaluate every configured rule against the diff and the index |
| `--base REF` / `--head REF` | the change to check (default `origin/main`, `main` or `master`, and `HEAD`) |
| `--format text\|json\|sarif` | output format (default `text`) |
| `--out FILE` | write the report to a file instead of stdout |
| `policy explain` | list the rule types, what each means, and an example block |

Each violation is printed with its evidence (`file:line` where the index has
one) and its confidence, followed by a summary. **Exit status** is 0 when no
error-severity rule is violated (and, with a plain message, when the repository
has no `policy:` block), 2 when one is, and 1 when the check itself could not
run.

The rules read the committed index, so it must be built at `--head`. When it
was built at another commit (the change under review is not in it),
`policy check`, `ci check --fail-on violations` and `arch --fail-on` refuse with
**exit 3** and name the commit it was built at, and `pr-impact` gives no
`APPROVE`: its verdict is `REVIEW`, with the reason. Run `graphlume index` at
the head commit first.

`--format sarif` writes SARIF 2.1.0 for GitHub code scanning. Each rule type is
a SARIF rule with a stable id (`graphlume.policy.max-blast-radius`,
`.no-new-cycles`, `.architecture`, `.contracts`, `.max-out-degree`,
`.forbid-edge`, `.acyclic-packages`), declared even when it has no results. A violation about the change as a whole is anchored to a changed file,
because code scanning drops results with no location; a contract finding in
another repository is anchored to the estate file, and its real location is in
the message.

```
$ graphlume policy check --base origin/main
ERROR   graphlume.policy.no-new-cycles
        package dependency cycle through the change: b -> a -> b. It is reported because one of its dependencies is written in a changed file; GraphLume has only the head index, so it cannot tell whether this cycle already existed before the change
        at b/b.go:5, medium confidence
        - b/b.go:5: b depends on a (written in a changed file)
        - a/a.go:5: a depends on b

policy FAILED: 1 error(s), 0 warning(s); rules checked: no_new_cycles
$ echo $?
2
```

### `ci check`

**Answers:** is this pull request safe to merge? Computes the diff's blast radius
against `--base`, checks the `architecture:` block, evaluates the `policy:` block
when there is one, and writes a Markdown pull-request comment (default), JSON or
SARIF 2.1.0.

| Flag | Effect |
|---|---|
| `--base REF` / `--head REF` | the change to check |
| `--format markdown\|sarif\|json` | output format |
| `--out FILE` | write the report to a file |
| `--fail-on violations\|none` | `violations`: **exit 1** on an architecture violation or an error-severity `policy:` violation; `none` turns the gate off. `--fail-on-violations` is its deprecated alias |

Policy results are added to the Markdown (a `Policy` row and section) and to the
SARIF run; without a `policy:` block the output is unchanged. When the policy has
an `architecture:` rule, its severity decides whether architecture violations
fail the build, so `severity: warning` there stops `--fail-on violations` from
failing on them. A violation that rests on a `low` edge never fails the build
and is never a SARIF `error`: it is in the report, as a warning or a note. That
holds for every rule and for `min_confidence: low`, which widens what a rule
reports and not what fails: a `forbid_edge` dependency, a package cycle or a
deprecated call recorded only by a `low` edge is a warning, and
`max_out_degree` and `max_blast_radius` fail only when the bound is exceeded by
`medium` or better edges alone.

`--format json` (or `--json` without `--format`) prints one document:
`impact`, the diff's whole blast radius (`base_rev`, `head_rev`,
`changed_files`, `seeds`, `impacted`, `risk` and the rest, every seed listed;
`risk.level` is `none` when the range changes no file);
`architecture_declared` and, when it is true, `arch`, the report
`arch --json` prints; `policy_declared` and, when it is true, `policy`, with
`evaluated` (the rules run), `violations` (each with `rule_id`, `severity`,
`message`, `path`, `line` and `confidence`) and `notes`.

---

### `infra`

**Answers:** which service does this code run in, and what restarts when a
configuration key changes? Read from Dockerfiles, Compose files, Kubernetes
manifests, Helm charts and Terraform.

| Flag | Effect |
|---|---|
| `--for PATH` | which deployment unit does this repo-relative file run in |
| `--key NAME` | what does changing this configuration key name restart |
| `--keys` | list every configuration key name each unit sets |
| `--format F` | restrict to `dockerfile`, `compose`, `kubernetes`, `helm`, `terraform`, `cloudformation`, `workflow` or `gitlab-ci` |
| `--disk` | scan the working tree instead of the index; works before `graphlume index` |

**Values are never printed.** These files hold credentials, and the guarantee is
structural rather than a filter: the extractor has no field a value fits in, and
a Kubernetes `Secret` is read as the key names it declares. What you get is
"`DB_PASSWORD`, from Secret `db-creds`", which is the half you can act on.

Manifests are stored by `graphlume index`, so a service is a node in the same
graph as the code and a key name binds to the code that reads it; `resolve`
joins a service to the endpoints built from its build context. `--disk` reads
the tree directly instead, and the output says which of the two it is reading,
because they can disagree.

What could not be read is reported: a manifest that fails to parse is listed
with the reason, and Helm templates are reported as unrendered rather than
guessed at. Terraform is read as block headers only, never attribute values.
CloudFormation is read as resources and the references between them; property
values are never read into the output. GitHub workflows and GitLab CI pipelines
are read as jobs, their order and the build and apply commands they run.
**Not read:** systemd units, other CI systems, Pulumi and CDK programs.

```
$ graphlume infra
The index holds no deployment manifests. If you expected some, re-run 'graphlume index';
to check the working tree directly, run 'graphlume infra --disk'.

Read: Dockerfile, docker-compose.yml, Kubernetes manifests, Chart.yaml and values.yaml,
.tf files, CloudFormation templates, GitHub workflows and .gitlab-ci.yml. systemd units,
other CI systems and Pulumi or CDK programs are not read — that is a coverage limit, not
a finding about your deployment.
```

## Change-safety and context tools

These run against the committed index. Each takes the global `--json`.

### `events`, `events topic`

**Answers:** which topics, queues and exchanges exist, and who publishes to or
consumes from them?

`graphlume events` lists them across Kafka, RabbitMQ/AMQP, SQS, SNS, Google
Cloud Pub/Sub, ActiveMQ (STOMP/JMS), MQTT, Redis pub/sub and streams, NATS,
Socket.IO, Celery, BullMQ and Temporal. MQTT topics keep their `/` levels and
`+`/`#` wildcards. `graphlume events topic <name>` lists the functions that publish
to or consume from one. MCP equivalent: `events`, in the `full` profile.

### `handoff`

**Answers:** what does the next session need to know about the work in this
working tree? It diffs the working tree against the revision the index was
built at and lists the indexed definitions the diff changed (deleted ones
first), their direct callers (compiler-proven `exact` kept apart from
inferred), the tests to run, changes no indexed definition covers, and every
changed file. It is the MCP `handoff` tool printed for a person.

Lines are mapped onto definitions only when the diff's base is the revision the
index was built at. A file the index holds as committed is mapped on the diff's
old side; one it already holds edited (serve's edit check, `watch`, or an index
run over the edits) on the working tree's side, and the capsule then says
`aligned_to_working_tree`, with changed definitions unresolved where lines were
removed. A file the index holds in some other version (edited again since it
was re-indexed) is listed but not mapped, and the other files still are. Against
any other base, or when no changed file can be mapped, it says
`line_mapping_unaligned` and lists files only. Paths are the project's
own, also when the project is a subdirectory of its repository, and a user's
`diff.mnemonicPrefix` or `diff.noprefix` does not change them. An empty caller
or test section is unresolved, not absent, and so are the changed files when
git could not be run. The goal takes at most an eighth of the budget.

| Flag | Effect |
|---|---|
| `--base <rev>` | revision to diff against (default: the one the index was built at, else `HEAD`); a revision git cannot resolve is refused, exit 2 |
| `--budget N` | estimated token budget for the text (bytes/4), 100 to 20000 (default 1500); any other value is refused, exit 2 |
| `--goal <text>` | a goal line for the capsule's header |
| `--from-pr <n>` | render a task brief from a pull request number, or `diff` for the working tree, instead of the capsule |
| `--client <name>` | brief format with `--from-pr`: `claude-code` (default), `cursor` or `codex` |

`--json` carries the complete lists under `handoff`; the text is cut to the
budget and says how many entries each section left out.

### `plan-change <symbol>`

**Answers:** what is the ordered, checkable sequence of steps to change this
symbol safely? Output carries the target, direct callers, risk, covering tests
and pre/post-conditions per step.

The callers are the ones the index bound. When references spelled like the
symbol were left unbound, or its language yields no references, the risk level
is `UNKNOWN` with the counts and no score, in place of `LOW`. `MODERATE` and
`HIGH` are printed as "or higher", because a floor survives missing callers.

| Flag | Effect |
|---|---|
| `--min-confidence <tier>` | lowest edge confidence to walk: `exact`, `high`, `medium` (default), `low` |
| `--symbols <a,b>` | dry run of an edit to these symbols (takes no `<symbol>` argument) |
| `--files <a,b>` | with or without `--symbols`: files the edit will change, relative to the project root |
| `--limit <n>` | how many plan steps to list (default 50; `0` with `--json`: every row) |
| `--offset <n>` | skip this many plan steps before listing |

MCP equivalent: `plan`.

**Dry run of an edit.** With `--symbols` (and `--files`), `plan-change` checks
an edit you are about to make across everything it names, in one answer:

```bash
graphlume plan-change --symbols Charge,Refund --files billing/ledger.go
graphlume plan-change --symbols billing.Charge --json
```

- the direct callers proven at `exact` or inferred at `high`, to update, with a
  count of the `medium` and `low` sites left out (`impact --enumerate` lists
  them);
- the routes the planned symbols serve (as a bound handler) or call;
- the tables the planned code reads or writes and the configuration keys it
  reads, inside the planned symbols and anywhere in the planned files, names
  only;
- the declared policy rules that govern the planned files (the symbols' files
  included);
- sibling worktrees with uncommitted edits to those files, with the same
  deadlines and fail-open note as `context`;
- the smallest test command for the planned symbols' tests, as `tests` writes it.

A planned symbol or file the index does not hold is listed as **not in index
(new, excluded, or misspelled)**: the index is a snapshot, so an absent target is
unresolved, never proof of a mistake, and the rest of the plan is still answered.
A name several definitions share is listed with the qualified names to plan
instead. Up to 50 symbols and 50 files; the output is the same for the same
targets in any order. MCP equivalent: `impact` with `mode: "dry_run"`,
`planned_symbols` and `planned_files`.

### `partition <symbol>...`

**Answers:** which of the symbols a task changes can go to separate sub-agents
or branches, and how sure is that?

```
graphlume partition placeOrder cancelOrder renderCart sendEmail
graphlume partition placeOrder refund --base origin/main --json
```

Two symbols share a partition when they are defined in the same file, when one
calls the other through an `exact` or `high` edge, when both write the same
table through one, or when both call, through one, a symbol the change set
touches. Reading a table couples nothing, and neither does a `medium` or `low`
edge. Each coupling is listed with its reason, the file, table or callee it runs
through, and the weakest confidence it rests on.

A partition is marked `independence_unproven`, with every reason, when one of
its symbols makes a call the index found candidates for and did not bind (or has
not resolved yet), sits in a language whose binding rate is below the coverage
floor, has more edges than the graph returns at once, or is linked to another
partition by a `medium` or `low` edge; and every partition is, when the change
set could not be read. A single partition claims nothing and is never marked.
Nothing found between two partitions is not proof they are apart, and the
report says so.

The same symbols in any order give the same output. A name several definitions
share is refused with the qualified names to pass instead.

| Flag | Effect |
|---|---|
| `--base <rev>` | measure the change set from this revision (default: the working tree against `HEAD`) |
| `--changed <paths>` | comma-separated changed files instead of reading git; an empty value is an empty change set |

MCP equivalent: the `partition_work` prompt, which runs this command and hands
each proven-apart partition to its own sub-agent.

### `rename <old> <new>`

**Answers:** can this symbol be renamed at its definition and at every
reference GraphLume resolved, and is every one of those sites safe to edit?
A dry run by default: it lists every site with its confidence and says whether
the rename could be applied. Nothing is written without `--apply`.

`--apply` writes only if **every** site passes:

1. its confidence is at or above the floor: `exact` (a compiler-proven edge) by
   default, or `high` with `--floor high`;
2. the file is byte-for-byte what was indexed (otherwise re-index);
3. the old name occurs on the site's line exactly once, or the recorded column
   lands on it exactly;
4. the file is inside the project root, and is a regular, writable file (a
   read-only file is the owner saying "do not touch", and is refused);
5. every reference was fetched, and the new name is not already defined in a
   file being edited.

If any site fails, nothing is written, every failing site is listed, and the
exit code is 4. Files are written atomically (write, then rename), contained to
the project root, with the hash re-checked immediately before each replace. If
a later write fails, the files already written are restored. Only one edit runs
per project root at a time: a `.graphlume-edit.lock` file at the project root
exists only while a commit is running, and a second `rename --apply` that finds
it is refused. A lock left behind by a crashed process is **never** stolen; the
error names the lock's holder and its path, and once you have confirmed no
graphlume process is running, delete it by hand and retry. It exists only
during a commit, so there is no need to ignore it in `.gitignore`, though it can
appear briefly in `git status`.

After applying, a task contract for the rename is written to
`.graphlume/rename-contract.json` and [`verify`](#verify) runs on the changed
files. **Verify reads the pre-rename index**: it checks the change against what
was indexed before the edit. Run `graphlume index` afterwards to refresh it.

| Flag | Effect |
|---|---|
| `--apply` | write the edits (default is a dry run) |
| `--floor exact\|high` | weakest confidence an edit may rest on (default `exact`). `high` accepts an explicit import plus an unambiguous receiver type, measured 86.8-96.1% precise, and prints a warning saying so before applying |
| `--path <substr>` | substring of the defining file's path, when several definitions share the name |
| `--max-sites N` | refuse renames with more references than this (default 2000) |
| `--no-build` | with `--apply`, do not build the changed Go packages after writing; the rename is then checked by parsing only |
| `-o`, `--out FILE` | where to write the rename's task contract (default `.graphlume/rename-contract.json`) |
| global `--json` | machine-readable report, including `leftovers` |

| Exit | Meaning |
|---|---|
| 0 | dry run: would apply. Apply: written, and `verify` passed or advised, and no occurrence of the old name remains |
| 1 | error, `verify` returned `fail`, or a rollback after a failed write was incomplete |
| 4 | refused: nothing was written (a site below the floor, an unchanged-file or ambiguity failure, a locked project root, a read-only file) |
| 3 | applied, but **not verified complete**: `verify` was `unverified`, or `LEFTOVER OCCURRENCES` of the old name remain in indexed files |

**Limits.** GraphLume never compiles your code. A reference it could not bind,
and interface implementations or overrides that have no edge to the symbol, are
not listed and **not renamed**; comments and strings that mention the old name
are listed as leftovers but left alone. Every run prints this as a
`NOT COMPLETE` note. Search for the old name, then build and test.

A dry run on a copy of `fixtures/payment-platform` (Java, so no compiler index
exists and every site is `high`, below the default `exact` floor):

```
$ graphlume rename updateStatus applyStatus
Rename updateStatus -> applyStatus  (src/main/java/com/pay/service/TransactionService.java:updateStatus, src/main/java/com/pay/service/TransactionService.java:18)
REFUSED: nothing was written. Every site must be exact or better, unambiguous on its line, and unchanged since indexing.
  High sites need a compiler-backed index to become exact ('graphlume indexers install', then 'graphlume scip import'), or an explicit --floor high (measured 86.8-96.1% precise).

SITES
  high  src/main/java/com/pay/controller/CallbackController.java:23  CALLS
  high  src/main/java/com/pay/service/TransactionService.java:18     DEFINITION

REFUSED SITES
  high    src/main/java/com/pay/controller/CallbackController.java:23  confidence high is below exact
  high    src/main/java/com/pay/service/TransactionService.java:18  confidence high is below exact

NOT COMPLETE: GraphLume renames the definition and the references it resolved, nothing else, ...
$ echo $?
2
```

(The `NOT COMPLETE` note is truncated here; the tool prints it in full.) With
the explicit opt-in to `high`, on the same copy:

```
$ graphlume rename updateStatus applyStatus --floor high --apply
WARNING --floor high: `high` bindings measure 86.8-96.1% precision against compiler indexes (docs/accuracy.md); at 90%, a rename touching thirty sites gets three wrong. Read every high site below, then build and test.
Rename updateStatus -> applyStatus  (src/main/java/com/pay/service/TransactionService.java:updateStatus, src/main/java/com/pay/service/TransactionService.java:18)
APPLIED to 2 file(s), but NOT VERIFIED COMPLETE: the old name is still in the files listed under LEFTOVER OCCURRENCES.

SITES
  high  src/main/java/com/pay/controller/CallbackController.java:23  CALLS
  high  src/main/java/com/pay/service/TransactionService.java:18     DEFINITION

LEFTOVER OCCURRENCES (2 line(s) still name updateStatus; showing 2)
  References GraphLume could not bind, or comments and strings. Nothing here was changed; review each by hand.
  src/test/java/com/pay/controller/CallbackControllerTest.java:8  verify(transactionService).updateStatus("txn-1", "COMPLETED");
  src/test/java/com/pay/service/TransactionServiceTest.java:7  service.updateStatus("txn-1", "COMPLETED");

VERIFY: PASS  (contract: /tmp/rn/.graphlume/rename-contract.json)
  [UNKNOWN] The repository declares no architecture, so there was no rule for this change to break. ...
  [UNKNOWN] The contract names no covering test, so for the 1 changed scope symbol(s) there is nothing to check coverage against. ...
  Checked against the pre-rename index; run 'graphlume index' to refresh it.

NOT COMPLETE: GraphLume renames the definition and the references it resolved, nothing else, ...
$ echo $?
3
```

Here the two test files call the method through a mock and a field that
GraphLume did not bind, so the old name survives; the exit code is 3, never 0,
until you handle them by hand. Verify passing does not make a rename complete.

MCP equivalent: none. The MCP `rename` and `plan` tools only plan. The MCP server's edit actions (`replace_body`, `insert_after`, `safe_delete`) are the `graphlume_edit` tool, listed only when the server runs with `serve --allow-edits` or `allow_edits: true` in the user config; see [`serve`](#serve).

### `move <symbol> <from-file> <to-file>`

**Answers:** can this Go declaration be moved to another file of its package,
and exactly what would change in the two files? It moves one top-level
declaration (a function, type, constant or variable, with its doc comment) and
corrects the import lists of both files: the imports the moved code uses are
added to the target, and the ones nothing else uses are removed from the
source. A method is named `Type.Method`. A dry run by default: nothing is
written without `--apply`.

Inside a package a move changes no reference, so the whole edit is syntax, and
it is read with the Go standard parser from the files as they are now. Paths
are relative to the project root.

`--apply` writes only if **all** of this holds:

1. both files are Go files in one directory and one package, built under the
   same constraints (the same `//go:build` line and the same `_test`,
   `_GOOS`, `_GOARCH` file-name suffix), and neither is generated or a cgo
   file. A target that does not exist is created, with the source's package
   clause and `//go:build` line;
2. both files are byte-for-byte what was indexed (otherwise re-index), inside
   the project root, regular, writable, and not reached through a symlink;
3. the name is declared exactly once in the source file, on lines of its own,
   and the target does not already declare it;
4. every name the moved code writes before a dot is accounted for: a local, a
   name the package declares, or an import whose package name is **known** —
   written in the file, a standard-library path, or reported by `go list`. The
   name of a package outside the standard library is never guessed from its
   import path;
5. the move cannot change what the program does at start-up (below);
6. with `go` on PATH, the package builds with the planned files in place.

If anything fails, nothing is written, every reason is listed, and the exit
code is 2.

**What is refused, and why**

| Refused | Why |
|---|---|
| any language but Go | there is no exact way here to cut a declaration out of another language's file |
| a target in another directory, or with another `package` clause | every reference would need a new qualifier and import, and unexported names would stop resolving |
| a method on its bare name; a method leaving its receiver type's package | a method moves only as `Type.Method`, and only inside the package |
| `init` | init functions run in the order of the files that hold them |
| a member of a constant group that uses `iota` or leaves a value out | the other members' values depend on its position |
| a variable with an initialiser, in a package where any initialiser runs code | Go initialises package variables in declaration order, files taken by name; moving one changes that order, which is invisible only when no initialiser calls a function |
| files with different build constraints, a `_test.go` file on one side only, an old-style `// +build` line with no `//go:build` | the declaration would be compiled in different builds than before, and one machine's build cannot show it |
| generated files, cgo files, files named `_x.go` or `.x.go` | the generator would undo the move; a cgo preamble binds declarations to their file; the go command ignores those names |
| a name declared more than once in the file, or in one statement with other names (`var a, b = 1, 2`) | the name does not say what to move |
| a declaration that shares a line with other code | it cannot be cut out by lines |
| a `//go:embed`, `//go:linkname`, `//go:generate` or `//export` directive on the declaration | each ties it to its file in a way syntax does not show |
| the target already declares the name, imports the same package under another name, or uses the import's name for a different package | the result would not compile, or would mean something else |
| the source dot-imports a package the moved code may draw on | what a dot-import supplies is not syntax |
| an import whose package name is unknown (no `go` on PATH, or the module is not downloaded) and that the moved code may use | give the import an explicit name, or make the toolchain available |
| a package that does not build before the move | no build could then tell a break from what was already broken; `--no-build` accepts a result checked by parsing only |
| a file changed since indexing, not in the index, read-only, over 8 MiB, or a file of the package that cannot be read safely | as for [`rename`](#rename-old-new) |

**How it is written and checked.** Before anything is written the two new
files are scanned back into tokens and compared with the old ones: the source
must be what it was less the cut lines, the target what it was plus the
declaration, with no comment lost and no import changed beyond the plan. Then,
with `go` on PATH, the package is compiled with the planned files substituted
through `go build -overlay` (`go test -c` when the files are test files), still
without writing. A second build, with the planned source made uncompilable,
must then fail: that is what shows the first one compiled the moved code. Where
it does not fail — the file's build constraints exclude it on this machine —
the move is reported as not build-checked, never as passing. `go` runs with
`GOPROXY=off`: nothing is downloaded.

`--apply` then writes the target, then the source, each atomically, under the
same `.graphlume-edit.lock` as `rename`. A new file is hard-linked into
place, which fails rather than replace a file that has appeared since the plan
(on a filesystem without hard links it is renamed into place after a last
check that the name is free). If the second write fails the first is undone. The package is built once more from the files on disk, and both files
are restored if that build fails. The index is not updated: run
`graphlume index` afterwards.

Each site carries a confidence. It is `exact` only when a compiler checked the
result; without a build the sites are `high`, located by the Go parser and
compiled by nobody.

| Flag | Effect |
|---|---|
| `--apply` | write the edits (default is a dry run) |
| `--no-build` | do not compile the result; it is checked by parsing only, sites are `high`, and an apply exits 3 |
| global `--json` | machine-readable report: `declaration`, `sites`, `refusals`, `build`, `notes`, `limits` |

| Exit | Meaning |
|---|---|
| 0 | dry run: would apply. Apply: written, and the package built from the files on disk |
| 1 | error, or a rollback that could not restore a file |
| 4 | refused: nothing was written, or everything written was restored |
| 3 | applied, but **no build checked it**: `--no-build`, no `go` on PATH, or files this platform does not build |

**Limits.** One declaration per run. A type's methods stay where they are;
move each with `Type.Method`. A new file gets no licence or header comment.
The declaration is appended to the target, not placed among related
declarations. A file not gofmt-formatted is edited in place and left as it
was; a formatted one stays formatted. A declaration taken out of a group is
always written in gofmt's form, its doc comment included (an empty last `//`
line goes, as for any top-level doc comment). The build check compiles for
this machine's platform only. Moving to another package is not supported.

A dry run, an apply and a refusal on a small module:

```
$ graphlume move Normalize config/load.go config/keys.go
Move func Normalize: config/load.go -> config/keys.go  (config/load.go:27-32)
DRY RUN: nothing was written. Re-run with --apply to make these edits.

SITES
  exact  config/keys.go:1      create-file    new file, package config
  exact  config/keys.go:3      add-import     import "strings", which the moved code uses
  exact  config/keys.go:5-10   insert         func Normalize with its doc comment
  exact  config/load.go:27-32  remove         func Normalize with its doc comment
  exact  config/load.go:8      remove-import  import "strings", which nothing else in this file uses

BUILD: PASS  go build .
  compiled with the planned files in place of the two on disk (go's -overlay); nothing was written for it

NOTES
  config/keys.go is a new file: it gets the package clause, the build constraint and the imports the declaration needs, and no licence or header comment. Add one if this repository requires it.

LIMITS: move relocates one declaration between two files of one Go package and corrects both import lists. ...
$ echo $?
0
$ graphlume move Normalize config/load.go config/keys.go --apply
Move func Normalize: config/load.go -> config/keys.go  (config/load.go:27-32)
APPLIED to 2 file(s).

SITES
  exact  config/keys.go:1      create-file    new file, package config
  exact  config/keys.go:3      add-import     import "strings", which the moved code uses
  exact  config/keys.go:5-10   insert         func Normalize with its doc comment
  exact  config/load.go:27-32  remove         func Normalize with its doc comment
  exact  config/load.go:8      remove-import  import "strings", which nothing else in this file uses

BUILD: PASS  go build .
  built from the files on disk after writing
...
$ echo $?
0
$ graphlume move FromFile config/kinds.go config/keys.go
Move FromFile: config/kinds.go -> config/keys.go
REFUSED: nothing was written.

REASONS
  config/kinds.go:8  FromFile is part of a constant group in which iota numbers the members, so taking a member out would change the values of the others. Move the whole group by hand
...
$ echo $?
2
```

(The `LIMITS` paragraph is truncated here; the tool prints it in full.)

MCP equivalent: none. The MCP server does not move code; its edit actions write only under `serve --allow-edits` or `allow_edits: true`; see [`serve`](#serve).

### `outline <file>`

**Answers:** what is this file's interface, without its implementation? Bodies
are replaced by a placeholder; signatures, types and docstrings stay. The file
must be a regular file inside the project: a path outside it, or a symlink that
leads out, is refused.

| Flag | Effect |
|---|---|
| `--no-docstrings` | strip docstrings as well as bodies |
| `--placeholder <text>` | text left in stripped bodies (default `/* ... */`) |

MCP equivalent: `outline`.

### `minimize-diff [patch-file]`

**Answers:** what does this diff change, in fewer tokens? Reads a patch file or
stdin, strips redundant headers, names enclosing symbols and compresses long
unchanged runs.

```
git diff HEAD~1 | graphlume minimize-diff
```

MCP equivalent: `diff`.

## The loop: compile → work → verify

### `compile`

**Answers:** what brief should an agent have been given for this one-line ask?
Scope, non-scope, constraints, blast radius, tests, acceptance, and what it does
not know.

| Flag | Effect |
|---|---|
| `--max-scope N` | bound the scope list (0 = default) |

Everything is derived, nothing is invented: every constraint and risk carries the
file or symbol it came from, and a constraint with no evidence is dropped rather
than emitted. No model, no network, no clock — the same intent against the same
index produces a byte-identical contract.

```
$ graphlume compile "Add secret redaction to MCP responses"
# Task Contract

## Intent
Add secret redaction to MCP responses

## Interpretation
Concepts: mcp, redaction, responses, secret, add; action: add. …

## Scope
- `MCPProfile` in `internal/config/config.go` (class) — named by the task …

## Out of scope
- `Declarations` in `internal/analyze/config/config.go` — relevant (1.79) but
  dropped to stay inside the ~8000-token budget
…
```

Pipe `--json` into `verify`.

### `audit report`

**Answers:** who used which repositories and tools? `graphlume audit report
[audit-log]` reads an audit log and prints, for each token name, repository
and tool, how many calls were made and how many failed (a tool error or a
protocol error). Calls made without a token are listed as `(no token)`; lines
written before the log recorded a repository show `(unknown)`. With no file it
reads the one named by `$GRAPHLUME_AUDIT_LOG`.

| Flag | Effect |
|---|---|
| `--since <when>` | count calls from this date (`2026-11-01`), RFC 3339 time or duration back from now (`30d`, `24h`) (default `30d`) |
| `--format csv\|json` | output format (default `csv`) |

```
graphlume audit report --since 30d .graphlume/audit.jsonl
graphlume audit report --format json audit.jsonl
```

### `audit verify`

**Answers:** is the audit log complete and unedited? The server's audit log
(`.graphlume/audit.jsonl`) is a hash chain: every line carries `chain_v` (the
chain format, `1`) and `prev`, the sha256 of the line before it. When the log
rotates, the old file ends in a seal line (`"event":"audit_chain_seal"`) that
holds the sha256 of the file before it, signed with a key derived from this
machine's index-trust key, and the new file's first line points to the seal
and names the rotated file (`prev_file`).

`audit verify` walks the chain through the rotated files, oldest first, and
the live log. An edited, removed or inserted line is reported at the line
after it; a rotated file that was edited after its seal, or that lost its
seal, is reported at the seal; a missing rotated file is named, with the
files the chain breaks between. When the oldest files were removed by
retention, the report says where the chain starts. A log written before the
chain existed is `unchained`, not `broken`. Lines removed from the end of the
live log leave nothing after them to notice until the log rotates.

| Flag | Effect |
|---|---|
| `--dir DIR` | the directory holding `audit.jsonl` and its rotated files (default the project's `.graphlume`) |

`--json` prints the status, the files read, the counts of chained and
unchained lines, the seals checked and every break.

### `verify`

**Answers:** what did the change do, and did it honour its contract? It is not
a linter, a test runner or a reviewer. With no flags it checks the working tree
against `HEAD` (`git status --porcelain -z`, renames found, untracked files
listed one by one), reading each changed file's committed and current content:

| Check | Finding | Standing |
|---|---|---|
| A. callers broken by a signature change | a definition whose parameter count or declaration changed, or that was removed, and a caller of it in a file the change did not touch (`broken_caller`) | FACT when the caller is proven at `exact`; LEAD at `high` and below. Callers below `medium` are counted under `NOT CHECKED` |
| B. tests | a changed definition no test reaches (`untested_change`), and an edited test that reaches none of the changed definitions (`unreached_test`) | LEAD |
| C. data and configuration | a table a definition now writes (`new_table_write`), and a configuration key name a file now declares or reads (`new_config_key`). Key names only: no value is read into the report | LEAD |
| D. policy and credentials | a `forbid_edge`, `max_out_degree` or `acyclic_packages` violation in a changed file (`policy_violation`), and a changed env file, private key, keystore or credentials file (`secret_path`) | FACT for an `error` rule on an `exact` edge and for a credential file; LEAD otherwise (env templates included) |
| E. the contract (with `--contract`) | an edit to a file the contract excluded, a declared architecture rule broken, a blast-radius caller missed, a named test that no longer covers the change | as before |

An edited test's reach is read from its edited text (the names it calls, and
anything the index says calls those), because the index describes it before
the edit. A definition or caller the index does not hold is reported as
unresolved under `UNKNOWN`, never as "no callers" or "no tests". The rules
that compare two revisions (`max_blast_radius`, `no_new_cycles`, `contracts`)
are left to `graphlume policy check --base` and named as such.

After the findings, a `Run:` block names the smallest commands that run the
tests the index found reaching the changed definitions, as
[`tests`](#tests-symbol) writes them: one command per runner, directory and
signal, each test once under the strongest signal that found it. A test the
change added or edited is not in it; run it by name. `--json` carries the same
plan as `test_plan` and the change set as `changed_files`, which is what
[`report pr --verify`](#report-sarif-report-pr) puts in the pull-request comment.

| Flag | Effect |
|---|---|
| `--contract <path>` | contract from `compile --json`, or from the MCP `prompt` tool with `contract: true`; without one, check E is not asked |
| `--base <rev>` | measure the change from `<rev>` (committed changes included) instead of `HEAD` |
| `--changed <a,b,c>` | name the changed files instead of reading them from git |
| `--changed-from <file>` | file holding one changed path per line (`-` for stdin) |
| `--fail-on leads\|none` | `leads`: exit non-zero when only leads were found; `none` turns the gate off. `--fail-on-leads` is its deprecated alias |
| `--min-confidence exact\|high\|medium\|low` | raise the confidence floor |
| `--local-proof-only` | refuse to verify against compiler proof pulled from CI (`scip pull`, `index pull`) or a snapshot, so `exact` means proved on this machine |
| `--evidence <file>` | also write the edges the answer relied on to `<file>`; see [Evidence files](#evidence-files). Standard output and the exit code do not change |

With `--changed` or `--changed-from`, each file's before side is read from
`--base` (default `HEAD`); outside a git repository it cannot be, so checks A to
C say they could not compare it.

**The exit codes are the command.**

| Code | Disposition | Meaning |
|---|---|---|
| 0 | `pass` | every question was asked, nothing was found |
| 0 | `advisory` | findings exist, all of them leads (`--fail-on leads` makes this 1) |
| 1 | `fail` | at least one finding is a FACT |
| 3 | `unverified` | there was nothing to check against: no change, or no check engaged it |

A finding is a FACT when the edge behind it is compiler-proven, and a LEAD when
it rests on a heuristic edge — because the edge itself may be wrong. Presenting
the two identically makes the report either alarmist or ignorable, and both end
with it switched off.

`unverified` is deliberately not `pass`. "We looked and found nothing" and
"there was nothing to look at" must not render the same, or the gate stops
gating on the day contract generation breaks and nobody notices. All four,
observed:

```
$ graphlume verify --contract contract.json --changed internal/cli/opendb.go
VERIFY: FAIL
[FACT] internal/cli/opendb.go violates architecture rule cli-goes-through-the-registry:
       openReadOnly (cli) depends on CheckVersion (store).
  evidence: internal/cli/opendb.go:48 — openReadOnly REFERENCES CheckVersion, exact
            confidence; rule cli-goes-through-the-registry, verdict forbidden
  scip: scip-go 0.2.7
$ echo $?
1

$ graphlume verify --contract contract.json --changed src/main/java/com/pay/service/TransactionService.java
VERIFY: ADVISORY
[LEAD] …/TransactionService.java violates architecture rule services-do-not-touch-the-database:
       findTransaction (service) calls findById (repository).
  evidence: …/TransactionService.java:26 — findTransaction CALLS findById, high
            confidence; rule services-do-not-touch-the-database, verdict forbidden
  receiver type matches
$ echo $?
0
$ graphlume verify --contract contract.json --changed src/…/TransactionService.java --fail-on-leads
$ echo $?
1

$ graphlume verify --contract contract.json --changed src/main/java/com/pay/model/Transaction.java
VERIFY: PASS
No findings.
$ echo $?
0

$ graphlume verify --contract hollow.json --changed README.md
VERIFY: UNVERIFIED
No findings.
$ echo $?
2
```

Every report also prints what it could **not** check, under `NOT CHECKED` and
`UNKNOWN`, rather than presenting a narrow clean result as a broad one.

---

## Reporting and measurement

### `compare <base> <head>`

**Answers:** which symbols and relationships were added, removed or changed
between two **commits**, read from the committed indexes in this repository's
shared index store. Matching is on stable keys (path, name and kind for a
symbol; both ends and the kind for an edge), never on line numbers.

| Flag | Effect |
|---|---|
| `--max-per-section N` | cap the changes reported per section (0 = default) |

Each side is a commit id, or a unique prefix of at least 7 hex digits, whose
index the store already holds. A commit the store has not seen fails and says
so; nothing here runs git or builds an index. The MCP `compare` action takes the
same two commits (`name` is the base, `query` the head).

### `compat`

**Answers:** whether a change breaks the things that depend on it. Each
difference in a contract between a base revision and the current tree is named
**BREAKING**, **RISKY** or **SAFE**, with the symbols that still read or call
the changed thing.

| Flag | Effect |
|---|---|
| `--base <rev>` | the revision to compare against (required) |
| `--base-index <path>` | the index database holding the base revision's run (default: this project's) |
| `--changelog` | print the changes as release notes (Markdown) |
| `--sarif <file>` | also write the BREAKING and RISKY changes to a SARIF 2.1.0 file |
| `--fail-on <level>` | **exit 1** when a change at this level is found: `breaking` or `risky` (3 stays for a comparison that could not run, such as a missing base index) |

Rules, per kind: protobuf (field-number reuse, type changes, removed messages
and rpcs), SQL (dropped tables and columns, type changes, `NOT NULL` additions),
routes (removed routes, changed handlers) and exported Go, TypeScript and Java
signatures. Readers come from this repository's index, so a removed route or
declaration with no reader here is still never SAFE: another repository may use
it. The MCP `compat` action answers the route and signature rules for two
commits in the shared store. `graphlume report pr --compat <file>` adds a
Compatibility section to the pull-request comment from `graphlume --json compat`.

### `diff`

**Answers:** what changed about the code's **facts** between two indexed runs —
symbols added, removed, moved or orphaned; relationships added, removed or
re-graded; endpoints whose handler changed; tables that gained or lost a reader
or a writer.

| Flag | Effect |
|---|---|
| `--from <ref>` | base (older) side: a run id, or a commit SHA recorded on an indexed run |
| `--to <ref>` | head (newer) side (default: the committed run) |
| `--from-index <path>` | read the base side from this index database |
| `--to-index <path>` | read the head side from this index database |
| `--max-per-section N` | cap the changes reported per section (0 = default) |
| `--max-evidence-sites N` | cap the evidence sites carried per edge fact (0 = default) |

Nothing here invokes git. A ref matching no indexed run fails and says so — it
never falls back to whichever run happens to be committed. And committing a run
retires the one before it, so **one index database holds one committed run**;
comparing across commits normally means two index files, which is what
`--from-index`/`--to-index` are for.

```
$ graphlume diff --from-index /tmp/paybase/index.db --from 2 --to 3
diff 8e6705118c97…..8e6705118c97… (runs 2..3)
  base: status=ready accuracy=auto digest=3f5cf0b410ea
  head: status=ready accuracy=auto digest=03dbf1aa57cd

SYMBOLS
  moved    …/TransactionService.java:TransactionService (class)  line 6 -> 6 (+0)
  added    …/TransactionService.java:refund (method)  line 29

EDGES
  added    …:refund (method) -[CALLS]-> …/TransactionRepository.java:findById (method)
           high/source_code at …/TransactionService.java:30:24
  added    …:refund (method) -[CALLS]-> …/TransactionRepository.java:save (method)
           high/source_code at …/TransactionService.java:30:8

COULD NOT COMPARE
  - 1 files did not parse cleanly in one of the runs; changes inside them are
    marked uncertain
```

The report always ends with what it could not compare. A degraded run, a file
that did not parse, or two runs indexed in different accuracy modes all mean an
absence may be an indexing gap rather than a deletion.

### `docs`

**Answers:** generates `ARCHITECTURE.md` and `CAPABILITIES.md` from the indexed
graph, with Mermaid diagrams. Every claim cites the file and line it came from;
where the graph is silent, the document says so instead of guessing.

| Flag | Effect |
|---|---|
| `--out <dir>` | write the two files there (default: stdout) |
| `--check` | regenerate in memory and compare; **exit 1** on drift |
| `--fail-on drift\|none` | implies `--check`; `drift` exits 1 on drift, `none` reports it and exits 0 |
| `--max-components N` / `--max-depth N` / `--max-endpoints N` | caps (0 = default) |

Output is deterministic: the same index regenerates byte-identical files, so
these can be committed and reviewed like any other artifact. `--check` is the
useful one in CI.

`--json` prints the model the documents are written from, instead of the
documents: `components_declared`, `rules_declared`, `config_path`, `run_id`,
`limits` (the caps applied, such as `max_components`), `components`,
`crossings`, `endpoints` (each with `endpoint`, `handler`, `exposes`, `calls`,
`tables` and `omissions`), `inheritance`, `capabilities`, `shared_tables`,
`unclaimed_endpoints`, `unclaimed_tables`, `coverage`, `counts` and
`omissions`. Each claim carries `evidence`: `file_path`, `line`, `source`,
`confidence` and `detail`. `handler` is `null` when no handler was found for
the endpoint.

```
$ graphlume docs --out /tmp/paydocs
wrote /tmp/paydocs/ARCHITECTURE.md
wrote /tmp/paydocs/CAPABILITIES.md

$ graphlume docs --check --out /tmp/paydocs
documentation is current (2 file(s) checked).
$ echo $?
0
```

### `bench`

**Answers:** did the context engine retrieve the right code? Runs hand-written
cases through the engine and scores the pack it actually produces.

| Flag | Effect |
|---|---|
| `--fail-on regression\|none` | `regression`: **exit 1** when any case fails, for CI; `none` turns the gate off. `--fail-on-regression` is its deprecated alias |

A case names a task, the code a correct answer must contain (`expect`), and the
code it must not (`forbid`). The second half is what makes the number mean
something — recall alone is trivially gamed by returning the whole repository.

```
$ graphlume bench fixtures/bench/payment.yml
CASE                              RESULT  RECALL  TOKENS  MISSING
change-transaction-status-column  pass    100%    1567    —
idempotent-callback               pass    100%    1368    —
notification-failure-handling     pass    100%    1388    —

3/3 passed, mean recall 100%.
```

**What this does not measure:** whether an agent completed the task. Only whether
the context contained what a human said it should.

**Symbol lookup cases.** A file whose cases carry a `query` instead of a `task`
is scored as a symbol lookup bench (a file mixing the two is refused). Each
query is a name typed the way an agent types it — part of it, the wrong case,
snake_case, a typo, `Owner.member`, `package.Name` — and `expect` names the
definitions it means: an FQN or an FQN tail with a colon
(`TransactionService.java:TransactionService`), `Owner.member`, or a bare
name. The query goes down the ladder `symbol` offers: exact name, then
`Owner.member` (or `package.Name`, the package read as the file's directories),
then `match=fuzzy`. The report gives precision@1, precision@5 and recall@5 per
case, for the tuning cases, for the `held_out: true` cases apart, and per
`class`; `--json` carries the same. `--fail-on regression` exits 1 when any
case misses an expected definition in the top five. This scores entity lookup,
not free-text search.

```
$ graphlume bench fixtures/bench/self-lookup.yml
CASE                     CLASS    QUERY                    RUNG       RANK  P@1   P@5   R@5   MISSING
held-package (held out)  package  registry.ParseQualified  qualified  1     1.00  1.00  1.00  —
snake-method             snake    find_symbols_by_name     fuzzy      14    0.00  0.00  0.00  registry/query.go:Registry.FindSymbolsByName
...

SET              CASES  PASSED  P@1   P@5   R@5
tuning           20     19      0.85  0.61  0.95
held out         5      5       1.00  0.84  1.00
```

### `trace`

**Answers:** which indexed code did production actually reach? Takes an exported
OpenTelemetry or Jaeger file — a **file**, not a live collector — and lines it up
against the graph. No flags beyond the global ones.

Correlation is heuristic and every match says how it was made: a `code.function`
attribute names the symbol outright, an `http.route` matching an endpoint is
strong, a span name matching a symbol is weak and is only tried when nothing
better exists and the name is unique.

```
$ graphlume trace spans.json
otlp-json: 3 span(s) across 1 trace(s), service(s): pay

EXERCISED (3)
  ENTITY                  KIND      CALLS  ERRORS  P95   MATCHED BY
  POST /payment/callback  endpoint  1      0       40ms  route
  transactions            table     1      0       15ms  table
  updateStatus            method    1      0       25ms  code-attribute
```

Spans are **not persisted**. Runtime data ages out in hours while an index
describes a commit, and storing them together would produce a graph whose edges
are true at different times.

---

### `traces import <profile>`

**Answers:** which calls did the program really make, and which code ran hot?
Reads a profile of a run and records the calls in it as **observed** calls.

| Flag | Effect |
|---|---|
| `--format F` | `pprof`, `cprofile` or `cpuprofile`; by default the format is detected from the file |

```
graphlume traces import cpu.pprof          # go test -cpuprofile, net/http/pprof
graphlume traces import run.prof           # python -m cProfile -o run.prof app.py
graphlume traces import app.cpuprofile     # node --cpu-prof app.js
```

A call whose two ends are each one indexed function or method becomes an
observed edge; a call with an end the index lacks, or holds more than once, is
counted and left out rather than guessed. Observed is a tier of its own, shown
as `observed` and never merged into `exact`, `high`, `medium` or `low`: those
describe what the source proves, and a profile proves only that one run took
the path. A path the run did not take is absent, not dead.

The calls are kept in `.graphlume/observed.db` beside the index, so rebuilding
the index does not lose them. Importing again replaces the earlier profile of
the same format. `context` ranks symbols the profile saw hot ahead of equally
matched ones it did not; a profile never admits code the task did not match.
`--json` prints `format`, `tier`, `calls`, `edges` and `unresolved`.

---

### `impact`

**Answers:** what does a git range put at risk? Reads the files the range
changed, finds the symbols defined in them, and walks *inward* to everything
that depends on each.

| Flag | Effect |
|---|---|
| `--base REV` | the revision to compare from (required) |
| `--head REV` | the revision to compare to (default `HEAD`) |
| `--depth N` | hops to follow from each changed symbol |
| `--min-confidence` | floor for the walk (default `medium`) |
| `--max-seeds N` | maximum changed symbols to analyse |
| `--limit N` | rows per section (default 40); with `--json`, changed symbols per page (still bounded by size) and `impacted` rows (default 200); `--limit 0` for every row; sites per page with `--enumerate` (default 100, at most 1000) |
| `--enumerate <symbol>` | list every direct site of one symbol, bucketed by confidence, instead of a range's blast radius |
| `--offset N` | with `--json`, changed symbols to skip; with `--enumerate`, sites to skip; the output names the next offset |
| `--detail` | with `--json`, every changed symbol's full report (large) |

The direction is the point: a change threatens the code that depends on it,
not the code it calls, so this walks callers. Renamed and deleted files are
seeded under the name the index has for them, since those are the two changes
most likely to break a caller and the ones a naive diff would report as empty.

Nothing here checks out or re-indexes. The range is read from the repository
and the symbols from the committed run, so the index may describe neither end
of the range. That case is reported as **STALE INDEX** at the top rather than
answered quietly, because every symbol in a stale report is about other code:

```
$ graphlume impact --base HEAD~6 --head HEAD
Blast radius of HEAD~6..HEAD

UNVERIFIED PROVENANCE

  STALE INDEX: this index was built at commit c91cf807, which is neither end of the
  analysed range HEAD~6..HEAD. … Re-run `graphlume index` at one end of the range and ask again.

13 files changed; 192 changed symbols found in the index, 192 analysed.
144 symbols at risk through recorded references, plus 0 reachable only through dispatch.
Riskiest change: internal/resolve/infer/language.go:For — risk moderate (59/100, certainty low).
  This is the MAXIMUM over the changed symbols, never a total: two risks of 40 do not make an 80.
```

The result is a lower bound, always: files the index holds no symbols for are
named rather than counted, and an empty result is "nothing found", never
"nothing breaks". `--json` is the form a CI gate consumes. Its format is
`impact-summary/2`: `files` names each changed file once with its changed
symbols, riskiest first, each with its `direct` and `indirect` counts and risk;
symbols that reach nothing are counted in the file's `unreached` rather than
listed. The list stops near 24 KB (30k tokens for the whole answer) and says
where: `seeds_total`, `seeds_shown`, `seeds_unreached`, `seeds_truncated` and
`seeds_next_offset` for the next `--offset`. `--limit 0` lists every symbol,
and `--detail` prints each one's full report instead. `report pr --impact`
reads every form.

`--enumerate <symbol>` is the list to work through before a signature change:
every site that names the symbol directly, over the same edge kinds the walk
follows, at every confidence, with no floor.

```bash
graphlume impact --enumerate Charge
graphlume impact --enumerate billing.Charge --limit 50 --offset 50 --json
```

Each site lands in one bucket: `compiler_proven` (`exact`: a compiler proved
the site names the symbol, and it still needs its new arguments chosen, so it is
not a safe automated rewrite), `review_required` (`high` or `medium`: inferred,
read it first) and `low_confidence` (`low`: usually a name match, listed rather
than dropped so no site is left unedited). The counts cover every page; the JSON
carries `counts`, the three bucket lists, `total`, `offset`, `limit` and
`next_offset`, plus `unlisted_references` for references spelled like the symbol
that the index did not bind to it, which are in no bucket. `--base`, `--head`,
`--depth`, `--min-confidence` and `--max-seeds` are refused with it. MCP
equivalent: `impact` with `enumerate: true`.

### `owners <symbol>`

**Answers:** who has context on the code a change to this symbol reaches? It
computes the symbol's blast radius, then ranks the git identities that touched
the files in it by how much of the radius they touched. This is context, not
ownership: attribution is per file, the history window is bounded, and those
limits are printed with every answer.

| Flag | Effect |
|---|---|
| `--path <file>` | choose a definition by file path |
| `--depth N` | hops to follow out from the symbol |
| `--commits N` | how far back from `HEAD` to read history |
| `--limit N` | most identities to list |
| `--min-confidence <c>` | confidence floor for the blast radius |
| `--show-emails` | print each person's git address. Never in `--json` without this flag, and never over MCP |

A name with several definitions is answered with the list of them and exit 1;
under `--json` that is a document with `"ambiguous": true`, `query`, `message`
and `candidates` (`id`, `name`, `fqn`, `kind`, `path`, `line`).

### `pr-impact`

**Answers:** what does this pull request touch? It diffs a head revision
against a base, maps the changed line spans onto indexed symbols and renders
the impact as GitHub-ready Markdown, or JSON with `--json`.

| Flag | Effect |
|---|---|
| `--base <rev>` | base revision (default: `origin/main`, `main` or `master`) |
| `--head <rev>` | head revision (default `HEAD`) |
| `--out <file>` | write the Markdown to a file instead of standard output |
| `--verify <file>` | output of `graphlume --json verify`, read by the verdict |
| `--members <file>` | estate file: lists the member repositories whose contracts (routes, shared tables) this change touches, with owners from their CODEOWNERS; any such repository sends the verdict to `REVIEW` |
| `--as <name>` | this repository's name in the estate file (default: the root directory's name) |
| `--evidence <file>` | also write the edges the blast radius was walked along to `<file>`; see [Evidence files](#evidence-files). Standard output, `--out` and the exit code do not change |

The output starts with an overall verdict, `BLOCK`, `REVIEW` or `APPROVE`,
with its reasons, computed from `policy`, `guard` and the verify findings.
`BLOCK` exits 1; the others exit 0. A change that touches only documentation
and tests is `APPROVE` ("no code impact"). The thresholds are in
`.graphlume/review.yml`: `block_on_policy_errors` (true), `block_on_guard`
(true), `block_verify_facts` (1; 0 turns it off), `review_verify_leads` (1; 0
turns it off) and `review_on_warnings` (true). An impact the index cannot
place at either end of the range (it was built at another commit) is
approximate and goes to `REVIEW`, never `APPROVE`. With no `--head`, guard
reads the working tree; with one, it reads that commit's files from git, as the
GitHub App does for a pull request's head. `report pr --verdict <file>`
shows the verdict in the pull-request comment; the Action's `verdict` output
and its last step fail the job on `BLOCK`.
Outside GitHub, the recipes for [GitLab CI](../guides/ci/gitlab.md),
[Jenkins](../guides/ci/jenkins.md) and [Azure Pipelines](../guides/ci/azure.md) run
`verify` and `pr-impact` the same way.

The risk level is `low`, `moderate`, `high` or `unknown`, and `none` when the
range changes no file: there is nothing to be at risk, which is a different
answer from a low score. `ci check` and `report pr` say the same.

#### Evidence files

`verify --evidence <file>` and `pr-impact --evidence <file>` write a JSON
file for an audit or a compliance record: the edges the answer relied on, so a
reviewer can check each one against the commit it names. It carries
`"schema": "graphlume.evidence/v1"` and `schema_version`, and its JSON Schema
is `docs/reference/schemas/evidence.schema.json`.

| Field | Meaning |
|---|---|
| `command` | `verify` or `pr-impact` |
| `index.commit` | the commit the index was built from (empty for an index built outside git); every `file:line` below is read at this commit |
| `index.proof_source` | where pulled compiler proof came from (a CI run or a snapshot); absent when the proof was computed on this machine |
| `range` | the revisions compared, as named on the command line (`verify`: the base and `working tree`) |
| `changed` | the changed symbols the answer started from (symbol, qualified name, `file`, `line`): for `pr-impact` every changed symbol the diff mapped, for `verify` the changed definitions its walks started from; [`overlap`](#overlap) compares it across pull requests |
| `confidence_floor` | the lowest tier an edge needed to be used |
| `edges[]` | `kind`, `confidence` (the tier), `from` and `to` (symbol, qualified name, `file`, `line` of each definition), `site` (the `file` and `line` that record the edge, such as the call), and `provenance` |
| `edges[].provenance` | `source` (`compiler` for proof, otherwise the producer), `detail` (the compiler indexer or the resolver's rule) and, when a compiler upgraded the edge, the `prior_confidence` and `prior_source` it had before |

For `verify` the edges are the calls the caller question read (a signature
change or removal) and the edges each changed definition's upstream walk
followed; for `pr-impact`, the edges each changed symbol's blast radius was
walked along, from a symbol at risk to a changed symbol or another symbol at
risk. Dispatch reach has no recording edge and is not listed.

The file is deterministic: the same index and arguments write the same bytes.
Edges are sorted by their `from`, `to`, kind and site; paths are relative to
the repository (a path the index holds outside it is written as
`(outside repository)`), and nothing is read from a file body beyond the names
the answer already shows. The Action writes and uploads both files when its
`upload-evidence` input is `true`, and the `pr-impact` file when `cross-pr` is
`true`.

### `overlap`

**Answers:** which other pull requests change the same symbols as this one, or
their direct callers and callees? It compares this pull request's
[evidence file](#evidence-files) (`pr-impact --evidence`) with the evidence
files of others and names where they meet: a symbol both change
(`same_symbol`), a symbol the other changes that directly calls one this one
changes (`changes_caller`), or one that a symbol this one changes calls
directly (`changes_callee`). Only `exact` and `high` edges count, read from
either file. It has no flags of its own: the first argument is this pull
request's file, and each further argument is another's, as `label=path` (the
label names it in the output; with no `=`, the path is the label).

```
graphlume pr-impact --base origin/main --evidence mine.json
graphlume overlap mine.json '#123 (alice)=pr123.json' '#130 (bob)=pr130.json'
graphlume --json overlap mine.json pr123.json
```

The text form prints one line per other pull request, such as `Overlaps with
#123 (alice): ChargeCard changed in both; changes Checkout, a caller of
Refund`, and nothing when nothing overlaps. A file another schema, another
command (`verify`) or an older GraphLume wrote (no `changed` list) is skipped
with its reason on standard error; this pull request's own file must be
readable, or the command fails. `--json` prints `this`, `compared` (the other
files read), `overlaps[]` (`other`, `kind`, `ours` and `theirs` as symbol,
`fqn`, `file`, `line`, and `confidence`, the tier of the joining edge, absent
for `same_symbol`) and `skipped[]` (`other`, `reason`). It reads only the
files: no index, git or network. `report pr --overlap` puts the result in the
pull-request comment, and the Action's `cross-pr` input runs it over the
evidence other open pull requests uploaded.

### `affected`

**Answers:** which workspace members does a range of commits put at risk? It
finds the changed symbols of the range, the workspace member each one lives in
(Go modules, npm/pnpm/yarn workspaces, Maven/Gradle modules, Cargo crates),
and every member that depends on one of those, directly or through others.
Each member carries the reason it is listed and its tier: the weakest edge on
the strongest path from a changed member. A member with a dependency the
manifests do not resolve is listed at the low tier whenever something outside
it changed, because the change cannot be proven not to reach it.

| Flag | Effect |
|---|---|
| `--base <rev>` | the revision to compare from (required) |
| `--head <rev>` | the revision to compare to (default `HEAD`) |

```
graphlume affected --base origin/main
graphlume affected --base HEAD~3 --json
```

### `who`

**Answers:** who has context on the code a change to this symbol can reach?
Computes the blast radius, then asks git history who has touched the files it
lands in, ranked by how much of the radius they have touched.

| Flag | Effect |
|---|---|
| `--depth N` | hops to follow out from the symbol |
| `--commits N` | how far back from `HEAD` to read history |
| `--limit N` | maximum identities to list |
| `--min-confidence` | floor for the blast radius |

This is not CODEOWNERS. CODEOWNERS routes by the directory a file sits in,
which answers "who administers this path" and not "who has seen the code this
change can break": a two-line edit to a shared decoder reaches thirty call sites
in six packages, and the person listed for the decoder's directory may never
have touched any of them.

What it reports is context, not ownership, and every limit is printed with the
answer: git records that somebody changed a file, not that they understand it,
own it, or still work here; attribution is per file; the history window is
bounded; an identity is an address. A name that matches more than one
definition is refused rather than guessed:

```
$ graphlume owners Execute
"Execute" matches 2 definitions. Re-ask with a fully-qualified name:

  internal/cli/root.go:Execute             internal/cli/root.go:192
  internal/indexer/orchestrate.go:Execute  internal/indexer/orchestrate.go:477
```

### `report sarif`, `report pr`

**Answers:** what should a CI run show the reviewer? Turns the JSON that
`graphlume --json arch|blindspots|impact` already printed into two CI artefacts. It
reads those files, not the index, so it needs no database and runs anywhere the
JSON can be carried. At least one input is required; an input you do not pass is
reported as "not run", and so is `arch` output from a project with no declared
architecture. Each input is shape-checked: passing `blindspots` output to `--arch`
is an error naming the file.

`report sarif` writes one SARIF 2.1.0 run for code scanning.

| Flag | Effect |
|---|---|
| `--arch FILE` | output of `graphlume --json arch` |
| `--blindspots FILE` | output of `graphlume --json blindspots` |
| `--path-prefix P` | prefix joined onto every file path, for an index built from a subdirectory |
| `--out FILE` | output file, or `-` for stdout (default `-`) |

Findings with no file path cannot be shown by code scanning. They are left out
of `results` and counted in a run-level `toolExecutionNotification`, so they are
never silently lost. File URIs are percent-encoded.

`report pr` writes the Markdown body of a pull-request comment. It prints
text only and refuses `--json`; `ci check --format json` is the JSON form of
the same checks. A range that changes no file has risk level `none`.

| Flag | Effect |
|---|---|
| `--impact FILE` | output of `graphlume --json impact` |
| `--verify FILE` | output of `graphlume --json verify` |
| `--hotspots FILE` | output of `graphlume --json hotspots` |
| `--verdict FILE` | output of `graphlume --json pr-impact`; its verdict leads the comment, and it is an input on its own |
| `--compat FILE` | output of `graphlume --json compat`; a `BREAKING` or `RISKY` result turns a saved `APPROVE` verdict into `REVIEW` |
| `--overlap FILE` | output of `graphlume --json overlap`; adds an "Overlapping pull requests" section, one line per other pull request with at most three overlaps (and a count of the rest); nothing when nothing overlaps |
| `--arch FILE` | output of `graphlume --json arch` |
| `--blindspots FILE` | output of `graphlume --json blindspots` |
| `--max-rows N` | rows per table before the rest are counted (default 20) |
| `--out FILE` | output file, or `-` for stdout (default `-`) |

When `--impact` is given, the comment also carries a "How much of the blast
radius is proven" table: the share of `impact`'s reached symbols at each path
confidence (`exact (compiler-proven)`, `high`, `medium`; `low` only when
present), rounded to whole percent, with a one-line form in the summary row.
Symbols reached only through interface dispatch are a different claim and are
not counted; a confidence value that is not one of the four tiers is bucketed
as `unlabelled` and never echoed. When no symbol is `exact`, the comment says
that no part of the blast radius is compiler-proven and how to change that.
With no `--impact`, or an `impact` that reached nothing, the table is absent
and the summary row says "not run".

When `--verify` is given, a "Change checks" section states what
[`verify`](#verify) found, as raw factors with no score: broken callers with
a count per confidence of the call (`exact (compiler-proven)`, `high`,
`medium`), new database writes, new configuration key names, untested changed
symbols, policy violations and credential files, any other finding, and what
was not checked. Each finding row says FACT or LEAD, its confidence and its
evidence. A "Tests to run" block gives the commands from verify's
`test_plan`, each under a comment naming the signal and the weakest
confidence of its tests; a command over 2000 characters is left out and
counted, never cut. With `--hotspots`, the changed files that are among the
listed hotspots get a table of commits, size, symbols and inbound
relationships (the score is not shown: it is relative to one repository and
one window), and untested symbols show their file's commit count. The summary
row gives verify's disposition and its fact, lead and unknown counts. The
comment is rendered from the files alone: no index, network or model is
consulted.

The first line is the sticky marker `<!-- graphlume:pr-report -->`, which a
workflow searches for to edit its own comment instead of adding another. Text
that came from the repository (symbol names, paths, messages) is escaped, every
table is bounded with an "...and N more" line, the whole body is capped at
60000 characters with a truncation note, and a stale-index banner leads the
report when `impact` says the index does not describe the range.

```
$ graphlume --json blindspots > missed.json
$ graphlume report pr --blindspots missed.json
<!-- graphlume:pr-report -->
## GraphLume change-safety report

| Check | Result |
|---|---|
| Blast radius | not run |
| Change checks | not run |
| Architecture | not run |
| Blindspots | 38 (1 high) |

### Blindspots

| Severity | Kind | Target | Location |
|---|---|---|---|
| medium | unresolved\_call | request | src/main/java/com/pay/controller/CallbackController.java:23 |
| ... | ... | ... | ... |

_…and 18 more._
```

Neither subcommand sets a failing exit code for findings; gating stays with
`arch --fail-on` and `missed --fail-on`, so a workflow can publish first and
enforce afterwards. See the [CI guide](../USER_GUIDE.md#13-gate-pull-requests-in-ci).

### `pack`

**Answers:** one file holding the repository's source for a prompt. It bundles
files as XML, Markdown or JSON with a directory tree and token counts, and
redacts secrets unless told not to.

| Flag | Effect |
|---|---|
| `--format <f>` | `xml` (default), `markdown` or `json` |
| `--prefix <dir>` | only files under this path |
| `--max-file-kb N` | largest file to include, in KB (default 500) |
| `--tree` | include the directory tree (default true) |
| `--no-redact` | turn secret redaction off |
| `--out <file>` | write to a file instead of standard output |

### `export`

**Answers:** the committed symbol graph, in a format another tool reads.

| Flag | Effect |
|---|---|
| `--format F` | `csv`, `dot`, `graphml`, `json` or `svg` |
| `--out PATH` | write to a file instead of stdout; written beside its destination and renamed into place |
| `--min-confidence` | floor for exported facts (default `low`, which keeps everything) |
| `--include-secret-paths` | also export definitions in secret-bearing files (`.env`, credentials, keys, `secrets/`): their names only, never values. Left out by default |

```bash
graphlume export --format dot | dot -Tsvg -o graph.svg
graphlume export --format graphml --out graph.graphml     # Gephi, yEd, Cytoscape
graphlume export --format csv --out edges.csv             # spreadsheets, pandas
```

Every format carries edge direction, and every format that can hold a
confidence does. A format that cannot hold something says so — on stderr, so a
pipeline reading stdout is unaffected:

```
$ graphlume export --format csv | head -3
index_revision: 1  built at commit c91cf80
note: 675 symbol(s) share a fully-qualified name with another; their node ids carry a '@<path>' suffix …
note: csv export is lossy — edge list only: nodes with no edges are omitted, node kind is not carried, …
```

The CSV writer prefixes a cell starting with `=`, `+`, `-`, `@`, a tab or a
carriage return (or a full-width `=`, `+`, `-` or `@`) with a quote, so an
exported symbol name cannot become a spreadsheet formula.

### `system`

**Answers:** what crosses between repositories? Joins several members' indexes
into one read-only view and reports outbound HTTP calls answered by endpoints
declared elsewhere, and tables more than one member touches.

| Flag | Effect |
|---|---|
| `--member name=path/to/index.db` | a member, repeatable |
| `--members FILE` | the member list as YAML (`members: [{name, index}]`); paths resolve relative to the file |
| `--stale-after D` | age at which a member index is called out as old |
| `--max-edges`, `--max-shared-tables`, `--max-unjoined` | caps on each section |

Nothing is merged or migrated: each member keeps its own index, runs and
digest. Past two repositories, keep the list in a file — the estate is a
property of the team, not of an invocation, and retyping eight flags is how a
member silently goes missing. It is deliberately not `.graphlume.yml`, which is
per-repository configuration.

```yaml
members:
  - name: web
    index: ../web/.graphlume/index.db
  - name: orders
    index: ../orders/.graphlume/index.db
```

Confidence is weaker here than anywhere else in the tool, and the output says
so: matching `/users/{id}` against `/users/:id` is a guess no compiler proved,
so nothing this command produces is `exact`, and an edge's confidence is the
minimum over every leg of the path including the match. A call two members
could both answer is refused rather than assigned. The report always begins
with the members, including any whose index is absent or stale, and ends with
what it could not join. Exit status is 3 when a member could not be read, so
the report is a floor rather than a total.

A single member is refused: one repository is already answered by `api` and
`db`.

Agent tool: `estate`, on the `full` profile of a server started with
`graphlume serve --estate FILE` (see [`serve`](#serve)).

**Go module links.** When one member imports a Go module another member
defines, the report gains a `GO MODULE LINKS` section (`go_modules` in
`--json`). Each package-qualified call in the importer that its own index could
not bind — `lib.Do()`, `sub.X()` through `example.com/lib/sub`, `l2.Do()`
through an aliased import — is linked to the provider's exported package-level
declaration of that name, in the provider's package directory (subdirectories
and `_test.go` files excluded). The module paths come from the go.mod files the
members' indexes hold; an import belongs to the longest module path it is in,
so `example.com/library` is never a package of `example.com/lib`, and a nested
or `/v2` module is its own.

Method calls are followed too, when the source shows that the receiver's type
is one of the provider's types. The type is read from the indexed text of both
repositories (Go return types are not in the index: the type checker answers
them inside one repository, and no checker spans two), and it can come from
three places, each graded as the link's "type resolution" leg:

| Receiver | Example | Type resolution |
|---|---|---|
| a stated type | `func f(c *lib.Client) { c.Send() }`, `var c lib.Client`, `c := &lib.Client{}` | `high` |
| a provider variable or constant that declares its type | `lib.Typed.Send()` with `var Typed *Client = ...` | `medium` |
| a local assigned once from a provider function that declares one result | `c := lib.NewClient(); c.Send()` with `func NewClient() *Client` | `medium` |

The local is followed by the rules the single-repository resolver applies to a
value typed by what a call returns: one name, declared once in the function
with no stated type, from exactly one call `pkg.F(...)`. Several names from one
call (`c, err := lib.Open()`) give none of them a type, and any later
assignment withdraws it, except `c = c.With()` where `With` is declared to
return `c`'s own type. A provider variable with no stated type
(`var Default = &Client{}`) is not followed: reading the type of its
initialiser is the type checker's work.

The method is then found by Go's selector rule, read from the provider's
package: a method declared on the type, pointer or value receiver alike (`high`;
same-signature build variants `medium`, linked to each; differing variants
ambiguous). On an interface type the call links to the interface's method at
`medium`: it is the declaration the caller compiled against, and the one whose
change breaks it, but the implementation that runs is chosen at run time. A
method promoted through an embedded field links at `medium`, and only when
every embedded field at that depth or shallower is a type of the same package;
otherwise a field from another package could supply or shadow it, and the call
is counted. A link's confidence is the minimum over its legs: import binding,
module ownership, type resolution and method lookup.

Per importer and provider the section counts:

| Count | Meaning |
|---|---|
| function calls: linked | package-qualified calls linked to one declaration (`high`), or to each of several build-constrained variants with one signature, such as `do_linux.go` and `do_darwin.go` (`medium`) |
| function calls: ambiguous | calls matching several declarations whose signatures differ; not linked |
| function calls: unmatched | qualified calls naming no exported package-level declaration in that package |
| method calls: linked | method calls linked by the rules above |
| method calls: ambiguous | the method, the variable or the function has build variants that differ, or the method is promoted from two embedded types at one depth; not linked |
| method calls: not resolvable | not linked, by reason (`method_not_resolvable` in `--json`): `no_declared_type`, `type_in_other_package`, `no_such_declaration`, `no_such_method` (a field of function type included), `reassigned`, `several_values`, `field_access` (`lib.V.Field.M()`), `unreadable_embedding`, `unreadable_source`, and `untraced_value` |

`untraced_value` holds every call on a local or an expression the source does
not trace to a provider call — chains such as `lib.NewClient().Send()`
included — counted against every provider module the file imports. It is an
upper bound: most of those calls are on values of other packages' types. The
other reasons are listed call by call under "method calls not linked"
(`methods_not_resolved`), and links are listed in two groups, function calls
then method calls (`call_kind` in `--json`).

Version warnings sit under each pair and never stop a link: the importer
requires a release (`web requires example.com/lib v1.4.2; lib's index is at
commit abc1234 (go.mod has no version)`), a replace directive points somewhere
other than the provider's checkout, or no go.mod requires the module at all. A
pseudo-version naming the provider's indexed commit, and a local replace
pointing at the provider's checkout, raise no warning. A module path two
members both define is named and not linked. Limits of this version: Go only,
estate members only, never `exact` — no compiler checked the two repositories
together — and method calls only where the receiver's type is stated or comes
from one declaration: chains, fields of provider values, methods of a defined
type's underlying type, a local initialised from a method call
(`x := c.Make()`) or a generic function (`lib.New[T]()`), and a type that is
another package's are counted, not followed.

### `system index`

**Answers:** bring every member's index up to date in one command. Indexes and
then resolves each member named by `--members FILE` or `--member name=dir`, one
member at a time so peak memory stays that of one index run. A member names its
repository directory or that repository's `.graphlume/index.db`; any other
database path is refused, because the file indexed must be the file `system`
reads. A member with no index yet gets one.

```bash
graphlume system index --members ./estate.yml
graphlume system index --member auth=./services/auth --member payments=./services/payments
```

| Flag | Effect |
|---|---|
| `--continue-on-error` | carry on with the remaining members when one fails, and list the failures at the end |
| `--skip-resolve` | index only; skip the reference resolution pass |

`--json` prints one document: `members`, each with `name`, `root`,
`duration_ms`, `index` (the member's `index --json` answer) and `resolve` (its
`resolve --json` answer; `null` under `--skip-resolve`), and `failed`, one line
per member that failed. Progress goes to stderr. A failed member exits 1 after
the document.

### `system contracts`

**Answers:** does each client still call a route that exists, with the right
method? Compares the outbound HTTP calls indexed in every member with the
routes indexed in every member, and reports what does not line up.

```bash
graphlume system contracts --member web=../web/.graphlume/index.db \
                            --member orders=../orders/.graphlume/index.db
graphlume system contracts --members ./graphlume.system.yml
```

| Flag | Effect |
|---|---|
| `--member`, `--members`, `--stale-after` | the same flags as `system`, with the same meaning |
| `-n`, `--limit N` | most rows to list in each section (default 50); what was cut is counted |
| `--json` | the report as JSON, with the keys named below |

| Finding (`kind`) | Meaning | Strongest confidence |
|---|---|---|
| `method_mismatch` | the call's path matches a route, and no route with that path in any member accepts the call's method | `high` on a literal path, `medium` when a path variable absorbed a segment |
| `path_variable_mismatch` | a route starts where the call starts and the two differ in how many path segments follow | `medium` when the route needs a variable the call does not supply, `low` otherwise |
| `no_matching_route` | nothing any member declares matches the call: a broken call, or a call out of this system | `high` for a literal path, `low` for a run-time target |
| `base_path_unverified` | the call and a route agree only if a mount point, gateway prefix or client base URL is assumed | always `low` |

Every finding carries the file and line of the call and of each route it is
about; `no_matching_route` has no route side by definition. After the findings
come two weaker lists: `not_compared`, the calls the index holds too little of
to compare, and `uncalled_routes`, the routes no indexed call reaches. The
second is informational and always `low`: a mobile app, a cron job, a partner,
or a caller in a language whose calls are not extracted would not appear.

No finding is ever `exact` or above `high`. Only a compiler index can make
`exact`, and none spans two repositories.

What is compared is the method, the path and the number of path segments. Path
variables match across syntaxes (`{id}`, `:id`, `<int:id>`), and case, a
trailing slash, a query string and a fragment are ignored. Three things are not
guessed:

- **Hosts.** The host of an absolute URL is shown and never used, because no
  index records which member a hostname is.
- **Base URLs.** A target that begins with a run-time value, such as
  `` `${API_BASE}/orders` ``, keeps none of its path in the index. It is listed
  under `not_compared` with that reason.
- **Mount prefixes.** A service mounted under `/api`, or reached through a
  gateway prefix, declares its routes without it. A call that matches only if
  such a prefix is assumed is reported as `base_path_unverified`, naming the
  prefix that would have to be true.

Query, header and body parameters are in the index on neither side, so they
are not compared. Calls made from test files are counted and set aside: a test
calling a server it started is not a client of this system.

The report begins with the members. For each it lists the languages its
outbound calls were read in and the ones they were not. Calls are extracted
from Go (`net/http`, and gateway route tables), the JavaScript family (`fetch`,
`axios`, Node `http`), Python (`requests`, `httpx`, `aiohttp`, `urllib`),
Java and Kotlin (`RestTemplate`, `WebClient`, OpenFeign, Ktor,
`java.net.http`), C# (`HttpClient`, `WebClient`), Ruby (HTTParty, Faraday,
`Net::HTTP`), PHP (Guzzle, Laravel `Http`, curl) and Rust (`reqwest`,
`ureq`), plus gRPC stubs in Go, Python, Java and C#; a
member written in another language makes calls this report cannot see, and
says so. When the route
side is incomplete — a member whose index is missing, partial or older than
`--stale-after`, or a member holding a language routes are not extracted from
— every finding loses one confidence tier and the report names the member that
cost it.

Exit status is 0 when every member was read and 3 when one was not. Findings do
not change it: they are leads to check, not a gate.

### `system callers <member>:<symbol>`

**Answers:** who calls this symbol, in its own repository and in the others?
Lists the symbol's callers from its member's own graph and, through Go module
links, from every member that imports a Go module the member defines.

```bash
graphlume system callers lib:Do --members ./graphlume.system.yml
graphlume system callers lib:Do --path sub/ --members ./graphlume.system.yml
```

| Flag | Effect |
|---|---|
| `--member`, `--members` | the members, as for `system` |
| `--path SUBSTR` | choose among definitions sharing the name, as for `callers` |
| `-n`, `--limit N` | most callers to list (default 200); what was cut is counted |
| `--json` | `target`, `callers` (each with `member`, `caller`, `file`, `line`, `confidence`, `leg`), `warnings`, `caveats` |

Each row names the member, the caller, the file and line of the call, the
confidence and the leg: `local` for an edge the member's own index recorded
(with its source), `go-module` for a call stitched across a repository
boundary, which is `high` at most and never `exact`. When several definitions
share the name the first is answered and the rest are listed. A method is named
with its type, `lib:Client.Send`; its stitched callers are the method calls
linked by the rules under **Go module links** (`medium` unless the caller states
the receiver's type and the method is declared on it). The version warnings of
every pair a stitched row came through are printed under the rows.

### `system impact <member>:<symbol>`

**Answers:** what breaks, across repositories, if this symbol changes? Walks
inward from the symbol: its dependents inside its own member, the calls other
members make into it through a Go module import, and their dependents inside
their own repositories, up to `--depth` hops in all.

```bash
graphlume system impact lib:Do --members ./graphlume.system.yml
graphlume system impact lib:Do --depth 5 --json --members ./graphlume.system.yml
```

| Flag | Effect |
|---|---|
| `--member`, `--members` | the members, as for `system` |
| `--path SUBSTR` | choose among definitions sharing the name |
| `--depth N` | hops to walk, repository crossings included (default 3) |
| `-n`, `--limit N` | most dependents to list (default 500) |
| `--min-confidence C` | floor for every hop (default `medium`, as for `impact`) |
| `--json` | `target`, `members`, `dependents` (each with `member`, `symbol`, `file`, `line`, `depth`, `confidence`, `via`, `reaches`), `truncation_note`, `warnings`, `caveats` |

Every row carries its member, the evidence of the hop that reached it, its
depth, the edge kind it came through (`go-module` for a crossing) and the
weakest confidence on its path. A path that crosses a repository is `high` at
most; one that stays inside a member keeps that member's recorded grade. The
walk inside each member follows the same edge kinds as `impact`. When a bound
stops the walk the output says which, and the result is always a lower bound:
unresolved references, method calls whose receiver's type the source does not
show (chains, fields, reassigned locals, untyped declarations) and repositories
outside the estate are absent.

Both commands exit 3 when a member could not be read.

### `workspace sync`, `workspace links <service>`

**Answers:** which services depend on which? `sync` reads each member's
committed index read-only and records its HTTP routes, outbound calls and the
tables it reads or writes in a workspace database; `links` prints what one
service depends on (or, with `--upstream`, who depends on it).

```
graphlume workspace sync --members ./estate.yml
graphlume workspace links web
graphlume workspace links orders --upstream
```

| Flag | Effect |
|---|---|
| `--members FILE`, `--member name=path` | the members, as for [`system`](#system); one is enough. With neither, the services `workspace detect` finds under the project root |
| `--workspace-db PATH` | the database (default `<workspace root>/.graphlume/workspace.db`; the workspace root is the estate file's directory with `--members`, else the project root) |
| `--upstream` (`links`) | members that depend on the service, instead of what it depends on |
| `--key KEY` (`links`) | only links whose contract key on the service's side is `KEY` |
| `--limit N` (`links`) | most links printed (default 50) |

`graphlume workspace list` prints every project registered on this machine
(the registry `init` writes to); it takes no flags beyond the global ones. Each
row shows:

- `MODE`: the project's mode.
- `STATUS`: `indexed`, `not indexed`, or `missing` when the project folder no
  longer exists on disk.
- `SIZE`: the size of the project's `.graphlume` directory (`-` when the
  folder is missing).
- `LAST INDEXED`: the date of the last index run (`-` if never).
- `RUNNING`: GraphLume commands currently running in that project, comma
  separated, or `-` for none. `serve` and `ui` show as `serving`, `watch` shows
  as `watched`, and any other command (for example `enrich`) shows under its
  own name.
- `ROOT PATH`: the project root.

`graphlume workspace prune` drops every registry entry whose project folder no
longer exists (the `missing` rows above); a folder that cannot be read for
another reason is kept, and nothing in a project folder is deleted. A folder on
a drive that is not mounted looks missing too, so prune lists what it would drop
and asks first; without a terminal it refuses (exit 2) unless `--yes` is given.
An entry whose parent folder is missing as well is marked as a possible
unmounted drive. Prune also removes the temporary directories a killed GraphLume
run left behind: each names its owner process, and one is removed only when that
process is gone and the directory is over an hour old (`init`, `index` and
`watch` do the same as they start). It also bounds the JVM home that
containerised Java builds keep their Maven, Gradle and coursier caches in: an
artifact unused for 60 days is removed, then the least recently used until the
caches fit `accuracy.indexers.jvm_cache_max` (default `5g`). `--dry-run` lists
the registry entries that would be dropped and changes nothing; it skips the
temporary-directory sweep and the JVM cache prune, so it reports neither
(`temp_removed` is empty and `jvm_cache_removed` is 0). `--json` reports `dry_run`,
`pruned`, `temp_removed` and `jvm_cache_removed`.

`graphlume workspace detect` says what shape the project root has: one
repository, an explicit `.graphlume/workspace.yaml`, a directory of
independent repositories, or a monorepo of services.

```
$ graphlume workspace list
Registered Projects (2):

  ID   MODE         STATUS   SIZE     LAST INDEXED  RUNNING          ROOT PATH
  fx   single_repo  indexed  12.4 MiB 2026-11-21    serving,watched  /home/me/src/fx
  old  single_repo  missing  -        2026-11-20    -                /home/me/src/old
```

Every contract is a heuristic (confidence `medium`, never `exact`). A link is
marked stale when either member was re-indexed since its last sync, and the
output says to re-run `workspace sync`. A member outside the workspace root, or
without a committed run, is reported as failed without stopping the others;
`sync` then exits 1. `--json` emits the structured result of either command.

### `licenses`

**Answers:** regenerate `THIRD_PARTY.md` from the module graph, or verify it; with `--json`, the licence of every declared dependency.

Without `--json` (plain, `--check` and `--gate`) the command builds and checks
GraphLume's own `THIRD_PARTY.md` and runs only in the GraphLume source tree;
in any other project it is refused with a message naming `licenses --json`,
which works for every project.

| Flag | Effect |
|---|---|
| `--check` | verify the committed file lists the current module graph; non-zero exit if not — the form CI runs. The licence column is not compared, because it depends on what this machine's module cache holds |
| `--fail-on drift\|none` | implies `--check`; `drift` exits non-zero when the committed file is out of date, `none` reports it and exits 0 |
| `--gate` | fail on an unknown licence or one outside the allowlist; implies `--check`. Run `go mod download` first, so the module cache holds the licence files |
| `--gate --policy FILE` | in any project: check every declared dependency against a policy file, conventionally `.graphlume/licenses.yml`. Fails when a licence is denied or needs review; an unknown licence always needs review |
| `--notice` | write `THIRD_PARTY_NOTICES.md`: the project's declared dependencies, the licence found for each and where it was read |
| `--binary FILE` | with `--gate`, also check this built binary's linked modules against the file (repeatable) |
| `--json` | write nothing and run no toolchain: print each dependency the index declares with `license` (SPDX expression or `unknown`), `source` (`declared-metadata`, `license-file` or `unknown`), `path` of the evidence, `confidence` (exact, high, medium, low), `category` and, when unknown, `reason`; plus `summary` counts by category, source and confidence |

```
$ graphlume licenses --check
THIRD_PARTY.md is current (147 modules)
```

The policy file lists SPDX ids and the exceptions that accept one package. An exception without a `reason`, an unknown key and an id GraphLume cannot read are errors, so a typo never becomes an empty policy. `deny` wins over `review`, and `review` over `allow`. When `allow` is not empty, any other id is denied. For an `OR` expression the project may pick the branch it can accept; for `AND` it must accept both. An exception may name an `ecosystem` (`go`, `npm`, `pypi`, `cargo`, ...) and a `version`. One without an `ecosystem` covers the package only while a single ecosystem among the dependencies has that name: when an npm `foo` and a PyPI `foo` are both declared, it covers neither, and the finding says to add the ecosystem.

```yaml
allow: [MIT, Apache-2.0, BSD-3-Clause]
deny: [AGPL-3.0-only]
review: [MPL-2.0]
exceptions:
  - package: example.com/internal-fork
    ecosystem: go
    reason: owner confirmed the terms
```

`THIRD_PARTY.md` gains a Licence column, read from the local Go module cache.

Licences are read only from files already on this machine; nothing is downloaded and no package manager is run. In order of trust: the dependency's own metadata (an installed `node_modules/<pkg>/package.json`, a `package-lock.json` licence field, a repository virtualenv's `*.dist-info/METADATA`, a crate's `Cargo.toml` in `$CARGO_HOME/registry/src`, a POM in `~/.m2/repository` or the Gradle cache), then licence files (`LICENSE*`, `COPYING*`) in the Go module cache, `vendor/` and `node_modules`, identified by a built-in classifier that prefers an `SPDX-License-Identifier` line and otherwise matches canonical texts and fingerprints of the common licences. A licence not found is `unknown` with the reason; it is never guessed from a package name. The same JSON is the [`licenses`](../reference/mcp-tools.md#licenses) tool's result.

## Commands added with the full tool profile

Each prints a table for a person. The same answer as an agent sees it is
`graphlume tool call <tool>`; see [protocols](../guides/protocols.md).

### `dead-code`

Lists definitions nothing in the index calls, graded `likely` or `possible`.

```bash
graphlume dead-code
graphlume dead-code --path internal/billing/ --all
graphlume dead-code --include-test-only
```

| Flag | Meaning |
|---|---|
| `--path PREFIX` | Only files under this prefix |
| `--all` | Also list candidates graded `possible` |
| `--include-exported` | Also list exported definitions (implies `--all`) |
| `--include-test-only` | Also list, in a separate section, definitions whose every caller is in a test file |
| `-n`, `--limit N` | Most candidates to list (default 50) |

A row is `likely` only when it is known to be unexported, its file parsed
cleanly, no unbound reference is spelled like it, and its name appears nowhere
in the code outside its own definition. Never delete on this evidence alone.
Agent tool: `deadcode`.

The index knows whether a definition is exported for Go only. In every other
language a candidate is graded `possible` at best, with the reason "export
status unknown", and nothing is left out for being exported. A language with
definitions and no reference in the index is not judged at all: every
definition in it would look unused.

A function a framework calls is never `likely`. The handler a route was bound
to has the route pointing at it, so it is not listed at all. A definition
spelled like a handler some route names and could not bind (`route handler`),
and a definition that consumes an event topic (`event consumer`), are graded
`possible` with that reason, and the count of them is printed.

`--include-test-only` adds a second list under its own heading, `REACHED ONLY
FROM TESTS`: definitions that do have callers, every one of them in a test
file. It does not change the first list or its counts.

| What | How it is reported |
|---|---|
| Certainty | Always `possible`, reason `only reached from tests`. Never `likely`: code only its tests keep alive may be finished work that lost its last caller or a helper written for the tests, and an index cannot tell which |
| Order | Rows confirmed against the source text first, largest first; then rows whose name also appears in code that is not a test, marked `name appears elsewhere` (a production use the graph has no edge for, such as a function passed as a value, or an unrelated identifier spelled the same) |
| `TEST REFS` | How many references point at the definition, all from test files |
| Left out | Exported definitions unless `--include-exported`, definitions named like an entry point, languages the index does not bind references for, and route handlers and event consumers |

Its limits are printed with it. Callers are direct callers only, so a helper
called by a test-only function is not listed. A use the index could not bind is
not counted. Tests written in the same file as the code they test, as in Rust,
are not seen as tests. It is a second pass over the index, bounded by its own
scan budget, and says so if it stops short.

### `deprecated`

Lists the definitions their authors marked deprecated, with the callers the
index still holds for each, counted by confidence tier.

```bash
graphlume deprecated
graphlume deprecated --path internal/billing/ --min-confidence high
```

| Flag | Meaning |
|---|---|
| `--path PREFIX` | Only definitions in files under this prefix |
| `--min-confidence TIER` | Weakest caller to count: `exact`, `high`, `medium` or `low` (default: all) |
| `-n`, `--limit N` | Most deprecated definitions to list (default 50) |

The marker is the language's own: a Go `Deprecated:` paragraph, `@Deprecated`,
JSDoc or TSDoc `@deprecated`, C# `[Obsolete]`, Rust `#[deprecated]` and Python
`warnings.deprecated`. A use the index cannot bind is not counted, so no caller
listed does not mean none exists. The policy rule `no_new_deprecated_callers`
fails a change that adds a call to one. Agent tool: `deprecated`.

### `hotspots`

Ranks files by commits times size over recent history, with the files usually
committed alongside each.

```bash
graphlume hotspots
graphlume hotspots --path internal/ --commits 1000
```

| Flag | Meaning |
|---|---|
| `--path PREFIX` | Only files under this prefix |
| `--commits N` | How many recent commits to read (default 500) |
| `--include-tests` | Also rank test files |
| `--all-files` | Also rank files with no definitions (assets, generated text) |
| `-n`, `--limit N` | Most files to list (default 20) |

Needs a git repository. Agent tool: `hotspots`.

On a shallow clone (`git clone --depth N`, which is what most CI checkouts are)
the ranking is drawn from the commits the clone holds and says so: "Shallow
clone: N commit(s) available". The oldest of those commits counts as read but
contributes no files, because its parent was never fetched and what it changed
cannot be computed. "The repository's whole history fits inside the window" is
printed only for a full clone. `bus-factor` and `owners` state the same thing in
the same words, and `impact --base` with a revision older than the clone depth
fails with the reason and the fix (`git fetch --unshallow`).

### `bus-factor`

Lists the directories whose recent commits come from the fewest people, most
concentrated first.

```bash
graphlume bus-factor
graphlume bus-factor --path internal/ --months 6
graphlume bus-factor --depth 1
graphlume bus-factor --files --path internal/billing/
```

| Flag | Meaning |
|---|---|
| `--path PREFIX` | Only files under this prefix |
| `--commits N` | How many recent commits to read (default 5000) |
| `--min-commits N` | Fewest commits a directory needs to be measured (default 5) |
| `--depth N` | Group by the first N path segments instead of each file's own directory |
| `--files` | Measure each file instead of each directory |
| `-n`, `--limit N` | Most directories to list (default 20) |

```
$ graphlume bus-factor
Knowledge distribution from 38 commit(s) in the last 12 month(s) (2025-06-16 to 2025-07-23) by 6 author name(s).
4 directory(ies) measured, 3 with a bus factor of 1. Most concentrated first.

BUS FACTOR  DIRECTORY  COMMITS  PEOPLE  TOP CONTRIBUTOR  SHARE  THEIR LAST CHANGE  IDLE
1           auth       6        2       kit              83%    2025-07-15         8d
1           billing    11       2       Robin Vega       82%    2025-06-24         29d
1           search     6        2       ash              50%    2025-07-10         13d
2           api        8        3       Ash Berg         38%    2025-07-02         21d
```

| Column | Meaning |
|---|---|
| `BUS FACTOR` | The smallest number of people whose commits make up at least half of the commits that touched the directory |
| `PEOPLE` | Distinct author names among those commits |
| `SHARE` | The part of those commits made by the largest contributor |
| `IDLE` | Days between that person's last change there and the newest commit read. Measured against the history, not today |

The order is the lowest bus factor, then the largest share, then the most
commits. A commit counts once for each directory it touches. Below the table
the command gives the same figure for every commit read taken together, then
what it could not see, then what the figure cannot establish.

What to keep in mind when reading it:

- It counts who changed the code in the commits read, not who understands it.
  Review, pairing and co-authors named only in a commit message are not counted.
- People are the author names git recorded, exactly as spelled. Names are never
  merged, so one person under two spellings counts as two and a bus factor can
  read higher than it is. When two names committed from one address the output
  says which names, and still leaves them apart. Email addresses are never
  printed; a name that was itself recorded as an address is cut at the at sign.
- The output says how many commits were read and the dates they span: the
  last `--months` months, or the newest `--commits` commits when that budget
  runs out first, which the output also says. A shallow
  clone and a squash-merge workflow both distort the figures: the first has no
  history before its depth, the second records a whole branch as one commit
  under one name. On a shallow clone the command reads the commits the clone
  holds, says "Shallow clone: N commit(s) available", and never describes them
  as every commit reachable from HEAD.
- Directories with fewer than `--min-commits` commits are not measured and are
  counted in the output. They are unmeasured, not low risk. So are directories
  the index does not hold: never indexed, or deleted or renamed since. Renames
  are not followed.

A directory that is not a git repository gets an explanation, not an error.
Agent tool: `busfactor`.

### `wiki`

**Answers:** what is in each group of files? Writes `docs/wiki` (or `--out`):
an `index.md` and one page for each community that `communities` finds, with
its entry points (`main` and route handlers), key symbols (exported
definitions), routes, tables touched and files. Every line comes from the
index: no model is called and nothing is fetched, and the same index writes the
same bytes. A page describes how the indexed code refers to itself today; it is
not a design document.

| Flag | Effect |
|---|---|
| `--out <dir>` | directory the pages are written to (default `docs/wiki`) |
| `--limit N` | maximum communities to write a page for, largest first |

### `communities`

Groups files into communities: sets of files whose calls and references run
between each other more than they run outwards.

```bash
graphlume communities
graphlume communities --path internal/ --limit 10
graphlume communities --members 20 --min-confidence high
```

| Flag | Meaning |
|---|---|
| `--algorithm A` | Partition method: `leiden` (default) or `label_propagation` |
| `--path PREFIX` | Only group files under this prefix; relationships leaving it are counted, not followed |
| `-n`, `--limit N` | Most communities to list, largest first (default 20) |
| `--members N` | Most files to list for each community (default 8; 0 lists none) |
| `--min-confidence TIER` | Weakest relationship that links two files: `exact`, `high`, `medium` or `low` (default `medium`) |

Each community from `graphlume communities --members 3` has this shape
(`<dir>`, `<file>` and the numbers stand for your own):

```text
3. <dir>  (<N> files)
   NAMED FOR  the directory every member is under
   ID         <first member in path order>
   MOSTLY IN  <dir> (<N>)
   INSIDE     <N> relationship(s) between members
   CROSSING   <N> relationship(s) with a file outside
   MEMBERS, most referenced by the others first
     <file>  <count>
     ... and <N> more; raise --members to list them
```

A community is named for the directory all its members share, or for its
most-referenced file when they share none; `NAMED FOR` says which. `ID` is its
first member in path order: a real file, and the same on every run over the same
index. The number beside a member is how many relationships from the other
members end in it.

A community describes how the indexed code refers to itself. It is not a
declared architecture, and it is computed only from relationships the index
bound: a reference it could not bind is a missing link, so files that work
together can be listed apart or in no community. Every answer prints how many
references are unbound, how many low-confidence relationships were left out, and
how many files are in no community. A graph of more than 250,000 file-to-file
links is not partitioned; narrow it with `--path`. Agent tool:
`communities`.

### `path <from> <to>`

Shows the shortest routes from one symbol to another, each hop with its file,
line and confidence. When a longer route is stronger on every hop than any
shortest one (a chain the compiler proved behind a one-hop name match), the
shortest of those stronger routes are shown instead, and the answer says how
many shorter, weaker routes exist, how long they are and at what confidence
(`shorter_weaker` in `--json`); `--max-depth` set to that length lists them.

```bash
graphlume path handleCallback saveTransaction --max-depth 8
```

Flags: `--from-path`, `--to-path` (disambiguate by file), `--max-depth` (default
6), `--max-paths` (default 3), `--diagram mermaid|dot|html` (print the routes as a
Mermaid flowchart, Graphviz DOT or a standalone HTML page, with weaker edges
dashed; `explore` takes the same flag). The HTML page is laid out in layers and
drawn as inline SVG: no script, no network, so it opens in any browser and
attaches to a ticket. "No route found" is not proof of independence.
Agent tool: `trace`.

### `tour`

An order to read the code in: the HTTP routes with a bound handler and the `main`
functions, each followed by the calls it makes, breadth first.

```bash
graphlume tour
graphlume tour --depth 3 --limit 5 --json
```

Flags: `--limit` (entry points shown, default 8), `--depth` (calls deep, default
2), `--width` (callees followed per symbol, default 5), `--min-confidence`
(default `high`). Entry points that reach the most come first, then by path, so
the order is the same every run. It is built from the graph alone: no model, and
every line is a relationship the index holds at the confidence asked for.

### `lesson add` and `lesson report`

A local memory of what tasks taught about the index. After a task, record the
code the context did not give you and the code that helped; the report shows
what is missed again and again.

```bash
graphlume lesson add --task "add idempotency to callbacks" --missed RetryPolicy --missed ledger_entries --used Service
graphlume lesson report
```

`lesson add` takes `--task` (required), `--missed` and `--used` (repeatable) and
`--note`. `lesson report` takes `--top` (names per ranking, default 10) and
`--json`. Lessons are appended to `.graphlume/lessons.jsonl`: they survive
`index --full`, stay on this machine (the directory is git-ignored) and are plain
lines you can edit. A name is counted once per lesson, and a line that is not
valid JSON is skipped, not fatal.

### `mentions [name]`

Where prose and code meet: which Markdown documents name a symbol, or which
symbols a document names.

```bash
graphlume mentions TransactionService          # documents that name it, with the section
graphlume mentions --doc docs/adr/0007.md      # symbols that document names in backticks
```

Flags: `--doc <file>` (list the symbols a document names instead), `-n`/`--limit`
(default 30). A name in backticks or a code block is a deliberate reference and is
listed first. A bare word counts only if it is written like an identifier
(camelCase, PascalCase or snake_case) and is at least four letters. For `--doc`,
a name must be an identifier or used as a call (`name(`), and the output says
whether it has one definition (a clean link) or several (ambiguous).

These are **mentions** read from the text when you ask, not proven relationships:
nothing is stored, so they cannot go stale or differ between a full and an
incremental index, and a name that happens to match an unrelated definition is
still listed.

### `pattern <snippet>`

Finds code by its shape: a snippet with placeholders, compiled to a template over
the language's parse tree and matched against the indexed files of that language.

```bash
graphlume pattern --lang go 'os.Remove($P);'              # calls whose result is ignored
graphlume pattern --lang go 'log($$$ARGS)'               # every call to log, any arguments
graphlume pattern --lang go 'if err != nil { $$$ }'      # every such guard, empty ones too
graphlume pattern --lang go 'log($$$A)' --rewrite 'logf(ctx, $$$A)'   # a plan, nothing written
```

`$NAME` matches one node and `$$$NAME` a run of nodes (zero or more); `$_` and
`$$$` match without capturing. A name used twice must match the same text. A call
snippet ending in `;` matches only where the call stands as a statement of its
own, so its result is ignored; without the `;` it matches wherever it appears.
Languages: Go, Python, JavaScript, TypeScript and TSX.

Flags: `--lang` (required), `--within <prefix>`, `-n`/`--limit` (matches, default
200), `--rewrite <template>`, `--json`. The search is bounded: 5,000 files,
the match limit, 1 MiB per file, 2 seconds and two million node visits per file,
30 seconds in all. A search that hit a bound says so and names it, because there
may be matches it did not find.

`--rewrite` prints each file's planned change and writes nothing. A file whose
rewritten content would not parse is refused. To apply a plan, use the MCP
`pattern` action with the same arguments and `content` set to the template: it
answers with a `plan_token` (when editing is on and no file was refused or left
unsearched), and calling it again with that token writes exactly the plan, after
checking every file is unchanged and still parses.

### `implementations <name>`

Shows what implements or extends a type, directly or through other types, and
what it implements or extends. Direct subtypes come first; a deeper one shows its
depth and the type it names. Flags: `--path`, `--limit`, `--min-confidence`,
`--direct-only`, `--path` and `--line` (to choose between types of one name).
Only declared relationships are visible without a compiler
index. The first line is the one the agent tool `implementations` leads
with, including how many subtypes the index saw and could not list. A table row
is always a type: an anonymous class or a class declared inside a function is
counted on the first line and is not a row.

### `tests <symbol>`

Lists the tests that reach a symbol and how each was found. Flags:
`--min-confidence`, `--path`, `--gaps`, `--select`, `--base`, `--evidence`,
`--limit`, `--offset`. The default lists 50 tests and states the real total;
`--offset` reads the next page. `--json --limit 0` returns every row.
Agent tool: `tests`.

`tests --select --base <ref>` takes no symbol. It picks the tests a CI run
should execute for the commits since the merge base with `<ref>`, and says why
for each (`always`, `test changed`, `covers a changed file`, `uncertain`). The
rules in `.graphlume-select.yml` (`always:` globs of test files, `skip_changes:`
globs of changed files that select nothing) are read from the merge base, never
from the working tree, so a pull request cannot weaken them. `--evidence <file>`
is a JSON coverage map (`commit`, `sha256`, `tests`: test id `file::name` to the
files it covered); it is used only when `commit` is the merge base and `sha256`
(over the commit and the map) matches, and is otherwise rejected with the reason.
A test the evidence does not cover is uncertain and is always selected; with no
usable evidence every test is. The GitHub Action exposes this as
`select-tests-base` and `select-tests-evidence`.

The `SIGNAL` column, strongest first:

- `graph`: the test reaches the symbol through recorded call edges.
- `interface_dispatch`: the test calls a method the symbol implements or
  overrides (an interface or base-class method), so it runs the symbol when it
  holds this implementation. It is at most `medium` when the method has
  another implementation the test may hold instead.
- `naming_convention`: the test's name follows the symbol's.
- `co_location`: the test sits in the sibling test file.

A `Run:` block follows the table: the smallest commands that run the tests
listed. Go runs per package from the module that holds it
(`go test -race ./pkg -run '^(A|B)$'`, with `-bench` for benchmarks); pytest
takes `-k`; Jest or Vitest, whichever the nearest `package.json` names, run by
file, because the index names a JavaScript test by its function or file, not
by its title; Maven takes `-Dtest=Class#m1+m2` and Gradle `--tests Class.m`
(through `./gradlew` when the wrapper sits beside the build file). Tests found
by different signals never share a command, so each command is labelled with
the signal its tests share and the weakest of their confidences. A test no
command can be written for is named with the reason. `--json` carries the
commands under `plan`.

`--gaps` asks the other half of the question: which of the symbols a change to
this one reaches has no test found, as a queue to write tests from. It is
ordered by compiler-proven (`exact`) callers, most first; then by trace spans,
only when trace data is loaded (the CLI loads none, and says so); then by the
file's commits over the last 500, only when the history can be read; then by
file and line. A symbol not examined within the budget is counted, never
queued, and "no test found" is not "untested": the caveat is printed with it.

### `docs-check`

Reads the Markdown files in the index (READMEs, docs, ADRs, the files that
instruct agents) and reports each backticked reference that matches nothing:
a code-shaped name (`getUser`, `UserStore`, `get_user`, `pkg.Name`) with no
definition, and a repository path that is neither a file nor a directory. Each
finding carries `file:line` and, for a name, the closest name the index has
now. Flags: `--fail-on any|symbol|path` (exit 1 when a finding of that kind
exists). Plain words, commands, URLs, globs, placeholders and fenced blocks are
prose and are not judged. A name that is a config key or a column can be
reported, because the check compares with definitions. It never edits a
document. `--json` carries `findings`.

### `coverage import <file>`

```
graphlume coverage import coverage.out
graphlume coverage import lcov.info --dry-run
```

Reads a coverage report (Go coverprofile, LCOV, Cobertura XML or JaCoCo XML,
detected from the content) and stores, for each function, method and class in
the index, how many of its instrumented lines ran, how many it has, and the
highest hit count. It prints how many symbols received coverage and how many
instrumented files matched no indexed file (a Go profile names files by import
path and LCOV by absolute path; both are matched to the indexed path by their
longest shared tail, and a short name that fits two files is left unmatched).

It never runs tests: produce the report with your own test command first. One
profile is kept per index; importing another replaces it, and it goes away with
the index run it described. The import records the commit `HEAD` named at that
moment and each matched file's content hash.

A file that changes after the import (an edit, a re-index) is **stale**: its
numbers describe other code, so they are not used and the answer says so.
Importing again fixes it. `--dry-run` parses and prints the summary without
touching the index, which is what the command did before it stored anything.

A file that holds no coverage report is refused, and the coverage already
stored is kept: an empty file, and one whose content is none of the four
formats. A Go profile must start with its `mode:` line (`mode: set`,
`mode: count` or `mode: atomic`), as `go test -coverprofile` writes it; LCOV
needs its `SF:` or `TN:` records.

What uses it, and only these two:

- `impact` adds the target's covered share (`updateStatus: 12 of 14
  instrumented lines covered in the coverage imported at 087b9cb on
  2026-11-17`) and how many of the impacted callers have no covered lines,
  naming up to five. Nothing is added when no profile is stored.
- `tests` adds a note when the target has no covered line in a current
  profile: no test executed it in that run, whatever the graph found.

A coverage report holds the hit count per line for the whole run and never
which test produced it, so nothing is ranked or attributed to a test. A symbol
whose file is absent from the profile is "not known", not "zero": a package no
test was run for looks the same.

### `query [sql]`

Runs one read-only SELECT against the index.

```bash
graphlume query --schema
graphlume query "SELECT kind, COUNT(*) AS n FROM symbols WHERE index_run_id = :run GROUP BY kind"
```

`:run` is the committed run's id. Flags: `-n`, `--limit` (default 100, at most
5,000), `--schema`. Only a single SELECT or WITH statement is accepted and the
index is opened read-only. The tables are storage, not a stable interface.
Edges store their kind, source and evidence file as ids; read them by name
through the view `edges_v`, which `--schema` lists with the tables:

```bash
graphlume query "SELECT kind, COUNT(*) AS n FROM edges_v WHERE index_run_id = :run GROUP BY kind"
```

### `tool list`, `tool describe`, `tool call`

Runs any agent tool from the shell by its MCP name and arguments.

```bash
graphlume tool list --profile standard
graphlume tool describe trace
graphlume tool call callers name=ParseConfig min_confidence=high
```

`call` exits 1 when the tool reports a failure and 0 otherwise. A name shared
by several definitions is not a failure: the answer lists them with the `path`
and `line` that select each, and the exit status is 0. Flags: `--profile`
(default `full`), `--args JSON`, `--args-file FILE`, `--audit-log FILE`. Full
description: [protocols](../guides/protocols.md#command-line). What the first line
of an answer means: [reading an answer](../reference/mcp-tools.md#reading-an-answer).

### `stats`

**Answers:** what the agent tools were used for, from an [audit
log](../guides/protocols.md#audit-log): calls, answer sizes, time and failures per
tool, per transport and per day, and the slowest calls.

```bash
graphlume stats .graphlume/audit.jsonl
graphlume stats --since 2026-11-01 --slowest 20
tail -n 500 audit.jsonl | graphlume stats -
```

| Flag | Effect |
|---|---|
| `--since WHEN` | count only calls at or after this date, RFC 3339 time, or duration back from now (`24h`, `90m`, `7d`) |
| `--until WHEN` | count only calls before this date, RFC 3339 time or duration back from now |
| `--session ID` | count only one session's calls; the others are reported as left out, never as outside the date range |
| `--export csv\|json` | write the per-tool table as CSV (`encoding/csv`), or the summary as JSON; any other value is refused |
| `--slowest N` | how many of the slowest calls to list (default 10, at most 100) |
| `--purge-args` | rewrite the log without the call arguments that versions before 1.1.0 recorded; every other field is kept. Stop servers writing to the log first |
| `--card` | print a short [usage card](#the-usage-card) sized for a screenshot, with the network requests GraphLume itself sent; `--json` prints it as JSON |
| `--days N` | with `--card`, count only the last N days of calls and requests (the same as `--since Nd`) |
| `--svg FILE` | with `--card`, also write the card as one self-contained SVG (`-` writes only the SVG, to stdout) |

With no file it reads the one named by `GRAPHLUME_AUDIT_LOG`; `-` reads
standard input. It needs no index. Each table also gives P50, P95 and P99
latency as the upper bound of a histogram bucket (5 ms to 60 s); a percentile
above 60 s prints as `>60s` (`60001` in `--json`). The summary counts sessions,
repeated-call loops (the same call three times in five minutes, remembered for
the 256 most recently seen calls), failure streaks (three failed or empty
answers in a row within one session) and answers of 8,000 estimated tokens or
more. When a log holds events from before 1.1.0,
which recorded each call's arguments as sent, the summary says so and names
`--purge-args`.

```
$ graphlume stats audit.jsonl --slowest 3
Audit log: audit.jsonl
14 call(s) from 2026-11-12T09:35:35Z to 2026-11-12T09:39:18Z, 3 failed (21.4%).
Answers: 64,283 bytes of text, an estimated 16,076 tokens. Time answering: 955 ms.

BY TOOL
TOOL                  CALLS  FAILED  FAIL RATE  ANSWER BYTES  EST. TOKENS  TOTAL MS  SLOWEST MS
callers          6      2       33.3%      11,940        2,986        184       99
context      2      0       0.0%       45,434        11,360       627       519
search           2      0       0.0%       999           251          35        34
overview  1      0       0.0%       958           240          12        12
stats     1      0       0.0%       2,318         580          10        10
hotspots         1      0       0.0%       2,634         659          87        87
no_such_tool          1      1       100.0%     0             0            0         0

BY TRANSPORT
TRANSPORT  CALLS  FAILED  FAIL RATE  ANSWER BYTES  EST. TOKENS  TOTAL MS  SLOWEST MS
mcp        8      2       25.0%      34,921        8,733        144       108
cli        6      1       16.7%      29,362        7,343        811       519

BY DAY (UTC)
DAY         CALLS  FAILED  FAIL RATE  ANSWER BYTES  EST. TOKENS  TOTAL MS  SLOWEST MS
2026-11-12  14     3       21.4%      64,283        16,076       955       519

SLOWEST CALLS
TIME (UTC)            TOOL              TRANSPORT  MS   ANSWER BYTES  OUTCOME
2026-11-12T09:39:17Z  context  cli        519  22,457        ok
2026-11-12T09:35:35Z  context  mcp        108  22,977        ok
2026-11-12T09:39:16Z  callers      cli        99   1,824         ok

FILES THE ANSWERS NAMED
TRANSPORT  FILES  BYTES WHEN INDEXED  EST. TOKENS  A FILE IS COUNTED
mcp        16     283,106             70,777       once per session
cli        49     909,193             227,299      once per call: each 'tool call' is its own session
This is the size of the indexed files the answers pointed at: an upper bound on what
reading those files whole would have cost. It is not a saving. An agent with search
would not necessarily have read them, and could have read parts.

Token figures are estimates: bytes / 4, rounded up; no tokenizer is run and the true
count depends on the model. Times are the whole milliseconds the log records, so a call
faster than 1 ms counts as 0. This is usage; no saving is reported because none has been
measured.
```

How to read it:

- **It reports usage, not a saving.** No "tokens saved" figure is printed,
  because there is no measurement that supports one; see
  [benchmarking](../BENCHMARKING.md#5-agent-benchmark).
- **EST. TOKENS is an estimate**: each answer's bytes divided by four, rounded
  up. No tokenizer is run, and the true count depends on the model.
- **FAILED** counts answers the tool flagged as failures and calls that never
  reached a tool, such as an unknown tool name.
- **Times are whole milliseconds**, as the log records them, so a call faster
  than 1 ms counts as 0.
- **FILES THE ANSWERS NAMED** is the size of the indexed files the answers
  pointed at, and is printed only when the log carries it. It is an upper
  bound on reading those files whole, not a saving. It has one row per
  transport because the counting differs: an MCP session counts a file once
  however many answers name it, while each `graphlume tool call` is a session
  of its own and counts it again.
- **Only numbers, tool names and transports are printed.** The arguments in
  the log say what someone was working on, and are never read into the summary.
- A line that is not an audit event is skipped and counted, not fatal.

`--json` prints the same totals as `{file, calls, failures, failure_rate, tools,
transports, days, slowest, cited_files, ...}` with `token_basis: "estimated"`.
`cited_files` carries a `meaning` string that says what the figure is, so the
number does not travel without its label.
Agent tool: `stats`, which gives the same accounting for one live
session; see [MCP tools](../reference/mcp-tools.md#stats).

#### The usage card

```bash
graphlume stats --card --svg card.svg .graphlume/audit.jsonl
graphlume stats --card --days 14 .graphlume/audit.jsonl
```

```
GraphLume usage card: audit.jsonl
Window: the whole log (calls from 2026-11-12T09:00:00Z to 2026-11-12T09:10:00Z)
----------------------------------------------------------------
Tool calls            5 in 2 session(s)
Failed                1 (20.0%)
Answer bytes          7,700
Est. answer tokens    1,925 (an estimate: bytes / 4, rounded up)
Loops caught          1 (the same call 3 times in 5 minutes)
Failure streaks       0 (3 failed or empty answers in a row)
Files answers named   6, 90,000 bytes when indexed (an upper bound)
Network requests      0 made by GraphLume itself
----------------------------------------------------------------
CALLS PER TOOL    CALLS   FAILED
callers               3        0
context               1        0
search                1        1
----------------------------------------------------------------
Usage GraphLume observed. No saving is claimed: no measurement
supports one. Token figures are estimates. Files named is the
size of the indexed files the answers pointed at, an upper bound
on reading them whole; each 'graphlume tool call' counts them
again. Network requests are counted where GraphLume sends them
(~/.graphlume/network.jsonl); gh and the package managers it
runs count once per run, and nothing here describes what the
agent sends.
```

Every figure is one GraphLume observed. The card prints no saving of any
kind, and nothing about what the agent sends to its model, which GraphLume
cannot see. It names the log by its file name only, so a screenshot carries no
local path, and one log and one ledger always give the same text, JSON and SVG
bytes. The SVG has no fonts, images, links or scripts.

**Network requests** is read from `~/.graphlume/network.jsonl`. GraphLume's
one download path (indexer provisioning and the opt-in semantic model) writes
a line there before each HTTP request it sends, a redirect and a retry each
counting once, and a request to the network it cannot record is not sent (one to this machine, such as a `--from` bundle on loopback, only warns). The line holds the
time, the host and the file being fetched. The normal count is 0. Programs
GraphLume starts that fetch for themselves (`gh` for `index pull`, and the
package managers that install an indexer: `go install`, `npm`, `docker pull`,
`dotnet tool install`) get one line each before they start, naming the tool:
each run counts once, however many requests it makes, and a run the ledger
cannot record is not started. Versions before
1.1.0 kept no ledger. Without `--days`, `--since` or `--until` the card covers
the whole log and every recorded request; with them, both over the same
window.

## Serving

### `serve`

With `--http`, the same listener also serves the tools as plain HTTP at
`/api/v1` with an OpenAPI document, and `--audit-log FILE` records every call.
See [protocols](../guides/protocols.md).

**Answers:** runs an MCP server on stdio, or on Streamable HTTP with `--http`,
exposing the index to a coding agent.

**On a project with no index.** What happens depends on who started it:

| Started by | Behaviour |
|---|---|
| An MCP client, over a pipe (Claude Desktop, an editor, any agent) | Starts. Lists its tools. Every call is answered, not as an error, with the project directory and the commands to run in it (`graphlume init`, `graphlume index`, `graphlume resolve`) and `index_status: absent`. The server's `instructions` say the same at connect time. When the index exists, the same process answers from it. An index that is there but will not open is treated the same way: the server starts, and every answer says why and what fixes it, with `index_status` `newer`, `outdated` or `unreadable`. |
| A person at a terminal (standard input is a terminal) | Exits 3 with `no index at ... run 'graphlume init --index' first` |
| `--http` | Exits 3 with the same message |

It does not index implicitly in any of the three, and writes nothing to the
project. A client-launched server that exited was shown by the client as a
server that failed to start, with the message that says what to do left in a
log; that is why the stdio case differs.

**Which project.** The first of these that names one: `--project`; the
client's workspace roots, for a client before MCP 2026-07-28 that declares
them (roots are deprecated from that version, and the server cannot ask for
them); the working directory, or the nearest folder above it with an index. The
entries `graphlume install` writes name no project, so the folder the agent
starts in decides. When the result is the home folder or the filesystem root,
every answer says the server started outside any project, which of these it
tried, and how to fix it; it never picks a folder for you.

A client's root beats a guess from the working directory, is asked for again
(after 0.5, 1, 2 and 4 seconds) when the client does not answer, and again when
it says its roots changed. When the client opened several folders, every
indexed one is served: the first answers a call that names no project, any tool
takes an optional `project` (a root's path or its folder name) to ask another,
and the `estate` tool's action `roots` (full profile) lists them. A root with
no index is named in the answers along with `graphlume init --all`.

Every tool also takes an optional `root`: the path of a linked worktree of this
repository (`git worktree add`), or of a registered repository checked out
inside this project (a workspace member), answered from that checkout's own
index, so edits made only in the worktree are seen. A checkout with no index
starts from the nearest one there is: the shared store's index of its commit or
an ancestor, or the live index of another worktree of the repository. The
checkouts opened this way share a 1 GiB estimated-memory budget, the least
recently used closed first. A call without `root` is answered as before.

Any other `root` is refused before anything is opened for it, and the answer
names the allowed roots and the opt-in. Paths are compared after symlinks are
resolved, by file identity: a symlink inside the project that leads to another
repository and a `..` out of it are refused, and on macOS and Windows a path
spelled in another letter case still means the same directory. The folders the
client opened count as part of the project. Over `--http` the refusal describes
the allowed roots rather than printing the server's path. `--allow-any-root`,
or `serve.allow_any_root: true` in user config (a repository's `.graphlume.yml`
cannot set it), lets `root` name any registered repository or a linked
worktree of one.

| Flag | Effect |
|---|---|
| `--profile PROFILE` | MCP profile exposed to the agent: `compact` (one front-door tool of about 1,468 tokens), `minimal` (8 tools, ~3.2k tokens, the default), `standard` (21 tools, ~9.2k tokens), `full` (55 tools, 56 over stdio or with an estate, ~18.6k tokens), names, descriptions and input schemas; the [protocols guide](../guides/protocols.md) has the size as sent |

| `--list-tools` | print the exposed tools and exit |
| `--workspace <name\|dir>` | narrow the index the server keeps current to one monorepo workspace; see [Sparse workspaces](#sparse-workspaces) |
| `--http host:port` | serve MCP over Streamable HTTP at `/mcp` instead of stdio, for clients that only accept a remote server |
| `--allow-remote` | with `--http`, allow a non-loopback listen address |
| `--allowed-host name` | with `--http`, also accept this `Host`/`Origin` hostname, such as a tunnel's (repeatable) |
| `--allow-path-token-remote` | with `--http`, also answer `/mcp/<path token>` for a request that came through a tunnel or proxy. The path token is new each run, separate from the bearer token, and written to `.graphlume/mcp-path-token`. Without it the `/mcp/<token>` form answers only requests made on this machine. Not valid with `--tokens-file` |
| `--tokens-file FILE` | with `--http`, accept the named, scoped tokens in this file instead of one token; see [`serve create-token`](#serve-create-token) |
| `--all` | with `--http`, serve every repository in the registry from one listener: each answers at `/r/<id>/mcp` and `/r/<id>/api/v1` and is opened on its first request, and `/repos` lists the ids. Every tool takes an optional `project` (another served id), and on the `full` profile the `estate` tool answers across all of them. The token is taken only as `Authorization: Bearer`; without `--tokens-file` it comes from `$GRAPHLUME_MCP_TOKEN` or is generated into `~/.graphlume/serve-all-token`. One audit log serves every repository, and its lines and the metrics name each repository by its id. With `--tokens-file`, each token sees only the repositories its `repos` name; any other answers 404, as one that is not served. Not valid with `--estate`, `--watch` or `--allow-path-token-remote` |
| `--repos FILE` | with `--http`, serve the repositories this file lists as `--all` does: one registry id or repository root per line (relative to the file), blank lines and `#` comments skipped |
| `--github-app` | with `--all` or `--repos`, answer a GitHub App's pull-request webhooks at `/hooks/github-app`: for an opened, reopened, synchronized or ready-for-review pull request of a served repository, the head is fetched, the `pr-impact` analysis runs against the served index, and a check run carrying the verdict (BLOCK fails, REVIEW is neutral, APPROVE succeeds) and one annotation per guard finding (at most 50) is posted. Credentials come only from the environment: `$GRAPHLUME_GITHUB_APP_ID`, `$GRAPHLUME_GITHUB_APP_KEY_FILE` (path of the App's private key PEM) and `$GRAPHLUME_GITHUB_APP_WEBHOOK_SECRET` (the webhook's `X-Hub-Signature-256` secret); `$GRAPHLUME_GITHUB_API_URL` names a GitHub Enterprise Server API. The webhook does not take the bearer token |
| `--sync` | with `--all` or `--repos`, keep each repository current with its remote: every `sync.interval` (user config, `5m` unless set; `0` syncs only on a push) and on a push webhook at `/hooks/sync/<id>`, the server runs `git fetch`, fast-forwards the checked-out branch to its upstream, updates a copy of the index in `<index>.staging` and swaps it in; calls in flight finish on the old index. The webhook exists only when `$GRAPHLUME_SYNC_SECRET` is set and accepts a push signed with it (`X-Hub-Signature-256` or `X-GraphLume-Signature-256`, `sha256=` HMAC of the body) or carrying it in `X-Gitlab-Token`; it does not take the bearer token. A delivery already received (the same `X-GitHub-Delivery`, `X-Gitlab-Event-UUID` or `X-GraphLume-Delivery` id, or the same body under `X-Hub-Signature-256`), at any repository's path, is answered 200 and starts no sync. Pushes during a sync fold into one more sync; `/readyz` answers 503 while no served repository has an index or a repository's last sync failed |
| `--stateless` | with `--http`, keep no sessions, so clients can negotiate MCP 2026-07-28; the default is stateful (2025-11-25). `serve.stateless: true` in user config sets it too, and the flag wins. See [protocols](../guides/protocols.md#stateless-http) |
| `--audit-log FILE` | append one JSON line per tool call (default: `$GRAPHLUME_AUDIT_LOG`); records the call, never the answer. Rotated at `audit.max_mb` in user config, under a lock every writing process shares; see [rotating it](../guides/protocols.md#rotating-it) |
| `--check-edits` | on by default: before every answer, re-index the files changed in the working tree since the last check (except `handoff`, which reads the working tree itself, and `prompt`, whose grounding answers inside its own time budget from the index as it stands); `--check-edits=false` turns it off |
| `--watch` | also keep the index current between questions, as `graphlume watch` does. While another process watches the repository it leaves the work to that one, and takes over within 15 seconds of its end |
| `--allow-any-root` | let a tool's `root` argument name any registered repository, not only this project's worktrees and the registered checkouts inside it. `serve.allow_any_root: true` in user config sets it too. Has no effect with `--all` or `--repos`, whose tools take `project` instead |
| `--estate FILE` | on the `full` profile, also expose the `estate` tool over the members in this estate file (the format `system --members` reads) |
| `--allow-edits` | list the `graphlume_edit` tool (`replace_body`, `insert_after`, `safe_delete`) so edits can write to disk. Without it, or `allow_edits: true` in the user config, the tool is not offered and the front door refuses those actions. With `--tokens-file`, only an `editor` or `admin` token may write |
| `--read-only` | never list the `graphlume_edit` tool (`replace_body`, `insert_after`, `safe_delete`), even with `--allow-edits`, and mark every tool `readOnlyHint` with `destructiveHint` false so a client can tell reads from writes. Wins over `--allow-edits` |
| `--tool-profile NAME` | expose only a subagent's tool set: `scout` (8 tools: `context`, `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `explore`) or `analysis` (those plus `tests`, `impact`, `outline`, `plan`, `callees`). Overrides `--profile`. `context`, `symbol` and `search` carry `_meta["anthropic/alwaysLoad"]` so a client never defers them |
| `--reuse-token` | with `--http`, keep using an existing `.graphlume/mcp-token` across restarts instead of generating a new one each run |
| `--shared` | relay this stdio client to one server per user on `~/.graphlume/run/serve.sock` (mode 0600, in a 0700 directory), starting it when none answers. That server holds each repository open once, with one semantic model, for every client, and exits after 30 minutes with none. It runs with the `--profile`, `--tool-profile`, `--audit-log`, `--read-only`, `--allow-edits` and `--check-edits` of the relay that started it. A relative `--audit-log` (or `GRAPHLUME_AUDIT_LOG`) is each repository's own, taken from its root as plain `serve` takes it, so one committed `.mcp.json` works in every repository; each repository's log is opened with the audit settings loaded at its root, and repositories naming one file record through one writer; a later relay with any of them different is refused with the flags that differ named, never served tools it did not ask for. On Windows the socket is a Unix socket in the user's profile, not a named pipe. Not with `--http`, `--all`, `--repos`, `--list-tools`, `--watch` or `--estate`. When that server stops, the requests it had taken are answered with an error, and the next request starts a new one; a repository with no index, or one that does not open, is served as by plain `serve`, with answers that say why |

**Edits are in the next answer.** An agent works by asking, editing and asking
again. Before every answer the server compares the working tree with the index
and re-indexes the files changed since the last check, so the next answer
describes the code as it is now. The answer says so: its provenance carries
`edits_checked_at` and `refreshed_files`, and its text has a line such as
`refreshed before answering: internal/a.go`. `freshness: current` means the
files on disk match the index, uncommitted edits included; when they do not
(a change still being re-indexed, a file a parse limit left, or any edit with
`--check-edits=false`) the answer says `freshness: stale` and names the files
on a `changed since index:` line. See
[freshness](../reference/mcp-tools.md#freshness).

- A check costs about 0.2 s on a 2,000-file repository and 0.5 s on a
  25,000-file one. It runs at most every 2 seconds, and less often the longer
  it takes (ten times its own duration, up to 30 seconds), so it uses at most
  about a tenth of the server's time. Between checks, a stat of every file and
  directory the last check saw (0.6 ms on 576 entries, 8 ms on 9,000) finds an
  edit made since, and the check then runs at once, unless another writer held
  the index lock at the last attempt.
- Nothing is written when nothing changed.
- The index is written through its own handle and under `.graphlume/reindex.lock`,
  the lock git hooks and `--watch` take. When another update holds it for more
  than 2 seconds, the answer is given from the index as it stands and says so
  (`index_busy`).
- It never upgrades the schema. An index older than the build is reported once
  and left for `graphlume migrate`.
- A file saved after the check, or an editor buffer that is not saved, is not
  in the answer.
- `handoff` does not run the check. It reads the working tree itself (git diff
  and status) and maps each changed file on the side of the diff the index
  holds, so an index that has not caught up leaves it correct, and it says how
  many changed files the index is behind on. A later call of another tool
  re-indexes them. On a 19,000-file repository one edited file took 7 to 13 s
  to re-index, which every handoff after an edit used to wait for.

```bash
claude mcp add graphlume -- graphlume --project /path/to/repo serve
graphlume --project /path/to/repo serve --http 127.0.0.1:7788
```

Over HTTP every request needs the token from `GRAPHLUME_MCP_TOKEN`, or the one
generated for the run and written to `.graphlume/mcp-token` (mode 0600), as `Authorization: Bearer <token>` or as the last path
segment (`/mcp/<token>`). See the
[coding agents guide](../guides/coding-agents.md#remote-mcp-over-http).

The tool set is governed by `mcp.profile` in `.graphlume.yml` — `minimal`
(default), `standard`, `full`, or `compact` (single front door). The default is deliberately small: every tool's
schema is injected into the agent's context on every request, so a large surface
spends the very context this tool exists to save. Using `compact` exposes a single unified `graphlume` tool, about 1,468 tokens of names, descriptions and input schemas against about 3,184 for the default `minimal` profile and 18,618 for `full`. It routes a subset of the tools; an action naming one it leaves out (such as `hotspots` or `coverage`) is refused with `unsupported` and the profile that has it.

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

**A multi-repository estate.** With `--estate FILE` the `full` profile also
exposes the `estate` tool, which answers what `graphlume system` answers:
`action: links` (HTTP route links, shared tables and Go module links between
members, with version warnings), `action: callers` and `action: impact` for a
`member:symbol`, with `depth`, `min_confidence`, `path`, `limit` and `offset`.
Each member's index is opened read-only when first asked about, kept open while
in use and closed when idle. A member that cannot be opened is named in the
answer with the reason, and the others still answer.

```bash
graphlume serve --profile full --estate ./graphlume.system.yml
```

Without the flag, the estate comes from `estate:` in user config (absolute, or
relative to that file), then from `estate:` in `.graphlume.yml`. The
repository's path is repository content, so it is held to the rule
`policy.contracts.estate` is held to: relative, inside the repository, and
still inside it once symlinks are resolved, or the server refuses to start.
The members listed in that file are held to the same rule: an `index:` that is
absolute, climbs out of the repository or leads out through a symlink stops
the server with an error naming the member. To read members beside the
repository, name the estate yourself with `--estate` or `estate:` in user
config, which is trusted to name indexes anywhere.
The tool is not registered when no estate is configured, and a token's
`tools` list may name it. See the [MCP tools reference](../reference/mcp-tools.md#estate).

Responses are bounded and never contain whole files. Repository content is
labelled as untrusted evidence, because indexed source may have been written by
someone other than you.

### `serve create-token`

**Answers:** makes one named token for a server shared by a team, prints it
once, and stores only its SHA-256 hash.

| Flag | Effect |
|---|---|
| `--name NAME` | required. Who or what the token is for; the audit log records it. Lower-case letters, digits, `.`, `_`, `-` |
| `--profile P` | the tools the token may use: `minimal` (default), `standard` or `full` |
| `--role ROLE` | what the token may do: `viewer` (default, read only), `editor` (the edit actions may write, when the server runs with `--allow-edits`) or `admin` (editor, plus listing every project on the server's machine) |
| `--tool NAME` | narrow the profile to this tool (repeatable). Default: the whole profile |
| `--expires WHEN` | `2027-01-31` (works through that day, UTC) or an RFC 3339 time. Default: no expiry |
| `--tokens-file FILE` | append the hashed entry to this file, created with mode 0600. Without it the entry is printed for you to add |

```bash
graphlume serve create-token --name ci --profile minimal --tokens-file team-tokens.jsonl
graphlume serve --http 127.0.0.1:7788 --tokens-file team-tokens.jsonl --audit-log .graphlume/audit.jsonl
```

```
$ graphlume serve create-token --name ci --profile minimal --tokens-file team-tokens.jsonl
Token "ci" (profile minimal, no expiry):

    rcx_<64 hexadecimal characters>

This is the only time it is shown. GraphLume keeps its SHA-256 hash, not the token.
Appended the entry to team-tokens.jsonl. A running server loads it within 5 seconds, or at once after 'graphlume reload'.
```

`--json` prints `{name, token, entry, tokens_file, appended}`. The command needs
no index. It refuses what the server would refuse (a duplicate name, a tool the
profile does not expose, a tokens file that is already malformed) and an expiry
that has already passed.

A line may also narrow a token by repository and by path:
`"repos":["payments-*","web"]` (ids or globs) limits a `serve --all` server to
those repositories, and any other is answered 404, exactly as one that is not
served, from `/repos`, `project`, the `estate` tool and the projects list
alike; `"paths":["svc/**"]` narrows every answer to files those globs match,
after the query, with its counts taken over what is left (rename and test
plans included). Where a page was counted over the whole repository, the
answer gives no total (`total_withheld`) and paging still reaches every
readable row. The tools whose answer covers the whole repository in its own
form (`structure` and the reports: `policy`, `arch`, `deps`, `licenses`,
`vulns`, `sbom`, `tour`, `adr`, `lessons`, `events`, `upkeep`, `rundiff`) are
not offered to a token with `paths`, and a line that names one in `tools` is
refused. `/metrics` names every token and repository, so it answers only an
`admin` token with neither `repos` nor `paths`. On a one-project
server a token whose `repos` do not match the project's name gets 404 on
every route.

With `--tokens-file`, `serve` takes a token only as `Authorization: Bearer`, a
tool outside a token's scope does not exist for it, `GRAPHLUME_MCP_TOKEN` is
ignored, and the file is read at start and again on `graphlume reload` (SIGHUP on Unix), and within 5 seconds of any change to the file: a revoked token is refused on its next request. A malformed
file stops the server at start; on a reload it leaves the tokens as they were. Running it behind a reverse proxy, and what
shared mode does not do (no SSO, no user directory): [sharing one index with a team](../guides/protocols.md#sharing-one-index-with-a-team).

### `serve list-tokens` and `serve revoke-token`

**Answers:** which named tokens a tokens file holds, and removes one.
`list-tokens` shows each token's name, role, profile, tool allow-list and
expiry (and whether it has expired); never a token or a hash.
`revoke-token NAME` deletes that entry and leaves every other line and comment
as it was; an unknown name is an error and changes nothing.

| Flag | Effect |
|---|---|
| `--tokens-file FILE` | required. The tokens file to read or change |

```bash
graphlume serve list-tokens --tokens-file team-tokens.jsonl
graphlume serve revoke-token ci --tokens-file team-tokens.jsonl
```

`--json` prints `{tokens_file, tokens}` for `list-tokens` and
`{name, tokens_file, revoked, remaining}` for `revoke-token`. A running server
reads the file again within 5 seconds of the change (at once on
`graphlume reload`) and refuses the revoked token from then on.

### `ui`

**Answers:** a local, read-only web portal over the index. One page for every
function, type, file, route and table, and pages in six groups:

- **Architecture:** the visual graph, paths between two symbols, stack traces.
- **Change and risk:** review a branch, plan a change to one thing, contract
  changes and deprecated code.
- **Surface inventory:** routes, tables, events, configuration, dependencies.
- **Health and quality:** blind spots, how complete the index is per language,
  hotspots, unused code, invariants and policy.
- **Agents:** savings, activity, SQL, how to connect an agent, notes.
- **This machine:** every index, the settings in force, and what each command
  does.

It prints the address; add `--open` to open it in your browser too.

A symbol page has tabs for Callers, Calls, What could break, Tests and Type
hierarchy; route and table pages follow the same pattern. A page asks the same
tools under `/api/v1` that an agent does, so the two cannot disagree; what no
agent asks (savings, settings, notes, languages, contract changes) comes from the
command of the same name. Each answer shows "What this answer cannot see"
and "Ask your agent the same thing", the exact `graphlume tool call ...`
command that returns it. Confidence reads as a word: proven, very likely,
uncertain or a guess. There is a Light and Dark theme toggle. See the
[portal guide](../guides/portal-guide.md).

**One portal for every index.** The portal is a hub: one background process
on one port that serves every attached repository at
`http://127.0.0.1:7777/p/<id>/`. `graphlume ui` in an indexed repository
attaches it, starts the hub if none is running, prints that repository's URL
and returns to the shell. Run it in another repository, in another terminal,
and it joins the same hub instead of failing on the port. Switch indexes with
the selector at the top of the page; add or remove them on the page's
**Indexes** view or with the subcommands below. The hub opens an index only
when it is viewed, keeps at most six open and closes one unused for 15
minutes.

A hub left running from an older GraphLume build is replaced, not joined: when
the hub that answers is an older release than this one, and the process
registry lists a portal with that same pid and address, `graphlume ui` stops it
and starts one of this build (the attached list is kept) and says which version
it replaced. A hub that is the same version, newer, not a release, or not found
in the registry is left running and joined, with a warning when versions differ.
With `--json` the answer carries `restarted_from`: the replaced hub's version,
or `""` when none was replaced; the other fields are `url`, `login_url`,
`project`, `hub_pid`, `hub_version`, `address` and `joined`.

| Flag | Effect |
|---|---|
| `--port N` | the hub's port; `0` picks a free one (default `$GRAPHLUME_UI_PORT`, else `7777`) |
| `--host ADDR` | loopback address to bind: `127.0.0.1`, `::1` or `localhost`; any other address is refused |
| `--print-url` | print this repository's URL on the hub and exit, without starting anything; the ID is the registry's, or the one registration will give it. When the repository has no index or is not attached, a note on stderr says what to run. With `--json`: `{"url","project","registered","indexed","attached"}` |
| `--open` | open this repository's page in the default browser |
| `--foreground` | serve the hub in this terminal (Ctrl+C stops it) instead of in the background |
| `-d`, `--background` | kept for compatibility; the hub runs in the background unless `--foreground` |

| Subcommand | Does |
|---|---|
| `ui projects` | every registered repository: ID, name, attached or available, indexed or not, last indexed, languages, path (`--attached`, `--available`, `--json`) |
| `ui attach [id\|path\|name]` | add an indexed repository to the hub; with no argument at a terminal, pick from a list. A name two repositories share is refused: use the ID |
| `ui detach <id\|path\|name>` | remove it from the hub; its index and registry entry are untouched |
| `ui relocate <id> <newpath>` | point a project at its new directory after a move; keeps its ID and attachment. `ui` at a new path offers this when the origin and first commit match a project whose directory is gone |
| `ui stop` | stop the hub: it is asked to shut down (SIGTERM) and killed only if it has not within about five seconds; its run entry and token file are removed. The attached list is kept for the next `graphlume ui`. With `--json`: `{"stopped":[pid…],"failed":[{"pid","error"}],"attached":[id…]}` |

The attached list is `~/.graphlume/hub.json`; the registry
(`~/.graphlume/registry.json`, written by `init`) stays the record of which
repositories exist. A change from the page or the CLI reaches a running hub
within seconds. Run `graphlume index` or keep `graphlume watch` running to
refresh an index.

The portal opens every index read-only. Its writes are the hub's attached
list (the Indexes view's Add and Remove), cleanup from the same view, a run of
the compiler indexers from Index Health, and stopping the hub. They need the token the hub makes at start, take a registry ID
(never a path), and pass the same loopback and same-origin checks as every
other request. The token is in the URL `graphlume ui` prints (and `--open`
opens) as `?hub_token=…`; with `--json`, `url` is the page and `login_url` the
page with the token. No route of the hub returns it: see
[security](../security.md#the-portal-hub).

It binds to `127.0.0.1` and refuses requests whose `Host` is not a loopback
address, because a page on the public internet can otherwise point your own
browser at `localhost:7777` and read the structure of your code. It also
refuses cross-origin requests. Everything is served from the binary: no npm, no
build step, no CDN, and a Content-Security-Policy that forbids loading from any
other origin, so it works offline.

```
$ graphlume ui --print-url
http://127.0.0.1:7777/p/checkout/
```

### `ui export`

**Answers:** one portal view as a single file you can attach to a ticket or
keep with a review, which opens offline in any browser with nothing installed.

| Flag | Effect |
|---|---|
| `--view VIEW` | `map` (default), `pipeline`, `radial`, `cluster`, `sequence` or `tables` |
| `--at PATH\|SYMBOL` | the directory, file or symbol the view is drawn at (default: the whole index) |
| `--out FILE` | the file to write (required); `-` writes to stdout |
| `--svg` | write a standalone SVG instead of an HTML page |
| `--depth N` | hops to follow, 1 to 6 (default 3); `radial` draws at most 2 rings |
| `--min-confidence TIER` | weakest relationship drawn (default `medium`) |

| View | What it draws | `--at` |
|---|---|---|
| `map` | the entries of a directory and the relationships between them, summed by file | a directory |
| `pipeline` | routes, their handlers, what those call, and the tables reached | a directory or a symbol |
| `radial` | what a symbol calls and what calls it, in rings by distance | a symbol, or a directory to start at its first route handler |
| `cluster` | the directories under a path as groups, each listing its largest files | a directory |
| `sequence` | the calls a symbol makes, in source order, as a sequence diagram | a symbol, or a directory to start at its first route handler |
| `tables` | the tables used under a path, the code that reads and writes them, and their column facts | a directory |

The file is self-contained. Its CSS, SVG and script are inline, it links to
nothing, and its Content-Security-Policy allows only its own style sheet and
script (by SHA-256) and refuses every request, so opening it fetches nothing.
Text from the index that contains `://` is written with the colon as a
character reference, so it reads the same in a browser and no address appears
in the file's bytes. The header names the index revision and run, and the
confidence legend.

It draws only what the index holds, read-only. Anything defined in, or found
through, a secret-bearing path (`.env` files, keys, credentials, `secrets/`
directories) is left out with the edges that touch it, and the header says how
many items were left out without naming them; `--at` cannot name such a path.
The same index and flags write the same bytes. The file carries the structure
of your code, so it is only ever written by this command, readable by you
alone (mode `0600`).

Each view is capped so it stays legible (for example 24 nodes per pipeline
column and 40 map entries); the note under the heading says what was cut.

```
$ graphlume ui export --view pipeline --out pipeline.html
Wrote the pipeline view to pipeline.html (html, 12953 bytes): 9 nodes, 9 edges.
Left out 1 item from secret-bearing paths.
The file is self-contained: it opens offline and requests nothing.
```

### `view`

```
graphlume view <index-or-artifact> [--port N] [--open]
```

Opens the portal, read-only, on an index you were given and did not build: a
repository directory holding `.graphlume/index.db`, an `index.db` file, or an
index artifact directory (`index.db` and `manifest.json`, as `index export`
writes; the checksum is verified before it is shown).

It listens on 127.0.0.1 only and prints one URL carrying a one-time token. The
first browser to open it is given an HttpOnly session cookie and a page key
(kept for this port only; every API call needs both) and the token is dropped
from the address; the same URL does nothing afterwards, and a request
without the session gets 401. Only reads are served. A tool call may name only
files the index holds (and the folders above them): an absolute path, a `..`
path or any file the index does not know is refused with 403. With `--json` it
prints `{"url","address","read_only","loopback","files","one_time_token"}`.

### `install`

**Answers:** register GraphLume's MCP server with every coding agent detected on
this machine, in the format each agent expects, preserving everything else in
each config file.

| Flag | Effect |
|---|---|
| `--profile PROFILE` | MCP profile written into each agent's entry: `minimal`, `standard`, `full`, `compact` or `frontdoor`. Without it, a client with a profile of its own gets that one (Cursor `standard`; Continue, Gemini CLI, Goose, LM Studio, Windsurf and Zed `compact`) and every other entry names no profile, so `serve` uses `mcp.profile` from `.graphlume.yml`, else `minimal`. `init`, `setup` and `install` write the same entry for a client. Any other name is refused with `invalid_argument` |
| `--links` | display 1-click install deep links for Cursor, VS Code, Windsurf, and LM Studio |
| `--dry-run` | report what would be written without writing it |
| `--list` | list every supported agent, whether it is detected, its config file, and the manual step for agents set up by hand |
| `--create` | also write configs for agents that are not detected |
| `--local`, `--project-scope` | write only project-scoped configs (`.mcp.json`, `.cursor/mcp.json`, `.vscode/mcp.json`, ...) |
| `--rules` | add guidance to agent instruction files that already exist, and to `AGENTS.md` with `--agents-md` (default true) |
| `--agents-md` | also create `AGENTS.md`, or write or update the GraphLume block in it. Opt-in: without it `AGENTS.md` is not created and a block already there is left as it is. Refused with `--no-rules` or `--no-agents-md` |
| `--no-rules` | skip creating or updating `AGENTS.md` and instruction files |
| `--client CLIENT` | restrict configuration to specific clients (repeatable, e.g. `--client claude-code`; `--only` is a deprecated alias, and `--client` wins if both are given). A name that matches no supported client is refused with `invalid_argument`, naming the clients, rather than filtering out every agent |
| `--no-agents-md` (deprecated) | no effect: `AGENTS.md` is skipped unless `--agents-md` is given |

Covers 30 agents automatically, including Claude Code, Codex CLI, Copilot CLI,
Gemini CLI, Cursor, VS Code, Windsurf, Antigravity, Zed, Goose and Kiro. A file
that cannot be merged safely, such as JSON with comments, is left untouched and
reported as `manual`. The full list is in the
[coding agents guide](../guides/coding-agents.md).

```
$ graphlume install --dry-run
would update  Claude Code                  ~/.claude.json
would update  Codex CLI                    ~/.codex/config.toml
would create  Cursor                       ~/.cursor/mcp.json

Nothing was written. Run without --dry-run to apply.
```

### `clean`, `uninstall`

**Answers:** how do I remove GraphLume? `clean` with no flags resets the current
repository: it removes `.graphlume/`, the git hooks and the injected guidance
blocks, unregisters the project, and removes project-scoped MCP configs. Its
flags widen the scope:

| Flag | Effect |
|---|---|
| `-a`, `--all` | the whole machine: remove the login service, stop processes, unregister from every agent, remove `~/.graphlume/` and clean every registered project |
| `--agents` | only unregister the MCP server from detected agents |
| `--processes` | only stop running `serve` and `watch` processes |
| `--hooks` | only remove the git hooks |
| `--self` | also remove the `graphlume` binary |
| `--dry-run` | show every action, change nothing; with `--json`, print what it would do as one document (`dry_run`, `login_service` when one is installed, `processes`, `agents`, `projects`, `global`) |
| `-y`, `--yes` | do not ask for confirmation (`-f`, `--force` still works for one release, deprecated) |
| `--explain` | describe every artifact GraphLume writes and how to recover it |
| `--all-projects` | clean every registered project, and nothing machine-wide |
| `--everything` | the same as `--all` |
| `--target <id\|name\|dir>` | clean this registered project instead of the current one (repeatable) (a registered name given to `--project` still works for one release, deprecated) |
| `--list` | list the registered projects and what GraphLume has in each; with `--json`, print `{"projects": [...]}` |
| `--only <parts>` | clean only these parts, comma-separated: `processes`, `claude`, `hooks`, `guidance`, `ignore`, `mcp`, `index`, `cache`, `registry` |
| `--keep <parts>` | clean every part except these, comma-separated (the same names) |

`--processes`, and the process step of `--all` and `uninstall`, stop only
the GraphLume processes of the user running the command: what they remove is
that user's `~/.graphlume`, so another user's `serve` or `watch` is left
running, even under `sudo`.

A project clean that removes the index (the default, or any `--only`/`--keep`
that leaves `index` in) first counts the invariants in `index.db` and the
lessons in `lessons.jsonl`. When there are any it asks `This removes N
invariant(s) and M lesson(s). Continue? [y/N]`; with no terminal to ask on it
refuses unless `--yes` is given. Save invariants first with
`graphlume invariant export --out FILE`, or keep them with `--keep index`.

A cleanup that changes things refuses `--json` (`invalid_argument`); only the two previews, `--list` and `--dry-run`, answer it.

`uninstall` is `clean --everything`: it takes `--dry-run`, `--yes` and `--self`. A
binary installed by Homebrew, Scoop or WinGet is left for that package manager
to remove.

### `du`, `gc`

**Answers:** how much disk does GraphLume use outside the project indexes, and
what can go? `du` sizes, by category: `temp` (temporary directories indexing
made), `set-aside` (index copies moved aside as damaged or untrusted),
`parse-cache`, `compiler-cache`, `go-export-cache` (checked Go dependencies),
`toolchains` (provisioned indexers),
`shared-store` (committed indexes, without the parse cache) and
`dead-registry` (registry entries whose project directory is gone). Each line
also says how much of it `gc` would reclaim, and a last line counts the shared
stores that no registered project on disk uses. With `--json` it prints
`{"categories": [{"name", "entries", "bytes", "reclaimable_bytes"}], "total_bytes", "reclaimable_bytes", "unused_stores", "unused_store_bytes"}`.

`gc` lists what no registered project uses: temporary directories whose
process is gone, set-aside copies, compiler caches of repositories no longer
registered, and dead registry entries. It is a dry run unless `--apply` is
given. An item whose index's writer lease is held (a `serve` or `watch` is
running on it) is left and listed as skipped. Parse caches, the Go export
cache and toolchains are counted by `du` but never removed by `gc`.

`gc --stores` also lists the shared stores that no registered project on disk
uses, and `gc --stores --apply` removes them, each with its parse cache and any
index kept in it, notes included. A project on a disk that is not mounted now
counts as gone, so read the list first.

| Flag | Effect |
|---|---|
| `--apply` | remove the items; without it `gc` only lists them |
| `--stores` | also the shared stores no registered project on disk uses |
| `--older-than <duration>` | only items unchanged for at least this long, e.g. `72h` |

With `--json`, `gc` prints `{"applied", "remove", "skipped", "bytes"}`.

### `agent`

**Answers:** the two things that make GraphLume usable by an agent — the MCP
registration, and the guidance that tells the agent *when* to reach for it.

| Flag | Effect |
|---|---|
| `--guidance` | print only the guidance block, to append to `CLAUDE.md` or `AGENTS.md` |
| `--check` | report which parts of the integration are wired up; reads only |
| `--write PATH` | write the guidance block to a new file; refuses to replace one unless `--force` |
| `--force` | with `--write`, replace an existing file and say so |

The guidance is the part that is usually missing. An agent with the tools wired
up but no guidance still greps, because nothing told it a blast radius is
available before it edits a symbol, or that an empty caller list means
"unresolved" rather than "unused". The default prints and leaves placement to
you; nothing here touches your configuration.

```bash
graphlume agent --guidance >> CLAUDE.md
```

`--check` never reports a missing piece as a failure — an un-integrated project
is the normal starting state — so it exits zero unless something is broken:

```
$ graphlume agent --check
[ok  ]  index             revision 1 — 690 files, 9059 symbols, 16495 relationships
[ok  ]  resolution        79% of the 20656 references that name something this index defines are bound
[ok  ]  mcp tools         profile "minimal" exposes 8: overview, search, …
                            means: impact and tests are not exposed on this profile
                            do:    set mcp.profile: standard in .graphlume.yml to add them
[warn]  mcp registration  not in this repository's .mcp.json
                            do:    graphlume agent, and run the 'claude mcp add' line it prints
[warn]  guidance          not found in CLAUDE.md or AGENTS.md
                            means: the agent has the tools but no rule telling it when to use them
```

### `brief`

**Answers:** what an agent should know about *this* repository before its first
edit, kept in the GraphLume block of `AGENTS.md`.

```bash
graphlume brief --agents-md                       # the root AGENTS.md
graphlume brief --agents-md --dir services/api    # services/api/AGENTS.md
graphlume brief --agents-md --check               # exit 1 when it has drifted
```

| Flag | Effect |
|---|---|
| `--agents-md` | write the brief into the GraphLume block of `AGENTS.md` (required: the one format) |
| `--dir <subdir>` | brief that directory, in its own `AGENTS.md` (default: the root) |
| `--check` | write nothing; exit 0 when the file already says what the index says, 1 when it does not |

The brief regenerates the existing managed block, between
`<!-- graphlume:guidance -->` and `<!-- /graphlume:guidance -->`, and keeps every
byte outside it. A file without the block gets it appended after a blank line; a
missing file is created; an opening marker with no closing one is refused. At the
root the block keeps the standard guidance (what `agent --guidance` prints) and
adds a `## Repository brief` after it; `init --rules` keeps that brief when it
refreshes the guidance.

The brief, read from the index:

- **Commands:** build, test and vet from `go.mod`; the `build`, `test`, `lint`
  and `typecheck` scripts of `package.json` (with pnpm or yarn when their lock
  file is there); pytest, Maven, Gradle (through the wrapper when there is one)
  and Cargo; then `graphlume context` and `graphlume verify`. In a subdirectory
  the Go commands name its packages.
- **Entry points:** the routes with a bound handler and the `main` functions that
  reach the most, as `tour` ranks them (8 at the root, 5 in a subdirectory).
- **Tables written** and **configuration keys read** by code, names only; a
  value is never read.
- **ALWAYS / ASK / NEVER** rules, and each declared policy rule in a line (in a
  subdirectory, the rules that govern a file there).

The block is at most 120 lines at the root and 30 to 60 in a subdirectory. Every
list is capped and says how many it left out. Names from the index keep only
letters, digits and the punctuation names and routes use, so no indexed name can
close the markers. Nothing in the block depends on the index revision or the
clock, so `--check` reports drift only when what the brief says has changed.

### `guard`

Runs tree-sitter AST and call-graph structural anti-slop checks on working-tree changes (`guard diff`), or with `--staged` on what the next commit would hold, which suits a pre-commit hook.

```bash
graphlume guard diff --base HEAD
graphlume guard diff --staged
graphlume guard diff --base HEAD --format json
graphlume guard diff --base HEAD --format sarif
```

| Flag | Effect |
|---|---|
| `--base REV` | base git revision to compare against (default `HEAD`) |
| `--format FMT` | output format: `text`, `json`, or `sarif` |
| `--staged` | check the staged changes against `HEAD` instead of the working tree; what is not staged is not read |
| `--threshold N` | caller in-degree threshold for `AST004_UNCOVERED_BLAST_RADIUS` warnings (default `5`) |

A changed file in a language with no structural queries (anything but Go, Python, JavaScript, TypeScript and Java) is skipped, never failed: the text output ends with `skipped: unsupported language: <paths>`, and `--json` lists it under `skipped` with `"reason": "unsupported language"`.

With an index, `AST004` is about the functions the change edited, added or removed, not every function of a changed file, and is cleared by a change to a test linked to the function. `AST007_INVARIANT_IN_SCOPE` (a warning) names each approved [invariant](#invariant) about a changed file or an edited function. `AST006_SECRET_ADDED` is a credential on a line the change added, in a file of any language; it names the line and never the value. A value in an issuer's own format (a private key, an AWS, GitHub or Stripe key) blocks, and so does a credential in an added `.env` or key file; a value known only by the name beside it, such as a password, is a warning, as everything in a test file is. A moved line, a renamed file and an example file's placeholders are not reported.

Exits `1` (`2` under `--exit-codes legacy`) if any blocking finding (`AST001_ASSERTION_EROSION`, `AST002_TEST_WEAKENING`, `AST003_SILENT_ERROR_SWALLOWING`, `AST005_BOUNDARY_VIOLATION`, or `AST006_SECRET_ADDED`) is detected.

### `lock`

Tells the agents and people in the repository's other worktrees what you are changing. A lock is advice and stops nothing: an edit of locked code, from Claude Code's own tools (through [`hook post-tool`](#hook-post-tool)) or through GraphLume's, and the `context`, `handoff` and `prompt` answers about it say which worktree holds the lock and until when.

```bash
graphlume lock acquire internal/pay/settle.go::Settle --note "changing the retry"
graphlume lock acquire internal/pay/ --ttl 2h
graphlume lock list
graphlume lock acquire --id lock-4be1f0a29c33d871
graphlume lock release lock-4be1f0a29c33d871
```

A relative path is one from the folder you are in, as for any command.

| Subcommand / Flag | Effect |
|---|---|
| `acquire <file, directory/ or file::symbol>...` | lock every target, or none when another lock covers one of them (exit `1`, with the locks in the way). `--ttl` is from `1m` to `24h` (default `30m`); `--note` says why, in at most 200 characters; `--id` extends a lock you hold and adds what you name to it |
| `release <lock id>` | give the lock up |
| `list` | the locks held now, in every worktree |

Two symbols of one file can be locked apart. A lock expires by itself. Locks are kept on this machine, in one file per repository under `~/.graphlume/stores/locks`, shared by its worktrees and not by its other clones. An answer about locked code never repeats the note. Agents take locks with `graphlume_edit`'s `lock` action.

### `note`

Keeps short notes about a symbol or a file for the next agent or person: a gotcha, a decision and its reason, how a bug was fixed. A note is `current` until the code it is about changes, then `stale`; it is current again if the change is undone, or when you confirm it. A note about code that is gone is `orphaned`. Nothing leaves this machine.

```bash
graphlume note add internal/pay/settle.go::Settle --type gotcha --tag retries "retries twice, so callers must be idempotent"
graphlume note add internal/pay/settle.go --type decision "one file on purpose: the ledger lock spans it"
graphlume note search idempotent retries --within internal/pay
graphlume note show 12
graphlume note confirm internal/pay/settle.go::Settle
```

| Subcommand / Flag | Effect |
|---|---|
| `add <file[::symbol]> <text>` | write a note. `--type` is `note` (default), `gotcha`, `decision`, `bugfix` or `pattern`; `--tag WORD` can be repeated |
| `search [words]` | notes that match any word, in their text, tags or the code's name, best first, with notes that are not current ranked lower; without words, the newest. `--type`, `--within PATH`, `--limit N` (default `10`) |
| `show <number>` | one note |
| `confirm <file::symbol>` | mark every note about the symbol current for its code as it is now |

Agents find the same notes with the `memory_search` action, and an answer about code that has notes says so. A rebuild keeps them.

### `invariant`

Manages human-approved architectural invariants anchored to stable graph keys (`repo`, `module`, `file`, or `file::symbol`). Approved invariants are delivered just-in-time in MCP tool responses (ordered by severity `block` → `warn` → `info`, capped at 5 items / 1.5 KB).

```bash
graphlume invariant add --target "internal/pay/pack.go::PackMessage" --title "Never log Field 52" --body "Use RedactField52()." --severity block
graphlume invariant review
graphlume invariant approve <id>
graphlume invariant reject <id>
graphlume invariant list --status approved
graphlume invariant export --out invariants.json
graphlume invariant import invariants.json
graphlume invariant remove <id>
```

| Subcommand / Flag | Effect |
|---|---|
| `add` | add an invariant (immediately `approved` when run by human CLI; pass `--pending` to queue). `--target`, `--title`, `--body`, `--severity` (`info`, `warn` (default) or `block`) and `--kind` (`repo`, `module`, `file` or `symbol`; inferred from the target when left out) |
| `approve <id>` | promote a `pending` or `stale` invariant to `approved` and refresh its `anchored_ast_hash` |
| `reject <id>` | mark an invariant as `rejected` |
| `review` | list `pending` and `stale` invariants, or pass `--approve <id>` / `--reject <id>` |
| `list` | list invariants filtered by `--status` and `--target` |
| `invariant export --out FILE` | write every invariant, whatever its status, to a JSON file |
| `invariant import FILE` | add the invariants in a file written by `invariant export`, keeping their IDs, statuses and approvals; an ID already in the index is skipped. Import only a file you trust: approved invariants are shown to agents |
| `invariant remove <id>` | delete an invariant |

Invariants are written by people, so a rebuild cannot recreate them. `init --force`,
`index pull --force` and `snapshot pull --force` carry them into the new index;
the old file is kept (`index.db.pre-force` or `index.db.bak`) until the next
successful `graphlume index`. `invariant import` reads at most 16 MiB and
refuses a larger file.

### `completion`

Standard Cobra shell-completion generator: `graphlume completion bash|zsh|fish|powershell`. A shell
other than these four is an error (`invalid_argument`, exit 2), and
`graphlume completion` alone prints the help.
