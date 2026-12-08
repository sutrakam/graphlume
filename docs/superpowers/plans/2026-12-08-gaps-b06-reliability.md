# Batch 6: Freshness and Watcher Reliability Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** these situations no longer leave the index wrong or stale, or let it grow without limit:
- network and virtual filesystems;
- event overflow;
- a lost root;
- a crash;
- a full disk;
- many writers.

**Architecture:**
- Reads run inside a snapshot transaction.
- The watcher probes its event source at start-up, and falls back to polling when the probe gets no event.
- Leaked temp directories and set-aside indexes are swept by one janitor, which runs at start-up and in prune.
- A corrupt index self-heals once, in the background, and the event is reported.

**Spec:** register §1 (G3–G9), §2 (W3–W8), §7 (X11–X13, X15–X18), §6 (P12, P18).

## Review Focus

1. **Polling over a 50k-file tree must not peg a CPU.** Sweep in batches, at most 2k `stat` calls per 100 ms: `TestPollingSweepRateLimited`.
2. **The janitor must never delete a directory a live process owns.** The owner pid plus flock is checked: `TestJanitorSkipsLiveOwner`.
3. **Self-heal must not loop on a disk that keeps corrupting.** It runs once per 24 h per repo, then reports and stops: `TestSelfHealOncePerDay`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 6.1 | G3 | `internal/mcp/server.go` (tool dispatch), `internal/store/` | Each tool call runs inside one read transaction, through a new `store.DB.Snapshot(ctx) (*sql.Tx, error)`; every handler reads through it | `TestAnswerReadsOneSnapshot` → a writer committing in the middle of a call is not visible to that call | Pass |
| 6.2 | G4 | `internal/acquire/fs/walk.go` | Skip a directory whose `.git` is a file (a linked worktree or submodule). Submodules are indexed only when `submodules: true` is set | `TestNestedWorktreeSkipped`; `TestSubmoduleOptIn` | Pass |
| 6.3 | G5 | `internal/cli/editrefresh.go` | The edit check compares the indexed HEAD and index-state hash with the live ones on each call. A `stash` or `reset --hard` is detected and refreshed | `TestResetHardDetectedOnNextCall` | Pass; docs/git-workflow.md updated |
| 6.4 | G6 | `internal/acquire/fs/walk.go` | A file whose first 200 bytes are `version https://git-lfs.github.com/spec/v1` is skipped, with an LFS note in `status` | `TestLFSPointerSkipped` | Pass |
| 6.5 | G7 | `internal/lease/lease.go` | On contention, read the `.pid` file; if that process is dead (`kill(pid,0)` = ESRCH, or `OpenProcess` on Windows), take the lease at once | `TestDeadHolderLeaseTakenImmediately` → under 200 ms | Pass |
| 6.6 | G8 | `internal/store/` (checkpoint loop) | While a repo is idle (no write for 30 s), run `wal_checkpoint(TRUNCATE)`; if the WAL is over 64 MB, keep a checkpoint pending and retry | `TestIdleCheckpointTruncatesWAL` | Pass |
| 6.7 | G9 | `internal/cli/hooks.go`, `docs/git-workflow.md` | For husky and lefthook, `hooks install` prints the exact line to add, using the absolute path when known plus a `command -v graphlume` fallback | `TestWorkTreeHookSnippetHasFallback` | Pass |
| 6.8 | W3 | `internal/watch/` (new `probe.go`, `poll.go`) | At start, write `.graphlume/.watchprobe` and wait 2 s for its event. If none arrives, switch to a size+mtime sweep (as the macOS scanner does), rate-limited, and say `no file events here (network or VM filesystem); polling every 2 s` once | `TestProbeFallsBackToPolling` (fake event source); `TestPollingSweepRateLimited` | Pass |
| 6.9 | W4 | `internal/watch/scan.go:341` and the fsnotify path | If the root disappears or its inode changes, stop that repo with `repository moved or deleted: <path>` | `TestRootDeletedStopsWatch` | Pass |
| 6.10 | W5 | `internal/watch/drain.go:63` | On queue overflow, re-walk the tree, re-register directories and mark every file for a check | `TestOverflowReRegistersNewDirs` | Pass |
| 6.11 | W6 | `internal/cli/watchall.go` | Per-repo backoff of 1 min, 5 min, then 30 min; a total descriptor budget (open-file limit minus 256) split across repos, refusing a repo with a message when it is exhausted | `TestWatchAllBacksOffFailingRepo`; `TestDescriptorBudgetShared` | Pass |
| 6.12 | W7 | `internal/acquire/fs/hidden.go` | Exclude `*~`, `*.orig`, `*.rej`, `*.tmp`, `*.bak`, `*.swp`, `___jb_tmp___` and `___jb_old___` | `TestEditorScratchFilesExcluded` | Pass |
| 6.13 | W8 | `internal/store/netfs_other.go`, a new `netfs_windows.go`, `internal/cli/` (index location) | Windows: `GetDriveType` returning `DRIVE_REMOTE`, or a UNC path, counts as network. On a network filesystem the index lives in `~/.cache/graphlume/idx/<hash(root)>/` unless `storage.allow_network_fs: true`, and the registry records `DBPath` | `TestNetworkFSIndexMovedLocal` (fake detector); `TestUNCPathIsNetwork` | Pass |
| 6.14 | X11 | new `internal/janitor/janitor.go`; `internal/indexer/run.go:120`, `internal/indexer/workcopy.go:29`, `internal/indexer/provision.go:855` | Every temp dir gets an `owner` file (pid plus a flock). `janitor.Sweep(prefixes)` removes dirs whose owner is dead and that are older than 1 h. It runs at the start of `init`, `index` and `watch`, and in prune | `TestJanitorRemovesDeadOwnerDirs`; `TestJanitorSkipsLiveOwner` | Pass |
| 6.15 | X12 | `internal/cli/init.go:699`, `internal/cli/indextrust.go:352`, the janitor | Keep the newest `index.db.damaged-*` or `untrusted-*` for 7 days and delete the rest; `status` and `doctor` list what remains | `TestSetAsidePruned` | Pass |
| 6.16 | X13 | `internal/indexer/workcopy.go:98-108`, prune | Cap jvm-home caches (Maven, Gradle, coursier) by age (60 days) and size (`indexers.jvm_cache_max`, default `5g`), deleting least recently used first | `TestJVMCachePrunedBySize` | Pass |
| 6.17 | X15 | `internal/cli/init.go:686-690` | Set the index aside only when `store.IsCorrupt(err)` is true or `quick_check` fails; for EACCES, BUSY or CANTOPEN, report it and stop | `TestInitDoesNotSetAsideOnPermissionError` | Pass |
| 6.18 | X16 | `internal/cli/autoindex.go`, `internal/cli/watch.go`, `internal/cli/commands.go:1418` | On corruption, auto-index and watch set the file aside once, rebuild, and write a `self-healed` line that `status` shows; at most once per 24 h | `TestAutoIndexSelfHeals`; `TestSelfHealOncePerDay` | Pass |
| 6.19 | X17 | `internal/store/` (error classification), `internal/cli/watch.go`, doctor | Classify ENOSPC and SQLITE_FULL as `disk_full`. Writers pause, with one message; `doctor` shows free space for the index volume | `TestDiskFullPausesWatcher` (fault injection) | Pass |
| 6.20 | X18 | `internal/procreg/procreg.go:104-118` | Also sweep `*.hub-token` files whose pid is dead | `TestDeadHubTokenSwept` | Pass |
| 6.21 | P12 | `internal/uihub/catalog.go:94`, `internal/cli/ui_hub.go:50`, `internal/cli/system_index.go:22` | Use `ProjectEntry.DBPath` when it is set (needed by 6.13) | `TestCatalogUsesDBPath` | Pass |
| 6.22 | P18 | `internal/cli/ui_hub.go:424`, network ledger writer | Rotate `hub.log` to `.1` before truncating; cap `hub.log` and `network.jsonl` with `auditfile` options (10 MB, 3 backups) | `TestHubLogRotatedNotTruncated`; `TestNetworkLedgerCapped` | Pass |
