# MCP tools reference

GraphLume runs as an MCP server over stdio (`graphlume --project <repo> serve`). This page lists the tools the server registers, taken from the server's own `tools/list` response. `TestToolReferenceMatchesTheServer` fails when the page and the server disagree about which tools exist, which profile exposes each, or what arguments each takes.


**Edit gate.** Every graded answer's `verdict` carries `edit`: `safe` when every row is compiler-proven, coverage is good and nothing was cut; `blocked` when a proposed patch breaks the build or coverage is too low for the rows to stand; `review` for everything between. It is derived from `verdict.status`, so the two never disagree, and an agent can branch on it before an automated edit.

## Contents

- [Profiles](#profiles)
- [Tools](#tools)
- [Parameters](#parameters)
- [Reading an answer](#reading-an-answer)
- [Choosing between definitions](#choosing-between-definitions)
- [Paging](#paging)
- [What an answer will not state as fact](#what-an-answer-will-not-state-as-fact)
- [Names](#names)
- [Prompts and instructions](#prompts-and-instructions)
- [Resources](#resources)

## Profiles

Every tool's schema is sent to the agent on every request, so the default profile is small. Set the profile in `.graphlume.yml`:

```yaml
mcp:
  profile: standard   # minimal (default), standard, full, or compact
```

| Profile | Tools |
|---|---|
| `compact` | 1: `graphlume` (front-door interface of about 1,470 tokens of schema; actions: explore, context, search, symbol, callers, callees, references, writers, impact, tests, diff, compress_diff, changes, implementations, overview, query, outline, skeleton, read_symbol, sandbox_query, memory_search, handoff, pack, endpoints, outbound, tables, blindspots, plan, rename, config, patch, paths, flow_verdict (FOUND, NO_FLOW or UNKNOWN, naming the coverage gaps), traceback (a pasted stack trace mapped to ranked suspects), mentions, history, flows (the ordered call steps from each entry point, grouped by community), gates (the conditions that decide whether a line runs) and flows_to (the assignments whose values may reach a line), shape_check (the fields a route's handler sends against the properties its consumers read), api_impact (a route's consumers), both from the program dependence graph `index --pdg` turns on, pattern (structural search with a code snippet; a rewrite comes back as a plan applied by `plan_token`), projects, and estate when an estate is configured) |
| `minimal` (default) | 8: `context`, `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `explore` |
| `standard` | 21: the 8 above and `tests`, `impact`, `coverage`, `rename`, `endpoints`, `tables`, `config`, `outline`, `compress_diff`, `plan`, `blindspots`, `changes`, `implementations` |
| `full` | 56: the 21 above and `dependency`, `diff` (the old name of `compress_diff`, kept for one release), `patch`, `preview_edit`, `owners`, `callees`, `trace`, `deadcode`, `deprecated`, `hotspots`, `busfactor`, `communities`, `graph`, `structure`, `stats`, `prompt`, `handoff`, `taint`, `skeleton`, `precheck`, `scope`, `stacktrace`, `estate` (registered only when an estate is configured), and the report tools `policy`, `arch`, `deps`, `licenses`, `vulns`, `sbom`, `tour`, `adr`, `lessons`, `events`, `upkeep`, `rundiff` (registered wherever the CLI serves tools; see [the report tools](#policy)), so 55 without an estate |

The counts are what `graphlume tool list --profile <name>` prints with an estate configured. `estate` is listed by a stdio server, whose `roots` action names the projects the session opened, and by any server that has an estate: `graphlume serve --estate <file>`, `estate:` in user config, or `estate:` in `.graphlume.yml` (see [`estate`](#estate)).

The front door's `at` argument answers `symbol`, `search`, `callers`, `callees`, `references`, `implementations` and `paths` at another commit or tag instead of the working tree. The answer comes from the shared store's kept index of that commit or, when the server is not `--read-only`, from a temporary index built from a detached checkout and removed before the answer returns. Its summary names the commit, and its notes name the files that index could not parse. Other actions refuse `at` with `invalid_argument`.

**Another checkout: `root`.** Started by `graphlume serve` for one project, every tool also takes an optional `root`: the path of a linked worktree of the repository, or of a registered checkout inside the project, answered from that checkout's own index. Any other path, whether named directly, through a symlink or with `..`, is answered `UNKNOWN` with `index_status: root_outside_project`, the allowed roots and the opt-in (`serve --allow-any-root`, or `serve.allow_any_root: true` in user config), and nothing is opened for it. With the opt-in, any registered repository is reachable. A server of several repositories (`serve --all`, `--repos`) takes `project` instead.

## Tools

| Tool | Profile | Parameters | What it does |
|---|---|---|---|
| `context` | minimal (default) | `task`, `count_only`, `cursor`, `expand`, `fresh`, `hub_degree_limit`, `limit`, `max_files`, `max_tokens`, `min_confidence`, `offset`, `seeds`, `view`, `within`, `fields` | Call this BEFORE EDITING: when you are about to change code, call it before exploring the repository by hand. |
| `overview` | minimal (default) | none | Call this to ORIENT in a repository you do not know yet; to start a task, call context instead. |
| `search` | minimal (default) | `query` (required), `expand`, `limit`, `offset`, `within`, `lang`, `mode`, `fields` | Full-text search across indexed source, and by meaning when semantic search is enabled. |
| `symbol` | minimal (default) | `name` (required), `kind`, `min_confidence`, `offset`, `match`, `within`, `fields` | Locate a symbol's definition by name. |
| `definition` | minimal (default) | `name` (required), `fresh`, `line`, `min_confidence`, `path`, `whole` | Get a symbol's definition with a bounded source excerpt and its immediate relationships. |
| `references` | minimal (default) | `name` (required), `count_only`, `cursor`, `exclude_tests`, `limit`, `line`, `min_confidence`, `offset`, `path`, `within`, `fields` | Find where a symbol is used. |
| `callers` | minimal (default) | `name` (required), `count_only`, `cursor`, `exclude_tests`, `limit`, `line`, `min_confidence`, `offset`, `path`, `within`, `fields` | Find the functions and methods that call a symbol — the callers, not merely the files mentioning it. |
| `tests` | standard | `changed`, `count_only`, `cursor`, `files`, `hub_degree_limit`, `limit`, `line`, `max_depth`, `min_confidence`, `offset`, `path`, `symbol` | Find the tests covering a symbol, and which signal found each one — a proven call edge is far stronger evidence than a matching filename, and the response names which you got. |
| `impact` | standard | `symbol`, `count_only`, `cursor`, `enumerate`, `exclude_tests`, `hub_degree_limit`, `limit`, `line`, `min_confidence`, `mode`, `offset`, `path`, `planned_files`, `planned_symbols` | Before changing a symbol, find out what depends on it. |
| `coverage` | standard | none | Ask this when a callers, references or impact result came back shorter than you expected, BEFORE concluding anything from it. |
| `rename` | standard | `name` (required), `new_name` (required), `allow_heuristic`, `apply`, `count_only`, `cursor`, `estate`, `limit`, `line`, `member`, `min_confidence`, `offset`, `path`, `plan_token` | Plan a symbol rename. |
| `endpoints` | standard | `count_only`, `cursor`, `limit`, `method`, `offset`, `query`, `within` | List the HTTP endpoints this service exposes, with the handler that serves each one and where it is declared. |
| `tables` | standard | `count_only`, `cursor`, `limit`, `offset`, `query`, `table`, `within` | Report which code reads and which code writes each database table, with per-table read/write counts. |
| `config` | standard | `count_only`, `cursor`, `key`, `limit`, `offset`, `query`, `status` | Look up one configuration key by name: where it is declared and how many places read it, joined into a single mismatch check; without a key, list every key a page at a time. |
| `outline` | standard | `path` (required) | Get a token-efficient structural outline of a source file by pruning implementation bodies while preserving all imports, types, interfaces, structs, function signatures, and the first line of each comment. |
| `compress_diff` | standard | `diff` (required) | Compress unified git diffs into structured, token-efficient representations. |
| `diff` | full | `diff` (required) | Alias of compress_diff, kept for one release so a client that learnt the old name keeps working: it compresses a unified git diff in the same way. |
| `plan` | standard | `symbol` (required), `count_only`, `cursor`, `hub_degree_limit`, `limit`, `line`, `min_confidence`, `offset`, `path` | Generate an ordered change plan for a symbol: the direct callers the index bound, a risk level, the test files found to cover it, and the steps in order. |
| `blindspots` | standard | `count_only`, `cursor`, `kind`, `limit`, `offset` | Audit the repository for code intelligence blindspots and hidden risks. |
| `explore` | minimal (default) | `name` (required), `fresh`, `limit`, `line`, `min_confidence`, `path`, `fields` | Deep-dive on a symbol in one call: returns its definition (whole when 80 lines or fewer), upstream callers, downstream callees, covering tests, blast-radius impact summary, and linked HTTP routes. |
| `changes` | standard | `base`, `budget`, `count_only`, `cursor`, `head`, `kind`, `limit`, `min_confidence`, `offset`, `view` | Find out what a range of commits puts at risk: the symbols the change touched, everything those can reach, and the tests among them. |
| `patch` | full | `content`, `diff`, `path` | Dry-run a change before writing it: pass a unified diff (one or more files), or one file's path and full new content. |
| `preview_edit` | full | `content` (required), `path` (required) | Preview one file's edit before writing it: pass the file's path and the full content you propose. |
| `owners` | full | `symbol` (required), `limit`, `line`, `months`, `path` | Find who has recent context on the code a change would touch: the people who have lately changed the symbols a change to this one can reach, ranked by how much of that code they have worked on. |
| `callees` | full | `name` (required), `count_only`, `cursor`, `limit`, `line`, `min_confidence`, `offset`, `path`, `fields` | List what a symbol calls: the definitions inside this repository that its body invokes, each with the file and line of the call and how the binding was established (exact, high, medium or low). |
| `implementations` | standard | `name` (required), `count_only`, `cursor`, `direct_only`, `limit`, `line`, `min_confidence`, `offset`, `path`, `fields` | List a type's hierarchy in both directions: what implements or extends it, directly or through other subtypes, and what it implements or extends itself. |
| `trace` | full | `from` (required), `exclude`, `from_line`, `from_path`, `kinds`, `max_depth`, `member`, `min_confidence`, `through`, `to`, `to_line`, `to_path`, `via`, `via_line`, `via_path` | Find how one symbol reaches another: the shortest chains of calls and references from 'from' to 'to', hop by hop, each hop with its file, line and confidence. |
| `deadcode` | full | `include_exported`, `include_test_only`, `limit`, `min_certainty`, `path` | List definitions that nothing in the index calls or references, graded by how far that can be trusted. |
| `deprecated` | full | `limit`, `min_confidence`, `path` | List the definitions their authors marked deprecated (a Go 'Deprecated:' paragraph, @Deprecated, JSDoc @deprecated, C# [Obsolete], Rust #[deprecated], Python warnings.deprecated) and, under each, the callers the index still holds, graded by confidence tier. Use it to plan a migration off an old API or to check that nothing new started using one. A use the index cannot bind (reflection, another repository) is not listed, so no caller shown does not mean none exists. |
| `hotspots` | full | `commits`, `include_tests`, `limit`, `path` | Rank files by how often they change against how much code they hold, from recent git history, and list for each the files that are usually committed with it. |
| `busfactor` | full | `commits`, `depth`, `files`, `limit`, `min_commits`, `months`, `offset`, `path` | Rank directories by how few people made their recent commits: bus factor, the largest contributor's share and how long ago they last changed it. |
| `communities` | full | `limit`, `members`, `min_confidence`, `path` | Group files by how they refer to each other: one row per community, then its most-referenced files. |
| `graph` | full | `query` (required), `limit` | Execute a guarded, read-only SQL query against the repository's code graph (tables: symbols, edges_v (edges with kind, confidence, source and evidence_file by name), files, file_edges, file_symbols, references, http_routes, data_access). |
| `structure` | full | `cursor`, `depth`, `include_subfolders`, `limit`, `min_confidence`, `offset`, `owners`, `path`, `top` | Folder-level map of the repository: one row per folder with its files, definitions, how many relationships leave it and reach it from other folders, how much of its code a test reaches, who has recently changed it, and a relative risk grade, plus the relationships between folders by confidence tier. |
| `policy` | full | `base`, `head` | Check the repository's own policy rules against the change between two git revisions and the index: symbols a change puts at risk, new dependency cycles, architecture violations and API contract findings. |
| `arch` | full | `crossings`, `min_confidence` | Check the code against the architecture the repository declares in .graphlume.yml: components, allowed dependencies, and every crossing and violation with the file and line that proves it. |
| `deps` | full | `all` | List the dependencies the project declares in its manifests and how many indexed files import each. |
| `licenses` | full | none | Report the licence of each declared third-party dependency from files already on this machine, with its source, evidence path and confidence; a licence not found locally is unknown with the reason. |
| `vulns` | full | `advisories`, `all`, `ignore`, `limit` | Check the declared dependencies against OSV advisories you supply as files in the repository, and say what the index shows about their use. |
| `sbom` | full | `name` | Produce the CycloneDX software bill of materials of the declared dependencies. |
| `tour` | full | `depth`, `limit`, `min_confidence`, `width` | A reading order for an unfamiliar codebase: entry points, then what each calls, breadth first. |
| `adr` | full | `query` | List the architecture decision records the repository keeps, or show the ones matching a number or part of a title. |
| `lessons` | full | `top` | Report what the recorded task lessons say the context keeps missing, and what keeps helping. |
| `events` | full | `broker`, `topic` | List the event bus topics the code publishes to or consumes from, each with its producers and consumers. |
| `upkeep` | full | none | Report what keeps this index current and proven: compiler proof progress, git hooks or watch, Claude Code registration, the estate file and this project's GraphLume processes. |
| `rundiff` | full | `from`, `to` | Compare two runs recorded in this index: definitions, relationships, routes and tables that changed. |
| `stats` | full | none | Report what the current session has used: calls, failures, answer sizes, time, and the cost of the tool definitions. |
| `prompt` | full | `contract`, `expand`, `include_diff`, `max_tokens`, `mode`, `scope_dir`, `task` (required) | Opt-in automatic prompt grounding against the index. |
| `handoff` | full; compact as `action: handoff` | `base`, `budget`, `goal`, `from_pr`, `client` | Token-budgeted handoff from the working tree's diff (or a task brief with `from_pr`): changed definitions (deleted first), their callers, tests to run, and every changed file. |
| `pack` | compact as `action: pack` | `query` (task), `files`, `symbols`, `budget` (older name `max_tokens`), `min_confidence`, `view` | Task context filled to a token budget (default 4000, 200 to 20000) in a fixed order: lines the task cites (`file.go:10-20`, read as they are today), declarations of the touched files, exact and high callers and callees (medium too, low only when `min_confidence` names it), then each symbol's line range (its condensed body with `view: bodies`), then the agent notes about those symbols. Ends with a parts table of what was included and cut, and INCOMPLETE when anything was cut. |
| `note` | `graphlume_edit` as `action: note` (needs edits allowed) | `name` (a symbol; without it the note is about the file in `path`), `path`, `line`, `type` (`note`, `gotcha`, `decision`, `bugfix` or `pattern`), `tags`, `content` (required to store, at most 500 characters), `kind` (`confirm` or `list`) | Store what you learned about a symbol for the next agent, against the symbol's stable identity and the digest of its content today. `pack` and `context` show it after the symbol, framed "agent note, unverified", with a state compared against the symbol on every read (`note_state`): `current` while the symbol is unchanged; `stale` once its body or signature changed, shown led by `[STALE: ...]` and never as current; `orphaned` once no symbol has its identity (deleted, renamed or moved), led by `[ORPHANED: ...]`; `unverified` for a note stored without a digest. `kind: confirm` re-confirms every note (and every `annotate` note) about the symbol against its code now, so a stale note reads current again; check the note first. `kind: list` with `path` lists the notes in that file with their state, orphaned ones included. An index pass keeps a stale note and deletes an orphaned one after 30 days. Notes are carried into an index rebuilt with `init --force` or installed by a pull or import (from an index built on this machine only); the notes a pulled index brings are dropped. At most 20 notes per symbol, oldest dropped. The text is redacted with the stored-text secret filter. A note written with `annotate` carries the same digest and is shown in the `symbol` answer with the same markers; one stored before notes kept digests reads `unverified` until confirmed. |
| `lock` | `graphlume_edit` as `action: lock` (needs edits allowed) | `path` (a file, or a directory ending in `/`), `name` (one symbol of the file), `content` (why, at most 200 characters), `lock_id`, `kind` (`release` or `list`) | Tell the agents in the repository's other worktrees what you are about to change. The answer gives a `lock_id`, which extends the lock, adds a path to it or releases it; no session is kept. A lock covered by another's is refused with the locks in the way. It lasts 30 minutes and is advice: edits, `context`, `handoff`, `prompt` and `impact` with a diff say that code is locked in another worktree, without its note. `graphlume lock` is the same on the command line. |
| `taint` | full | `files`, `max_call_depth`, `max_states_per_source`, `scope` | Call paths from route-bound handlers to command or SQL execution with no sanitizer on the way; leads, never exact. |
| `skeleton` | full; compact as `action: skeleton` | `path` (required) | Alias of `outline`, kept for one release: the same signature-only view of one file, each answer reporting its measured reduction. Call `outline` in new code. |
| `precheck` | full | `file_path` (required), `proposed_content` (required) | Check proposed content in memory before writing it: a Go syntax check; other languages come back unverified, never passed. |
| `scope` | full | `max_files`, `task` (required) | Brief a task before coding: entry files, tests to run, files not to read and hotspots. |
| `dependency` | full | `package` (required), `symbol` (required), `detail` | Look up a third-party dependency symbol's signature and documentation. |
| `stacktrace` | full | `trace` (required) | Resolve a pasted stack trace: each frame owned (definition, declaration, tests), ambiguous (candidates), external or unmatched; the innermost owned frame of the root cause is the primary suspect. |
| `estate` | full | `action` (required), `count_only`, `cursor`, `depth`, `limit`, `min_confidence`, `offset`, `path`, `symbol` | Ask across the repositories of a multi-repository estate: HTTP route links, shared tables and Go module links between members, and callers and impact of `member:symbol` across them. |

## Parameters

### `context`

Call this BEFORE EDITING, before exploring the repository by hand (overview orients; this plans a change). Give it the task in plain English and it returns the minimum set of files, symbols, tests and database tables the change touches, found by walking the call graph rather than by keyword matching. Every item states why it is there, and notable near-misses are listed with why they were excluded. Prefer it over grepping, and over search and symbol unless you are looking up one known symbol. For a vague or plain-English task, pass 3-8 identifier names the code likely uses in expand. Items give file and line range, with no source unless view is bodies; relationships below medium confidence are left out unless min_confidence asks for them.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task` | string | no | The change you are about to make, in plain English, e.g. 'Add idempotency to payment callback processing'. Sentences work better than keywords: it is parsed for intent, not matched literally. Omit it for up to 8 suggested questions. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `expand` | array | no | Up to 12 identifier names the code may use, e.g. ['capturePayment','settle']; weighted below the query's words. |
| `fresh` | boolean | no | Send source in full, even lines already sent this session (e.g. after compaction). |
| `hub_degree_limit` | integer | no | Do not expand THROUGH a symbol with more than this many edges. Default 0 (off). Set it (start at 50) when a result is enormous because the walk crossed a logger, util or base class; pruned symbols are still listed and counted, their neighbours not explored. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `max_files` | integer | no | Cap on returned items (default 20). Raise only if the default answer is genuinely too narrow. |
| `max_tokens` | integer | no | Token budget (characters / 4) to assemble the pack for, 1000 to 64000. Default 2000. A larger budget carries more source and items. The whole answer fits it; next_cursor reads on. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium (default) or low. Pass low to see low ones, or high for proven and strong ones only. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `seeds` | array | no | Up to 10 symbols to start the walk from, whatever the task says: ids, names or qualified names such as 'billing.Process'. A name with several definitions is refused with its candidates: re-send the id or a qualified name. |
| `view` | string | no | 'bodies' serves each item's source. By default an item gives its file and line range only, which an agent reads when it needs the code. |
| `within` | string | no | Only items under this directory or file, e.g. 'src/'. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

The whole answer is held to `max_tokens`: rows, notes, metadata and the size
line. When it does not fit, what gives way is, in order, the notes that only
explain the choice of items (why a candidate was left out), the end of long row
reasons, the end of long notes, the stable block, and then rows from the end of
the ranking. The first line's marker and the notes that say how far to trust the
answer are never dropped, and a note says what was left out. The rows cut are
read with `next_cursor`. A figure under 1000 is raised to 1000 and over 64000
lowered to it, `0` means the default, and the answer says so. The first row is always
sent: when it, the summary and the trust notes alone are more than the budget,
the answer says how many tokens that minimum takes.

The answer also carries a stable block (`stable_context`, and a
`stable_context: prefix_sha256=...` line in the text): the files not to open in
full, generated, vendored, lock or oversized, by path and size across the index
and by header for the pack's own files. It is sorted by path, at most 20 with
the total, laid out stable tiers first, and the same bytes with the same hash on
every call against the same index. A failed read is a note, never an empty list.
When another worktree of the repository edits one of the pack's files, the
answer says so; see [Sibling worktrees](#sibling-worktrees).
When this caller looks stuck (the same call repeated, its last calls failing),
the answer carries an `escalation` block; see [Escalation](#escalation).

The block also names the pack's files that rank among the repository's top
change hotspots over the last 200 commits, as `scope`'s does. Reading that
history can take seconds, so `context` waits at most 25 ms for it. A ranking
that is not ready by then is left out of that answer with a note saying so,
and carries on in the background. Calls that arrive meanwhile share it. The
finished ranking is cached for the repository's HEAD and the index run, so the
next call carries the advisories at no cost. HEAD is read from `.git/HEAD` and
the refs, through a linked worktree's git directory, with no git executable
needed. `git rev-parse` is asked only for a layout the files cannot settle,
such as reftable. A new commit at HEAD ranks again.

Where the user has enabled semantic search, a symbol whose text is near the task
by meaning can also seed the walk, but only when one task word in its own text
or its file corroborates it: similarity is one signal, and two are needed, as
two distinct words are for a text match. Such an item is tagged
`discovery_mode=semantic_seed` and carries no confidence: similarity is a way of
finding it, not a relationship. What the walk reaches from it keeps its own edge
confidence. If the stored vectors cannot answer, the pack is the lexical one with
a note. `prompt` grounding builds its pack the same way.

This use of semantic search in `context` and `prompt` is experimental and off by
default, even with semantic search enabled: the recall gate passed for `search`
and not for context packs. It is turned on in the user config with
`semantic.experimental_context: true` (or `graphlume context
--experimental-semantic` for one command).

`expand` takes the calling agent's guesses at the names the code uses: for "where
do we charge the card", `["capturePayment", "settle", "billing"]`. No model and no
network are involved; the terms are searched as text, as the task's words are,
with semantic search on or off. At most 12 are used, each 2 to 64 letters, digits
or `_ . - /`; operators, repeats, respellings (`capture_payment` of
`capturePayment`) and words already in the task are dropped, and one note says
how many and why. An expand term counts as half a task word: a file matching one
task word and one expand term is still not enough, so a single-word coincidence
stays out, and a file only expand terms match needs two of them. An item admitted
only because of them is tagged `discovery_mode=agent_expansion` and carries no
confidence; its reason lists the expand terms it matched, and so does every other
item's that matched any. Having no confidence, such an item is below `context`'s
default floor (`medium`), as a text match is; pass `min_confidence: low` to see
it. Up to four such files can start the graph walk, and what the walk reaches
keeps its own edge confidence. `prompt` grounding takes the same `expand`.

### `overview`

Call this to ORIENT in a repository you do not know yet; to start a task, call context instead. Reports what the project is, how much of it is indexed, its languages, and how much of the code GraphLume could resolve. The resolution figure is the important one: it says whether relationship answers for this repo are trustworthy or mostly inferred. Do not guess at coverage — this tool states it.

No parameters.

### `search`

Full-text search across indexed source. Prefer it over your own grep: it returns the paths of the matching files, best match first, at a fraction of the context. Use it when you know roughly what you are looking for but not where it lives, and to confirm any relationship result that came back empty, incomplete or low-confidence. For a vague or plain-English query, pass 3-8 identifier names the code likely uses in expand.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `query` | string | yes | Search terms. Matches identifiers and code text; camelCase names match by their parts ('callback' finds handleCallback). Punctuation separates words: 'errors.New' finds the two side by side. |
| `expand` | array | no | Up to 12 identifier names the code may use, e.g. ['capturePayment','settle']; weighted below the query's words. |
| `limit` | integer | no | Most files to return. Default 20, maximum 200. |
| `within` | string | no | Only files under this directory or file, e.g. 'src/'. |
| `lang` | string | no | Only files in this language, e.g. 'go' or 'python'. |
| `offset` | integer | no | Files to skip. The answer says when more match. |
| `mode` | string | no | lexical (full text), semantic (symbols by meaning, tests included) or hybrid (both, fused). Default hybrid if semantic search is enabled, else lexical. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

When the query is a phrase in plain words and fewer than 5 files hold all of it, a lexical search also lists up to 10 definitions whose name, comment or body uses some of the words (`validate webhook signatures`), counting a word's other forms and a small fixed list of synonyms, and ranks them with the calls between them. No model is used. A definition whose own text does not match, found only by calls to two or more that do, says so. Test files count only when the query asks for tests.

`mode` matters only where the user has enabled semantic search (`graphlume semantic enable`, in a terminal; no tool can enable it or fetch its model). Without it every mode is a lexical search, and the answer says so. `hybrid` fuses the full-text ranking with the semantic one by reciprocal rank and returns files; `semantic` returns symbols. The semantic ranking in `hybrid` leaves out the symbols of test files unless the query names tests (a word such as `test`, `tests` or `spec`, also inside an identifier like `CallbackControllerTest`): in the recall harness that raised hybrid recall@5 from 52.5 to 57.5 on GraphLume and from 39.0 to 47.5 on a private 17,730-file corpus, and left the payment fixture at 87.5. `semantic` ranks test files' symbols too. A result found only by meaning is tagged `discovery_mode=semantic_seed` and carries no confidence: it is a lead to verify, never a relationship. If the stored vectors cannot answer (made by another model, say), the answer is the lexical one with one note.

`expand` adds a ranked list of the files the caller's guessed identifier names
match, validated as for `context`, and fuses it with the full-text list (and the
semantic one in `hybrid`) by weighted reciprocal rank, at 0.6 of the full-text
weight. A file only the expand terms find is listed only when it matches two of
them, and is tagged `discovery_mode=agent_expansion`; every row says which expand
terms it matched. `mode: semantic` ranks symbols by meaning alone and does not
search them, and says so.

Where lists are fused (`hybrid`, or any mode with `expand`), a file that holds
part of the working-tree diff ranks higher: a definition the diff changes, as
`handoff` maps it onto the index, or one a resolved call edge joins to one. A
vendored or generated file ranks lower. Neither changes a confidence, and a
file with no callers is never ranked down for it. `context` weighs the diff
the same way when it fuses semantic or `expand` candidates, and also ranks up
an exported definition something calls and down one an explicit marker
(`@Deprecated`, `// Deprecated:`, a `@deprecated` doc tag,
`@warnings.deprecated`) deprecates.

### `symbol`

Locate a symbol's definition by name. Faster and more precise than search when you know the identifier. Every definition of the name is listed with its file and line; when there are several, pass one row's `path` and `line` to the other tools to choose it. If this returns nothing, the symbol may still exist under another name or in an unindexed file — fall back to search rather than concluding it is absent.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | no | Symbol name, e.g. 'TransactionService'. Omit it and pass within and/or kind to list the definitions there, paged. |
| `kind` | string | no | Only this kind: class, interface, function, method, field, constant, type_alias. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `match` | string | no | exact (default: the whole name, not a substring), prefix or fuzzy (prefix, substring and near-miss spellings, best first). |
| `within` | string | no | Only definitions in this file or directory, e.g. 'src/'. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

### `definition`

Get a symbol's definition with a bounded source excerpt and its immediate relationships. Call this after symbol instead of reading the whole file. A truncated excerpt says so; `whole: true` returns the full body.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name, e.g. 'updateStatus'. |
| `fresh` | boolean | no | Send source in full, even lines already sent this session (e.g. after compaction). |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `whole` | boolean | no | Every line of the definition, not an excerpt. |

With `whole: true`, and as `action: read_symbol` on the front door, the answer
is every line of the one definition named, read from the file on disk, and a
`symbol_hash`. The file must hold the bytes the index read (`stale_index`
otherwise), so the lines are never another symbol's. Pass the hash back as
`symbol_hash` to an edit action and the edit is refused (`symbol_changed`) if
the symbol was changed in between. A symbol longer than one answer (about 20
KB) is cut, kept whole, and the answer names the `sandbox_id` to read on with.

`symbol`, `definition`, `explore` and `context` also list the documents that
name a definition, after it: an ADR as an item of kind `decision` (its title as
the name, the record's file, `status:` and `date:` in the excerpt), and an
OpenAPI operation as `api_operation` (method and path, `operationId:` in the
excerpt), for the handler serving it or the type its request or response
schema names. An ADR's link is `high` when it names an indexed file's exact
path or a name one definition has, and `low` for each of up to three
definitions sharing a name; `low` links are left out unless `min_confidence:
low` is passed. An operation's link to a handler is `high` when method and
path are written alike and `medium` when only the folded template matches. These
links carry source `documentation`: the document states them, which is
evidence about the text, not proof about the code; confidence tiers and
`min_confidence` apply to them as to any other edge.

When a row of `symbol` or `definition` is in a generated file, the answer also carries `redirects`: one per source the file's header names (`// Code generated ... DO NOT EDIT.` with `// source: user/v1/user.proto`, protoc's `Generated by the protocol buffer compiler`, sqlc, mockgen, OpenAPI Generator, `@generated`). Each says which indexed file to edit instead (`status: resolved`, with `to`, `match` and a confidence that is `high` or `medium`, never `exact`), or why none was chosen: `ambiguous` (several indexed files end with the source path; `candidates` lists them), `unresolved` (no indexed file matches; the source may be outside the repository or excluded) or `unnamed` (the header names no source). The text answer prints each as a `redirect:` line above the rows. The definition itself is still the answer.

### `references`

Find where a symbol is used. Every result carries a confidence tier: 'exact' is compiler-proven; 'high', 'medium' and 'low' are inferred and may be wrong. Pass min_confidence='high' when a wrong result costs more than a missing one. CRITICAL: an EMPTY result is ambiguous — nothing may reference this symbol, or GraphLume could not resolve the references that exist. Never conclude a symbol is unused from an empty result; confirm with search.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name whose relationships you want. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `exclude_tests` | boolean | no | Leave out sites in test files; the first line and verdict then describe the rest. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `limit` | integer | no | Most rows to return. Default 25, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `within` | string | no | Only sites in this file or directory (e.g. 'src/'); the first line and verdict then describe those alone. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

#### `writers` (front-door action)

A front-door action of the `compact` profile: who writes a field or a module-level variable. It lists the assignment sites (`x.f = v`, `x.f += v`, `x.f++`, `v = ...`) recorded as WRITES edges, with the same `name`, `path`, `line`, `min_confidence` and paging arguments as `references`. Reads are not listed; `references` has them. Written for Go, TypeScript, TSX and JavaScript.

### `callers`

Find the functions and methods that call a symbol — the callers, not merely the files mentioning it. Use before changing a signature or behaviour. Every result carries a confidence tier: 'exact' is compiler-proven; 'high', 'medium' and 'low' are inferred and may be wrong. Pass min_confidence='high' for only the bindings GraphLume can defend. CRITICAL: an EMPTY result is ambiguous and unresolved calls are reported separately, so absence of callers here is NOT evidence the symbol is dead. Confirm with search before deleting anything.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name whose relationships you want. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `exclude_tests` | boolean | no | Leave out sites in test files; the first line and verdict then describe the rest. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `limit` | integer | no | Most rows to return. Default 25, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `within` | string | no | Only sites in this file or directory (e.g. 'src/'); the first line and verdict then describe those alone. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

### `tests`

Find the tests covering a symbol, and which signal found each one — a proven call edge is far stronger evidence than a matching filename, and the response names which you got. Use before changing behaviour, to know what to run. A symbol reported as untested is a positive finding, not silence; when the calls to the symbol could not be bound the answer says UNKNOWN instead, and means it.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `changed` | string | no | Instead of one symbol: 'WORKTREE' finds the tests that reach any symbol in the files git reports changed in the working tree (tracked files only). |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `files` | array | no | Instead of one symbol: files (repo-relative) whose symbols' tests to find. The answer lists each test that reaches any symbol defined in them once, strongest evidence first. |
| `hub_degree_limit` | integer | no | Do not expand THROUGH a symbol with more than this many edges. Default 0 (off). Set it (start at 50) when a result is enormous because the walk crossed a logger, util or base class; pruned symbols are still listed and counted, their neighbours not explored. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `max_depth` | integer | no | Most calls between a test and the symbol, 1 to 8. 1 lists the tests that call it directly; 2 adds tests that call a function that calls it. Default 4. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `symbol` | string | no | The symbol whose tests to find, e.g. 'updateStatus'. Required unless files or changed is given. |

### `impact`

Before changing a symbol, find out what depends on it. Separates DIRECT callers (a proven call edge) from INDIRECT reach and from dispatch rows the runtime MAY execute but no call site proves, and names what it CANNOT see — dynamic dispatch, unresolved references, traversal limits. The risk level is 'unknown', never 'low', when the callers could not be determined, and the first line says so. The result is a LOWER BOUND: treat an empty or short result as 'nothing found', never as proof that changing the symbol is safe. Before a signature change, pass enumerate: true for every direct site at every confidence, bucketed compiler_proven (exact), review_required (high, medium) and low_confidence (low, listed, never dropped), with a count per bucket. Before an edit, mode dry_run with planned_symbols and planned_files names the callers to update, routes, tables, configuration keys, governing policy rules, sibling worktree conflicts and the minimal test command in one answer.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `symbol` | string | no | The symbol you are about to change, e.g. 'updateStatus' or 'TransactionService'. Required unless mode is dry_run. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `exclude_tests` | boolean | no | Leave out direct and indirect callers whose own file is a test file. The risk score and the tests list are still judged on the whole walk. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `enumerate` | boolean | no | List every direct site of the symbol at every confidence, in three buckets: compiler_proven (exact), review_required (high, medium) and low_confidence (low, never dropped), with a count per bucket. Paged by limit and offset. |
| `hub_degree_limit` | integer | no | Do not expand THROUGH a symbol with more than this many edges. Default 0 (off). Set it (start at 50) when a result is enormous because the walk crossed a logger, util or base class; pruned symbols are still listed and counted, their neighbours not explored. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to follow: exact, high, medium or low. Default medium, so low relationships (a hint that the name exists, not a defended binding) are left out and counted; pass 'low' to walk them too, or 'high' when the result will gate an automated change. |
| `mode` | string | no | Empty for the blast radius of symbol. 'dry_run' checks a planned edit before it is made: pass planned_symbols and planned_files, and the answer combines the proven and high callers to update, the routes served or called, the tables and configuration keys touched, the policy rules governing the files, sibling worktrees editing them and the minimal test command. A planned target the index lacks is reported as not in index (new, excluded, or misspelled). |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `planned_files` | array | no | With mode dry_run: files the edit will change, relative to the project root. |
| `planned_symbols` | array | no | With mode dry_run: the symbols the edit will change, by name or qualified name. |

### `coverage`

Ask this when a callers, references or impact result came back shorter than you expected, BEFORE concluding anything from it. It reports how many of this index's references were actually bound to a definition, and names the two populations excluded from that rate: the ambiguous ones, where several definitions matched and GraphLume refused to guess, and the ones that matched nothing here at all, which are mostly library calls. A low figure means every relationship answer from this index is a LOWER BOUND drawn from a minority of the evidence — an empty result then tells you about the index, not about the code — and the response names the command that raises it. Takes no arguments.

No parameters.

### `rename`

Plan a symbol rename. Returns the edit SITES — a file and a line each, with no column — split into 'apply' (confidence 'exact': a compiler proved the binding) and 'review' (GraphLume inferred the binding and may be wrong). You must locate the identifier on each line yourself; a line may contain it more than once or as part of a longer name. WRITES NOTHING. The plan is never complete: references GraphLume could not resolve are absent and are not reported as absent, so after applying it, run search for the old name to find bindings that were missed entirely.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol to rename. |
| `new_name` | string | yes | The replacement identifier. Used only to render the plan; nothing is written. |
| `estate` | boolean | no | Plan the rename across the estate: one plan per other repository that calls the symbol through a Go module link, found through the estate tool. Needs member. With apply=true (and editing enabled) each repository gets a local branch and a patch; nothing is checked out and nothing is pushed. The estate tool's action 'changesets' tracks them. |
| `member` | string | no | For estate: the estate member that defines the symbol, as named in the estate file. |
| `allow_heuristic` | boolean | no | Also write the review-half sites (bound by a heuristic, not proven). Set it on the preview to include them in the plan_token and again on apply; without it only proven sites are written and a token that includes heuristic sites is refused. |
| `apply` | boolean | no | Write the previewed edits. Requires plan_token from a preview of this rename; needs editing enabled. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `plan_token` | string | no | The single-use token a preview returned (valid 15 minutes). With apply, writes exactly the sites that preview listed under apply, after re-checking each file is unchanged. |

### `endpoints`

List the HTTP endpoints this service exposes, with the handler that serves each one and where it is declared. Routes are recognised from the framework's own syntax — a Spring annotation, a Go router registration, a FastAPI or Flask decorator, an Express member call — never from a string that merely looks like a path, which is what keeps a log message mentioning 'GET /users' out of the result. Pass method to filter to one HTTP verb, query to match part of a path or handler name, within to keep one folder; the answer is paged (limit, offset, next_offset) and states the total. An OpenAPI spec's operations no route serves are listed as spec_operation. NOT covered: GraphQL schemas, gRPC service definitions and API-gateway configuration — a service defined entirely in those reports no endpoints here, which is a coverage limit, not a finding about the code. Prefer this over grepping route decorators by hand.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `method` | string | no | Filter to one HTTP method, e.g. GET. Case-insensitive. |
| `query` | string | no | Keep only endpoints whose method and path, or handler name, contain this text, e.g. '/orders'. Case-insensitive. |
| `within` | string | no | Keep only endpoints declared in this file or under this directory, e.g. 'services/billing/'. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |

Without arguments the answer is what it always was: the first 50 routes. `page.total` is how many match, and `page.next_offset` is the offset that reads on (see [Paging](#paging)).

When the repository has an OpenAPI or Swagger document, the answer also says
where it and the code disagree: each operation no route serves is an item of
kind `spec_operation` (the spec's file and line, its `operationId` in the
excerpt), a route the spec does not declare has `not in the OpenAPI spec` in
its `why`, and a note gives both counts. A route matches an operation by method
and path with parameters folded (`{id}`, `:id` and `<int:id>` are one), with or
without the spec's `basePath` or server path in front.
A spec judges only the routes in its scope: under its base path when it
declares one, else in its service directory (the nearest directory above the
spec that holds a route, or the whole repository), so in a monorepo each
service's spec judges that service alone and a route no spec covers is not
reported.

### `tables`

Report which code reads and which code writes each database table, with per-table read/write counts. Pass table to look up one table by name, query to match part of a name, or within to count only the code in one folder; the answer is paged (limit, offset, next_offset) and states the total. READ and WRITE are counted separately: 'what touches this table' is a weaker question than 'what writes it', and the second is the one to check before changing a column. A table no migration here declares is still reported — that is the normal shape of a service reading a database another service owns. Some statements are assembled at run time; the response says how many, because whether that exact statement executes as written cannot be established by a static read. With table, the answer also lists the table's columns as each schema source states them: high for a schema.sql or structure.sql snapshot, a Prisma model or an ORM entity; medium for a column a migration creates or adds and low for one it alters, drops or renames away, both with the caveat incremental_migrations_not_replayed, since migrations are read one by one and never replayed. Prefer this over grepping for SQL string literals or ORM calls: those are exactly the queries this scan may also miss, and this tool says so instead of reporting a false all-clear.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `table` | string | no | Filter to one table name. Case-insensitive. |
| `query` | string | no | Keep only tables whose name contains this text, e.g. 'order'. Case-insensitive. |
| `within` | string | no | Count only the reads and writes made by code in this file or under this directory, e.g. 'services/billing/'. A table no code there touches is left out. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |

### `config`

Look up one configuration key by name: where it is declared and how many places read it, joined into a single mismatch check. Without key it lists every key, a page at a time, each with where it is declared, how often it is read and its status (undeclared, unread or declared), undeclared first; filter with query and status. The two findings worth acting on are a key READ but nowhere DECLARED — the way a service fails at start-up — and a key declared and never read, which is either dead configuration or a lookup this scan cannot see. VALUES ARE NEVER READ: no field in the response can hold one, so a wrong redaction rule cannot leak one either; a key whose name looks like a credential is labelled sensitive by name alone. With key it lists every declaration and every reader (site, symbol, confidence). Declarations come from .env, YAML, JSON, TOML, .properties, container environments, Terraform variables and Helm values; a key assembled at run time is not seen, which is a coverage limit, not a finding. Prefer this over grepping for the key string.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `key` | string | no | The configuration key to look up, e.g. DATABASE_URL. Omit it to list every key, a page at a time. |
| `query` | string | no | Listing only: keep keys whose name contains this text. Case-insensitive. |
| `status` | string | no | Listing only: keep keys in one state: undeclared (read, declared nowhere), unread (declared, read by no code) or declared (declared and read). |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |

With a key the answer is unchanged. Without one, each row is a `config_key` item whose `why` starts with its status: `undeclared: 3 read(s), declared nowhere; read at <file>:<line>`, `unread: declared in <file>:<line>, ...` or `declared: 2 read(s); declared in <file>:<line>`. The summary counts each status; `page.total` is how many rows match.

### `outline`

Get a token-efficient structural outline of a source file by pruning implementation bodies while preserving all imports, types, interfaces, structs, function signatures, and the first line of each comment. Use this instead of reading an entire large file when you only need to inspect declarations, API contracts, or symbol signatures. The answer reports the reduction it measured.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | yes | File path to outline (relative to repo root or absolute). Prunes implementation bodies to reduce token size while preserving all types, structs, interfaces, signatures, and the first line of each comment. Files outside the repository and files under `.graphlume/` or `.git/` are refused. |

### `compress_diff`

Compress unified git diffs into structured, token-efficient representations. Strips redundant index hashes and file timestamps, extracts enclosing symbol headers, and collapses unchanged context runs to minimize context token usage. Use this when analyzing pull requests, patches, or git diffs to preserve context window space.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `diff` | string | yes | Unified diff text (e.g. git diff output) to compress into a structured, token-efficient representation. |

### `diff`

Alias of compress_diff, kept for one release so a client that learnt the old name keeps working: it compresses a unified git diff in the same way. Call compress_diff in new code.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `diff` | string | yes | Unified diff text (e.g. git diff output) to compress into a structured, token-efficient representation. |

### `plan`

Generate an ordered change plan for a symbol: the direct callers the index bound, a risk level, the test files found to cover it, and the steps in order. Use it before modifying or refactoring existing code. The callers are the ones GraphLume could bind: when they could not be determined the risk is 'unknown' and the first line says so.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `symbol` | string | yes | The symbol you are about to change, e.g. 'updateStatus' or 'TransactionService'. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `hub_degree_limit` | integer | no | Do not expand THROUGH a symbol with more than this many edges. Default 0 (off). Set it (start at 50) when a result is enormous because the walk crossed a logger, util or base class; pruned symbols are still listed and counted, their neighbours not explored. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |

### `blindspots`

Audit the repository for code intelligence blindspots and hidden risks. Detects unresolved external and internal calls, untested critical functions with high fan-in, unmapped HTTP endpoints, orphan database tables, missing config declarations, and unparsed files. Use this to audit codebase health and find coverage gaps.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `kind` | string | no | Keep one category, a page at a time: unresolved_call, untested_critical, unmapped_endpoint, orphan_table, missing_config or unparsed_file. Omit it for every category. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |

Without arguments the answer is unchanged: every category, the rows over the answer's bound counted per category under `omitted`. With `kind` (or `limit` or `offset`) it lists that category's findings a page at a time, and `page.total` is how many there are (each category stops at 50).

### `explore`

Deep-dive on a symbol in one call: its definition (whole when 80 lines or fewer), covering tests, upstream callers (each with a confidence tier: 'exact' is compiler-proven; 'high', 'medium', 'low' are inferred), downstream callees, blast-radius impact reach and linked HTTP routes. An empty callers result is ambiguous and does not prove absence of callers; confirm with search.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name to explore. |
| `fresh` | boolean | no | Send source in full, even lines already sent this session (e.g. after compaction). |
| `limit` | integer | no | Maximum callers/callees to return (default 10). |
| `line` | integer | no | 1-based line number for precise symbol selection. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `path` | string | no | File path to disambiguate symbol. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

A definition of 80 lines and 4,000 bytes or fewer is read from the file on disk
once its bytes match the index, and the first line then says `Its excerpt is the
whole source` with the `symbol_hash` that the symbol editors take, so an edit needs
no `read_symbol` in between. A longer one, or one whose file has changed, shows
its opening lines and a note says how many there are.

### `changes`

Find out what a range of commits puts at risk: the symbols the change touched, everything those can reach, and the tests among them. Use it to review a branch or a pull request before merging, or to check your own work before you push — pass the base branch and, optionally, the head. Changed symbols are listed first, then the tests that reach them (run those first), then the other code within reach, each with its confidence tier. It reads the index as built: if the index is older than the head of the range, symbols added since are missing and the response says so. To ask about ONE symbol, use impact. Needs a git repository.

Through the single `graphlume` tool, `action=changes` with `view=review` is the review view, as on this tool: `name` may be left out and `budget` is the budget. `kind` stays the list filter; `kind=review` is refused.

`budget` bounds the whole answer in either view, the header included, the way `context`'s `max_tokens` does. 200 to 20000 is accepted and anything else refused. The review view takes 4000 when none is given; the plain list then has no budget and returns a page of 50. A header of trust notes can be more than a small budget: the first row is sent anyway, and the answer says how many tokens that minimum takes. The rows cut, by the budget or the page, are read with `next_cursor` in both views. A caller is flagged BROKEN CALLER only on an exact or high edge, when its callee's declaration line changed or its file was deleted (a renamed file alone flags nothing); a medium or low caller in the same position is listed with `verify`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `base` | string | no | The revision the change starts from: a branch, tag or commit, e.g. 'main' or 'origin/main'. Required, except with view review (default: the merge-base with the default branch). |
| `budget` | integer | no | Estimated token budget for the whole answer (200 to 20000; view review defaults to 4000). The least relevant rows are cut first; next_cursor reads them. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `head` | string | no | The revision the change ends at. Default 'HEAD'. WORKTREE: also what is edited and not yet committed. STAGED: also what is staged. |
| `kind` | string | no | Return only one list, to page through it with limit and offset: changed (the changed symbols), file (every changed file), reached (code that depends on the changes, tests excluded) or test (tests that reach them). Default: all lists together. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `min_confidence` | string | no | Lowest confidence to follow: exact, high, medium or low. Default medium. Use 'high' when the result will gate a merge. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `view` | string | no | Set 'review' for one answer a reviewer reads: changed symbols with their changed lines, callers (a caller left behind by a changed declaration is flagged BROKEN CALLER) and covering tests. base then defaults to the merge-base with the default branch. |

### `patch`

Dry-run a change before writing it: pass a unified diff (one or more files), or one file's path and full new content. Lists the callers that removed or re-signed definitions would break, and for Go type-checks the patched packages and their importers in memory and names every line that would stop compiling. Nothing is written.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `content` | string | no | The proposed full file content to dry-run speculatively in memory. With path; or pass diff instead. |
| `diff` | string | no | A unified diff (git diff, diff -u) of one or more files, applied in memory to the working tree. Use instead of path and content. |
| `path` | string | no | File path of the file being modified, e.g. 'internal/service.go'. With content; or pass diff instead. |

### `preview_edit`

Preview one file's edit before writing it: pass the file's path and the full content you propose. Lists the callers the change would break (removed definitions, changed parameter counts) and, for Go, every line that would stop compiling. Nothing is written to disk.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `content` | string | yes | The proposed full content of the file. It is analysed in memory and never written. |
| `path` | string | yes | File path of the file you are about to change, relative to the project root, e.g. 'internal/service.go'. |

### `owners`

Find who has recent context on the code a change would touch: the people who have lately changed the symbols a change to this one can reach, ranked by how much of that code they have worked on. Use it to suggest a reviewer for a pull request, or to find who to ask before changing unfamiliar code. It reports who CHANGED the code recently, read from git history, and not who owns it or must approve it: someone in CODEOWNERS may be absent. Names only; email addresses are never returned. Needs a git repository.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `symbol` | string | yes | The symbol you are changing, e.g. 'updateStatus' or 'TransactionService'. |
| `limit` | integer | no | Most people to list. Default 5. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `months` | integer | no | How many months of history to read, counted back from the newest commit. Default 12 (at most 5000 commits). |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |

### `callees`

List what a symbol calls: the definitions inside this repository that its body invokes, each with the file and line of the call and how the binding was established (exact, high, medium or low). Use it to read a function's dependencies without opening the file, or to walk down from an entry point. It lists only calls the index could bind to a definition HERE: calls into libraries and the standard library never appear, so an empty or short result means 'nothing bound inside this repository', not 'calls nothing'. For the opposite direction use callers.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name whose relationships you want. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

### `implementations`

List a type's hierarchy in both directions: what implements or extends it, directly or through other subtypes, and what it implements or extends itself. Use it before changing an interface, an abstract method or a base class, when the callers of the declaration are not the whole story because the work happens in the types built on it. Each row carries its confidence tier; exact means a compiler index proved the relationship. Only DECLARED relationships are visible from syntax, so a Go type that satisfies an interface without naming it is absent until a compiler index is imported — an empty result means none declared, not none exist.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Symbol name whose relationships you want. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `direct_only` | boolean | no | Only direct subtypes. Default false: also those reached through other subtypes, direct ones first. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `line` | integer | no | Line the definition starts on, to choose among overloads. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |
| `path` | string | no | File or directory of the definition, to choose between namesakes. |
| `fields` | array | no | Project only these item fields (e.g. symbol, path, line, why, excerpt), to save tokens. |

### `trace`

Find how one symbol reaches another: the shortest chains of calls and references from 'from' to 'to', hop by hop, each hop with its file, line and confidence. Use it to answer 'how does this request end up writing that table', to confirm a suspected dependency before a refactor, or to explain a blast radius entry you did not expect. Only the SHORTEST routes are returned, at most three. No route found is not proof of independence: one unresolved call or interface dispatch along the way breaks the chain, and the response says so.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `from` | string | yes | Symbol the path starts at, e.g. 'handleCallback'. |
| `to` | string | no | Symbol the path should reach, e.g. 'saveTransaction'. Required unless member is set. |
| `exclude` | array | no | Symbol names to exclude from paths. |
| `from_line` | integer | no | Line the 'from' definition starts on. |
| `from_path` | string | no | File or directory of the 'from' definition, when several symbols share the name. |
| `kinds` | array | no | Edge kinds to traverse (e.g. ['calls']). |
| `max_depth` | integer | no | Longest route to look for, in hops. Default 6. Raise it only if the answer was 'no route found' and you expect a long one. |
| `member` | string | no | Trace across repositories: the estate member that holds 'from'. Follows its HTTP calls to the routes and handlers they reach in other members, and on from those handlers. 'to' then only narrows the answer to routes ending at that handler. Needs an estate. |
| `min_confidence` | string | no | Confidence floor: exact, high, medium, or low. |
| `through` | array | no | Further symbols the path must pass through, in order, after 'via' (at most 3; each must name one definition). |
| `to_line` | integer | no | Line the 'to' definition starts on. |
| `to_path` | string | no | File or directory of the 'to' definition, when several symbols share the name. |
| `via` | string | no | Intermediate symbol the path must pass through. |
| `via_line` | integer | no | Line the 'via' definition starts on. |
| `via_path` | string | no | File path of the 'via' definition. |

### `deadcode`

List definitions that nothing in the index calls or references, graded by how far that can be trusted. 'likely' means the definition is known to be unexported, its file parsed cleanly, no unbound reference anywhere is spelled like it and its name appears nowhere else in the source text; 'possible' means one of those could not be ruled out, and the row says which. Export status is known for Go only, so in other languages nothing is graded better than 'possible'. Only 'likely' is returned unless you ask. Use it to find cleanup candidates or to check whether code you are about to maintain is reachable at all. NEVER delete on this evidence alone: reflection, dependency injection, framework registration and other repositories all reach code without a reference this index can bind, so search for the name first. Tests, entry points and, by default, exported definitions are left out.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `include_exported` | boolean | no | Also report exported definitions, which are never better than 'possible'. Default false: in a library the whole public API has no caller in the index. |
| `include_test_only` | boolean | no | Also list definitions that DO have callers, every one of them in a test file. They come in their own section, always 'possible' and never 'likely': production code only its tests keep alive is a judgement call, not unused code. Default false: it is a second pass over the index. |
| `limit` | integer | no | Most candidates to return. Default 25. |
| `min_certainty` | string | no | 'likely' (the default) returns only candidates where every ordinary reason for a missing caller was ruled out. 'possible' adds the rest, which are mostly uses the index could not bind: search before trusting any of them. |
| `path` | string | no | Only report definitions in files under this path prefix, e.g. 'internal/billing/'. |

### `deprecated`

List the definitions their authors marked deprecated (a Go 'Deprecated:' paragraph, @Deprecated, JSDoc @deprecated, C# [Obsolete], Rust #[deprecated], Python warnings.deprecated) and, under each, the callers the index still holds, graded by confidence tier. Use it to plan a migration off an old API or to check that nothing new started using one. A use the index cannot bind (reflection, another repository) is not listed, so no caller shown does not mean none exists.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `limit` | integer | no | Most deprecated definitions to return. Default 25. |
| `min_confidence` | string | no | Weakest caller to count: exact, high, medium or low. Default: every tier is counted and reported. |
| `path` | string | no | Only report definitions in files under this path prefix, e.g. 'internal/billing/'. |

### `hotspots`

Rank files by how often they change against how much code they hold, from recent git history, and list for each the files that are usually committed with it. Use it to decide where a refactor pays back, to see where review attention should go, and — through 'changes with' — to find files coupled to the one you are editing even though no call or import connects them, which is a dependency impact cannot see. The score is relative to this repository and this commit window; it orders the list and is not a quality measurement. Needs a git repository.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `commits` | integer | no | How many recent commits to read. Default 500. |
| `include_tests` | boolean | no | Also rank test files. Default false: tests change with the code they cover. |
| `limit` | integer | no | Most files to return. Default 10. |
| `path` | string | no | Only rank files under this path prefix. |

### `busfactor`

Lists the directories where recent work is concentrated in the fewest people,
most concentrated first. The bus factor of a directory is the smallest number
of people whose commits make up at least half of the commits that touched it in
the history read; one means a single person made half or more of them.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | no | Only measure files under this path prefix, e.g. 'internal/billing/'. |
| `months` | integer | no | How many months of history to measure, counted back from the newest commit. Default 12. |
| `commits` | integer | no | The most recent commits to read to cover those months (the commit budget). Default 5000, which is also the maximum. |
| `limit` | integer | no | Most directories to return. Default 15, maximum 200. |
| `offset` | integer | no | Directories to skip, for the next page. The answer names the next offset when more measured directories exist. |
| `min_commits` | integer | no | Fewest commits a directory needs before it is measured. Default 5. Directories below it are counted in the answer, not listed. |
| `depth` | integer | no | Group by the first N path segments instead of by each file's own directory, e.g. 1 for top-level directories. Default 0. |
| `files` | boolean | no | Measure each file instead of each directory. Default false. |

Each row gives the bus factor, the commits and distinct author names behind it,
the largest contributors with their shares, and for the largest the date of
their last change there and how many days before the newest commit read that
was. The summary gives the same figure for every commit read taken together.

What the answer always states:

- the window: the months asked for (12 by default, counted back from the newest
  commit), how many commits fell inside it, the dates they span, and whether the
  commit budget ran out before the whole period was read. The structured answer
  carries the same in `history_window` (`months`, `since`, `from`, `to`,
  `commits`, `budget`, `covered`), and `page` gives the measured total and the
  next offset;
- how many directories had too few commits to measure. Those are unmeasured, not
  low risk, and an empty list means nothing could be measured;
- how many directories the history touched that the index does not hold;
- that it counts who changed the code, not who understands it;
- that a shallow clone or a squash-merge workflow distorts the figures. On a
  shallow clone it says so in a note of its own, with how many commits the
  clone holds. `hotspots` and `owners` say the same.

People are the author names git recorded, exactly as spelled. Names are never
merged: when two names committed from one address the answer names both and
leaves them apart. No email address is returned, in the text or the structured
result. Without a git repository the tool answers that nothing was measured; it
does not fail. Command: `graphlume bus-factor`.

### `communities`

Groups the repository's files into communities: sets of files whose calls and
references run between each other more than they run outwards. Use it to see how
an unfamiliar repository divides, or to find the files that belong with the one
about to change.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | no | Only group files under this path prefix. Relationships that leave the prefix are counted and not followed. |
| `limit` | integer | no | Most communities to return, largest first. Default 8. |
| `members` | integer | no | Most files to list for each community, most referenced first. Default 5. |
| `min_confidence` | string | no | Weakest relationship that links two files: exact, high, medium or low. Default medium. |

Each community is one `community` row followed by its `member` rows.

| Part of the row | Meaning |
|---|---|
| Name | The label: the directory every member is under, or, when they share none, the most-referenced member. The row says which. |
| Path | The community's id: its first member in path order. A real file, and the same on every call over the same index, whatever `limit` and `members` are. |
| Reason | Size, the directory holding most of it, relationships inside against relationships crossing its boundary, and how many members are not listed. |

What the answer does not claim, and says so each time:

- A community describes how the indexed code refers to itself. It is not a
  declared architecture.
- Only relationships the index bound are counted. A reference it could not bind
  is a missing link, so files that work together can be reported apart or in no
  community. The answer states how many references are unbound.
- Low-confidence relationships are left out by default, because one wrong name
  match can merge unrelated groups. The answer counts what was left out;
  `min_confidence: low` counts them.
- Files in no community are counted, not listed. Unlinked is not unused.

Bounds: a community and each listed member are one item each, and an answer
holds at most 50, so `members` is reduced when `limit` is large and the answer
says by how much. A file graph of more than 250,000 file-to-file links is not
partitioned: the answer is empty, marked truncated, and asks for a `path`.

The partition is deterministic label propagation over the file graph; no model
and no randomness is involved. Command: `graphlume communities`.

### `graph`

Execute a guarded, read-only SQL query against the repository's code graph (tables: `symbols`, `edges_v`, `files`, `file_edges`, `file_symbols`, `references`, `http_routes`, `data_access`). `edges_v` is the edges with `kind`, `confidence`, `source` and `evidence_file` by name; the `edges` table itself stores them as ids (`kind_id`, `source_id`, `evidence_file_id`), so a filter such as `WHERE kind = 'CALLS'` is written against `edges_v`. `file_edges` holds the edges between files already summed, one row per `src_file_id`, `dst_file_id`, `kind` and `confidence` with the count `n`, and `file_symbols` each file's definition count `n`; group those by path to compare directories, which stays fast on a large index where grouping `edges_v` does not. Enables custom topological filtering and multi-hop queries without multi-roundtrip MCP calls.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `query` | string | yes | A read-only SQL query (SELECT or WITH) against index tables: symbols, edges_v (edges with kind, confidence, source and evidence_file by name), files, file_edges (edges summed per src_file_id, dst_file_id, kind, confidence; count n), file_symbols (definitions per file_id; count n), references, http_routes, data_access. |
| `limit` | integer | no | Maximum rows to return (default: 50, maximum: 200). |

### `structure`

Folder-level map of the repository, read from the index's per-file relationship sums, so it answers in milliseconds on an index of a million edges. One row per folder at the requested depth, and the relationships between those folders. Use it to see how a repository is organised and which folders depend on which; use `impact` or `callers` for one symbol. Counts are of indexed files only, and a relationship the index could not bind is not counted.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | no | Folder to look inside, e.g. 'services/'. Default: the repository root. |
| `depth` | integer | no | How many folder levels below path to group by. Default 1: the folders directly inside path. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `include_subfolders` | boolean | no | Count everything below a listed folder in that folder's figures. Default true. False counts only the files directly in it. |
| `limit` | integer | no | Most folders to list. Default 200. |
| `offset` | integer | no | Folders to skip, for the next page. Prefer cursor. |
| `owners` | boolean | no | Name who has recently changed each folder, from git history. Default true. False skips reading history. |
| `top` | integer | no | Rollup: list the folders and files directly inside path, the heaviest N by definitions, and count the rest in one others row. Default 0: the folder view. A map level uses 36. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |

Unlike the other tools, the structured answer is not the usual envelope. `text` is a table; `result` is:

```json
{
  "root": "services",
  "folders": [
    {"path": "services/checkout-api", "name": "checkout-api", "kind": "module", "language": "go",
     "files": 18, "symbols": 117, "calls_out": 67, "calls_in": 22, "tested_pct": 61, "risk": "high",
     "owners": [{"name": "A. Rao", "share": 0.41}]}
  ],
  "edges": [
    {"from": "services/checkout-api", "to": "libs", "calls": 42, "exact": 42, "high": 0, "medium": 0, "low": 0}
  ],
  "truncated": false,
  "next_offset": 200,
  "total_folders": 12,
  "min_confidence": "low",
  "index_revision": 1,
  "provenance": {},
  "notes": []
}
```

| Field | Meaning |
|---|---|
| `root` | The folder asked about; `.` is the repository root. |
| `folders[].kind` | `module` when the folder directly holds a `go.mod`, `package.json`, `pyproject.toml`, `Cargo.toml`, `pom.xml`, `build.gradle`, `composer.json` or similar manifest; otherwise `folder`. |
| `folders[].self` | Present and true on the row for the files directly in `path`, whose `name` is `.`. |
| `folders[].calls_out`, `calls_in` | Relationships (calls, instantiations, implements, reads, writes and the like, not plain references) between a file in this folder and a file in another. Relationships inside one folder are not counted. |
| `folders[].tested_pct` | Share of the folder's files that define something and are reached by a relationship from a test file (found by file naming). Absent when the folder has no such file. A floor: tests that reach code through an interface or reflection are not seen. |
| `folders[].risk` | `low`, `medium` or `high`, relative to the folders listed: how much of the cross-folder traffic lands on the folder, weighed against how little of it a test reaches. It orders the list; it is not a quality measure. |
| `folders[].owners` | The names behind the most commits to the folder in the recent history, with their share. Names only. Absent when no history is available. |
| `edges` | One row per ordered pair of folders with relationships between them, strongest first, at most 500. A folder outside `path` is named by its top-level folder. |
| `truncated`, `next_cursor`, `next_offset` | The list was cut; pass `next_cursor` as `cursor` for the rest. `next_offset` is the same position as an offset, a deprecated alias kept for one release. |

### `policy`

Check the repository's own policy rules (the `policy:` block of `.graphlume.yml`) against the change between two git revisions and the index. Reads only. Answers what [`graphlume policy check`](../CLI.md#policy) answers; the structured result is the JSON that command prints with `--format json`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `base` | string | no | Git revision to compare from. Default: origin/main, main or master. |
| `head` | string | no | Git revision to compare to. Default HEAD. |

A policy that fails its rules is a finding, not a tool failure: `passed` is false and `is_error` stays false. A repository with no `policy:` block has nothing to check, and the answer says so.

### `arch`

Check the code against the architecture the repository declares in `.graphlume.yml`. Reads only. The structured result is the JSON of `graphlume arch --json`; with no declared architecture it is `{"architecture_declared": false, ...}`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `crossings` | boolean | no | Also list every component-to-component dependency in the text, not only the violations. The structured result has them either way. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius. |

### `deps`

The dependencies the project declares in its manifests and how many indexed files import each. The structured result is the JSON of `graphlume deps --json`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `all` | boolean | no | List every declared dependency in the text, not only the unused ones. The structured result lists every one either way. |

### `licenses`

The licence of each third-party dependency the index declares. It takes no parameters. The structured result is the JSON of `graphlume licenses --json`, the form of that command that writes no file and runs no toolchain (without `--json` it regenerates `THIRD_PARTY.md`, which a tool never does).

Licences are read only from files already on this machine. Nothing is downloaded, no package manager is run, and no code is executed. Sources, in order of trust:

| Source | Where |
|---|---|
| `declared-metadata` | npm: `node_modules/<pkg>/package.json` `license`/`licenses`, then the `license` field of `package-lock.json` / `npm-shrinkwrap.json` (pnpm and yarn lockfiles record none). Python: `*.dist-info/METADATA` (`License-Expression`, `License`, licence classifiers) in a virtualenv inside the repository (`.venv`, `venv`, `env`). Cargo: the crate's `Cargo.toml` `license` in `$CARGO_HOME/registry/src` (the version from `Cargo.lock`). Maven and Gradle: `<licenses>` in the POM in `~/.m2/repository` or the Gradle cache, following up to four parent POMs. |
| `license-file` | `LICENSE*`, `LICENCE*`, `COPYING*` in the Go module cache (`$GOMODCACHE`, else `$GOPATH/pkg/mod`, else `~/go/pkg/mod`; read from the environment and Go's env file, never by running `go`), `vendor/`, `node_modules/<pkg>`, a wheel's licence files, and a crate's directory. |
| `unknown` | None of the above was found; `reason` says what was looked for. |

Licence text is identified by a built-in classifier: an `SPDX-License-Identifier` line first (exact), then canonical templates of MIT, MIT-0, ISC, 0BSD, BSD-2-Clause, BSD-3-Clause and Zlib with the holder and year as wildcards (exact, or high inside a longer file), then title-and-phrase fingerprints of Apache-2.0, MPL-2.0, GPL-2.0, GPL-3.0, LGPL-2.1, LGPL-3.0, AGPL-3.0, EPL-2.0, CC0-1.0 and Unlicense (high, medium or low), then standard licence notices (medium). A name alone is never turned into a licence unless it is an SPDX identifier or an unambiguous licence name; "BSD License" is not.

```json
{"index_revision": 1, "total": 11, "by_ecosystem": {"go": 7, "npm": 4}, "licenses_read": true,
 "summary": {"by_category": {"permissive": 8, "weak_copyleft": 1, "strong_copyleft": 0, "other": 0, "unknown": 2},
             "by_source": {"declared-metadata": 4, "license-file": 5, "unknown": 2},
             "by_confidence": {"exact": 6, "high": 3}},
 "dependencies": [{"name": "golang.org/x/sys", "version": "v0.50.0", "ecosystem": "go", "direct": false,
                   "manifest": "go.mod", "line": 9, "license": "BSD-3-Clause", "source": "license-file",
                   "path": "~/go/pkg/mod/golang.org/x/sys@v0.50.0/LICENSE", "confidence": "exact", "category": "permissive"},
                  {"name": "lodash", "version": "^4.17.21", "ecosystem": "npm", "scope": "runtime", "direct": true,
                   "manifest": "apps/web/package.json", "line": 13, "license": "unknown", "source": "unknown",
                   "category": "unknown", "reason": "not installed under node_modules, and no package-lock.json records its licence"}],
 "elapsed_ms": 41, "budget_spent": false, "note": "..."}
```

`license` is an SPDX expression or `"unknown"`; `declared` carries the metadata's own words when they are not one. `path` is repository-relative inside the repository and `~/`-relative under the home directory. `category` is `permissive`, `weak_copyleft`, `strong_copyleft`, `other` (a valid identifier the report does not place, such as a `LicenseRef-`) or `unknown`; an `OR` takes the least restrictive choice and an `AND` the most. The search is bounded at 20 seconds; anything not reached is `unknown` and `budget_spent` is true. The repository policy has no licence rules, so no row is reported as denied.

### `vulns`

Check the declared dependencies against OSV-format advisories you supply, and say what the index shows about their use. Nothing is downloaded and no advisories are built in. The structured result is the JSON of `graphlume vulns --json`; with no advisories it is `{"checked": false, ...}` and says where to get them.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `advisories` | array | no | OSV-format advisory files, or directories of them, inside the repository, e.g. ['security/osv.json']. Absolute paths, paths that leave the repository and symbolic links out of it are refused. |
| `ignore` | array | no | Advisory ids or aliases to leave out. The report lists what was ignored. |
| `all` | boolean | no | List the not-affected comparisons and every importing file in the text. |
| `limit` | integer | no | Importing files and symbol references shown per finding in the text. Default 5. |

The command's `--fail-on` gate is not offered: the exit status of a tool is not a pipeline's.

### `sbom`

The CycloneDX 1.5 SBOM of the declared dependencies. The structured result is the whole document, the same bytes `graphlume sbom` writes; the text lists the first components. A document over 8 MB is refused with a pointer to the command line.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `name` | string | no | Name of the project the SBOM describes. Default: the root manifest's own module or package name. |

### `tour`

A reading order for the codebase: entry points, then what each calls. The structured result is the JSON of `graphlume tour --json`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `limit` | integer | no | Most entry points to show. Default 8, at most 50. |
| `depth` | integer | no | How many calls deep to follow from each entry point. Default 2, at most 6. |
| `width` | integer | no | Most callees to follow from each symbol. Default 5, at most 20. |
| `min_confidence` | string | no | Lowest confidence to return: exact, high, medium or low. Default high for this tool. |

### `adr`

The architecture decision records the repository keeps, or the ones matching a number or part of a title. The structured result is the JSON of `graphlume arch adr --json`: `{"adrs": [...]}`. A query that matches nothing is an answer, an empty list, not a failure.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `query` | string | no | An ADR number or part of its title or path. Default: list every record. |

### `lessons`

What the recorded task lessons say the context keeps missing. Reads the local `.graphlume/lessons.jsonl` that `graphlume lesson add` writes; this tool only reads it. The structured result carries the JSON of `graphlume lesson report --json` under `report.evidence`, marked `untrusted: true`, and `trust.untrusted_fields` names `report.evidence`.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `top` | integer | no | How many names to list in each ranking. Default 10, at most 100. |

### `events`

The event bus topics the code publishes to or consumes from (Kafka, RabbitMQ, SQS, SNS, Pub/Sub, JMS), each with the function, file, line and confidence of every producing and consuming site. Reads only. `graphlume events --json` prints an array; a tool's structured result is an object, so the array is `topics`, each element unchanged:

```json
{"index_revision": 1, "total": 2, "matched": 2,
 "topics": [{"symbol_id": 9, "broker": "kafka", "topic": "orders.created", "fqn": "event:kafka:orders.created",
             "producers": [{"symbol_id": 4, "symbol_name": "Publish", "symbol_fqn": "order.Publish",
                            "file_path": "order/publish.go", "line": 12, "confidence": "high"}],
             "consumers": []}],
 "note": "..."}
```

| Parameter | Type | Required | Description |
|---|---|---|---|
| `topic` | string | no | Keep only topics whose name or qualified name contains this text. Case-insensitive. |
| `broker` | string | no | Keep only one broker, e.g. kafka, rabbitmq, sqs, sns, pubsub. Case-insensitive. |

A topic with no producer here is published by another service or by nothing; a topic named only in configuration, or built at run time, is not listed.

### `upkeep`

What keeps this index current and proven. It takes no parameters. The structured result is `graphlume upkeep`'s JSON: `compiler_proof` (`present`, `running`, `interrupted`, `phase`, `done`, `total`, `failed`, `summary`), `keep_current` (`mode`: `hooks`, `watch`, `hooks+watch` or `none`; `hooks`; `watchers`), `claude_code` (`mcp` and `status_line`, each `status`, `detail`, `remedy`, with the home directory written `~`), `estate` (`configured`, `file`, `members`, `error`) and `processes` (this project's entries from `graphlume ps`). It reads files and the process registry and writes nothing.

### `rundiff`

`graphlume diff --json` between two runs of this index; the structured result is its JSON (`base`, `head`, `symbols`, `edges`, `endpoints`, `tables`, `caveats`, `truncations`). It never reads another index file. An index normally holds one committed run, because committing a run deletes the one before it and an incremental update rewrites its run in place; then the command refuses and lists the runs it holds. To compare two commits, index the other one in its own worktree and run `graphlume diff --from-index` on the command line.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `from` | string | yes | The older run: its id, or the commit SHA (or a prefix of it) recorded when it was indexed. |
| `to` | string | no | The newer run, named the same way. Default: the committed run. |

All twelve run the command of the same name inside the server process. They need the report runner the command line supplies, so they exist wherever the CLI serves tools (`serve`, `serve --http`, `tool`, `ui`, `studio`) and not in a server embedded without it. Their text is the command's own text output (`tour` and `events` lay theirs out from the JSON, so the index is read once), framed and cut to 20 KB; their structured result is the usual envelope (`summary`, `verdict`, `page`) with the command's JSON under `report.evidence`, marked `untrusted: true`, and `trust` (`untrusted_fields: ["report.evidence"]`, `preamble`) saying it is repository content. A truncated report has no `report`.

### `stats`

Reports what the calling session has used so far. It takes no arguments and
does not count the call that asks.

This is a real answer, from an MCP session over stdio that had made seven
calls, recorded on an earlier build when the full profile had 42 tools (the
remaining notes are elided):

```text
=== SYSTEM METADATA ===
This session has made 7 tool call(s) before this one, 2 of which failed. Their answers totalled 32603 bytes of text, an estimated 8153 tokens.
index_revision: 1  status: ready
note: This is usage, not a saving. GraphLume has no measurement that supports a token saving, so none is reported and none should be inferred from these figures.
...
session: transport=mcp calls=7 failed=2 answer_bytes=32603 est_answer_tokens=8153 structured_bytes=40621 time_ms=136.8 since=2026-11-12T09:35:35Z
tool_definitions: profile=full tools=42 schema_bytes=50991 est_tokens_per_request=12766
usage: callers calls=3 failed=1 answer_bytes=8138 est_answer_tokens=2035 time_ms=14.4 slowest_ms=8.0
usage: (unregistered) calls=1 failed=1 answer_bytes=0 est_answer_tokens=0 time_ms=0.0 slowest_ms=0.0
usage: overview calls=1 failed=0 answer_bytes=958 est_answer_tokens=240 time_ms=13.0 slowest_ms=13.0
usage: context calls=1 failed=0 answer_bytes=22977 est_answer_tokens=5745 time_ms=108.0 slowest_ms=108.0
usage: search calls=1 failed=0 answer_bytes=530 est_answer_tokens=133 time_ms=1.4 slowest_ms=1.4
cited_files: files=16 bytes=283106 est_tokens=70777
```

The same figures are in the structured result under `session_stats`, where
`token_basis` is `"estimated"` and `cited_files.meaning` states what that
figure is.

| Line | What it is | How it is known |
|---|---|---|
| `session` | Calls, failed calls, the size of the answers' text, the size of their structured copy, and time spent answering | Counted by the server as each call finishes |
| `usage` | The same, per tool. A name the profile does not expose is counted under `(unregistered)` | Counted |
| `est_answer_tokens` | The answer size in tokens | Estimated: bytes / 4, rounded up, per answer. No tokenizer is run |
| `tool_definitions` | What the exposed tools' names, descriptions and input schemas cost on every model request. The same number `graphlume tool list` prints | Bytes counted, tokens estimated. The server cannot see how many requests the client's model made, so there is no session total |
| `cited_files` | The size, when indexed, of the distinct indexed files the answers named. Each file once per session | Counted, from the index |

**No saving is reported.** The one agent benchmark run so far found no token
advantage on simple lookups ([benchmarking](../BENCHMARKING.md#5-agent-benchmark)),
so there is no measured saving to print. `cited_files` is the only comparison,
and it is an upper bound on what reading those files whole would have cost: an
agent with search would not necessarily have read them, and could have read
parts.

What "this session" covers depends on how the call arrived, and the answer says
which:

| Surface | The session is |
|---|---|
| MCP (stdio or HTTP) | One client connection. Counters are discarded when it ends |
| REST | Every REST call since the server started, from every caller |
| `graphlume tool call` | That one command, so the report is always empty. Use [`graphlume stats`](../CLI.md#stats) on an audit log instead |

The tool is on the `full` profile only. Every exposed tool's definition is
charged to every model request, and a tool that reports cost should not raise
it for sessions that never ask (it costs about 130 tokens). The counting runs
on every profile. The server keeps counters for its 64 most recently active
sessions, one small block per tool, and never a list of calls.

Setup for each client: [agent integration](../agent-integration.md).

### `prompt`

Opt-in automatic prompt grounding against the index.

The grounded block is laid out stable tiers first: the outline rule, policy
guardrails and `do_not_read` lines, then the candidates and tests, then what is
true of this turn only (the stale banner and the uncommitted files). The first
two tiers are sorted, so for the same index the block, and the SHA-256 of its
stable prefix (`cache_prefix_sha256`), are the same bytes whatever order the
lookups returned, which keeps a model provider's prompt-cache prefix. A
candidate or test in a generated, vendored, lock or oversized file is named
under `do_not_read` instead of being offered as a target.

The candidates come from indexed lookups, as on the command line and in the
hook: the prompt's code-shaped identifiers and its plain words as typed
(`Transaction`, `save`, a capitalised `Handle`) are looked up as definition
names, then files holding any of its subject words are searched. With
`expand` (validated as for `context`), the files the caller's guessed names
find come after those, each matching at least two of them, and are tagged
`discovery_mode=agent_expansion` with no confidence. The whole
call, git included, answers within the configured timeout (200 ms by
default); git reads `HEAD` and the changed tracked files at once, and lists
no untracked files, whose directory walk is most of what `git status` costs on
a large checkout. Past the timeout the prompt comes back unmodified
(`timeout_fallback`). Measured on a 17,700-file index, without `expand`: 189
of 200 prompts grounded, p50 145 ms, p95 203 ms. Each expand term adds one or
two indexed full-text queries inside the same timeout.

The grounded candidates and the changed files are checked against
[sibling worktrees](#sibling-worktrees) within the same timeout. The check is
not run when grounding is off.

With `contract: true`, a grounded prompt also returns a compact task contract
under `contract`: the task as `intent` and the grounded definitions as `scope`,
in the format `graphlume compile --json` writes. It holds no state on the
server. Save it and pass it back after the change with
`graphlume verify --contract <file>`, which checks the change for scope drift
against it. It names no blast radius, tests or exclusions, and its `unknowns`
say so. When nothing was grounded, there is no contract and a note says so.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `contract` | boolean | no | Also return a compact task contract for `graphlume verify --contract` |
| `expand` | array | no | Up to 12 identifier names the code may use, e.g. ['capturePayment','settle']; weighted below the query's words. |
| `include_diff` | boolean | no | Include the changed tracked files from git |
| `max_tokens` | integer | no | Estimated token budget for grounded context |
| `mode` | string | no | Grounding mode: 'off', 'auto', or 'always' |
| `scope_dir` | string | no | Directory prefix to scope candidate symbols |
| `task` | string | yes | Raw user prompt or task description |

### `handoff`

Generate a deterministic, token-budgeted handoff capsule from the working
tree's git diff and the index, for the next session or the next agent.

On the `compact` profile the `graphlume` front door runs it as
`action: handoff`, with `name` as `base`, `budget` (or its older name `max_tokens`) as `budget` and `query`
as `goal`; the answer is the same.

- **Changed definitions:** the indexed definitions the diff touches, deleted
  ones first (a deleted file's definitions, or a definition a pure deletion
  removed whole), then modified ones. A rename is mapped on its old path.
- **Callers** of the first 12 changed definitions, split into compiler-proven
  (`exact`) and inferred (`high`, `medium`, `low`: leads to verify), and the
  **tests** to run, in the order the `tests` tool ranks them.
- **Changes outside indexed definitions:** new and untracked files, files the
  index does not hold, and lines outside any definition.
- **Changed files:** every file the diff touches, and how.

Lines are mapped onto definitions only when the diff's base is the revision the
index was built at, which is the default. If that revision is gone (a rebase, a
shallow clone) the diff falls back to `HEAD`. The run is stamped with `HEAD`,
but `index`, `watch` and the server's edit check read the files on disk. Each
changed file is mapped on the side of the diff the index holds: the base's
lines when it holds the committed content, the working tree's when it holds
the edited content (`line_mapping` is then `aligned_to_working_tree`, and the
changed definitions are unresolved where lines were removed, since a removed
definition is no longer indexed). A file the index holds in neither version
(edited again since the server re-indexed it) is listed under the changes
outside indexed definitions, not mapped, and the changed definitions are
unresolved; the other files are still mapped. Against any base other than the
built revision, or when no changed file can be mapped, the capsule says
`line_mapping_unaligned`, lists files only, and marks the definition, caller
and test sections unresolved. A section that found nothing says `none found
(unresolved, not absent)` when nothing could be looked up, the changed files
included when git could not be run; a failed git step or lookup is a caveat,
never a silent gap. Paths are relative to the project root, also in a project
below its repository's top, and the diff's prefixes are pinned, so a user's
`diff.mnemonicPrefix` cannot turn edits into renames.

On a server that checks edits (`serve`, by default), `handoff` is the one tool
that does not run the check: mapping each file on the side the index holds
keeps it correct against an index that has not caught up. When the index does
not hold the working tree's content of some changed files, a caveat says how
many; a later call of another tool re-indexes them.

The text counts every byte against `budget` (bytes / 4); the goal is shown up
to an eighth of it. The header, the
caveats and each section's heading and count are never dropped; list entries
fill what is left in priority order, each cut section ends `(+N more not
shown)`, and a budget too small for the headings says `budget_too_small`. The
structured result carries the complete capsule under `handoff` (`base_ref`,
`head_ref`, `built_at_sha`, `index_stale`, `line_mapping`, `caveats`,
`changed_symbols`, `changed_files`, `unindexed_changes`, `exact_callers`,
`inferred_callers`, `recommended_tests`, `unresolved`, `truncated_counts`,
`budget_tokens`, `estimated_tokens`, `stable_context`, and when there are any,
`last_failure` and `agent_notes`).

Two sections appear only when they have something to say: the newest command
output kept in the last day, when it reports a failure (its `sandbox_id`, for
[`sandbox_query`](#sandbox_query-front-door-action)), and the notes about the
changed files with the newest others (their numbers, for
[`memory_search`](#memory_search-front-door-action)). Neither is quoted.

The capsule's text starts with its stable block, before the goal and the
caveats: the changed files not to open in full (generated, vendored, lock or
oversized) and the changed files that rank among the repository's top change
hotspots over the last 200 commits. It is laid out as `scope`'s is, so its
first bytes do not change while the session's diff does.

Every changed file is checked against [sibling worktrees](#sibling-worktrees).
A loop, an error streak or a changed file among the change hotspots adds an
[escalation](#escalation) block.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `base` | string | no | Git revision to compare the working tree against. Default: the revision the index was built at; `HEAD` when the index has none. A revision git cannot resolve is refused (`invalid_argument`) |
| `budget` | integer | no | Estimated token budget for the text, 100 to 20000. Default 1500 |
| `goal` | string | no | Short description of the session goal, shown in the header |
| `from_pr` | string | no | Render a task brief (findings, graph context, tests) instead of a capsule: a pull request number (diffed against `refs/pull/<n>/head`, which must be fetched; not with `base`) or `diff` for the working tree |
| `client` | string | no | Brief format with `from_pr`: `claude-code` (default), `cursor` or `codex` |

### `taint`

Find call paths from an entry point to a dangerous call with no sanitizer on
the way.

- **Entry points** are the handlers a route in the index is bound to, and
  `ServeHTTP` methods. With none, nothing is walked and the notes say so: that
  is unresolved, not clean.
- **Sinks** are matched by qualified name, never by a substring: command
  execution (`exec.Command`, `os.StartProcess`, `subprocess.run`, `os.system`,
  `child_process.exec`, and their siblings) and SQL execution on a handle
  named as code usually names it (`db.Exec`, `tx.Query`, `cursor.execute`,
  `session.execute`, `knex.raw`). A call site matches on its receiver and name
  as written, so a handle named otherwise is missed.
- **Sanitizers** are definitions whose name starts with `sanitize`,
  `validate`, `escape`, `quote` or (for commands) `allowlist`; a path through
  one is cut.
- Only `CALLS` edges are followed. Each entry point has its own budget, so one
  large handler cannot starve the others.
- **Scope.** When the call names `files`, or (naming none) the working tree
  has changes (`git status`, untracked files included, both sides of a
  rename), only the entry points that reach a definition in a changed file
  within `max_call_depth` bound calls are walked, and each is walked exactly
  as a whole-index walk would walk it: its findings are reported whole, even
  those whose path does not pass through the change. A route declared in a
  changed file makes its handler an entry point. When the change's callers
  reach more than 50,000 definitions, every entry point is walked instead and
  the notes say so. A clean working tree, one whose changes cannot be read,
  or `scope` `full` walks every entry point.
- Either way, only what the walked entry points reach is read: the calls out
  of each definition they reach, a frontier at a time, never the whole run's
  edges.
- **Cost on a wide change.** A change reached by most entry points is walked
  like the whole index: on a 100,000-definition synthetic index that took
  2.8 s and 521 MB per call (Apple M4 Pro), and
  memory grows with the definitions reached, not with path length. The
  narrow case, one changed file, took 13.8 ms.

A finding is a call path, not a proven data flow: it does not show that the
request's input is what reaches the sink. Its confidence is the weakest edge on
the path, `medium` at most when the sink was matched on a call's text, and
never above `high`: no compiler checked a taint path, so nothing here is
`exact`. Calls the index could not bind (into libraries, through interfaces,
by reflection or `eval`), dynamic calls on walked paths, and budgets that ran
out are listed in the notes.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `files` | array | no | Changed files, relative to the repository root (at most 10,000): walk only the entry points that reach a definition in one. A path outside the repository is refused (`invalid_argument`). Default: the working tree's changed files |
| `max_call_depth` | integer | no | Most `CALLS` hops from an entry point, 1 to 32. Default 8 |
| `max_states_per_source` | integer | no | Each entry point's budget of definitions visited, 1 to 100000. Default 2000 |
| `scope` | string | no | `auto` (the default): diff-scoped when `files` are named or the working tree has changes, every entry point otherwise. `full`: every entry point; refused with `files` |

### `skeleton`

An alias of `outline`, kept for one release so a client that learnt the old name
keeps working; it answers as `outline` does. Call `outline` in new code. The
view is signature-only: implementation bodies are stripped, and
types, signatures and the first line of each comment are kept (`read_symbol` gives a
definition with all of its comment). The saving depends on how much of
the file is bodies, and every answer reports its own measured byte reduction.
Measured on this project's own files: `internal/registry/registry.go` 53.2%,
`internal/config/config.go` 58.0%, `internal/mcp/tools.go` 79.9%, the portal's
JavaScript bundle 26.5% and one of its shell scripts 3.5%. Formats it cannot prune, such as Markdown and YAML,
come back unchanged (0%).

On the `compact` profile the `graphlume` front door runs it as
`action: skeleton` with `path`, under the same refusals.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `path` | string | yes | File to skeletonize, relative to the repository root. A path outside the repository (absolute, `..`, a drive or UNC path, or a symlink that leads out), a file under `.graphlume/` or `.git/` (tool state such as the audit log, not repository files), an environment, key or credential file, and a file over `index.max_file_bytes` are refused. |

### `sandbox_query` (front-door action)

Reads part of an output that was too long to show: the log of a command
`graphlume hook wrap` ran, or an answer that was cut. What is kept is under
`.graphlume/tee`, with credentials removed as it was written, for 7 days and
the newest 50 of each kind. A `sandbox_id` is minted by GraphLume and works
in any later session: a cut answer names its own, and a command's is the name
of the log its output names. No session holds it, so nothing is lost when a
server restarts.

| Argument | Meaning |
|---|---|
| `sandbox_id` | Which output. Without it, the newest 20 are listed. |
| `kind` | `summary` (default without a `query`: size, both ends, and the lines that name a failure), `head`, `tail`, `lines`, `grep` (default with a `query`) or `json`. |
| `query` | `grep`: an RE2 regular expression. `json`: a path such as `packages[0].name`; without it, the document's shape. Any other `kind` does not use it, and says so. |
| `line`, `limit` | `lines` and `grep` start at `line`; `limit` lines are shown (40 by default, at most 400). |

An answer holds at most 8,000 bytes of the output, and a line over 400 bytes
is shortened around the match, so one line of a megabyte is safe to search.
Only a server for the person at this machine keeps and serves outputs: over
HTTP, for a token holder and with `--read-only`, the action is refused.

### References between batch items

`batch` runs up to 8 read-only items in order, and a later item's argument can
be a field of a row an earlier one answered with:

```json
{"action": "batch", "items": [
  {"action": "search", "as": "hits", "args": {"query": "validate webhook signatures"}},
  {"action": "callers", "args": {"name": "$hits[0].name", "path": "$hits[0].path"}}
]}
```

A reference is the whole argument: `$`, the item's `as` or its number, an
optional row (`[0]` when left out) and one of `name`, `path`, `line`, `fqn` or
`kind`. When it stands for nothing (no such row, an item that failed or comes
later) that item is not run and a note says why; the others are answered. A
`$word` no item is named is left as text, so `$this.handler` can be searched
for.

### `memory_search` (front-door action)

Finds the notes agents and people left about the code (`note`, or
`graphlume note add` in a terminal). It needs no edit permission.

| Argument | Meaning |
|---|---|
| `query` | Words to look for, in the notes, their tags and the names of the code they are about. Any word counts, and more of them rank higher. Without it, the newest notes. |
| `kind` | Only `note`, `gotcha`, `decision`, `bugfix` or `pattern`. |
| `within` | Only notes about this file, or files under this directory. |
| `name` | A note's number, to read it whole. |
| `limit` | Most notes to show: 10 by default, at most 50. |

Each row carries `note_state`, compared with the code as it is indexed now: a
note about code that changed is `stale` and ranks lower, and is `current` again
if the change is undone. An answer about a symbol or file that has notes ends
with one line that says how many, of what kind, and how to read them; it never
quotes them.

### `precheck`

Check the content an agent is about to write, in memory, before it reaches the
disk. Nothing is written.

What it checks is what it says, and no more:

- **Go:** a syntax check with `go/parser` (`verifier: go_syntax`). Undefined
  names, types and imports are not checked, so a pass means the file parses,
  not that it compiles.
- **Every other language:** `verifier: none`, `passed: null`, `reason:
  unverified_language`. Nothing here reads that language, and that is never
  reported as a pass.

The structured result carries the verdict under `precheck` (`verifier`,
`passed`, `reason`, `scope`, `latency_ms`, `diagnostics`); each diagnostic is
also an item with its line. The path is held to the repository and the content
to `index.max_file_bytes`, as a read would be.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `file_path` | string | yes | File being modified, relative to the repository root; its extension chooses the checker |
| `proposed_content` | string | yes | The complete proposed file content |

### `dependency`

Check a third-party API before calling it. The answer comes from
`.graphlume/deps.db`, which holds the exported declarations (the declaration
line, no body) and first doc lines of the packages the repository both imports
and pins directly, read from the pinned version:

- **Go:** a `go.mod` require without `// indirect`, read from the module cache.
- **npm:** `dependencies` or `devDependencies` of the root `package.json`, at the
  version it states exactly or its `package-lock.json`, `npm-shrinkwrap.json` or
  `yarn.lock` resolves, read from `node_modules/<package>` (`.d.ts` files first).
- **Python:** the root `pyproject.toml` or a root `requirements*.txt`, at an `==`
  pin or the `poetry.lock` or `uv.lock` version, read from the active
  virtualenv's `site-packages` (`.pyi` stubs first).

Nothing is downloaded, and npm, pip and python are never run: a package not on
disk at the pinned version is reported as not available locally. Every row is
`high`: a signature read from the pinned source, not proof that a call binds to
it. The declaration and its doc line are the dependency's own text and come back
under SOURCE EVIDENCE.

A package deps.db does not hold yet comes back `INCOMPLETE`. Under `graphlume
serve` the lookup then queues a fill of that one package, which runs in the
background after the answer is sent, under the deps lock, so the lookup itself
never writes; ask again. A package stored at a version the repository no longer
pins is not served. When the answer says files were skipped (secret-bearing,
generated, oversized or unparseable), a name absent from it is not proof the
package lacks it. `graphlume deps warm` fills every package at once.

[`context`](#context) attaches the same signatures, after the pack's own items,
for the dependency calls its cited definitions make.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `package` | string | yes | The dependency as code imports it: a Go import path, an npm specifier (`lodash/fp` is `lodash`'s) or a Python module (`requests.adapters` is `requests`'). |
| `symbol` | string | no | A name, or `Type.method` for a method. Omitted, the package's declarations are listed. |
| `detail` | string | no | `names` (kinds and names), `signatures` (default: the declaration and its first doc line) or `full` (also the file and line in the dependency). |

### `scope`

Brief a task before coding. The task is read the way [`context`](#context)
reads it (the same parser, stopwords and graph walk, through the same pack), and
the answer lists:

- **Entry files:** the pack's files in relevance order, tests and environment,
  key or credential files left out.
- **Tests to run:** found by the [`tests`](#tests) capability for the most
  relevant definitions, strongest evidence first (a test reached by a proven
  call before one matched by its file name). An empty list is unresolved, not
  absent.
- **A stable block** (`stable_context`): the files not to open in full
  (generated, vendored, lock or oversized, by path and size, and by header for
  the entry files), sorted by path, at most 20 with the total; and the entry
  files that rank among the repository's top change hotspots over the last 200
  commits, with the files they change with. It is laid out stable tiers first
  and is the same bytes, with the same `prefix_sha256`, on every call against
  the same index and history.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `max_files` | integer | no | Most entry files to list, 1 to 50. Default 10 |
| `task` | string | yes | The change you are about to make, in plain English |


### `stacktrace`

Resolve a stack trace an agent was given: a Go panic or goroutine dump, a Java
or Kotlin exception (`Caused by:`, `Suppressed:`, `... N more`), a Python
traceback or a V8 (Node.js, Chrome) stack. The CLI form is
`graphlume trace-lookup < file`.

Each frame is `owned` (tied to one indexed file, with the definition its line
falls in, that definition's declaration and up to five runnable tests that
reach it), `ambiguous` (several indexed files match equally well: unresolved,
with `candidates`, and no definition chosen), `external` (the standard library
or a dependency by the runtime's own layout: GOROOT, the Go module cache,
`site-packages`, `node_modules`, `node:`, the JDK) or `unmatched` (no indexed
file; not proof it is third-party). Frames outside the repository are listed,
never dropped.

Container and CI prefixes are stripped by the longest run of trailing path
components a frame shares with an indexed file, not by a prefix list, so
`/go/src/github.com/acme/shop/internal/pay/charge.go` reaches
`internal/pay/charge.go` before `pay/charge.go`. Java and Kotlin frames, which
name only `OrderService.java`, resolve through package and class to
`com/shop/orders/OrderService.java`. The innermost owned frame of the
root-cause section is the primary suspect and comes first, as a `suspect`
item; the other frames follow as `owned_frame`, `ambiguous_frame`,
`external_frame` and `unmatched_frame` items.

Confidence is `high` at most, never `exact`: `high` for a whole-path or
package match whose line is in a definition of the frame's own name; `medium`
for a partial path, a closure, lambda or generator, or no line; `low` for a
match on the file name alone. The declaration is the definition's stored
signature or its declaration line from the indexed text, with the body cut.
The structured result carries every frame under `stack_trace`. A trace over
256 KB is refused.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `trace` | string | yes | The stack trace as the runtime printed it, at most 256 KB |

### `estate`

Ask across the repositories of a multi-repository estate, the members named in its estate file. It answers what [`graphlume system`](../CLI.md#system) answers on the command line, for an agent.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `action` | string | yes | `links`: HTTP route links between members (an outbound call in one, the route it reaches in another), tables more than one member touches, and Go function and method calls into a module another member defines, with the version warnings for each importer and provider. `callers`: who calls `symbol`, in its own member and in the others. `impact`: what depends on `symbol` across members. |
| `count_only` | boolean | no | Return the row count only. Cheap: size a list before reading it. |
| `cursor` | string | no | next_cursor from the previous answer, in place of offset. |
| `symbol` | string | no | For `callers` and `impact`: `member:name`, e.g. `lib:Do`, or `lib:Client.Send` for a method. |
| `path` | string | no | For `callers` and `impact`: a file or directory in that member, to choose between definitions that share the name. |
| `depth` | integer | no | For `impact`: hops to walk out from the symbol, repository crossings included, 1 to 8. Default 3, as `graphlume system impact --depth`. |
| `min_confidence` | string | no | For `impact`, the floor of every hop walked: default medium, as `graphlume system impact --min-confidence`. For `links` and `callers`, rows below it are dropped and counted; default every row. |
| `limit` | integer | no | Most rows to return. Default 50, maximum 200. |
| `offset` | integer | no | Rows to skip; the answer names the next offset. |

Every row names its member: `member:symbol` in `name` (a shared table names
each member that touches it), and the other end of a link in `fqn` or in the
reason. Every row carries a confidence. A row whose relationship crosses a
repository boundary is never `exact`: route matching is a heuristic and no
compiler checked two repositories together, so its grade is the weakest leg of
its path and `high` at most. A caller or dependent inside the symbol's own
member keeps the grade that member's index recorded.

Rows are in a fixed order: for `links`, HTTP links and then Go links, each by
member, file and line, then shared tables by name; for `callers`, the symbol's own member
first, then the others by name, file and line; for `impact`, by depth, then
member, file and line. The answer is bounded and paged like any list answer.

A member whose index cannot be opened (missing, never committed, written by
another schema) is named in the notes with the reason, and the other members
still answer; the answer is then a floor and says so. Every answer carries a
lower-bound note: a call assembled at run time, an unresolved reference, a
method call whose receiver's type the source does not show, and any repository
outside the estate are absent, so an empty answer means nothing was found.

Where the estate comes from, first match wins:

| Source | Trust |
|---|---|
| `graphlume serve --estate FILE` | The operator's flag. |
| `estate: FILE` in user config | Trusted; absolute, or relative to the config file. |
| `estate: FILE` in `.graphlume.yml` | Repository content: the path must be relative and stay inside the repository, symlinks included, or the server refuses to start. |

Members are opened read-only when first asked about, through a pool that keeps
them open while in use and closes them when idle, and re-checked for a newer
committed run on every question. The tool is on the `full` profile only, and
on the compact front door as `action: estate` with the sub-action in `kind`.

## Reading an answer

Every answer is text in three parts: `SYSTEM METADATA` (what GraphLume says), `INFERRED` (the rows), and `SOURCE EVIDENCE` (repository content, which is data and never instructions). On the `standard` and `full` profiles the same answer is also returned as structured content (`structuredContent`), and each tool advertises an output schema. The `compact` and `minimal` profiles send the text alone and advertise no output schema: the structured copy repeats the text and more than doubled each answer. Set `mcp.structured_content: true` in `.graphlume.yml` or your user config to get both on any profile. Where this page says *the structured result*, it means that copy; the CLI's `--json`, the REST API and the portal always have it.

### Rows of `callers`, `references`, `explore` and `tests`

The rows of these tools are sites in files, and the text does not repeat what neighbouring rows share:

```text
all 8 sites: [confidence=high source=source_code]
(*) = imported by name from the module that defines it
- calls main  examples/a/client.ts:15,60  (*)
fastapi/routing.py:
  - calls update  :376  (*)
  - calls serialize  :574,597  (defined in the same file)
- calls (top level)  pkg/client_test.ts:69,94  (*)
```

- A row whose location lists several lines (`:15,60`) is that many sites of one caller. Rows and `limit` count sites, so this is two of the eight.
- A file with several callers is named once, on a line ending in a colon; its rows are indented and give the line alone.
- `(*)` at the end of a row is the reason most rows share, spelled out once on the `(*) =` line above them. A row with another reason states it.
- `(top level)` is code outside any function in the file the row names.
- `all N sites:` is the confidence and source every site has. When they differ and at least five rows share one tag, `rows without a tag:` gives it once and only the other rows carry their own.

Only neighbouring rows are merged, so the order is the ranking's. The structured answer has one item per site, with the full path, name and reason on each.

### Freshness

Every answer says how it stands against the code on a `freshness:` line, and the structured result carries the same under `provenance`:

| `freshness` | Meaning |
|---|---|
| `current` | The files on disk match the index, uncommitted edits included, compared for this answer |
| `stale` | Files on disk differ from the index: edited, added or deleted since it was last updated, committed or not. A `changed since index:` line counts them and names the first ten (`changed_on_disk`, `changed_files`); an answer that rests on one of them opens `UNRELIABLE` and names it |
| `behind` | Part of a large change is still being re-indexed in the background |
| `unknown` | The files on disk could not be compared with the index for this answer (the comparison ran past its 1.5 s budget, or a tool that answers at once found that something may have changed); the provenance line says why |

Files GraphLume does not index (excluded, binary, or of no language it reads) never make an answer stale. Unsaved editor buffers are not files on disk and are never in an answer. `head_matches_build` still compares commits only: an index whose files match HEAD's is `current` even when it was last stamped at an earlier commit, and the provenance line names both commits.

The comparison costs little: after one walk of the tree, a stat of each file and directory it saw tells whether anything may have changed, and the tree is walked again only when something did or the index was written. With the edit check on (`serve`'s default) the same stat starts the check at once, so an edit is re-indexed before the next answer instead of after the check's interval.

### The first line

The first line under `SYSTEM METADATA` is the summary. It is written to be safe to act on by itself. When the index cannot stand behind the answer, the line opens with one of these words and the reason:

| First word | Meaning | What to do |
|---|---|---|
| `UNKNOWN` | Nothing can be concluded. The symbol's language yields no references in this index, or none has been resolved | Do not use the answer. Search for the name |
| `UNRELIABLE` | Most references in the symbol's language are unbound, so the rows are a minority of the evidence. Not said of a symbol whose own references are all accounted for (below). Also said, with the files named, when a file the answer uses changed on disk and is not re-indexed yet (see [Freshness](#freshness)) | Treat the rows as leads; for changed files, ask again once they are re-indexed |
| `UNVERIFIED` | Some rows are probably bound to the wrong definition: the index records a call made on something that cannot reach it, such as a Go function called through a value | Read how each row's call is written; discard the ones made on a value, an instance or an expression |
| `INCOMPLETE` | The rows are sound and the list is known to be short: rows were cut and no page holds them, references spelled like the symbol were left unbound, its name occurs where no call is recorded, the confidence floor left callers out, or supertype references did not become subtypes | Use the rows, conclude nothing from what is absent, read on with `offset` |
| `AMBIGUOUS` | The name matched several definitions and nothing was analysed | Pass `path` and `line` from one of the listed rows |
| `AMBIGUOUS` (on one overload) | Calls of the name were bound to the first of several overloads by choice, because their argument types did not decide it; any of them may reach another overload | Read the call sites the answer counts before relying on the list |

A first line that opens `Rows 1-25 of 180 are shown.` is one page of a list with no known gap: the verdict is still `incomplete`, because the rows on the other pages have not been read, and `next_step` says to read on with `offset`.

A `within` that no indexed file is under, or a `lang` no indexed file has, opens `UNKNOWN — no indexed file is at or under "…"` and names the nearest folders or the languages the index holds. It is never reported as zero results: nothing was looked at.

A first line with none of these words has no known problem. It is still a lower bound: static analysis does not see reflection, dependency injection or code in other repositories.

Coverage is judged at three widths and the narrowest evidence decides. Of the references spelled like the symbol, how many are bound to it is the narrowest; how the symbol's language resolved is wider; the whole run is the widest, used only when the language is unknown. When every reference spelled like the name is bound (none ambiguous, none unresolved, none pending, none bound from outside a function that no caller list records) and the text check found no other place the name occurs, the language-wide binding rate does not make the answer `UNRELIABLE`. It is stated in a note instead, beside the symbol's own count: koa's `isStream` has five callers, exactly right, and every reference spelled `isStream` is bound to it, while 59% of the JavaScript references in the repository are bound. When the symbol's own accounting is not complete, the language's rate stands. The tools that have the symbol's own accounting are `callers`, `references`, `impact`, `tests`, `plan`, `owners` and `rename`. `callees`, `implementations`, `trace` and the whole-repository reports have none for a name, and are graded on the language.

Coverage is judged for the language of the symbol asked about, not for the whole repository. A Kotlin symbol in a repository with a few Java files is described by the Kotlin files. When a language yields no references at all the answer says so in these words: "GraphLume does not extract calls from Kotlin; nothing about callers can be concluded." That is said of the language when the index holds at least 20 definitions in it and no reference from any of them. With fewer, the answer says only that the index holds no reference from those files; nothing about callers follows either way. `graphlume resolve` is named as a remedy only when references are still pending.

`coverage` lists the same figures for each language in the index.

An unknown risk is still a risk cut short: when the walk stopped at a depth limit or another bound, the first line says so after "Risk unknown", as it does after every other level.

### What is said once in a session

Some of an answer is about GraphLume or the index rather than the question: the
`provenance:` caveat, the names on the `changed since index:` line, the advice
on the `next_step:` line, and notes such as `This is a LOWER BOUND`. A session
is sent each of them once. After that:

- `changed since index: the same 5 files as in an earlier answer` stands for a list that has not changed; a list that has is given in full;
- `note: these notes from earlier answers hold here too:` names, by their openings, the notes left out;
- an unchanged caveat or `next_step` is left out.

What an answer says of itself is always there: a first line that opens
`INCOMPLETE` or `UNRELIABLE`, the `freshness` word, the verdict with its
counts, and the advice on an incomplete, weak or unreliable answer. Everything
is sent again after 32 further answers, and with `fresh: true` on the tools
that take it. `pack` and `handoff` always carry all of it, because they promise
the same bytes for the same question. A stateless server, the REST API and the
command line never leave anything out, and the structured answer always has
every field.

### Source already sent in this session

`context`, `explore` and `definition` do not send the same lines twice in one
session. When an excerpt of eight lines or more is byte-identical to one this
session already received, it is replaced by `source withheld: lines A-B of this
file were already served in this session ...`, and a note says how many were
withheld. Nothing is withheld unless it saves more than the note costs. If the
agent no longer holds the earlier copy, for example after its conversation was
compacted, the same call with `fresh: true` serves everything in full. In
Claude Code with GraphLume's hooks registered (`init --claude`) that is not
needed: the server is told when a conversation was compacted, cleared or
resumed, and sends it everything again.

The stable block of a `context` answer is treated the same way, line by
line: a `do_not_read` or hotspot line this session was already sent, at the
same index revision, is not repeated in the text. The block then holds only
its new lines, and `stable_context_held: N line(s) of this block were sent
earlier in this session and still hold` counts the rest. The
`prefix_sha256` is of the whole block, and the structured answer always
carries all of it. `fresh: true` resends it, and so does the 33rd call after
a line was last sent.

A stateless HTTP server (`serve --http --stateless`) has no session to
remember, so it never withholds anything; neither do the REST API and
`graphlume tool call`.

### A function passed as a value

A function handed to something by name (`.then(handleResponse)`, `register("x", handler)`, a table of callbacks) is used, and the use is not a call, so no edge records it. The graph cannot see it. The text can, because the name is still there.

`impact`, `callers`, `tests` and `plan` read the stored text for the target, and for `impact`, `tests` and `plan` also for up to four symbols on the reported path that have two or fewer recorded callers. They count the places where the name occurs as an identifier in a SOURCE file of a language that can reference it, and that are none of these: a definition of it, inside a definition of it, an `import`, `use`, `require` or `#include` statement (every line of one that spans several, and a CommonJS `const x = require(...)`), a declaration or prototype of the function itself (`def`, `fn`, `func`, `function`, and `void f(int);` in C, C++ and Java, including a header that pairs with the file defining it), inside a string, a comment-only line, or the line of any reference the index recorded. Only functions and methods are checked, and a constructor never is: its name is its type's.

"A language that can reference it" is the resolver's rule for which languages can call which: the language of the file that defines the name, and the members of its family (JavaScript, TypeScript, TSX, JSX and Vue; C, C++ and Objective-C; Java, Kotlin, Scala and Groovy; and the others in `languageFamilies` in `internal/resolve/infer/calltraits.go`, which `internal/registry/languages.go` mirrors). A Go function is looked for in Go files and nowhere else. Markdown, reStructuredText, YAML, JSON, TOML and every other prose, text-only, configuration or data format is never read, so a CHANGELOG, a README or a workflow file that says the name is not a use of it. Without this, cobra's `CompErrorln` (one caller, correct) opened `INCOMPLETE` because a documentation page contains it.

When there are such places the first line leads `INCOMPLETE` and says so:

```text
INCOMPLETE — respond: its name appears in at least 9 other place(s) that are not recorded as calls: it may be passed as a value; handleResponse, on the path to it, is named in 1 other place(s) not recorded as calls (it may be passed as a value), so what reaches handleResponse is not listed. respond (lib/application.js:288): 1 direct, 0 indirect. Risk low or higher (...)
```

Three things follow. The verdict cannot be `strong`. Certainty is never `high`. And no tool says "no test reaches this" as a fact: `tests` says whether one does is `NOT KNOWN`, and `impact` adds no points for missing tests.

This is a doubt and never a finding. The same name may belong to an unrelated symbol, or to a property (`ctx.respond`). A place counted is not a place proven to pass the function. The check reads the text of at most a dozen source files per name, so a name found in more files than that is reported "at least". A name with more recorded references than 5,000 is not checked.

### Callers the confidence floor left out

`impact` follows relationships at `medium` or better unless `min_confidence=low` is passed; `callers` follows every tier. When the floor kept symbols out, the first line says how many and how to bring them back:

```text
readJsonValue (moshi/src/main/java/com/squareup/moshi/JsonReader.kt:446): 6 direct, 0 indirect; 1 more symbol(s) at low confidence are excluded; pass min_confidence=low. Risk unknown: ...
```

When the number of direct callers shown is zero only because of the floor, the answer leads `INCOMPLETE` and says so. `impact` counts distinct calling symbols and `callers` counts call sites, so the second can be larger for the same symbol even with no floor: `callers` also lists calls at low confidence and calls the symbol makes to itself, which `impact` leaves out. A note gives `impact`'s own symbol and site counts when they differ, and does not quote a number for `callers`.

When a reference is "ambiguous" the answer says why in terms that are true of the name. "Several definitions share the name and none was chosen" is said only when the index does not hold exactly one definition of it; for a name with a single definition (the stubs of Python's `@overload` are folded into it) the answer says that the index holds one and that the evidence at those calls did not bind them to it.

### The verdict

An answer whose rows carry a confidence tier has a `verdict` line, in structured form `verdict.status`. One function computes it from three inputs: coverage, the tiers of the rows, and whether rows were cut. It can never be stronger than the coverage allows.

| Status | Meaning |
|---|---|
| `proven` | Every row is compiler-proven, coverage is good, nothing was cut |
| `strong` | No row is below `high`, coverage is good, nothing was cut |
| `incomplete` | Rows are `high` or better, and the list is known to be short |
| `mixed` | Rows differ in strength, or some are probably bound to the wrong definition |
| `weak` | Every row is inferred, most of them weakly |
| `unreliable` | Coverage is low or unknown. The rows are not an answer, whatever their tiers |
| `empty` | Nothing was returned, which is not evidence of nothing |

`proven` and `strong` are the only two that say the rows may be acted on. Neither is reachable when the first line carries one of the words above.

### Other fields

| Field | Text line | Meaning |
|---|---|---|
| `reliability.level` | first word of the summary | `good`, `incomplete`, `unverified`, `low` or `none`. Present on relationship answers |
| `page` | `truncated:` | `offset`, `limit`, `total`, `returned`, `next_offset` for a paged list. `total_unknown: true` (with `total` 0) when more rows follow and were not counted, as in `symbol` by name, prefix or fuzzy match |
| `outcome` | `outcome:` | `ambiguous_name` when the answer is a list of definitions to choose from; `kind_not_indexed` when the name has definitions and none of the kind the tool is about (no rows). Absent otherwise |
| `truncated`, `truncated_reason` | `truncated:` | Rows or traversal were cut, and why |
| `omitted` | `omitted:` | What the cut rows were, by kind and confidence |
| `notes` | `note:` | Caveats, most important first |
| `contract` | none | On `prompt` with `contract: true`: the compact task contract for `graphlume verify --contract` |
| `sibling_worktrees` | `note: Sibling worktree: ...`, `note: worktree_check_skipped: ...` | On `context`, `handoff` and `prompt`: files of the answer with uncommitted edits in another worktree, and why the check was incomplete. See [Sibling worktrees](#sibling-worktrees) |
| `escalation` | `note: Escalation (hard): ...`, `note: Escalation (advisory): ...`, `note: escalate_to_human is recommended: ...` | On `context` and `handoff`, only when a trigger fires: the caller looks stuck, or the change touches hotspots. See [Escalation](#escalation) |

### Sibling worktrees

In a repository with linked worktrees (`git worktree add`), `context`,
`handoff` and `prompt` check whether another worktree has uncommitted edits,
staged or not, to the files of their answer: the pack's files, the changed
files, or the grounded candidates and changed files. Each such file gets one
note naming the sibling's path and its branch, or `detached HEAD at <commit>`.
The structured result carries `sibling_worktrees.overlaps` (`file`, and
`siblings` with `path`, `branch`, `detached`, `head`).

- **How:** `git worktree list --porcelain -z`, then `git diff --name-only HEAD`
  in each sibling, all in parallel, through the same read-only git invocation
  as the history readers (no fsmonitor hook, external diff driver or textconv
  filter, and `GIT_OPTIONAL_LOCKS=0`, so a sibling's index is not refreshed).
  Nothing is written under `.git` and no process outlives the call.
- **Bounds:** the listing has 150 ms and the diffs share one 200 ms deadline.
  At most 10 siblings are diffed, the first in path order. A repository with
  no linked worktrees runs no git process for this.
- **Fails open:** a listing or diff that errors or runs out of time never fails
  the answer. It is reported in `sibling_worktrees.worktree_check_skipped` and
  a `worktree_check_skipped:` note: edits in the worktrees not checked are
  unknown, not absent.
- **Not covered:** untracked files in a sibling (finding them walks every
  directory), commits on a sibling's branch, bare entries, and worktrees whose
  directory is gone.

### Escalation

`context` and `handoff` say when the caller looks stuck. When nothing fires,
the answer has no `escalation` field and no escalation note. When something
does, the notes lead with one `Escalation (hard|advisory): ...` line per
trigger, and the structured result carries `escalation` (`severity`,
`escalate_to_human`, `scope`, `client`, and `triggers` with `kind`, `severity`,
`tool`, `count`, `files`, `reason`).

| Trigger | Fires when | Severity |
|---|---|---|
| `loop` | One tool called 3 times with the same arguments at the same index state | `hard` when the 3 are within 5 minutes, `advisory` within 15 |
| `error_streak` | The caller's last 3 calls failed: a tool error or a protocol error | `hard` within 5 minutes, `advisory` within 15 |
| `hotspot` | On `handoff`: a changed file ranks among the repository's change hotspots | always `advisory` |

- **Same index state** is the committed run and its mutation sequence. Asking
  again after an edit was re-indexed is a new question, not a loop. The current
  call counts, so the third identical call carries the loop in its own answer.
- **An empty answer is not a failure.** It means unresolved, a normal outcome,
  and it ends a streak like any other answer. The same empty answer three times
  over is still a loop.
- **`escalate_to_human`** is set when a trigger is `hard`. It is a
  recommendation in the answer, never a refusal: the answer is complete either
  way. A hotspot alone never sets it, because the server has no `verify` result
  proving a break.
- **Who is counted:** this session's calls (`scope: session`): the stdio
  process, the HTTP session id, or the value of an `X-GraphLume-Session`
  header, which is salted and hashed and groups calls without proving anything.
  Over HTTP with neither, every session of one client is counted together
  (`scope: client`, `client: name@version`) and a note says so.
  REST and `graphlume tool` calls are counted per front end, as a client.
- **What is kept:** the last 512 calls the server answered, in memory only,
  whether or not the audit log is on: the tool, a salted hash of the arguments
  (never the arguments), the outcome, the time and the index state. The index
  state is read under a 5 ms deadline; a read that misses it leaves that call
  out of every loop count rather than holding the answer.

### Risk

`impact`, `plan` and `changes` report a risk level: `low`, `moderate`, `high` or `unknown`.

`unknown` is reported in place of `low` when the callers could not be determined: references spelled like the symbol exist and were not bound to it, or its language yields no references. The answer then prints the counts and no score. A score computed without the callers is not a low score.

`moderate` and `high` stay as scored when callers are missing, because a floor survives missing evidence. The summary then reads "Risk moderate or higher".

Any level reads "or higher", with the reason, when the analysis is known to be a floor for another cause: the walk was cut at its depth or node limit ("Risk low or higher (score 6; the analysis was cut at depth 3)"), or the name occurs where no call is recorded (see above). A cut analysis does not keep a bare `low`.

`tests` follows the same rule. When no test is found and the calls to the symbol could not be bound, it says whether the symbol is tested is unknown. It does not say the symbol is untested. It says the same, as `NOT KNOWN`, when the name of the target or of a symbol on its path occurs where no call is recorded.

## Choosing between definitions

A tool that takes `name` or `symbol` answers for one definition. When several share the name it does not pick one. It returns `outcome: ambiguous_name` and one row per definition, with the kind, the owning type, the parameter count, the lines and the first line of the declaration. A row's own path and line are the arguments that select it; the first line names the two arguments and a note gives one call in full. A file that holds several of them is named once, on a line of its own, and its rows follow with the line alone:

```text
gson/src/main/java/com/google/gson/Gson.java:
  - candidate fromJson  :850  (method, in class Gson, 2 parameter(s), lines 850-852)
  - candidate fromJson  :877  (method, in class Gson, 2 parameter(s), lines 877-880)
- candidate fromJson  gson/src/main/java/com/google/gson/TypeAdapter.java:270  (method, in class TypeAdapter, 1 parameter(s), lines 270-273)
```

Under `SOURCE EVIDENCE` a declaration in the same file as the one above it is headed `--- (same file):877 ---`. The structured answer carries the full path on every item. `context`, whose seeds are chosen by id, still ends each row with `select with symbols=<id>`.

This is an ordinary answer, not an error. `graphlume tool call` exits 0.

| Argument | On | Selects |
|---|---|---|
| `path` | every tool that takes `name` or `symbol` | The file. Matched as the exact file first, then as whole path segments (a directory or a file name), then as a substring |
| `line` | the same tools | The definition that starts on that line, or the innermost one that contains it |
| `from_path`, `from_line`, `to_path`, `to_line` | `trace` | The same, for each end |

`path` and `line` together select any definition. A qualified name does not: it is the file and the identifier, so overloads in one file share it.

A name may also be written as an owner and a member: `Guard.AgainstNull`, `Guard::AgainstNull`, `Mailer#deliver`. It is tried only when the name is not itself a definition and not a qualified name, and it selects the member whose qualified name ends in the owner and the member. Leading segments the index does not hold, such as a namespace, are dropped one at a time (`Serilog.Guard.AgainstNull` finds `Guard.AgainstNull`). An owner that does not declare the member finds nothing.

A tool that is about one kind of thing prefers that kind when several definitions remain. `implementations` prefers a type over a method of the same name. `callers`, `callees` and `trace` prefer a function or method. The answer says when it chose this way. `definition` shows every matching definition and `symbol` lists them all.

When the name has definitions and none is of that kind, the tool does not answer for the wrong one. The first line says so, with `outcome: kind_not_indexed` and no rows:

```text
UNKNOWN — no type named "BenchmarkReporter" is indexed, so implementations answered for nothing. The only definition(s) of that name: a method at src/reporter.cc:33, and none has an extends or implements relationship recorded.
```

A zero there would be a statement about a constructor, read as one about the type. A `path` or `line` is the caller choosing and is honoured. `implementations` still answers for a method that has an extends or implements relationship recorded (an override is one), and `callers` still answers for a class, where it counts what constructs it.

### Type hierarchies

`implementations` lists every type that reaches the target through `extends` and `implements` edges, direct ones first, then by depth and the strength of the path. Each type appears once, at its shallowest depth, and a row below depth 1 says which type it names and that its confidence is the weakest link of the path. The walk is bounded at depth 8 and 20,000 types; a floor is reported "at least". `direct_only=true` lists the direct subtypes alone and still counts the rest:

```text
HandlerInterface (src/Monolog/Handler/HandlerInterface.php:21): 69 implementing or extending it (4 directly, 65 through other types; direct_only=true lists the direct ones alone), 0 it implements or extends.
```

A row is always a type. An anonymous class expression, or a class declared inside a function body, is attributed by the extractor to the function that contains it, so its extends edge starts at a function (hono's `buildInitParams` holds a class that extends `RegExpRouter`). Such an edge is not a subtype row. It is counted on the first line, in one clause, and the enclosing functions are named in a note:

```text
Router (src/router.ts:29): 6 implementing or extending it, all directly; 1 anonymous or local type(s) inside functions also extend it (not rows: they are not types), 0 it implements or extends.
note: 1 anonymous or local type(s) declared inside functions extend or implement Router: inside buildInitParams (src/router/reg-exp-router/prepared-router.ts:98). They are subtypes with no name of their own, so they are counted here and are not rows of the list.
```

This does not lead `INCOMPLETE` by itself: the edges are recorded and counted. The anonymous expressions the index recorded no edge for are the text check below.

Supertypes are the target's direct ones. The index holds supertype references that did not become subtypes, and when it does the first line leads `INCOMPLETE` with their count, so the verdict cannot be `strong`:

| What the first line counts | Why the type is missing |
|---|---|
| Supertype references that bound to the target and became no edge | The extending type has no definition in the index: `impl Matcher for ExternalType` |
| Supertype references that are ambiguous, unresolved or pending | The spelling is all that is known |
| Lines in a source file that declare ANOTHER named type with the target in its supertype list, and are recorded as no supertype reference | The extractor did not read the declaration, such as `class URL(click.ParamType[str])` |
| Lines that build an anonymous class or object with the target as a supertype (`new Target() {`, Kotlin's `object : Target()`, `new class extends Target`), counted apart | An anonymous type has no name, so a list of types cannot carry it. The first line says "N anonymous class or object expression(s) name it as a supertype and are not listed" |

The last two are a text check of the kind described under "A function passed as a value", and a doubt, not a finding. It reads source files of a compatible language only, and a line counts only when it reads as a declaration in the form its language writes it: `extends` and `implements` in Java, TypeScript and PHP, `:` in Kotlin, C#, C++ and Swift, `extends` and `with` in Scala, `impl Target for X` and `trait X: Target` in Rust, the parenthesised bases of a Python `class`, `<` and `include` in Ruby. The target must be in the supertype list as a whole name at its top level. So a generic constraint (`<T extends Target>`, `where T : Target`), a wildcard bound (`? extends Target`), a type argument of another supertype (`extends Base<Target>`), a constructor or method parameter, a forward declaration (`class Target;`), the target's own declaration and every line of documentation are not counted. Go has no pattern, because its interfaces are satisfied without naming them and its embedded types are references. Types that reach the target only through a type whose own supertype reference is unbound are not counted. The count of supertype references that did not bind comes from the index and not from the text, and is unaffected.

## Paging

`context`, `references`, `callers`, `callees`, `implementations`, `rename`, `impact`, `tests`, `plan`, `blindspots`, `changes`, `endpoints`, `tables`, `config` (when it lists keys) and `estate` take `limit`, `offset` and `cursor`. The `graphlume` front door passes `limit`, `offset` and `cursor` on to the action it runs.

| Argument | Default | Maximum |
|---|---|---|
| `limit` | 50; 25 on `callers` and `references` | 200 |
| `offset` | 0 | none |
| `cursor` | none | one cursor, in place of `offset` |

An answer that does not carry every row says how many exist and what to pass next:

```text
truncated: showing rows 1-25 of 125 caller(s), so 100 are not shown here. Pass offset=25 to read on (limit accepts up to 200)
next_cursor: AWQCBtGr8pSloI6KwwGxFCc4cFV9qgAkZHc_SqdF (pass it as cursor to read on; it is refused only if the row it continues after is gone)
```

`next_cursor` (also a field of the structured answer) carries the next offset and the row it continues after (the last row of the page: its kind, name, path and line), under an HMAC with a key the server makes when it starts. Pass it back as `cursor` with the same other arguments. An offset reads whatever the index holds when the next page is asked for, so a re-index or an incremental update in between skips or repeats rows without a word. A cursor resumes after its row instead: an edit that does not touch the rows being paged, or a re-index that keeps them, does not refuse it, and where the whole answer is held in memory rows added or removed ahead of the row do not matter. It is refused only when the row is gone:

Every tool that takes a symbol accepts it as `name` or as `symbol`; when both are given the tool's own spelling is used. Arguments that do not match a tool's schema are refused as `invalid_argument` with the argument names the tool takes in the hint.

| Code | When | What to do |
|---|---|---|
| `anchor_gone` | The row the cursor continues after is no longer in the answer: it was removed or renamed, or, for an answer paged in the store (`callers`, `references`, `rename`, `callees`, `implementations`), rows ahead of it moved it | Call again without `cursor`, from the first page |
| `invalid_cursor` | The cursor was altered, was issued by another server (or before a restart), belongs to a call with other arguments, or came with `offset` | Pass `next_cursor` exactly as given with the same arguments, or call again without it |

`anchor_gone` is a recoverable condition, so it comes back as an ordinary answer with no rows and the way out in its notes, not as `isError`. `invalid_cursor` is a malformed argument and is a tool error (`isError` with the code in the text), as every malformed argument is, not a JSON-RPC error. 

An answer is also limited in size, so a page can hold fewer rows than `limit`. The limit is 24 KB of rendered text, except where the call carries a token budget: `context`'s `max_tokens` (2000 when none is given), `changes`' `budget`, and `budget` on the `graphlume` tool's `search`, `symbol`, `read_symbol`, `explore`, `callers`, `callees`, `references`, `impact`, `context`, `memory_search` and `batch`. Those hold the whole rendered answer to the budget × 4 bytes. The last rows are left for the next page; only the source of a first row that would not fit by itself is shortened. When a `budget` does not hold every row, long notes are folded into one line, `Cut short to fit budget=N: ...`, with the opening of each, before rows are cut. A page that could hold no row at all carries no cursor and names the budget to repeat the call with. A cursor may be followed with another `budget`. `page.returned` and `page.next_offset` say how many it holds. `search`, `deadcode`, `hotspots` and `owners` take `limit` with their own defaults and no `offset`; `structure` and `busfactor` page with an `offset` of their own and carry no cursor.

## What an answer will not state as fact

**Whether a definition is exported.** The index sets its exported flag from the first letter of the name. That is the language's own rule in the languages below and a guess everywhere else. Outside them an answer says the export status is unknown, `impact` adds no points for it either way, and `deadcode` grades the candidate `possible`.

| Language | Why the flag is trusted |
|---|---|
| `go` | An upper-case first letter is the language's own export rule |

The table is `exportedFlagTrusted` in `internal/capability/exported.go`. `TestExportedTableIsDocumented` keeps this copy in step with it.

**How often a low-confidence relationship is right.** It varies by language and by project. `impact` leaves `low` relationships out by default and counts what it left out, but quotes no precision figure. [Accuracy](../accuracy.md) says how precision is measured, and `graphlume accuracy` measures it on your repository.

**That a row is a call to the definition.** A qualified call is bound through what its qualifier names: an imported package, a module, a type. A call on a value whose type nothing states is bound on the member name alone, and only when one type declares a member of that name. The index records which it was (`symbol_references.receiver_kind`). Each caller row says how the call is written when it carries a qualifier (`written as errors.New`), and a note counts the calls made on a value or an expression, which are the rows most likely to be a call to something else.

## Names

Every tool is `<verb>_<noun>`, with one name and no aliases; see
[naming conventions](naming-conventions.md).

## Prompts and instructions

The server sends under 900 bytes of session instructions and offers five
prompts: `plan_refactor` (argument `symbol`), `review_change` (argument
`symbols`), `review_brief` (arguments `base` and `head`), `get_oriented` and
`partition_work` (arguments `symbols` and, optionally, `task`).
See [protocols](../guides/protocols.md#mcp).

`review_brief` (arguments `base`, optional `head`) is computed when it is
asked for. It lists the symbols the range changed, each with four factors
shown as measured: `proven_callers` (direct callers a compiler proved, tests
excluded), `churn` (recent commits touching the file, counted as `hotspots`
counts them), `tests` (tests that reach the symbol; `untested` when none do)
and `policy_violations` (from `graphlume policy check` for the same range, by
rule id). The list is ordered by those factors in that sequence, each compared
as a raw count, then by path and name; there is no weighted score. A factor
that could not be measured (no git history, no policy) is said to be
unmeasured, never shown as zero. The first 50 entries are listed and the rest
are paged through `changes`; the review steps follow the list. Outside a git
repository, or with no index, the prompt answers with why.

## Resources

Every profile, `compact` included, offers two read-only resources, as
`application/json`. They add no tool and no schema to the tool list.

| URI | What it holds | `ttlMs` | `cacheScope` |
|---|---|---|---|
| `graphlume://deny-list` | `secret_bearing`: the file names, extensions, directory names, name patterns, public suffixes and template suffixes of the files GraphLume never lists, excerpts or serves. `do_not_read`: the rules of the files not to open in full (vendored directories, lockfiles, generated suffixes, generated-file header markers in the first 512 bytes, and the size above which a file is oversized), with this index's files that match them by path and size: the same list, bounded the same way, as `context`'s stable block, and `files_total` for all of them. `index_revision` names the run. Without an index, `unresolved` says why and `files` is null. | 0 | `private` |
| `graphlume://policy` | The `policy:` block of `.graphlume.yml` the server was started with: each configured rule type in catalogue order with its SARIF id and summary, and the block as configured. With no block, `rules` is empty and `note` says that no rule is checked. | 300000 | `private` |

Both lists are the classifiers' own tables, not a copy kept beside them. The
deny list changes with every re-index, which `serve` runs as files are edited,
so it is never served as fresh. The policy changes only when the server
restarts. Both describe one private repository, so only the requesting user's
client may cache them.

A client without resource support gets the same two documents from
`overview`, which every profile exposes (on `compact`, `action: overview`):
two notes give the counts and the configured rule types and name the two
resources. Where structured results are sent, `rules.deny_list` and
`rules.policy` carry the documents whole.
Conventions are not offered.
