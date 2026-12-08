# GraphLume gap register

Date: 2026-12-08. Code at `85feac8` (dev). Everything ships in v1.1.0.

This file lists every known gap in one place. The phases and order of work are in [2026-12-08-agents-ides-edge-case-plan.md](2026-12-08-agents-ides-edge-case-plan.md).

## How this was found

- Ten read-only code audits:
  - IDE and filesystem behaviour;
  - agent clients;
  - git and worktrees;
  - languages;
  - CLI;
  - MCP tools;
  - portal and hub;
  - security and operations;
  - frameworks and repo layouts;
  - install, docs and tests.
- An end-to-end run on 10 real repositories.
- CPU and memory profiles of a full index and of a one-file update.
- Items marked **✓** were checked again by hand in the code.
- Paths are relative to the repository root. Where a path is shown without a top folder, it is under `internal/`.

**Severity**

| Code | Meaning |
|---|---|
| **S** | Security or data loss |
| **M** | Major: a wrong answer or a broken common workflow |
| **m** | Minor: polish, consistency or a rarer setup |
| **F** | A missing feature |

**Effort:** S is hours, M is a day or two, L is several days.

| Area | S | M | m | F |
|---|---|---|---|---|
| 1. Git, worktrees, concurrency | 0 | 4 | 5 | 0 |
| 2. Filesystem and watcher | 0 | 3 | 5 | 0 |
| 3. Agent clients | 0 | 4 | 7 | 0 |
| 4. MCP tools | 0 | 12 | 21 | 9 |
| 5. CLI | 2 | 6 | 25 | 10 |
| 6. Portal and hub | 1 | 4 | 21 | 10 |
| 7. Security and operations | 10 | 6 | 4 | 9 |
| 8. Languages and frameworks | 0 | 13 | 25 | 8 |
| 9. Performance | 0 | 3 | 2 | 0 |
| 10. Install and packaging | 0 | 3 | 19 | 9 |
| 11. Docs | 0 | 4 | 8 | 0 |
| 12. Tests and CI | 0 | 1 | 4 | 0 |
| 13. Enterprise: server, audit, workflows | 0 | 4 | 10 | 8 |
| 14. Index size and incremental speed | 0 | 3 | 5 | 0 |
| 15. Lessons from GitNexus | 0 | 2 | 11 | 8 |
| **Total (328)** | **13** | **72** | **172** | **71** |

The same gap is often found from more than one direction. Each one is listed once, in the area where it is fixed, and the other areas cross-reference it.

---

## 1. Git, worktrees, many agents on one repository

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| G1 | M | A new worktree builds its index from scratch: 30 agent worktrees mean 30 full builds, with no answers until each finishes | `cli/autoindex.go:175` (post-checkout on `worktree add`) | Seed it from the main checkout's index with SQLite online backup, re-stamp trust for the new path, then run an incremental update | M |
| G2 | M | The server's edit check ignores a rebase, merge, cherry-pick, revert or bisect in progress, so it indexes intermediate states and conflict markers **✓** | `cli/editrefresh.go`, `cli/writerlease.go` never call `RewriteInProgress` | A shared "git operation in progress" check covering `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `sequencer/` and `BISECT_LOG`, used by serve, watch and hooks | S |
| G3 | M | Answers can mix files from before and after an update, because each slice commits 100 files | `cli/watch.go` (lockedRefresh), read paths | Run each tool call in one read transaction (a WAL snapshot) | M |
| G4 | M | Visible nested worktrees and submodules are indexed into the parent, which duplicates symbols | walker | Skip a directory whose `.git` is a file; index submodules only when `submodules: true` is set | S |
| G5 | m | `git stash` and `reset --hard` fire no hook, so the index waits for the next edit check or watcher tick | git has no hook for these | Document it; the edit check compares the index revision with HEAD at each call | S |
| G6 | m | Git LFS pointer files are indexed as text | walker | Detect the `version https://git-lfs` header and skip the file | S |
| G7 | m | Taking over the writer lease after the holder dies takes up to 5 s | `lease/lease.go` | Check whether the holder's pid is alive on contention | S |
| G8 | m | A WAL checkpoint can be starved by readers in other processes, so the WAL grows | store | A periodic `wal_checkpoint(TRUNCATE)` while the repo is idle; cap the WAL size | S |
| G9 | m | Hooks kept in the work tree (husky, lefthook) run a bare `graphlume`, which fails under a minimal PATH | `cli/hooks.go:647` | Document chaining; give an absolute fallback path when it is known | S |

## 2. Filesystem, IDE behaviour, watcher

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| W1 | M | Default build-output excludes apply only at the root. Nested `target/`, `build/`, `dist/` and `node_modules` are indexed, and `bin/`, `obj/`, `out/`, `venv/`, `__pycache__/`, `Pods/` and `DerivedData/` are never excluded **✓** | `config/config.go:861-864`, `ignore.go:119` | Make the patterns match at any depth; add the missing ecosystems | S |
| W2 | M | The watcher ignores `.gitignore`, so it watches gitignored build trees. They count toward the 8,192-directory cap and fire events on every build **✓** | `predicate.go:9` | Prune directories that the root and first-level `.gitignore` files ignore, plus the default excludes | S |
| W3 | M | No polling fallback on Linux or Windows. WSL2 `/mnt/c`, Docker bind mounts, NFS and 9p deliver no events, and `watch` says nothing | watcher | A write-and-wait probe at start; fall back to a size and mtime sweep and say so once | M |
| W4 | m | A deleted or moved root is dropped silently by the macOS scanner | `scan.go:341` | Detect it and stop with a message | S |
| W5 | m | An event-queue overflow (more than 4,096) loses watches on new directories | `drain.go:63` | Re-walk the tree and re-register on overflow | S |
| W6 | m | `watch --all` restarts a failing repository every minute, adding up to 8,192 descriptors each time | `cli/watchall.go` | Back off (1 min, 5 min, 30 min) and keep a total descriptor budget | S |
| W7 | m | Visible editor scratch files are indexed: `foo.go~`, `*.orig`, `*.rej`, `*.tmp`, `*.bak`, and JetBrains `___jb_tmp___` | `hidden.go` (dot-files only) | Exclude them by default | S |
| W8 | m | Network filesystems only get a warning. Mapped SMB drives on Windows are not detected, and SQLite WAL over NFS/SMB can corrupt the index | `netfs_other.go` | `GetDriveType` = `DRIVE_REMOTE`; keep the index on local disk under the user cache unless `storage.allow_network_fs` is set | M |

## 3. Agent clients (Claude Code, Cursor, Codex, Gemini, Antigravity, JetBrains, desktop apps)

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| C1 | M | Desktop clients start the server in `$HOME` with no `--project`. Roots are asked once, with a 500 ms limit, never retried, and `roots/list_changed` is ignored. A stray index above the working directory wins **✓** | `cli/serve_noindex.go:296-305` | Always ask for roots; retry with backoff; handle `list_changed`; prefer a root over a working-directory guess | M |
| C2 | M | User-level entries run a bare `graphlume`, which GUI apps started from the Dock often can't find | install | Write the absolute (unresolved) binary path for GUI clients | S |
| C3 | M | Multi-root workspaces serve only the first root | `cli/serve_noindex.go:357` | Serve every indexed root; tools take an optional `project` | M |
| C4 | M | Config read-modify-write races the client's own writes to `~/.claude.json`; key order is lost, and large integers become floats | install and clean | Recheck mtime and size before the rename, retry once; edit with an order-preserving JSON patch | M |
| C5 | m | The `full` profile has about 54 tools, over Cursor's limit of about 40 | profiles | Default Cursor to `standard`; warn when a profile exceeds a client's limit | S |
| C6 | m | Edge cases in the Codex TOML splice: quoted and inline tables; uninstall leaves the `.env` sub-table and Continue's file | install | Handle both; remove both on uninstall | S |
| C7 | m | Only Claude Code gets the read and search hook | hooks | Register hooks for clients with a documented mechanism; elsewhere, say plainly in `install --list` that the client has none | M |
| C8 | m | The statusline is never set up automatically | `init` | In `init --all`, install it when Claude Code is detected and no statusline is set; never replace another one; add `--no-statusline` | S |
| C9 | m | No detection that the parent process died, so orphaned `serve` processes can linger | serve | Exit on stdin EOF plus a parent-pid poll | S |
| C10 | m | Remote development (SSH, devcontainer, WSL, Codespaces) is undocumented | docs | Add a guide: install inside the remote, and how the client's server entry maps there | S |
| C11 | m | `install --list` doesn't show the short client names that `--only` accepts | `cli/install.go` | Add a name column | S |

## 4. MCP tools (what agents call)

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| T1 | M | The `min_confidence` description says the default is low, but `context` defaults to medium **✓** | `mcp/tools.go:114`, `mcp/taskcontext.go:74`; docs/reference/mcp-tools.md:113 vs :165 | `context` gets its own argument with the correct text | S |
| T2 | M | `plan` has the same mismatch | `mcp/capabilities.go:30,1095` | Separate argument struct, "Default medium" | S |
| T3 | M | `symbol` stops at 50 rows with no truncated flag and no paging | `mcp/tools.go:988`, `registry/query.go:54` | Read limit+1 and mark truncated; add `within` and `offset` | S |
| T4 | M | `explore` swallows read errors and reports them as "0 callers" | `mcp/explore.go:90,94,162,179,202` | A failed section says "unavailable: <err>" | S |
| T5 | M | `explore` and `impact` give different reach for the same symbol (hub limit 50 vs 0, floor low vs medium) | `mcp/explore.go:161` | Use the same defaults, or state the ones used | S |
| T6 | M | `explore` lists 10 of N callers and callees without saying so | `mcp/explore.go:57-63` | Mark truncated; point to `callers` | S |
| T7 | M | `rename` misses interface declarations, sibling implementations and overrides, so the applied plan may not compile **✓** | `mcp/rename.go:746` (`checkValueUse=false`), `:331-337` | Add IMPLEMENTS/EXTENDS counterparts as sites | M |
| T8 | M | `rename` has no name-collision check and no check for a Go export flip | `mcp/renamecheck.go:99-124` | Look up `new_name` in the same scope; warn on a capitalization change | M |
| T9 | M | The front door's description is wrong in three ways **✓**: it says changes/owners/hotspots are in standard (full only); it calls `search` regex (it is FTS5); its `diff` parameter claims to feed impact, which ignores it | `mcp/tools.go:727-728`, `registry/read.go:557`, `mcp/frontdoor.go:221-241` | Correct the text; pass the diff to impact's dry run | S |
| T10 | M | No tool answers "what do my uncommitted edits break". `changes` needs a commit `base` and is full-only; on standard, `diff` only compresses text | `mcp/change.go:32-45` | `changes head=WORKTREE/STAGED`; move `changes` and `implementations` into standard; rename `diff` to `compress_diff` | M |
| T11 | M | `search` returns file paths only, with no line, snippet or match count | `mcp/search.go:286-291` | Return the best 1–3 lines per file (FTS5 `snippet()`) | M |
| T12 | M | Any edit between pages makes the cursor stale; with `watch` running, every page can come back `stale_cursor` | `mcp/cursor.go:262-272`, `mcp/server.go:640` | Key cursors on stable sort keys | M |
| T13 | m | An unknown `symbol kind` gives "Not found" | `mcp/tools.go:60` | Validate it and list the valid kinds | S |
| T14 | m | `graph` SQL can see rows from a staging run during a rebuild | `mcp/tools.go:714-719` | Committed-run views; list the columns in the description | M |
| T15 | m | `overview` and the server instructions disagree on what to call first | `mcp/tools.go:386`, `mcp/guidance.go:52` | Align the wording | S |
| T16 | m | `search` has no `within`, `lang` or `offset`; past 200 results nothing is reachable | `mcp/search.go:16-22` | Add them | S |
| T17 | m | `context` can't be scoped to a folder | `mcp/taskcontext.go:21-45` | Add `within` | S |
| T18 | m | No `exclude_tests` on callers, references or impact | `mcp/tools.go:93` | Add it, using `capability.IsTestPath` | S |
| T19 | m | `context` has three overlapping size knobs (`limit`, `max_files`, `max_tokens`) | `mcp/frontdoor.go:135` | Alias one and document which one wins | S |
| T20 | m | `stale_cursor` and "not resolved" come back as `isError`, against the server's own policy | `mcp/cursor.go:164`, `mcp/frontdoor.go:121` | Return them as guidance | S |
| T21 | m | A wrong argument name gets the raw SDK error. Tools use `name`, `symbol` and `file_path` inconsistently | `mcp/minconfidence_test.go:173` | Aliases, or rewrite schema errors with a hint | S |
| T22 | m | `graph` errors use `bad_request`, which has no hint | `mcp/query.go:48` | Use `invalid_argument` and name the tables | S |
| T23 | m | The 60 s timeout discards all partial work | `mcp/usage.go:585,680` | Return what was reached with `truncated_reason=deadline` | M |
| T24 | m | Report tools can return 8 MiB of structured output, in a different envelope | `mcp/reports.go:56,84`, `mcp/folders.go:113` | Cap it; use the common envelope | M |
| T25 | m | Paging uses both `next_cursor` and `next_offset` | `mcp/server.go:621`, `mcp/tools.go:481,489` | One name | S |
| T26 | m | `explore` repeats a portal note in every answer | `mcp/explore.go:226` | Drop it from MCP answers | S |
| T27 | m | `outline` and `skeleton` duplicate each other | `mcp/tools.go:526,619` | Merge them, or alias one | S |
| T28 | m | No tool annotations (`readOnlyHint`, `destructiveHint`), and the front door mixes read and write actions | `mcp/frontdoor.go:415-456` | Annotate every tool; split write actions into a separate edit tool | S |
| T29 | m | Only 2 static resources: no templates, no subscriptions, no `list_changed` | `mcp/resources.go:96-115` | Templates for symbol, outline and status; `resources/updated` after a refresh | M |
| T30 | m | No argument completion for prompts | `mcp/guidance.go:115-210` | A prefix lookup on symbol names | S |
| T31 | m | No progress notifications; only two tools honour cancellation | `mcp/taint.go:81`, `mcp/handoff.go:927` | Progress per hop or batch | M |
| T32 | m | The output schema leaves `items` untyped | `mcp/server.go:619` | A minimal item schema | S |
| T33 | m | The hub's map views misread rows that contain `|` (see P5) | `mcp/query.go:63` | Structured rows | S |
| TF1 | F | Field and variable read/write sites ("who writes this field") | `pkg/model/model.go:128` (tables only) | | L |
| TF2 | F | CODEOWNERS owners and required reviewers | `mcp/owners.go:133` (git authors only) | | M |
| TF3 | F | Git history of one symbol (`git log -L`) | | | M |
| TF4 | F | Tests for a file or a set of changed files (reverse mapping) | | | M |
| TF5 | F | Feature-flag usage (LaunchDarkly, Unleash, OpenFeature, home-grown) | | | M |
| TF6 | F | Outbound HTTP and gRPC calls within one repository | | | M |
| TF7 | F | Column spans on reference sites, so rename edits can be applied directly | `mcp/rename.go:33-53` | | S |
| TF8 | F | List symbols by package, file or kind without SQL | | | S |
| TF9 | F | `changes` and `implementations` in the front door and the standard profile | | | S |

## 5. CLI

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| L1 | S | `init --force` deletes the index, including invariants written by people, with no backup **✓** | `cli/init.go:198-204`, `registry/oracle.go:264` | Carry invariants into the new index, or keep `index.db.pre-force` | M |
| L2 | S | `index pull --force` and `snapshot pull --force` drop local invariants, and `.bak` is deleted on success | `cli/index_artifact.go:1413-1450` | Copy invariants into the candidate; keep `.bak` until the next good run | M |
| L3 | M | Plain `clean` removes the project's `.graphlume/` (lessons, invariants), hooks and configs without asking | `cli/clean.go:190` | Ask, or require `--force`, when the index holds them; add `--keep index` | S |
| L4 | M | `watch --all` is refused from `$HOME`. The broad-root check is keyed on `cmd.Name()`, so it also catches `hooks install` and `indexers install` **✓** | `cli/root.go:466-469,841` | Skip it for `--all`; key on `CommandPath()` | S |
| L5 | M | Git hooks pin the symlink-resolved, versioned binary path, so they skip silently after `brew upgrade`, while `status` still says "kept current by git hooks" **✓** | `cli/hooks.go:647-657,58-63`, `cli/commands.go:314` | Write the unresolved shim path; `hooks status` and `doctor` check that the binary exists and its version | S |
| L6 | M | Gates exit 1 for both "violation found" and "tool broke" | `cli/arch.go:145`, `cli/root.go:829` | A distinct code for operational errors | M |
| L7 | M | No exit-code convention: "2" has 6 meanings; `vulns` uses 3 for usage errors; "not found" is 1 in some commands and 0 in `tool call` | `cli/policy.go:30`, `cli/system.go:145`, `cli/enrich_status.go:215`, `cli/supplychain.go:249` | 0 ok, 1 verdict, 2 usage, 3+ operational | M |
| L8 | M | Windows: ANSI colours and spinners are written without enabling VT processing | `cli/ux.go:45-56` | `SetConsoleMode(ENABLE_VIRTUAL_TERMINAL_PROCESSING)` with a fallback | S |
| L9 | m | The debug bundle is incomplete (skips 4 doctor checks, no log tails) and not anonymised (absolute paths, username) | `cli/bundle.go:88-180` | Reuse the full doctor list; home-relative paths; add log tails, processes, indexers and hooks | M |
| L10 | m | `uninstall --self` on a Homebrew or Scoop binary fails after everything else is already wiped | `cli/uninstall.go:23`, `cli/clean.go:754` | Check the package manager first; print `brew uninstall` | S |
| L11 | m | `--yes` vs `--force` consent flags are inconsistent | `cli/init.go:541`, `cli/indexers.go:780`, `cli/clean.go:364` | `--yes/-y` for "don't prompt"; `--force` for "destroy" | S |
| L12 | m | `--hooks` means git hooks in `init` and `clean` but a session hook in `setup` | setup help | Rename it to `--session-hook` | S |
| L13 | m | Client selection is `--only` (install), `--client` (setup), and `--ide all` (init) | `cli/install.go:538`, `cli/setup.go:53` | `--client` everywhere | S |
| L14 | m | `--profile` defaults and help differ per command | `cli/init.go:545`, `cli/serve.go:364`, `cli/tool.go:62` | One shared help string showing the effective default | S |
| L15 | m | Gate flag names vary: `--fail-on`, `--fail-on-violations`, `--fail-on-regression`, `--fail-on-leads`, `--strict`, `--check` | | Standardise on `--fail-on`, with aliases | S |
| L16 | m | `--all` has four meanings (init wizard, clean wipe, watch/ps repos) | | `clean --everything` only | S |
| L17 | m | `clean --project` shadows the global `--project` with different meaning | `cli/clean.go:356` | Rename it to `--target` | S |
| L18 | m | No `--json` on `clean --list`, `clean --dry-run`, `install` or `install --list` | `cli/clean.go:48`, `cli/install.go:445` | Emit the structs that already carry JSON tags | S |
| L19 | m | `init --all` has no `--dry-run` | | Reuse `installClients(dryRun)` | M |
| L20 | m | "No index" advice says "run `graphlume init`", which doesn't index; `index` refuses without init | `cli/root.go:623`, `cli/index.go:96` | Say `init --all`; let `index` create the index | S |
| L21 | m | `workspace list` says "indexed" for a deleted folder and shows no size | `cli/workspace.go:84-128` | Use the `clean --list` columns | S |
| L22 | m | `logs` can't show `hub` or `network`; `--follow` exits when the log does not exist yet | `cli/why.go:131-146` | Accept user-level logs; wait under `--follow` | S |
| L23 | m | Shell completion is static only | (no `ValidArgsFunction`) | Enum and registry-backed completions | M |
| L24 | m | `doctor --vacuum` has no free-space check | `cli/commands.go:1314` | Check first; add `index compact` | S |
| L25 | m | Windows `clean --processes` sees only registered processes | `cli/clean.go:415` | `CreateToolhelp32Snapshot` | M |
| L26 | m | Windows `reload` is unsupported, so revoking a token needs a restart | `cli/reload_windows.go:10` | Watch the token file's mtime | S |
| L27 | m | `-o/--out` and `-n` vary across commands; `scip import --max-bytes` takes a negative value for "no cap" | | Align the names; use `0` or `off` for "no cap" | S |
| L28 | m | `snapshot pull` has no `--update`; nothing installs an `index export` directory | | `--update`; `index import DIR` | S |
| L29 | m | `--memory-limit` and `--workers` exist only on `index` | `cli/index.go:144` | Add them to `init`, `watch` and `resolve` | S |
| L30 | m | `ui` help shows its default twice; `-d` is a dead flag | | Fix the text; `MarkDeprecated` | S |
| L31 | m | No `FORCE_COLOR`, `CLICOLOR_FORCE` or `--color` | `cli/ux.go:46` | Honour them | S |
| L32 | m | `migrate` takes no backup and has no disk-space check | | Check free space; keep `index.db.pre-vN` | S |
| L33 | m | No reference page for the `query` language | docs | Write one | S |
| LF1 | F | `graphlume upgrade` / `version --check` | | | M |
| LF2 | F | `invariant export`, `import` and `remove` | | | S |
| LF3 | F | `workspace prune` for registry entries whose folder is gone | | | S |
| LF4 | F | A launchd, systemd or Task Scheduler service for `watch --all` | | | M |
| LF5 | F | `ps stop <pid>` / `watch stop` | | | S |
| LF6 | F | `serve list-tokens` and `revoke-token` | `cli/serve_team.go:348` | | S |
| LF7 | F | `indexers uninstall <name>` | | | S |
| LF8 | F | Index pull from a generic URL, S3 or GitLab | | | M |
| LF9 | F | `migrate --check` | | | S |
| LF10 | F | `status --fail-if-stale` for CI and hooks | | | S |

## 6. Portal and hub (`graphlume ui`)

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| P1 | S | Reads need no token, so any local account can list repos and read source through `/p/<id>/api/v1/tools/*`. The security doc claims otherwise **✓** | `uihub/server.go:66-81,131`, `docs/security.md:388-411` | An HttpOnly SameSite cookie from the token, required on every route except bare health | M |
| P2 | M | The answer cache re-runs up to 96 calls in every open runtime on each revision change, so the hub burns CPU while agents edit | `answercache/cache.go:108,481-506` | Debounce; re-warm only recent calls; skip idle runtimes | S |
| P3 | M | More than 6 open tabs thrash the runtimes (60 s `overview` poll, runtime limit of 6) | `portal/assets/app.js:3914`, `multirepo/pool.go:88`, `uihub/runtimes.go:233` | Answer the poll from a revision stat; make the limit configurable | M |
| P4 | M | Symbol tabs (callers, impact, tests) show only the first page | `portal/assets/app.js:467-475,892` | "Load more" with offset paging | S |
| P5 | M | Map and graph views misread rows that contain `|` or a newline **✓** | `mcp/query.go:62-79`, `portal/assets/app.js:1877`, `portal/assets/map.js:103` | Read the structured rows | S |
| P6 | m | No `Sec-Fetch-Site` or remote-loopback check, so an `<img>` on any site can make the hub open projects | `portal/portal.go:87-110` vs `studio/guard.go:58-69` | Port Studio's guard | S |
| P7 | m | `--open` puts the token in the browser launcher's argv, visible in `ps` | `cli/ui.go:327,432` | Hand it over with a one-time code | S |
| P8 | m | A slow answer for the previous symbol page overwrites the new page's tab counts | `portal/assets/app.js:838,892` | Closure slots; abort on render | S |
| P9 | m | Browser requests have no timeout or abort | `portal/assets/app.js:70-76` | An AbortController per render | S |
| P10 | m | A stale page is shown only by a 1.6 s toast | `portal/assets/app.js:119` | A persistent banner | S |
| P11 | m | "Last indexed" comes from the registry, which the watcher and hooks never bump | `uihub/catalog.go:78`, `cli/index.go:293` | Read the index's own revision time | S |
| P12 | m | The catalog ignores the registry's `DBPath` | `uihub/catalog.go:94`, `cli/ui_hub.go:50` | Use `DBPath` (needed for W8) | S |
| P13 | m | One hung NFS root blocks the project list | `uihub/catalog.go:90` | Stat with a timeout; report `unreachable` | S |
| P14 | m | A moved repository can only be detached | `uihub/server.go:370` | `ui relocate`, or rebind by git identity | M |
| P15 | m | The hub never exits when idle | `cli/ui.go:271-347` | An idle timeout | S |
| P16 | m | An older running hub isn't restarted after an upgrade | `cli/ui.go:427` | Offer a restart on `schema_newer` | S |
| P17 | m | On a shared machine, `ui` joins another user's hub on 7777 | `cli/ui_hub.go:364-404` | Check the owner; otherwise pick the next port | S |
| P18 | m | `hub.log` is truncated at each spawn, and nothing caps its size or that of `network.jsonl` **✓** | `cli/ui_hub.go:424` | Rotate to `.1` and cap the size | S |
| P19 | m | "Raise accuracy" has no hub-wide concurrency cap | `cli/ui_enrich.go:18` | A semaphore of 1–2 with a queue | S |
| P20 | m | Map views hit the 3 s limit and the 200-row cap on big directories | `portal/assets/map.js:90-111` | Server-side rollup queries | M |
| P21 | m | Search is exact-name only, with no prefix or fuzzy match and no "more" | `portal/assets/app.js:673,3462` | Symbol FTS with paging | M |
| P22 | m | Every symbol page eagerly runs 5 tools | `portal/assets/app.js:892` | Counts only; load the body when a tab opens | S |
| P23 | m | An unknown route silently shows Home | `portal/assets/app.js:3382` | A "no page" state | S |
| P24 | m | The search combobox has no `aria-activedescendant` | `portal/assets/app.js:3453` | Option ids | S |
| P25 | m | Canvas map nodes can't be reached by keyboard | `portal/assets/map.js:230,1776` | Arrow and Tab focus, a live region | M |
| P26 | m | Docs say the hub never writes, but cleanup and enrich do | `docs/portal-architecture.md:53`, `portal/portal.go:28` | List every write route and its guard | S |
| PF1 | F | Source view with line anchors | | | M |
| PF2 | F | Open-in-editor links (vscode://, idea://, cursor://) | | | S |
| PF3 | F | Search across all attached projects | | | M |
| PF4 | F | Live updates (SSE) instead of a 60 s poll | | | M |
| PF5 | F | A freshness column per project: HEAD moved, pending updates, watcher | | | S |
| PF6 | F | A settings page and a view of the effective config | | | M |
| PF7 | F | A diff view next to the blast radius | | | M |
| PF8 | F | Permalinks pinned to a revision | | | S |
| PF9 | F | Hub version, stop and restart controls in the page | | | S |
| PF10 | F | Studio wired to the multi-repo hub | `cli/studio.go` | | L |

## 7. Security, privacy, operations

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| X1 | S | Files inside `.graphlume/` are written through symlinks. A cloned repo that commits `reindex.lock.pid` as a link to `~/.zshrc` gets that file overwritten by `serve` **✓** | `cli/indexlock.go:141`, `lockfile/lock_unix.go:23`, `lease/lease.go:76`, `cli/watchlease.go:64`, `auditfile/auditfile.go:395` | `O_NOFOLLOW` or `os.Root`; refuse when `git ls-files .graphlume` is not empty | S |
| X2 | S | Many vendor token formats are not redacted: OpenAI `sk-proj-`, Anthropic `sk-ant-`, `glpat-`, `npm_`, `pypi-`, `hf_`, `SG.`, `dop_v1_`, `shpat_`, Azure `AccountKey=` and `sig=`, Twilio | `security/patterns.go:101-218`, `security/redact.go:26,635` | Port the gitleaks vendor rules | S |
| X3 | S | Redaction improvements never reach existing indexes (unchanged files are skipped by hash) | `registry/storedtext.go:24`, `cli/index_artifact.go:1286` | A redactor version stamp; rewrite stored text once | S |
| X4 | S | Atomic writes skip fsync, so a power cut can leave `~/.claude.json`, `.mcp.json` or `config.yml` empty **✓** | `cli/clean.go:873-905`, `config/declined.go:137-173` | Sync the file and its directory | S |
| X5 | S | `watch` never re-checks the schema version after a hook migrates the index; the `ErrSchemaNewer` remedy says `init --force` | `cli/watch.go:106`, `cli/commands.go:1422` | Check before each write transaction; fix the remedy text | S |
| X6 | S | A repo's `.graphlume.yml` overrides the user's settings (profile, capabilities, context budgets) with no ceiling | `config/config.go:950,986,1309-1341` | The user wins; the repo layer can only lower, and is capped | S |
| X7 | S | No sudo detection: a root-owned trust key makes every index foreign afterwards **✓** | (no `Geteuid` anywhere) | Refuse without `--allow-root`, or chown to `SUDO_UID` | S |
| X8 | S | Sensitive-path gaps: `.dev.vars`, `.yarnrc.yml`, `gradle.properties`, `local.properties`, `.docker/config.json`, `.terraformrc`, `.vault-token`, `*.ovpn`, `.flaskenv`; the `isEnvExample` exemption is too broad | `security/paths.go` | Add the names; match suffixes only | S |
| X9 | S | The symbol-text redactor fails open when it isn't wired | `registry/registry.go:738`, `cli/registry_redactor.go:10` | Refuse to write unredacted; add an archtest | S |
| X10 | S | Hardening gaps: | | | S |
| | | `~/.graphlume` is 0750, not the documented 0700 **✓** | `docs/security.md:575` | 0700 | |
| | | SQLite runs with `trusted_schema` on | | `trusted_schema=OFF` | |
| | | TS and Python Docker runners mount read-write, with network on and no cap-drop or limits | `indexer/run.go:595,745` | `:ro --network=none --cap-drop=ALL` plus limits | |
| | | `export` forces mode 0644 | `cli/export.go:668` | Honour the umask | |
| X11 | M | Temp directories leak after a crash: `graphlume-scip-*`, `graphlume-work-*` (full repo copies), `graphlume-provision-*`. 7 stale ones were on this Mac | `indexer/run.go:120`, `indexer/workcopy.go:29`, `indexer/provision.go:855` | Owner pid plus flock; sweep at start | S |
| X12 | M | Set-aside `index.db.damaged-*` and `untrusted-*` copies (up to 156 MB each) are never pruned | `cli/init.go:699`, `cli/indextrust.go:352` | Keep the newest for 7 days | S |
| X13 | M | Maven, Gradle and coursier caches in `jvm-home` grow without limit | `indexer/workcopy.go:98`, `indexer/run.go:626` | An age or size cap in the prune | S |
| X14 | M | Background builds run at full priority, and the memory limit isn't applied to watch or serve | `cli/enrich.go:255`, `cli/index.go:82` | nice 10 plus macOS background QoS; apply the memory limit | S |
| X15 | M | `init` sets aside a healthy index on any open error (EACCES, BUSY) | `cli/init.go:686-690` | Only when `quick_check` fails | S |
| X16 | M | A corrupt index is never repaired in the background; hooks and watch keep failing | `cli/commands.go:1418` | Set it aside once, rebuild, and report it | M |
| X17 | m | A full disk (ENOSPC, SQLITE_FULL) isn't classified, so the watcher keeps retrying | | Pause and report; show free space in `doctor` | S |
| X18 | m | Hub token files outlive a crashed hub | `procreg/procreg.go:104` | Sweep dead pids | S |
| X19 | m | The network ledger misses `gh`, `docker pull` and npm/dotnet subprocesses | `cli/index_artifact.go:459`, `indexer/provision.go:1023` | Write a ledger line before spawning | S |
| X20 | m | The "sanitized" bundle isn't anonymised (see L9) | `cli/bundle.go:88` | Placeholders | S |
| XF1 | F | Per-user auth for local servers (cookie, or a 0600 Unix socket) | | | M |
| XF2 | F | `graphlume gc` / `du` covering temp dirs, set-asides, caches, toolchains and dead registry entries | | | M |
| XF3 | F | Pause background work on battery or thermal pressure | | | M |
| XF4 | F | Self-healing for corrupt or foreign indexes, reported in status | | | M |
| XF5 | F | A `doctor` check of hook health (binary exists, version matches) | | | S |
| XF6 | F | Downgrade path and a version compatibility matrix | | | M |
| XF7 | F | Metrics: watch lag, update count, errors per repo (`observe.Init` is never called) | | | M |
| XF8 | F | `doctor --secrets`: rescan an existing index with the current rules | | | S |
| XF9 | F | A per-user index location for shared checkouts | | | M |

## 8. Languages, frameworks, repo layouts

**Coverage today**

| Language | Tier | Exact proof | Needs |
|---|---|---|---|
| Go | typed | go/types | Module cache; host GOOS only (N25) |
| TS / JS | typed | scip-typescript | Node |
| TSX | resolved (N9) | scip-typescript | Node |
| Vue, Svelte | resolved | via TS shadow | Node |
| Python, .ipynb | typed | scip-python | Node |
| Java, Kotlin | typed | scip-java | JDK, build, Docker or `--allow-repo-build` |
| Scala | typed | none (no sbt/Bazel detection) | |
| C, C++, CUDA | typed | scip-clang | compile_commands.json; 2 platforms |
| Rust | typed | rust-analyzer | cargo |
| C# | typed | scip-dotnet | .NET 10 + consent |
| Ruby | typed | scip-ruby | 2 platforms |
| PHP | typed | none | |
| Swift, ObjC, Dart | resolved | none | |
| Elixir, Lua, Zig, Bash, HCL, Clojure, Erlang, Haskell, OCaml, R, Julia, Solidity, Groovy, F# | resolved | none | |
| SQL, protobuf, Thrift, GraphQL, Prisma, Starlark, YAML, TOML, CSS, HTML | parsed | none | |
| Angular templates, ERB, EEx/HEEx, Pug, Dockerfile, Jsonnet | text | none | |
| Astro, .mdx, .razor, .cshtml, .hbs, .gotmpl | unmapped | none | |

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| N1 | M | Spring routes and JPA entities in Kotlin are not extracted | `analyze/api/routes.go:343-370`, `analyze/db/orm.go:95` | Route `.kt` through the Spring and JPA extractors | M |
| N2 | M | No Rails, Laravel/Symfony or Phoenix routes **✓** | `analyze/api/routes.go:127-199` | Extractors for `routes.rb`, `routes/*.php` plus `#[Route]`, `router.ex` | L |
| N3 | M | ASP.NET MVC attribute routes are missing (only minimal APIs are read) | `analyze/api/routes.go:1585` | An attribute-route extractor | M |
| N4 | M | Django `include()` mounts are never composed; DRF routers are not read | `analyze/api/routes.go:1076-1097` | Add them to the pymount graph | M |
| N5 | M | gRPC rpc→handler is ambiguous whenever generated stubs are committed | `registry/handlers.go:117-129,190` | Exclude generated files; prefer `Unimplemented*Server` embedders | M |
| N6 | M | ORM-to-table only for GORM, JPA, SQLAlchemy and Prisma | `analyze/db/orm.go:28-32,92` | Django and EF Core first, then TypeORM and ActiveRecord | L |
| N7 | M | TSX gets weaker receiver typing than `.ts` **✓** | `resolve/infer/language.go:914`, `parse/queries.go:1204` | Register the TS var-type query for tsx | S |
| N8 | M | The TS heuristic resolver ignores tsconfig `paths` and workspace package names | `resolve/infer/qualifier.go:195,243-258` | Feed in the `indexer/tsworkspace.go` data | M |
| N9 | M | Template usages are invisible, so template-only methods look dead | `parse/definitions.go:31`, `generic.go:333` | Extract Angular and ERB references | M |
| N10 | M | Maven reactors, Gradle multi-projects and .NET solutions are not folded: N builds, and sibling modules fail | `indexer/detect.go:244-272` | Fold them under the root | M |
| N11 | M | Java and Kotlin proof needs Docker or `--allow-repo-build`; Kotlin coverage is unverified | | Say so in `init`; verify scip-java's Kotlin support | S |
| N12 | M | Lombok and Spring DI are unresolved | | `medium` heuristics for `@Data`, `@Getter`, `@Builder`, `@Autowired`, `@Bean` | M |
| N13 | M | The Python `**/env*` exclude drops `environment.py` and `envs/` **✓** | `compilerindex.go:783` | `**/env/`, `**/.env/`, `**/venv*/` | S |
| N14 | m | Routes for JAX-RS, Quarkus, Micronaut, Ktor and Fastify `route({})` | `analyze/api/routes.go:403-539` | | M |
| N15 | m | Next.js pages and server actions; SvelteKit, Nuxt and Remix routes | `analyze/api/routes.go:207-245` | | M |
| N16 | m | No OpenAPI or Swagger ingestion | `analyze/generated/generated.go:21` | | M |
| N17 | m | Generated markers miss .NET `<auto-generated>`, Dart `*.g.dart` and `*.freezed.dart`, and `*.Designer.cs` | `analyze/generated/generated.go:168` | | S |
| N18 | m | sqlc and protoc links are file-level only | `analyze/generated/generated.go:26` | | M |
| N19 | m | Actix path attributes are missed, and Rocket is labelled Actix | `analyze/api/routes.go:1633` | | S |
| N20 | m | PHP namespaces are not mapped through PSR-4 | `parse/lang_php.go:52` | | S |
| N21 | m | pytest fixtures make no edges | | | S |
| N22 | m | `settings.gradle` is not a marker, so the check in `java.go` is dead code | `indexer/detect.go:73`, `indexer/java.go:64` | | S |
| N23 | m | `.mdx`, `.razor`, `.cshtml`, `.hbs`, `.gotmpl` and Astro are unmapped | `langdetect/detect.go:395` | | M |
| N24 | m | Protobuf, GraphQL, Thrift and SQL types are not bound across files | | | M |
| N25 | m | go/types checks only the host GOOS and default tags, without saying so | `resolve/gotypes/loader.go:198` | `go_build_tags`; report the files left unchecked | M |
| N26 | m | Bazel and sbt are not detected | `indexer/java.go:72` | | M |
| N27 | m | No exact proof for PHP, Swift, Dart or Scala; no detection markers | `indexer/detect.go:73-107` | Evaluate scip-php; say "heuristic only" in `init` | L |
| N28 | m | `.mjs`, `.cjs`, `.mts` and `.cts` are missing from detection and routes | `indexer/detect.go:392`, `analyze/api/routes.go:360` | | S |
| N29 | m | scip-clang and scip-ruby are pinned for 2 platforms only | `releasepins.go:84,119` | Say so per platform | S |
| N30 | m | `.slnx` is not recognised | `indexer/detect.go:252` | | S |
| N31 | m | UTF-16 source files are skipped as binary **✓** | `acquire/fs/walk.go:1041` | Detect the BOM and transcode | M |
| N32 | m | A UTF-8 BOM is stripped only in the C preprocessor | `parse/cond.go:144` | Blank it before detection and parsing | S |
| N33 | m | Files over 2 MiB lose text search too | `config/config.go:181,831` | A text-only fallback | M |
| N34 | m | Lockfiles, `*.map`, `*.min.css` and `*.bundle.js` are not excluded | `config/config.go:864` | | S |
| N35 | m | `third_party/`, `extern/` and `bower_components/` are indexed as first-party code | `config/config.go:861` | Classify them as vendored | S |
| N36 | m | `linguist-generated` in `.gitattributes` is ignored | | | S |
| N37 | m | The tree-sitter heap ceiling is off by default | `parse/heapceiling.go` | | S |
| N38 | m | Cross-language links are heuristic only | | | L |
| NF1 | F | Route extractors: tRPC, plus the ones in N2, N3, N14 and N15 | | | L |
| NF2 | F | More ORMs: Sequelize, Drizzle, Mongoose, Ent | | | L |
| NF3 | F | Compiler proof for PHP, Dart, Swift, Scala and Bazel builds | | | L |
| NF4 | F | Template reference extraction: HEEx, Razor, Blade | | | M |
| NF5 | F | Go build-tag and GOOS variants | | | M |
| NF6 | F | Composer PSR-4 resolution | | | S |
| NF7 | F | UTF-16 decoding | | | M |
| NF8 | F | Text-only fallback for oversized files | | | M |

## 9. Performance

| ID | Sev | Gap | Measured | Fix | Target |
|---|---|---|---|---|---|
| R1 | M | `init` peaks at 1.6 GB on a 2,300-file Go repo; parsing takes 13 of 23 s | profile | Find the biggest holders at the peak; bound go/types by memory; turn on the tree-sitter heap ceiling | < 600 MB |
| R2 | M | A one-file update takes 3.5 s and 570 MB. It is dominated by `settleOwedChecked` → `CheckGoTypes` → `ImportFacts` SQLite reads. With `gotypes_scope=affected` it still takes 2.8 s | profile | Default `affected`; cache the package graph in `serve` and `watch`; add the missing index on the import query | < 500 ms |
| R3 | M | `watch --all` uses 517 MB for 10 repos | run | Close idle writer connections; measure each repo's share | < 250 MB |
| R4 | m | Each `serve` uses about 90 MB; 30 editor windows use about 2.7 GB | run | `serve --shared` over a Unix socket, with thin stdio relays | one process |
| R5 | m | A 620-file branch switch rebuilds in 26 s | run | Incremental update for mid-size changes; tune the bulk threshold | < 10 s |

## 10. Install and packaging

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| I1 | M | `install.ps1` can't upgrade while any `serve` runs (it copies over the running exe) **✓** | `install.ps1:168` | Rename the old exe to `.old`, copy, delete `.old` on the next run | S |
| I2 | M | Docker examples fail on Linux: no `--user`, so `.graphlume` can't be written | `Dockerfile:10,92`, `README.md:147`, `docs/USER_GUIDE.md:102` | `--user "$(id -u):$(id -g)"` everywhere | S |
| I3 | M | Git hooks break after a package-manager upgrade (see L5) | | | |
| I4 | m | `install.ps1` finds "latest" through the GitHub API, which rate-limits | `install.ps1:55` | Use the redirect | S |
| I5 | m | `install.ps1` doesn't set PATH for the current session | `install.ps1:173` | `$env:Path +=` | S |
| I6 | m | `install.ps1` aborts when the sigstore bundle is missing | `install.ps1:117` | Catch the 404 | S |
| I7 | m | `install.ps1` has no `-Full` option | | | S |
| I8 | m | `install.sh` needs curl and has no wget fallback | `install.sh:47` | | S |
| I9 | m | The `install.sh` `cp` fallback writes over a running binary | `install.sh:296` | Copy, then `mv` | S |
| I10 | m | `install.sh` only prints a PATH note (`~/.local/bin` is not on macOS PATH) | `install.sh:320` | Offer to fix it | S |
| I11 | m | The `_cgo` Linux archives need glibc 2.39 and are undocumented | `.github/workflows/build-release.yml:143` | Build them against an older glibc | S |
| I12 | m | Minimum OS versions are undocumented | `docs/getting-started/installation.md:93` | | S |
| I13 | m | Windows arm64 is missing from Scoop, winget, aqua and MCPB | `scripts/release/update-manifests.sh:127`, `packaging/aqua/registry.yaml:26` | | S |
| I14 | m | The Scoop docs contradict each other | `docs/operations/distribution.md:15`, `docs/getting-started/installation.md:152` | | S |
| I15 | m | With `--user`, the container's `HOME` isn't writable | `Dockerfile:62`, `Dockerfile.full:75` | `chmod 1777` | S |
| I16 | m | The MCP Registry OCI entry and the Docker MCP catalog entry have the uid problem | `server.json:13`, `packaging/docker-mcp/server.yaml` | | S |
| I17 | m | No smoke test of the container image before it is pushed | `.github/workflows/release.yml` | | S |
| I18 | m | `smithery.yaml` can't work as written | `smithery.yaml:13` | | S |
| I19 | m | The MCPB manifest says `init --index`; the docs say `init --all` | `packaging/mcpb/manifest.json` | | S |
| I20 | m | The Action's `fetch --depth=1` can make a full clone shallow | `action.yml:212` | | S |
| I21 | m | The Action breaks on Windows runners and ignores `version` when a binary is already on PATH | `action.yml:93` | | S |
| I22 | m | VS Code extension `engines ^1.125` is too new for forks | `editors/vscode/package.json:18` | | S |
| IF1 | F | One-step uninstall (`install.sh --uninstall`, `install.ps1 -Uninstall`) | | | S |
| IF2 | F | Hosted apt and yum repositories | | | M |
| IF3 | F | A Chocolatey package | | | S |
| IF4 | F | armv7, 32-bit and FreeBSD builds | | | M |
| IF5 | F | An arm64 musl toolchain pack | `install.sh:98` | | M |
| IF6 | F | VS Code MCP server provider (`mcpServerDefinitionProviders`) | | | M |
| IF7 | F | JetBrains and Neovim integrations | | | L |
| IF8 | F | CI recipes for GitLab, Jenkins and Azure | | | S |
| IF9 | F | A Windows ARM64 MCPB bundle | | | S |

## 11. Docs

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| D1 | M | Stale model-download text after the bundled-model change **✓** | `docs/USER_GUIDE.md:415`, `.github/SECURITY.md:42`, `Dockerfile:25`, `semantic/builtin/builtin.go:7`, `docs/security.md:645`, `README.md:128,142,166,556` | One pass | S |
| D2 | M | USER_GUIDE `init --all` lacks the hooks step, `--hooks`/`--no-hooks` and the semantic default | `docs/USER_GUIDE.md:129-146` | | S |
| D3 | M | Troubleshooting has no install section (xz, Gatekeeper, PATH, file in use, SmartScreen, rate limit, proxy, Docker) | `docs/troubleshooting.md` | | M |
| D4 | M | Troubleshooting has no agents/MCP section (no tools, binary not found, wrong project, tool cap, writer lease, hooks silent) | `docs/troubleshooting.md` | | M |
| D5 | m | No user docs for `watch --all`, the writer-lease and fair-lock defaults, or post-rewrite | `docs/USER_GUIDE.md:333` | | S |
| D6 | m | installation.md says v1.0.0, `.tar.gz` and "zero CGO" | `docs/getting-started/installation.md:3,91` | | S |
| D7 | m | Superseded docs are still in the tree | `docs/operations/troubleshooting.md`, `docs/concepts/architecture.md`, `docs/operations/performance.md` | Delete them, or leave one-line pointers | S |
| D8 | m | The VS Code extension changelog still says 1.0.0 | `editors/vscode/CHANGELOG.md:5` | | S |
| D9 | m | No guide for worktrees, many agents and many repos | | `docs/guides/many-agents.md` | M |
| D10 | m | The exit-code docs are wrong (see L6, L7) | `docs/CLI.md:143-155,5011` | | S |
| D11 | m | `accuracy.md` says Go has no IMPLEMENTS edges | `docs/accuracy.md:~2766` | | S |
| D12 | m | The security doc's claims about the hub token and `~/.graphlume` permissions don't match the code (see P1, X10) | `docs/security.md:388,575` | | S |

## 12. Tests and CI

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| Q1 | M | CI never runs on macOS; Windows is opt-in | `.github/workflows/ci.yml:6-16,210` | A macOS job; Windows in the default chain (still started only on request) | M |
| Q2 | m | `install.ps1` has no behaviour test | `cli/installers_test.go:187` | A pwsh test against an httptest release | M |
| Q3 | m | No container, Alpine or arm64 runtime test | `tests/integration` | | M |
| Q4 | m | Thin or untested packages | see the table below | Direct unit tests, hostile config first | M |
| Q5 | m | Timing tests built on sleeps can flake under `-race` | `cli/editrefresh_yield_test.go:50`, `cli/writerlease_test.go:76`, `lease/lease_test.go:22`, `pipeline/pipeline_writer_test.go:169`, `cli/lock_starvation_test.go:112` | Channels or injected clocks | S |

Q4 packages:

| Package | Source lines | Test lines |
|---|---|---|
| `hookindex` | 377 | 0 |
| `policy` | 618 | 63 |
| `diffguard` | 736 | 133 |
| `answercache` | 560 | 97 |
| `capability/captest` | 902 | 0 |

## 13. Enterprise: shared server, compliance audit, team workflows

This section was added after comparing GraphLume with the enterprise list from Sourcegraph, Augment, Greptile, GitNexus and Gortex. Items marked "Have" were confirmed in the code.

**Already in place**
- `serve --http` speaks Streamable HTTP and serves `/api/v1`.
- Named tokens, each limited to certain tools and roles, with expiry: `--tokens-file`, `serve create-token`.
- `/healthz`.
- `--audit-log`, which is:
  - rotated by size, backup count and age (`auditfile/auditfile.go:57-64`);
  - recorded for MCP and REST calls, with the token name, session, client, trace id, tool, argument hash, outcome and duration (`mcp/audit.go:49-95`).
- The GitHub Action posts a sticky PR comment with the blast radius, verify findings and test commands (`action.yml:34-39`).
- `pr-impact` writes Markdown or JSON.
- `policy check` outputs SARIF.
- `rename` and `move` plans within one repo.

### 13a. One shared server for many repositories

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| E1 | F | `serve --http` serves one repository. A team needs one endpoint for every repo | `cli/serve.go` (one project per process) | `serve --http --all` (or `--repos file`): route `/r/<id>/mcp` and `/r/<id>/api/v1`; each tool takes an optional `project`; `estate` answers across all of them | L |
| E2 | F | Token scopes limit tools and roles, but not repositories | `cli/serve_team.go:30-49,340` | Add `repos:` and `paths:` to each token; answers from repos outside the scope don't exist for that token, including `estate` results across repos | M |
| E3 | F | No server-side repo sync: the server indexes only checkouts that someone keeps current | | `serve --all --sync`: fetch each repo on a schedule or from a push webhook, update incrementally, and swap the new index in atomically | L |
| E4 | M | No resource limits across many repos on one server | `multirepo/pool.go:88` (6 runtimes, for the UI hub) | Open indexes lazily; keep an LRU with a memory budget; limit concurrent calls per repo; one writer per repo (reuses R3 and R4) | M |
| E5 | F | No deployment kit for a team server | | Helm chart, Kubernetes manifest, systemd unit; `/readyz` that reports index freshness for each repo; how to put it behind TLS | M |
| E6 | m | A rebuild while serving can make answers fail or go stale for its duration | | Build into a staging file, then swap it in, keeping the old one open for in-flight calls | M |
| E7 | m | No limits per token or per client: one agent loop can starve the others | | Token-bucket limits per token; return 429 with `Retry-After` | S |
| E8 | m | The server has no usage view (calls, latency and errors per repo and per token) | `mcp/auditsummary.go` (offline summary only) | Prometheus `/metrics`, covering XF7 too | M |

### 13b. Audit log fit for compliance

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| E9 | M | Not tamper-evident: lines can be edited or deleted without trace | `auditfile/auditfile.go` (no hash or signature) | A hash chain across lines and across rotated files, signed with the trust key at each rotation; `audit verify` to check it | M |
| E10 | M | Entries don't name the repository or the caller's address, so on a shared server you can't answer "who read which repo" | `mcp/audit.go:49-95` | Add `repo`, `remote_addr`, `user_agent`, plus the identity-provider subject once SSO exists | S |
| E11 | m | The portal hub (`graphlume ui`) writes no audit lines | `uihub/` (no audit path; only `restapi` is wired) | Send hub tool calls through the same auditor | S |
| E12 | m | No SIEM export | | Optional OTLP logs and syslog (RFC 5424) output; field names that map to ECS and OCSF, documented | M |
| E13 | m | No access report for reviewers | `mcp/auditsummary.go` | `audit report --since 30d`: per token, which repos and tools were used, how often, and errors; CSV and JSON | S |
| E14 | m | Retention is set per run by flags; there is no policy file or minimum | `auditfile/auditfile.go:57-64` | `audit.retention` in the user config, with a minimum when compliance mode is on; refuse to start when the audit log can't be written (fail closed) | S |
| E15 | m | Configuration changes aren't audited (token file reloads, policy changes, `--allow-edits`) | `cli/reload*.go` | Write a `config_change` line with a diff hash | S |

### 13c. Team workflows

| ID | Sev | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|---|
| E16 | M | The PR comment has no single verdict to gate on | `action.yml:34`, `pr-impact` output | An overall `BLOCK`, `REVIEW` or `APPROVE` with the reasons, set from `policy`, `guard` and verify thresholds; exit code and GitHub check-run status to match | S |
| E17 | F | Only a GitHub Action; no GitHub App (org-wide install, no workflow edits, check runs) | | GitHub App mode of `serve --all`: a webhook receiver plus check runs. Depends on E1 and E3 | L |
| E18 | F | GitLab, Bitbucket and Azure DevOps: no merge-request comments, no CI recipes, and `index pull` needs `gh` | `cli/index_artifact.go:459`, `docs/.../ci-cd-gates.md` | A provider interface (comment, check status, artifact fetch); GitLab first, then Bitbucket and Azure | M each |
| E19 | F | Changes across many repos at once: `rename` and `move` plan within one repo only | `mcp/rename.go` | `rename --estate`: one plan per repo for consumers found through `estate` contracts; a changeset per repo (branch plus patch), and a list that tracks their state | L |
| E20 | F | Compliance rules in plain English | `policy` (structured rules only) | A rule library ("SQL must be parameterised", "PII handlers must audit-log", "no new public endpoint without auth"), compiled to `policy` and `invariant` checks run in CI. No model is needed at check time | M |
| E21 | m | A policy violation found in review can't be handed to a coding agent | `mcp/handoff.go` | `handoff --from-pr`: a task brief with the findings and graph context for Claude Code, Cursor or Codex | S |
| E22 | m | PR review only checks the PR's own repo | `pr-impact` | List the downstream repos (through `estate` contracts) that a changed route, proto or table breaks, and tag their owners (with TF2 CODEOWNERS) | M |

## 14. Index size and incremental speed, measured against how other tools work

**Measured on r02** (2,276 files, 20.6 MB of source): `index.db` is 107 MB, 5.2 times the source size.

| Part | MB | Share |
|---|---|---|
| `files_fts` stored content (a full uncompressed copy of the source) | 21.5 | 20% |
| `files_fts` index (porter stemming) | 16.8 | 16% |
| 75 secondary indexes | 31.5 | 29% |
| `symbol_references` + `edges` + `symbols` | 24.0 | 22% |
| Embeddings (already int8 + binary) | 5.6 | 5% |
| Other | 7.6 | 7% |

In `edges`, the repeated text columns (`evidence_file`, `kind`, `confidence`, `source`, `detail`) take 4.6 of 8.4 MB.

**Where incremental time goes**
- Changing a file deletes its symbols. Every edge *into* them is deleted too, including exact edges from files that didn't change (`pipeline/compilerrestore.go:37-40`).
- Those edges are then bound again and the compiler proof is restored. That is a large part of the 2.7–3.5 s cost of a one-file update (R2).
- The Go export-data cache already exists (`resolve/gotypes/exportcache.go`), so the remaining cost is in deleting and restoring edges and in the `ImportFacts` SQLite reads.

**How other tools avoid this** (well-documented designs; I haven't checked their numbers)
- **Stable symbol identity.** SCIP, Kythe and Glean key a symbol by a stable string (package, path, name, signature), not a row id. A changed file replaces only its own facts, and edges from other files still point at the same key.
- **Per-file partial results** (GitHub stack-graphs). Each file's name-binding graph is built from that file alone. Resolution stitches the per-file pieces together at query time, so an edit redoes one file.
- **Demand-driven invalidation** (rust-analyzer's salsa, gopls). A body-only edit doesn't change a signature, so dependents aren't recomputed.
- **Content-addressed caches** (Bazel, gopls, Sourcegraph per-commit SCIP uploads). Parse and extract results are keyed by content hash, so switching branches back and forth, or opening a new worktree, re-uses them.
- **Search without a second copy of the source.** Zoekt keeps a compressed trigram index; ripgrep-based tools read the working tree. Neither stores the text twice uncompressed.
- **Code-aware tokenising.** Identifiers are split on camelCase and snake_case, with trigrams for substring search. English stemming (porter) mangles identifiers.

| ID | Sev | Gap | Evidence | Fix | Expected effect | Effort |
|---|---|---|---|---|---|---|
| K1 | M | Symbols are deleted and re-inserted on change, so edges from unchanged files are deleted, bound again and have their proof restored | `pipeline/compilerrestore.go:37-40`, `idx_symbols_stable_key` exists but edges reference row ids | Update symbols in place by stable key, keeping row ids; delete only symbols that disappeared; edges from unchanged files are left alone | The largest cut to R2: no rebinding or restore for untouched callers | L |
| K2 | M | `files_fts` stores a full uncompressed copy of the source | `CREATE VIRTUAL TABLE files_fts USING fts5(path, content, expanded …)` | External-content FTS over a zstd-compressed blob table, or contentless FTS with snippets read from the working tree after a hash check | About −15 to −18 MB (about 15%) on r02 | M |
| K3 | M | No content-addressed cache of parse and extract results; a branch switch re-parses every changed file even if it was parsed before | `pipeline/` (only the hook hash cache and the compiler restore exist) | Cache per-file extraction keyed by git blob SHA plus the extractor version, shared by all worktrees of a repo | Switching back to a branch, and seeding a worktree (G1), become mostly cache hits; R5's 26 s switch drops sharply | M |
| K4 | m | Porter stemming on code: `parsing` and `parser` collapse, while `getUserId` stays one token | `tokenize = 'porter unicode61'` | A code tokenizer (split camelCase, snake_case and digits; no stemming) plus an optional trigram table for substring search | Better search ranking; usually smaller too | M |
| K5 | m | Repeated text in `edges` (and likely in `symbol_references`) | 4.6 of 8.4 MB in `edges` | `evidence_file` becomes `file_id`; `kind`, `confidence` and `source` become small-integer enums; consider WITHOUT ROWID | About −5 to −8 MB | M |
| K6 | m | 75 secondary indexes take 29% of the file | `dbstat` | Run every tool query with `EXPLAIN QUERY PLAN`; drop or merge unused and overlapping indexes (for example the `idx_refs_*` family) | Likely −10 MB or more, and faster writes | S |
| K7 | m | No signature-vs-body distinction in invalidation: a body-only edit still re-resolves dependents | resolve | Hash each symbol's signature separately; when only bodies changed, keep incoming edges and re-resolve only outgoing ones | Most edits become one-file updates | M |
| K8 | m | No incremental tree-sitter reparse (`ts_tree_edit`) for live edits | parse | Only matters once editor buffers are sent in (E-series / live overlay); keep the old tree per open file in `serve` | Edit-check under 50 ms for open files | S |

**Combined target for r02:**
- Index from 107 MB to about 60–70 MB (K2, K4, K5, K6).
- One-file update from 3.5 s to under 500 ms (K1, K7, then R2).
- Branch switch and new worktree mostly from cache (K3).

## 15. Lessons from GitNexus (read from `~/Downloads/GitNexus-main`, v1.6.12)

**Source.** This section comes from GitNexus's own `ARCHITECTURE.md` and `docs/optimize/main-pipeline-performance-report.md`. Line numbers refer to `ARCHITECTURE.md`. Its licence is PolyForm Noncommercial, so take ideas only, never code.

**Speed and size: GitNexus is not faster.**
- In its own report, editing one file in a 1,193-file tree takes **20.8 s**; GraphLume takes 3.5 s on 2,276 files.
- A full build of a 2,513-file tree takes **about 295 s with a 2.4–2.8 GB peak**. That run included its optional `--pdg` data-flow layer. GraphLume takes about 23 s with a 1.5 GB peak on a similar-sized repo.
- The machines and repos differ, so these are rough comparisons, not like for like.
- GitNexus is TypeScript with native addons and LadybugDB (formerly KuzuDB), a graph database with vector support. It does not run compilers: rename states it never calls compiler or language-service APIs. GraphLume's compiler-proven `exact` edges (go/types, SCIP) and single static binary remain advantages.

**Where GitNexus is better: storage and caching design, epistemic reporting, and analysis breadth.**

| ID | Sev | What GitNexus does | Where | What it would fix here | Effort |
|---|---|---|---|---|---|
| GX1 | M | **One store shared by all worktrees of a repo and by clones with the same `origin`.** It keeps one immutable graph per commit and settings, plus a per-checkout overlay holding only local edits; each checkout keeps just a pointer file | ARCHITECTURE.md:725-740 (`stores/<key>/commits/<commit>-<featureKey>/`, `checkouts/<slot>/`) | G1 (new worktrees build from scratch) and the 10–30-agent case; a worktree on an already indexed commit is ready at once | L |
| GX2 | M | **A durable parse cache keyed by path + content hash + a "parser identity".** The identity is a SHA-256 over the extractor source, the grammars and the native binaries, so any parser change invalidates it automatically. Entries are packed into 32 MiB files with per-section hashes checked on read | :754-817 | K3: make the content-addressed cache safe across GraphLume upgrades without hand-bumped versions | M |
| GX3 | m | **File-row digests.** After resolution, each candidate file's graph rows are compared with the digest saved at its last write, and only changed files are written | :125-129 | Fewer writes per update; pairs with K1 | M |
| GX4 | m | **Incremental resolution groups per language.** Files that can change each other's resolution without an import edge are invalidated together (Java uses one workspace-wide group) | :117-123 | Correctness of incremental updates for implicit visibility (Java packages, C# namespaces) | S |
| GX5 | m | **Answers say whether a count is exact or a lower bound, and why.** Unresolved receivers and suppressed overloads are counted per member and persisted; `impact` and `context` return `epistemic: exact or lower-bound` with machine-readable `causes` | :456-466, 506-516 | GraphLume has UNKNOWN and INCOMPLETE notes, but no per-member count of what it couldn't resolve | M |
| GX6 | m | **Resource admission.** Up to 75% of RAM is shared by concurrent analyses; each worker gets its own heap cap; a combination that doesn't fit is refused up front | :696-704 | R1 (1.6 GB peak) and X14 (no memory cap for background builds) | M |
| GX7 | m | **Parsing in chunks of about 20 MB**, with per-file results written to a disk store so trees are freed early. Its docs say this lets it index the Linux kernel | :645-659 | R1 memory | M |
| GX8 | m | **The graph is published before embeddings.** The embedding job runs afterwards and can resume; search says "degraded" until it finishes | :684-690 | Faster `init`; semantic search never holds up the graph | S |
| GX9 | m | **Rename gives a single-use `plan_token`.** Applying it re-checks file hashes and makes exactly the previewed edits; in read-only mode only previews are allowed | :430-436 | Safer rename apply (T7, T8), and the read/write split in T28 | S |
| GX10 | m | **Callable-value flow.** Functions passed or assigned as values produce CALLS edges at the indirect call site (sets capped at 32, finite budget, no partial output) | :438-446 | Missing edges through callbacks and handlers in JS, Python and Go | M |
| GX11 | m | **Interface dispatch that respects generic arguments.** `IValidator<string>` never reaches an `IValidator<int>` implementation | :448-452 | Fewer false callers for generic interfaces | M |
| GX12 | m | **Wider route coverage:** routes inferred from raw `node:http` dispatch; Express mounts composed through helper call sites; Hono, Expo and Laravel; consumers found through fetch wrappers, with unproven ones counted as `unverifiedConsumers` (a lower bound) | :181-283 | N2, N15, A19; honest consumer counts in `endpoints` and `estate` | M |
| GX13 | m | **Staleness classification:** `current`, `behind`, `diverged` or `unknown` against HEAD, in every read tool | :27 | Agents see clearly why an answer may be stale | S |
| GX14 | F | **Execution flows ("processes")** from entry points through steps, plus Leiden communities | :112-113 | GraphLume has `communities`; no entry-point-to-steps flow view | M |
| GX15 | F | **Optional CFG and data-flow layer (`--pdg`):** control dependence ("what gates X") and reaching definitions ("where does Y flow"), with taint explanations | :518-531 | GraphLume has `taint`; no CDG or reaching-def query | L |
| GX16 | F | **`shape_check`:** compares a response's shape with how consumers access its properties. **`api_impact`:** a change report for a route, listing its consumers | :43, 40 | Breaking-API-change detection across front end and back end | M |
| GX17 | F | **Dependency-injection and Spring edges:** INJECTS edges, Spring AOP `ADVISED_BY`, auto-configuration `CONDITIONAL_ON` | :106-111 | N12 | L |
| GX18 | F | **Cross-repo trace** joined over a contract link, with group queries merged by RRF | :50-57 | `estate` finds contracts; there is no cross-repo `trace` path | M |
| GX19 | F | **Agent skills and plugins:** Claude Code skills for exploring, impact, refactoring, debugging and PR review (with a reviewer swarm), plus Cursor and Factory plugins | `.claude/skills/`, `gitnexus-claude-plugin/` | Workflows agents can start with one command; GraphLume ships guidance text only | M |
| GX20 | F | **Wiki generation** from the graph | `docs/wiki-generation.md` | Docs onboarding (low priority) | M |
| GX21 | F | **COBOL, R and Objective-C providers** | `docs/languages/` | Coverage for legacy and enterprise codebases | L |

**What GraphLume should not copy**
- **A separate graph database.** SQLite with recursive CTEs is enough at this scale, and LadybugDB brings checkpoint, shadow and lock sidecars, plus recovery steps of its own (ARCHITECTURE.md:742-746, RUNBOOK.md).
- **The Node runtime with native addons:** the single static binary is a selling point.
- **Analysis without compilers:** keep compiler proof as the top confidence tier.
