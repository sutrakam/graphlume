# Verification of the multi-persona audit (dev @ be85e61)

Each claim was traced in the code (read-only), with timings on a copy of a real
index of this repository where relevant. Verdicts: CONFIRMED, PARTIAL (real but
narrower or different), FALSE, OWNER (an owner action, not a code bug).
Severity is ours, not the audit's.

## Fix first (correctness and security)

| # | Item | Verdict | Severity | Note |
|---|------|---------|----------|------|
| S1 | `hook_pre_tool` ignores token scope; `hookRoot` follows caller cwd | CONFIRMED | High under `serve --http --tokens-file` | Needs `--hook=mcp`. Leaks outlines, ranges, callers of other repos, not whole files. Fix: register only when allowed; pin root to the served repo. |
| S2 | Repo `.venv/bin` on PATH for scip-python without build consent | CONFIRMED | High | `--environment` omitted when `<venv>/bin/pip` exists, so repo `pip`/`python` run. Fix: no repo dirs on PATH without consent; always pass `--environment`. |
| S3 | `studio --addr :PORT` binds all interfaces, says loopback | CONFIRMED | High with `--allow-writes` | Guard checks Host only; write token handed out. Fix: default empty host to 127.0.0.1; also check RemoteAddr. |
| A1 | scipimport stores by-name fallback (and same-line overwrite) as `exact` | CONFIRMED | High | Live for every scip-* file import (`strict` only in ImportFacts). Fix: carry match kind, apply `provenOnlyIfDirect` to endpoints; refuse ambiguous same-line keys. |
| S7a | `.graphlume.yml` symlink to `/dev/zero` exhausts memory on every command | CONFIRMED | Medium | Fix: Lstat, regular file only, LimitReader. |
| A4a | infer routes Python/Lua/Dart/Zig imports through `scriptModule` | CONFIRMED | Medium-High | Python dotted modules get 0 targets. Fix: use `moduleOf`, add a Python mapper. |
| R3 | writerlease marks a hint handled before the pass succeeds | CONFIRMED | Medium | Hint lost on lock contention. Fix: advance `handled` only on success. |
| R4 | `resumeContinueHolding` keeps importing into a stale run | CONFIRMED | Medium | Needs a 4th concurrent write. Fix: one final restart with yield off. |
| R7 | `init --force` deletes DB/WAL/SHM before taking the lock | CONFIRMED | Medium | Fix: lock first. |
| R1 | runHub/runStudio hang when Serve fails | CONFIRMED | Medium | Fix: select on Serve error and ctx. |
| U-A | Front door turns refused edits into silent dry runs | CONFIRMED | P1 | Fix: return `permission_denied`. |

## Real, lower priority

| # | Item | Verdict | Note |
|---|------|---------|------|
| S4 | `probeHub` trusts Address/PID, can leak hub token | CONFIRMED | Shared-host only. |
| S5 | gitdir/commondir followed outside repo in fallback | PARTIAL | Needs no git or broken gitdir and a non-git source tree; writes fixed hook content. |
| S6 | auto-index log written with no linked-dir check at all | CONFIRMED | Log lines only. |
| S7b–d | readEstate, `.mcp.json` reads unbounded | PARTIAL | Writes are guarded; reads unbounded. hooks.go reads are FALSE. |
| R2 | Migrate crash leaves unstamped DB treated as foreign | PARTIAL, Low | No data lost; misleading message. |
| R5 | editRefresher Close race, queue leak | CONFIRMED | Low-Medium. |
| R6 | enrichRerun lost wakeup | CONFIRMED | Low-Medium. |
| R8 | installIndex `.bak` crash window | CONFIRMED | Medium; stamp before moving, auto-recover `.bak`. |
| R9 | `clean --processes` silent on Windows | CONFIRMED | Prints "none found" and deletes. |
| R10 | ticket remove-before-unlock | PARTIAL, Low | Correct on Unix; one-poll false positive. |
| R11 | prune NaN%, `ui stop` exit 0, swallowed uninstall error, two env-leaky tests | CONFIRMED | Low. |
| A2 | buildScopes tie-break | CONFIRMED | Documented trade; sort end descending fixes it deterministically. |
| A3 | gotypes implements gaps (generics, embedded cross-pkg, test variants, go.work + Files) | CONFIRMED | Missed edges, never wrong ones. |
| A4b | truncated lists become Unresolved | PARTIAL | They become Ambiguous; gap only via A4a. |
| A5 | cgo backend query drift | CONFIRMED, Low | Opt-in build only. |
| A6 | analyze: test-file calls leak; Spring state/value bugs; Prisma `@@map` split | CONFIRMED | C#/Rust GraphQL claim FALSE in effect. |
| A7 | LSP languageId for tsx/jsx/js; global query cap starves languages | CONFIRMED | Medium. |
| U-B | minimal profile told to call unregistered tools; frontdoor omits ~27 tools; `doctor --claude` hard-codes compact | CONFIRMED | AGENTS.md partial (only `tests` lacks fallback). |
| U-C | dead install hints, duplicate status/doctor rows, SessionStart hook not removed, init/setup silent no-ops, indexers bundle/stage plain text under `--json` | CONFIRMED | clean/migrate `--json` claim FALSE (refused properly). |

## Performance

| # | Item | Verdict | Measured / note |
|---|------|---------|-----------------|
| P1 | RefreshRunStats holds write lock across scans | PARTIAL | Scans run in parallel on file indexes; lock held ~0.45 s per edit batch here, linear in references. Worth fixing (compute before lock). |
| P2 | BackfillDefinitionText one big tx | CONFIRMED | One-time upgrade path only. |
| P3 | EmbedRun holds tx across embedding | PARTIAL | Static model, microseconds per symbol; seconds on first enable. |
| P4 | Side DBs open full pools | CONFIRMED, Low | `SingleConn: true`. |
| P5 | walGuard 5 ms polling; TRUNCATE busy_timeout 0 | PARTIAL | Polling real (idle power); TRUNCATE falls back to PASSIVE by design. |
| P6 | Unprepared statements in loops | CONFIRMED, Low | Except scip-import `DeleteEdges` (~1 s on large drops). |
| P7 | Unchanged files rewritten | mostly FALSE | Diff is by hash; only event rereads rewrite unchanged text. |
| P8 | NamesInFilesDefining instr scan | CONFIRMED | 1.3 s for 50 moved types at 31k symbols; incremental only when a supertype moves. |
| P9 | scopedSelection serial queries; diffAgainst maps | PARTIAL | Constant-factor memory; batch the queries. |
| P10 | Paths bypass CSR; 80 B/edge | CONFIRMED | floorPasses claim moot (feature off by default). |
| P11 | Shortlist alloc; catalogue cache thrash | FALSE (mostly) | Subslice, no per-row alloc; one cache per server. |
| P12 | tree.Release skipped | PARTIAL | Pool pressure, not a leak; `NewParser` per parse FALSE. |
| P13 | Multi-repo pool, contract matching, watch limit, scale tests | PARTIAL | Watch limit 8192 not configurable (real); no 50k–300k CI tier (real). |

## Release and gate

| # | Item | Verdict | Note |
|---|------|---------|------|
| D | windows/arm64 absent from packaging though pinned | CONFIRMED | Add everywhere or drop pins. |
| E | Full-edition manifests | PARTIAL | Hashes filled by update-manifests.sh, but release.yml never publishes `-full` or builds `Dockerfile.full`; Windows Ruby claim false; owner name drift across files. Nix v1.0.0 is expected. |
| F | models-v1 not published (CI zero-egress and release verify fail) | CONFIRMED, OWNER | Code already says publishing is an owner action. |
| G | Local gates omit portal e2e, cgo differential, zero-egress | CONFIRMED | Leftover `*.test` files are gitignored. |
| — | 9 batch plan docs, worktrees, branches | OWNER | Owner decision. |

## In progress in this working tree (not yet committed)

A full index over an existing one now sets aside only the statistics triggers
(`registry.DeferTriggers`); restoring them marks the published run's figures
stale. Second `index --full` on this repository: about 47 s → about 26 s.
Status and doctor no longer call a load in progress interrupted.

The steady-state incremental update (8–9 s here) is mostly the Go type check
(4.8 s, of which ~4.3 s checks 140 packages one at a time) and the fact import
(1.9 s). Checking packages in parallel in dependency order is the fix; not
started.
