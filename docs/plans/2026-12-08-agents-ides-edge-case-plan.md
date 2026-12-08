# Many agents, many IDEs, many languages: edge cases and the plan to close them

Date: 2026-12-08. Code at `85feac8` (dev). Everything ships in v1.1.0.

## How this was found

- Four read-only code audits, each on one area:
  - IDE and filesystem behaviour;
  - agent clients;
  - git, worktrees and many agents on one repository;
  - languages and build output.
- The highest-impact claims were checked again in the code. The five checked are marked **verified**.
- An end-to-end run on 10 real repositories, with a throwaway `HOME` and offline:
  - `init --all`, `watch --all`, simultaneous edits, a 620-file branch switch, rebases, a second watcher, the portal hub.
  - Results are in the section "Measured" below.
- CPU and memory profiles of a full index and a one-file update on a 2,300-file Go repository.

Already fixed in `85feac8`, so not repeated here:
- one watcher per repository;
- `watch --all`;
- watcher updates applied in slices, using the user's config;
- `init --all` installs the git hooks;
- post-rewrite hook, and deferral while a rebase is in progress;
- `writer_lease` and `fair_lock` on by default;
- pruning of compiler caches nobody uses.

## Measured (10 repositories, Apple Silicon, offline)

| What | Result |
|---|---|
| `init --all` per repo | 1.0 s to 29.8 s; peak memory 296 MB to **1.6 GB** (2,300-file Go repo) |
| Index size per repo | 3 MB to 156 MB |
| `watch --all` (1 process, 10 repos) | 517 MB, ready in 1.1 s, about 2 CPU-seconds per 30 s idle, 1,504 descriptors |
| 10 × `watch` (previous build) | 1,098 MB, about 3 CPU-seconds per 30 s idle, 1,584 descriptors |
| One edit in each of 10 repos | all updated in 6.3 s (previous build: 7.6 s) |
| 620-file branch switch plus edits in 9 other repos | all done in 28.6 s; the switched repo rebuilt in 26.4 s |
| Rebase of 5 commits | 1 update (previously one per replayed commit); 0 updates while stopped on a conflict; 1 after `--abort` |
| One `serve` after a search | about 90 MB |
| One-file update, 2,300-file Go repo | **3.5 s, 570 MB**; with `gotypes_scope: affected` 2.8 s, 550 MB |
| Portal hub, 10 repos | each page 1 to 3 ms |

## P0: wrong or missing answers in common setups

1. **Default excludes only apply at the repository root. Verified.**
   - `config.go:861` lists `target/**`, `build/**`, `dist/**`, `vendor/**`. A pattern that contains a slash is anchored to the root (`ignore.go:119`).
   - So nested `module/target`, `app/build`, `pkg/dist` and nested `node_modules` are indexed unless `.gitignore` lists them.
   - `bin/`, `obj/`, `out/`, `venv/`, `__pycache__`, `Pods/` and `DerivedData/` are never excluded at all.
   - The watcher's ignore check skips `.gitignore` by design (`predicate.go:9`), so it also watches gitignored build directories. That counts toward the 8,192-directory limit and fires events on every build.
   - **Fix:**
     - Make the build-output defaults match at any depth (`**/target/**` and so on).
     - Add the missing ecosystems.
     - Let the watcher prune directories that `.gitignore` ignores at the root and at the first level (cheap to compute), and every directory the default excludes name.
   - **Test:** a Gradle multi-module tree, a .NET solution and a Python `venv/`, each with no `.gitignore`. Expected: nothing indexed under them, and watch starts.

2. **New worktrees get no index.**
   - `git worktree add` fires post-checkout, which runs a full cold index plus resolve (`autoindex.go:175`). 30 agent worktrees mean 30 full builds, and each agent gets no answers until its build finishes.
   - **Fix:**
     - When a worktree has no index and its main checkout has a committed one at a reachable commit, copy that index with SQLite's online backup.
     - Stamp it for this path, then run an ordinary incremental update.
     - The trust stamp must name the path, so a copy is re-stamped and not taken on trust.
   - **Test:** add a worktree on a branch 50 commits away. It should answer in seconds, and its answers should equal a cold build's.

3. **The server ignores rebase, merge, cherry-pick and bisect state. Verified.**
   - `editrefresh.go` and `writerlease.go` never call `RewriteInProgress`. The edit check before each answer indexes every intermediate rebase state, including files with conflict markers, which undoes the hook deferral.
   - **Fix:**
     - Extend the check to cover `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `sequencer/` and `BISECT_LOG`, and rename it to a "git operation in progress" check.
     - While one is in progress, the server answers from the index it has and says why.
     - The watcher and the hooks use the same check.
   - **Test:** a rebase stopped on a conflict. Expect no conflict-marker symbols in the index, and the answer names the rebase.

4. **Desktop clients start the server in `$HOME` with no `--project`.**
   - `roots/list` is asked only by the server that has no index, only once, with a 500 ms limit (`serve_noindex.go:296-305`, **verified**). It is never retried and does not handle `roots/list_changed`.
   - A stray index above the working directory wins without roots ever being asked.
   - The entry runs a bare `graphlume`, which GUI apps started from the Dock often can't find on their PATH.
   - **Fix:**
     - Always ask for roots when the client supports them.
     - Retry with backoff, and handle `roots/list_changed`.
     - Prefer a root over a working-directory guess.
     - Write the absolute binary path into user-level entries for GUI clients (Claude Desktop, Antigravity, LM Studio, Goose, JetBrains).
   - **Test:** a fake client whose roots answer arrives late and changes partway through the session.

5. **Multi-root workspaces serve only one folder.**
   - `pickWorkspaceRoot` takes the first root (`serve_noindex.go:357`).
   - **Fix:** serve every root that has an index; tools take an optional `project`, and the estate tool lists them. A root with no index is named in answers with the command that fixes it.

## P1: reliability under many agents

6. **Network filesystems only get a warning.**
   - `reindex.lock` and SQLite WAL still run on NFS/SMB, and on Windows a mapped SMB drive isn't detected at all (`netfs_other.go`). Two machines writing over SMB can corrupt the index.
   - **Fix:**
     - Detect mapped drives on Windows (`GetDriveType` gives `DRIVE_REMOTE`).
     - On a network filesystem, keep the index on local disk under the user cache, keyed by the repository path, unless `storage.allow_network_fs` is set.

7. **Answers can mix files from before and after an update.**
   - Updates commit 100 files at a time, and an answer isn't read from one snapshot, so during a branch switch one answer can describe some files old and some new.
   - **Fix:** run each tool call in one read transaction. WAL gives a stable snapshot per transaction for free. Calls that span several statements take a `BEGIN DEFERRED` at the start.

8. **No polling fallback on Linux or Windows.**
   - WSL2 `/mnt/c`, Docker bind mounts, NFS and 9p deliver no events, and `watch` says nothing about it.
   - **Fix:**
     - At start, probe with a write-and-wait on a temporary file under `.graphlume`.
     - With no event within 2 s, switch to a sweep of sizes and times (the macOS scanner already does this) and say so once.

9. **Watcher blind spots.**
   - Root deleted or repository moved: the macOS scanner drops it silently (`scan.go:341`).
   - An overflow of more than 4,096 events loses watches on new directories (`drain.go:63`).
   - `watch --all` restarts a failing repository every minute, adding up to 8,192 descriptors each time.
   - **Fix:**
     - Detect a missing or moved root and stop with a message.
     - On overflow, re-walk and re-register the tree.
     - In `watch --all`, back off a repository that keeps failing (1 min, 5 min, 30 min).
     - Keep a total descriptor budget across repositories; the open-file limit minus a margin.

10. **Statusline is not set up automatically.** In `init --all`, when Claude Code is detected and no `statusLine` is set in user or project settings, install GraphLume's. Never replace another statusline; name the command to switch. Add `--no-statusline`.

11. **Hooks for agents other than Claude Code.**
    - Cursor, Gemini CLI, Codex and Copilot get only AGENTS.md text.
    - **Fix:** for clients with a documented hook mechanism, register the same read-and-search interception that Claude Code gets, after checking each client's current hook spec. Otherwise say plainly in `install --list` that the client has none.

12. **Writing agent configs races the client's own writes.**
    - Install and clean read `~/.claude.json`, change it and rename the result over it, with no recheck. If Claude Code writes the file in between, one side's change is lost.
    - Key order is lost, and large integers become floats.
    - **Fix:**
      - Re-read and compare the modification time and size just before the rename; retry once on a change.
      - Edit the file with a JSON patch that keeps key order and numbers as they are.
      - Make the Codex TOML splice handle quoted and inline tables; uninstall removes the `.env` sub-table and Continue's file.

13. **The `full` profile has about 54 tools, over Cursor's limit of about 40.** Default Cursor to the `standard` profile, and warn when a profile goes over a client's known tool limit.

14. **No backup before `migrate`, no disk-space check.** Check free space against the index size plus WAL before migrating, and keep `index.db.pre-vN` until the next successful run.

## P2: performance

15. **`init` peaks at 1.6 GB on a 2,300-file Go repository.**
    - Parsing takes 13 of 23 s; go/types with scope `full` loads every package.
    - **Plan:**
      - Profile the heap at its peak, not at the end, and find the largest holders.
      - Bound go/types concurrency by memory.
      - Turn the tree-sitter heap ceiling on by default (`parse/heapceiling.go`).
    - Target: under 600 MB for this repository.

16. **A one-file update costs 3.5 s and 570 MB.**
    - Profile: `settleOwedChecked`, then a whole-module `CheckGoTypes`, then importing those results into SQLite, about 1.2 s of SQLite page reads.
    - `gotypes_scope: affected` gives 2.8 s, so most of the cost is fixed per process: opening the index, loading the package graph.
    - **Plan:**
      - Make `affected` the default once its equivalence test passes on GraphLume and the 10 repositories.
      - Cache the loaded package graph in long-lived processes (`serve`, `watch`).
      - Find the slow query in the import step with `EXPLAIN QUERY PLAN`, and add the missing index.
    - Target: under 500 ms for one file in `serve` and `watch`.

17. **Memory of `watch --all` is 517 MB for 10 repositories.** Each repository keeps its own index handle and walker, and the semantic model is shared. Close each repository's writer connection while it is idle, and measure each repository's share. Target: under 250 MB for 10.

18. **Many `serve` processes, about 90 MB each.** With 30 editor windows that is about 2.7 GB. Offer one shared local server per user: `serve --shared` over a Unix socket. Each client's stdio entry becomes a thin relay to it, started on demand, with one model, one writer per repository and one edit check.

## P3: language coverage

19. **Java and Kotlin compiler proof is off by default.**
    - It needs Docker or `--allow-repo-build`, plus a successful build.
    - **Plan:**
      - Say this in `init` output with the exact command.
      - Find out whether scip-java covers Kotlin; if not, stop counting Kotlin as covered.
      - Add Lombok-aware heuristics for `@Data`, `@Getter`, `@Builder` and `@Value`, generating the implied methods as `medium`.
      - Add Spring `@Autowired` / `@Bean` injection edges as `medium`.
20. **The Python exclude `**/env*` is too broad.** It drops `environment.py` and `envs/` from scip-python (`compilerindex.go:783`, **verified**). Narrow it to `**/env/`, `**/.env/` and `**/venv*/`.
21. **`linguist-generated` in `.gitattributes` is ignored.** Read it and treat those files as generated: indexed, but down-weighted and never reported as dead code.
22. **Astro has no grammar mapping**, so `.astro` files are skipped as "no grammar". Map them through the HTML/TS front-matter split, as Svelte is handled.
23. **Visible editor scratch files are indexed.**
    - `foo.go~`, `*.orig`, `*.rej`, `*.tmp`, `*.bak` (`hidden.go` only covers names starting with a dot).
    - Exclude them by default; the JetBrains `___jb_tmp___` / `___jb_old___` names too.
24. **Visible nested worktrees and submodules are indexed into the parent**, which duplicates symbols. Skip a directory whose `.git` is a file (a linked worktree or submodule). Index submodules only when `submodules: true` is set.
25. **Git LFS pointer files are indexed as text.** Detect the LFS pointer header and skip the file.

## Order of work

1. **P0 items 1 and 3.** Small; they fix wrong answers today.
2. **P0 item 4 and P1 item 10.** Client start-up and statusline.
3. **P0 item 2.** Worktree seeding; the biggest win for many agents.
4. **P1 items 6, 7, 8, 9 and 12.** Reliability.
5. **P2 items 15 to 17.** Performance, each with a before-and-after measurement on the 10 repositories.
6. **P0 item 5, P1 items 11, 13 and 14, and P3.**
7. **P2 item 18** (shared server). It's a design change and needs its own design first.

Each item ships with:
- a test that fails before the fix;
- a measurement where the item is about performance;
- docs and CHANGELOG lines.

The 10-repository run (`scratchpad/multi/run.sh`, to be moved into `scripts/bench/multirepo.sh`) is repeated after each phase.

---

# Part 2: every remaining gap, major and minor

The audits above covered agents, IDEs, git and file systems. Six more read-only audits then covered:
- the CLI;
- the MCP tools;
- the portal and hub;
- security and operations;
- languages and frameworks;
- installation, docs and tests.

Each item gives:
- the evidence, as file:line;
- a one-line fix;
- the effort: S = hours, M = a day or two, L = several days.

Items marked **verified** were checked again by hand. Duplicates found by more than one audit are merged.

## S: security and data loss (fix before anything else)

| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| S1 | **Files inside `.graphlume/` are written through symlinks.** A cloned repo that commits `.graphlume/reindex.lock.pid` as a link to `~/.zshrc` gets that file overwritten by the next `serve`, hook or `index`. **Verified** | `cli/indexlock.go:141`, `lockfile/lock_unix.go:23`, `lease/lease.go:76`, `cli/watchlease.go:64`, `auditfile/auditfile.go:395` | `O_NOFOLLOW` (or `os.Root`) on every file in the index directory; refuse when `git ls-files .graphlume` is not empty | S |
| S2 | **The portal hub serves reads with no token.** Any local account can list repos and read source through `/p/<id>/api/v1/tools/*`; `docs/security.md` claims the token "stops other local users". **Verified** | `uihub/server.go:66-81` | HttpOnly SameSite cookie from the token, required on every route except a bare health check; port Studio's `Sec-Fetch-Site` and remote-loopback checks; stop putting the token in argv with `--open` | M |
| S3 | **`init --force`, `index pull --force` and plain `clean` destroy human-written invariants and lessons, with no backup or prompt.** **Verified** for `init --force` | `cli/init.go:198`, `cli/index_artifact.go:1413-1450`, `cli/clean.go:190` | Carry invariants and lessons into the new index; keep `index.db.pre-*` until the next good run; ask before `clean` removes an index that holds them; add `invariant export/import/remove` | M |
| S4 | **Many vendor token formats are not redacted:** OpenAI `sk-proj-`, Anthropic `sk-ant-`, `glpat-`, `npm_`, `pypi-`, `hf_`, `SG.`, `dop_v1_`, `shpat_`, Azure `AccountKey=`/`sig=`, Twilio | `security/patterns.go:101-218` | Port the gitleaks vendor rules | S |
| S5 | **Redaction improvements never reach existing indexes.** Unchanged files are skipped by hash | `registry/storedtext.go:24` | Stamp a redactor version; rewrite stored text once when it changes; add `doctor --secrets` | S |
| S6 | **Sensitive-path list gaps** (`.dev.vars`, `.yarnrc.yml`, `gradle.properties`, `local.properties`, `.docker/config.json`, `.terraformrc`, `.vault-token`, `*.ovpn`); the `isEnvExample` exemption is too broad; the symbol-text redactor fails open when not wired | `security/paths.go`, `registry/registry.go:738` | Add the names, narrow the exemption to suffixes, and add an archtest that the redactor is wired | S |
| S7 | **Atomic writes skip fsync.** A power cut can leave `~/.claude.json`, `.mcp.json` or GraphLume's `config.yml` empty. **Verified** | `cli/clean.go:873-905`, `config/declined.go:137-173` | `Sync()` the file and its directory, as `multirepo/registry.go` already does | S |
| S8 | **`watch` never re-checks the schema version** after an upgrade migrates the index under it; the `ErrSchemaNewer` remedy says `init --force` | `cli/watch.go:106`, `cli/commands.go:1422` | Check the version before each write transaction and restart or exit on a change; change the remedy text | S |
| S9 | **A repo's `.graphlume.yml` overrides the user's settings** (profile, capabilities, context budgets) with no ceiling | `config/config.go:950,986,1309-1341` | The user's value wins; repo values can only lower, and are capped | S |
| S10 | **No sudo detection.** `sudo graphlume init` leaves a root-owned trust key, and afterwards every index is treated as foreign. **Verified** | (no `Geteuid` anywhere) | Refuse to run as root without `--allow-root`, or chown to `SUDO_UID` | S |
| S11 | **Hardening:** `~/.graphlume` is 0750, not the documented 0700 (**verified**); SQLite runs with `trusted_schema` on; Docker runners for TS and Python mount read-write with network, no cap-drop and no memory limit; `export` forces 0644 | `indexer/run.go:745`, `cli/export.go:668` | 0700, `trusted_schema=OFF`, `:ro --network=none --cap-drop=ALL` plus limits, honour the umask | S |

## A: major (wrong answers, broken common workflows)

### Agents and MCP tools
| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| A1 | **Tool descriptions disagree with the code.** The `min_confidence` text says the default is low, but `context` and `plan` default to medium. The front door says `search` is regex (it is FTS5) and that changes/owners/hotspots are in standard (full only). Its `diff` parameter is said to feed impact, which ignores it. **Verified** (3 of 4) | `mcp/tools.go:114,727-728`, `capabilities.go:30`, `frontdoor.go:221` | Correct each description; give `context` and `plan` their own argument struct | S |
| A2 | **Silent truncation.** `symbol` stops at 50 with no truncated flag; `explore` lists 10 of N callers silently and reports read errors as "0 callers" | `tools.go:988`, `explore.go:57-63,90-202` | Read limit+1 and mark truncated; report a failed section as unavailable, never 0 | S |
| A3 | **`rename` misses interface declarations, sibling implementations and overrides, and has no name-collision check.** The applied plan can fail to compile. **Verified** | `rename.go:746`, `renamecheck.go:99` | Add IMPLEMENTS/EXTENDS counterparts as sites; check `new_name` in the same scope; flag a Go export flip | M |
| A4 | **No tool answers "what do my uncommitted edits break".** `changes` needs commits and is full-only; on standard, the tool called `diff` only compresses text | `change.go:32-45` | `changes head=WORKTREE/STAGED`; move `changes` and `implementations` into standard; rename `diff` to `compress_diff` | M |
| A5 | **`search` returns file paths only**, with no line or snippet, so the agent greps again | `search.go:286` | Return the best 1–3 lines per file with line numbers (FTS5 `snippet()`); add `within`, `lang`, `offset` | M |
| A6 | **Paging breaks when anything is edited.** Cursors are keyed on the mutation sequence, so with `watch` running every page can come back `stale_cursor` | `cursor.go:262` | Key cursors on stable sort keys | M |
| A7 | **`explore` and `impact` report different reach** for the same symbol (hub limit 50 vs 0, floor low vs medium) | `explore.go:161` | Same defaults, or state the ones used | S |

### CLI and operations
| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| A8 | **Git hooks pin the versioned binary path** (Homebrew Cellar, Nix store, Scoop). After an upgrade they skip silently, while `status` still says "kept current by git hooks". Found by 3 audits; **verified** | `cli/hooks.go:647-657` | Write the unresolved shim path; `hooks status` and `doctor` check that the binary exists and its version | S |
| A9 | **`watch --all` is refused from `$HOME`**, where a login item runs it. The broad-root check is keyed on `cmd.Name()`, so it also catches `hooks install` and `indexers install`. **Verified** | `cli/root.go:466,841` | Skip for `watch --all`; key on `CommandPath()` | S |
| A10 | **No exit-code convention.** Gates exit 1 for both "violation" and "tool broke"; "2" has 6 meanings; the docs claim usage errors exit 2, but they exit 1 | `arch.go:145`, `policy.go:30`, `docs/CLI.md:143,5011` | 0 ok, 1 verdict, 2 usage, 3+ operational; one table in the docs | M |
| A11 | **Windows console shows raw ANSI codes.** VT processing is never enabled | `cli/ux.go:45` | `SetConsoleMode(ENABLE_VIRTUAL_TERMINAL_PROCESSING)`, with a no-colour fallback | S |
| A12 | **Temp directories and set-aside indexes leak forever:** `graphlume-scip-*`, `graphlume-work-*` (full repo copies), `index.db.damaged-*`/`untrusted-*` (up to 156 MB each), Maven/Gradle caches in jvm-home. 7 stale scip dirs were on this Mac | `indexer/run.go:120`, `workcopy.go:29`, `init.go:699`, `indextrust.go:352` | Owner pid plus flock in each temp dir; sweep at start; age caps on set-asides and the JVM cache; one `graphlume gc`/`du` command | S |
| A13 | **Background builds run at full priority with no memory cap.** Only enrich lowers its priority; `--memory-limit` exists only on `index` | `enrich.go:255`, `index.go:82` | nice 10 plus macOS background QoS for hooks and watch; apply the memory limit there | S |
| A14 | **`init` sets aside a healthy index on any open error** (EACCES, BUSY); corrupt indexes are never repaired in the background | `init.go:686`, `commands.go:1418` | Set aside only when `quick_check` fails; auto-index and watch rebuild once and report it | M |

### Portal
| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| A15 | **Map and graph views misread rows that contain `|`** (TS union types, doc text). **Verified** | `mcp/query.go:63`, `app.js:1877` | Read the structured rows, not the text table | S |
| A16 | **The hub burns CPU while agents edit.** Up to 96 cached calls are re-run per revision; more than 6 tabs thrash the runtimes; every symbol page runs 5 tools eagerly; symbol tabs show only page 1 | `answercache/cache.go:481`, `pool.go:88`, `app.js:892` | Debounce re-warm; answer the freshness poll from a stat; fetch tabs lazily; add "load more" | M |

### Languages and frameworks
| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| A17 | **TSX (React) is "resolved", not "typed":** no var-type query. **Verified** | `resolve/infer/language.go:914`, `parse/queries.go:1204` | Register the TS query for tsx | S |
| A18 | **The TS heuristic resolver ignores tsconfig `paths` and workspace package names** (`@acme/ui`) | `resolve/infer/qualifier.go:195,243` | Feed the already-parsed `tsworkspace.go` data in | M |
| A19 | **Missing route frameworks:** Rails, Laravel/Symfony, Phoenix, ASP.NET MVC attribute routes, Spring and JPA in Kotlin, Django `include()` plus DRF routers. **Verified** (framework list) | `analyze/api/routes.go:127-199,343,1076` | Extractors, most-used first: ASP.NET MVC, Django include, Kotlin Spring, Rails, Laravel | L |
| A20 | **ORM-to-table only for GORM, JPA, SQLAlchemy and Prisma.** Missing: Django, EF Core, TypeORM, ActiveRecord, Eloquent, Sequelize, Drizzle, Mongoose, Ent | `analyze/db/orm.go:28,92` | Django and EF Core first | L |
| A21 | **gRPC rpc→handler is ambiguous whenever generated stubs are committed** (the usual case in Go) | `registry/handlers.go:117,190` | Exclude generated files; prefer types embedding `Unimplemented*Server` | M |
| A22 | **Maven reactors, Gradle multi-projects and .NET solutions are not folded:** N separate builds, and siblings fail | `indexer/detect.go:244-272` | Fold under the root pom, `settings.gradle` or `.sln`/`.slnx` | M |
| A23 | **Template usages are invisible** (Angular `.component.html`, ERB, HEEx, Razor, Blade), so template-only methods look dead | `parse/definitions.go:31` | Extract identifier references into the owning component or controller; meanwhile, never report them as dead | M |

### Install and docs
| # | Gap | Evidence | Fix | Effort |
|---|---|---|---|---|
| A24 | **`install.ps1` cannot upgrade while any `serve` runs** (copies over the running exe). **Verified** | `install.ps1:168` | Rename to `.old`, copy, delete `.old` on the next run; same `mv` pattern in `install.sh` | S |
| A25 | **Docker examples fail on Linux** (no `--user`, so `.graphlume` can't be written; `HOME` isn't writable with `--user`) | `Dockerfile:10,62`, `README.md:147`, `USER_GUIDE.md:102`, `server.json` | `--user "$(id -u):$(id -g)"` everywhere; `chmod 1777` home; image smoke test | S |
| A26 | **Stale model-download text in 7 places** after the bundled-model change. **Verified** | `USER_GUIDE.md:415`, `.github/SECURITY.md:42`, `Dockerfile:25`, `semantic/builtin/builtin.go:7`, `docs/security.md:645`, `README.md:128,166,556` | One pass | S |
| A27 | **USER_GUIDE misses this release's defaults:** `init --all` hooks, `watch --all`, writer lease on; installation.md still says v1.0.0, `.tar.gz`, "zero CGO" | `USER_GUIDE.md:129-146,333`, `installation.md:91` | Update | S |
| A28 | **Troubleshooting has no Install and no Agents/MCP sections.** No guide exists for worktrees and many agents | `docs/troubleshooting.md` | Sections keyed to exact messages; new `docs/guides/many-agents.md` | M |
| A29 | **CI never runs on macOS; Windows is opt-in** | `.github/workflows/ci.yml:6-16,210` | macOS job; Windows in the default chain (still started only on request) | M |

## B: minor (polish, consistency, rarer setups)

**MCP tools**
- An unknown `symbol kind` gives "Not found" instead of listing the valid kinds.
- `graph` SQL can see rows from a staging run; it should use committed-run views.
- `overview` and `context` both claim to be "call first".
- No `within` on `context`, and no `exclude_tests` on callers, references or impact.
- `context` has three overlapping size knobs.
- `stale_cursor` and "not resolved" come back as `isError` instead of guidance.
- A wrong argument name gets the raw SDK error; `name` and `symbol` are used inconsistently.
- `graph` errors use the code `bad_request`, which has no hint.
- The 60 s timeout loses all partial work, and no progress notifications are sent.
- Report tools can return up to 8 MiB of structured output in a different envelope.
- Paging uses both `next_cursor` and `next_offset`.
- `explore` repeats a portal note in every answer.
- `outline` and `skeleton` duplicate each other.
- Protocol features:
  - no tool annotations (`readOnlyHint`), and the front door mixes read and write actions;
  - only 2 resources: no templates and no `list_changed`;
  - no prompt argument completion;
  - the output schema leaves `items` untyped.

**CLI**
- **Flag naming:**
  - Consent flags: `--yes` vs `--force`.
  - `--hooks` means git hooks in some commands and a session hook in `setup`.
  - `--only` vs `--client` vs `--ide`.
  - `--profile` defaults and help differ per command.
  - Gate flags vary: `--fail-on*`, `--strict`, `--check`.
  - `--all` has four meanings.
  - `clean --project` shadows the global `--project`.
  - `-o` and `-n` mean different things in different commands.
  - `scip import --max-bytes` takes a negative value as "no cap".
- **Missing modes:**
  - `--json` on `clean --list`, `--dry-run` and `install --list`.
  - `--dry-run` on `init --all`.
  - `--update` on `snapshot pull`, and no `index import DIR`.
  - `--memory-limit` and `--workers` on `init`, `watch` and `resolve`.
  - `FORCE_COLOR` and `--color`.
- **Wrong advice and output:**
  - "Run `graphlume init`" advice should say `init --all`, and `index` should create a missing index.
  - `workspace list` says "indexed" for a deleted folder and shows no size.
  - `logs` can't show `hub` or `network`, and `--follow` exits when the log does not exist yet.
  - The `ui` help shows its default twice and keeps a dead `-d`.
- **Commands:**
  - Shell completion is static only.
  - `doctor --vacuum` doesn't check free space.
  - `uninstall --self` on a Homebrew or Scoop binary fails after everything else is wiped.
  - The `bundle` is incomplete and not anonymised.
- **Windows:**
  - `clean --processes` misses unregistered processes.
  - `reload` is unsupported.

**Operations**
- A full disk (ENOSPC/SQLITE_FULL) isn't classified.
- Hub token files outlive a crashed hub.
- The network ledger misses `gh`, `docker` and `npm` subprocesses.
- `hub.log` is truncated at each spawn (**verified**).
- The hub never exits when idle.
- An older running hub is not restarted after an upgrade.
- On a shared machine, `ui` joins another user's hub on 7777.
- "Raise accuracy" has no hub-wide concurrency cap.

**Portal**
- A slow answer to the previous symbol page overwrites the new page's tab counts.
- Requests have no timeout or abort.
- A stale page shows only a 1.6 s toast; it needs a persistent banner.
- "Last indexed" comes from the registry, which the watcher never bumps.
- The catalog ignores `DBPath`, which conflicts with Part 1 item 6.
- One hung NFS root blocks the hub.
- A moved repo can't be relocated.
- Map views hit a 3 s limit and a 200-row cap.
- Search is exact-name only.
- An unknown route silently shows Home.
- Accessibility:
  - the combobox has no `aria-activedescendant`;
  - canvas map nodes can't be reached by keyboard.
- The docs say the hub never writes, but cleanup and enrich do.

**Languages**
- Route extractors: JAX-RS/Quarkus/Ktor/Fastify; Next.js pages and server actions, SvelteKit, Nuxt, Remix; Actix path attributes and Rocket mislabelling.
- OpenAPI specs are not read.
- Generated-file markers miss .NET `<auto-generated>`, Dart `*.g.dart` and `*.Designer.cs`.
- sqlc and protoc links are file-level only.
- PHP PSR-4 namespaces are not mapped.
- pytest fixtures make no edges.
- Build-system detection:
  - `settings.gradle` is not a marker;
  - `.slnx` is not recognised;
  - Bazel and sbt are not detected.
- Unmapped extensions: `.mdx`, `.razor`, `.cshtml`, `.hbs`, `.gotmpl`.
- `.mjs`, `.cjs`, `.mts` and `.cts` are missing from detection and routes.
- Proto and GraphQL types are not bound across files.
- No exact proof for PHP, Swift, Dart or Scala; `init` should at least say they are heuristic-only.
- go/types covers only the host GOOS and default build tags.
- scip-clang and scip-ruby ship for 2 platforms only.
- File handling:
  - UTF-16 files are skipped as binary;
  - a UTF-8 BOM is stripped only in C;
  - files over 2 MiB lose text search too;
  - lockfiles, `*.map` and bundles are not excluded;
  - `third_party/` and `extern/` are not classified as vendored.
- `accuracy.md` still says Go has no IMPLEMENTS edges.

**Install and packaging**
- `install.ps1`:
  - finds the latest release through the API, which is rate-limited;
  - doesn't set PATH for the current session;
  - aborts when the sigstore bundle is missing;
  - has no `-Full`.
- `install.sh`:
  - needs curl, with no wget fallback;
  - its `cp` fallback writes over a running binary;
  - doesn't offer to fix PATH on macOS.
- The `_cgo` Linux archives need glibc 2.39.
- Minimum OS versions are undocumented.
- Windows arm64 is missing from Scoop, winget, aqua and MCPB.
- The two Scoop docs contradict each other.
- `smithery.yaml` is unusable.
- The MCPB manifest says `init --index`.
- The GitHub Action:
  - `fetch --depth=1` can make the clone shallow;
  - it has no Windows path and ignores `version` when a binary is already on PATH.
- The VS Code extension:
  - its changelog still says 1.0.0;
  - `engines ^1.125` is too new for forks.
- Superseded docs are still in the tree (`docs/operations/*`, `docs/concepts/architecture.md`).

**Tests**
- `install.ps1` has no behaviour test.
- No test runs on Alpine or arm64.
- These packages are thin or untested:
  - `hookindex` (0 test lines);
  - `policy`;
  - `diffguard`;
  - `answercache`;
  - `capability/captest`.
- Timing tests built on sleeps can flake:
  - `editrefresh_yield`;
  - `writerlease`;
  - `lease`;
  - `pipeline_writer`;
  - `lock_starvation`.

## F: missing features

| Area | Feature |
|---|---|
| Lifecycle | `graphlume upgrade` / version check; one-step uninstall script; launchd, systemd and Task Scheduler service for `watch --all`; `ps stop` / `watch stop`; `migrate --check`; `status --fail-if-stale` |
| Housekeeping | `graphlume gc` / `du` (temp dirs, set-asides, caches, toolchains, dead registry entries); `workspace prune`; `indexers uninstall` |
| Data | `invariant export/import/remove`; token `list`/`revoke`; non-GitHub index pull (URL, S3, GitLab) |
| Agent answers | Field read/write sites; CODEOWNERS; git history of one symbol; tests for a file or a set of changed files; feature-flag usage; outbound HTTP/gRPC calls within one repo; column spans for rename edits; symbol listing by package or kind |
| Portal | Source view with line anchors; open-in-editor links; search across projects; live push (SSE); freshness column; settings page; diff view beside the blast radius; permalinks pinned to a revision; hub version and stop/restart; Studio wired to the hub |
| Operations | Pause on battery or thermal pressure; metrics (watch lag, update count, errors per repo); richer debug bundle; per-user index location for shared checkouts; downgrade path / compatibility matrix |
| Distribution | apt/yum repos; Chocolatey; armv7 and FreeBSD builds; arm64 musl toolchain pack; VS Code MCP server provider; JetBrains and Neovim integrations; GitLab, Jenkins and Azure CI recipes |
| Languages | Compiler proof for PHP, Dart, Swift, Scala/sbt and Bazel; OpenAPI ingestion; template references |

## Order of work (whole plan)

| Phase | Items | Why first |
|---|---|---|
| 1 | S1–S11 | Security and data loss |
| 2 | Part 1 items 1, 3; A1, A2, A8, A9, A15, A17, A26, A27 | Small fixes for wrong answers and silent failures |
| 3 | Part 1 items 2, 4, 10; A3, A4, A5, A6, A7 | What agents rely on most: worktrees, client start-up, rename, uncommitted impact, search snippets |
| 4 | Part 1 items 6–9, 12–14; A10–A14, A16, A24, A25 | Reliability and operations |
| 5 | Part 1 items 15–17 | Performance, measured on the 10 repos |
| 6 | A18–A23, Part 1 items 19–25 | Language and framework coverage |
| 7 | A28, A29, then group B | Docs, CI and polish |
| 8 | Group F, Part 1 items 5, 11, 18 | New features, each with a short design first |

**Rough size:**
- Phases 1–2 are mostly S items: about 2–3 days.
- Phases 3–5: about 1.5–2 weeks.
- Phases 6–8 are open-ended; pick from them by user demand.
