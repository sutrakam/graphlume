# Batch 4: Content-Addressed Cache and Shared Store Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Write the store-layout design note (`docs/design/shared-store.md`) first and review it before task 4.2. Do not open GitNexus source while implementing (licence); the idea comes from the register §15 only. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:**
- A new worktree, a re-checked-out branch, or a second clone of the same repo reuses work already done. Parsing results come from a content-addressed cache, and indexes of already-indexed commits are shared.
- Semantic embeddings never block the graph.

**Architecture:**

1. **Parse cache.** A per-repo-family cache maps `(blob sha256, parser identity)` to the file's extraction result: symbols, refs and per-file facts, serialized and zstd-compressed, in 32 MiB packs with an index.
   - **Parser identity** is a SHA-256 over the extractor's Go build ID, the grammar versions and the language config. It is computed at build time into `internal/extractver`, so any change to GraphLume's extractors invalidates the cache with no manual bump.
2. **Shared store.**
   - **Location:** `~/.graphlume/stores/<key>/`, where `<key>` is the hash of the repo's normalised `origin` URL, or of the first commit for a repo with no remote.
   - **Contents:** the parse cache, plus one immutable committed index per `(commit, settings-hash)`.
   - **Per checkout:** each checkout's `.graphlume/` holds a `store.json` pointer and its own writable `index.db`, seeded by SQLite online backup from the nearest committed index. From there it is updated incrementally (batch 3).
3. **Embeddings** run as a resumable job after the graph is committed.

**Tech stack:** Go, modernc SQLite online backup (`sqlite3_backup_*`, if modernc exposes it; otherwise `VACUUM INTO`, which does), zstd.

**Spec:** [gap register](../../plans/2026-12-08-gap-register.md) §14 (K3), §15 (GX1, GX2, GX8), §1 (G1), §9 (R5).

## Review Focus

1. **Trust.** A seeded index carries the source's trust stamp for another path, so it must be re-stamped for the new path, and a store whose owner is a different uid must be refused: `TestSeededIndexIsRestamped`, `TestForeignOwnedStoreRefused`.
2. **Two worktrees writing the parse cache at once.** Packs are append-only, with per-section hashes. A torn write is a miss, never a wrong hit: `TestConcurrentCacheWritersNeverCorrupt`.
3. **`.graphlume.yml` differs between branches.** The settings hash is part of the committed-index key: `TestSettingsChangeMissesCommittedIndex`.
4. **Disk growth.** Committed indexes and packs are pruned by the existing compiler-cache prune, extended: keep the newest N commits per branch tip (default 3) and the last 30 days. `TestStorePruneKeepsBranchTips`.
5. **Opting out.** `storage.shared: false` and `GRAPHLUME_SHARED_STORE=off` restore today's layout exactly: `TestSharedStoreOff`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 4.1 | GX2 | `internal/extractver/` (build-time identity), new `internal/parsecache/{identity.go,pack.go,cache.go}` | `func Identity() [32]byte`; `func (c *Cache) Get(blob [32]byte) (*parse.FileResult, bool)`; `func (c *Cache) Put(blob [32]byte, r *parse.FileResult) error`. Packs are 32 MiB, `index.json` holds the ranges, and each section has a sha256 | `TestParseCacheRoundTrip`; `TestIdentityChangesWhenExtractorChanges` (build tags simulate the change); `TestCorruptSectionIsMiss`; `TestConcurrentCacheWritersNeverCorrupt`; `TestOldIndexStillAnswers` | Pass |
| 4.2 | K3 | `internal/pipeline/` (parse stage), `internal/acquire/git` (blob ids from `git ls-files -s`; content sha256 for untracked files) | The parse stage asks the cache first, keyed by content sha256 (not the git SHA-1, so untracked and edited files work too). It parses only on a miss | `TestBranchSwitchBackIsCacheHits` → after switching away and back, 0 files are parsed; `TestEditedFileMisses` | Bench: a 620-file branch switch back to a seen branch drops from 26 s to under 5 s (R5 measured here) |
| 4.3 | GX1 | new `internal/sharedstore/{key.go,store.go,seed.go}`, `internal/cli/init.go`, `internal/cli/indextrust.go`, `internal/cli/clean.go` (store-aware), `internal/cli/scipprune.go` → generalised prune | **Key and location.** `func Key(root string) (string, error)` uses the origin URL, or the root commit. **Commit.** `func (s *Store) CommitIndex(commit, settingsHash string, db string) error` publishes an immutable copy with `VACUUM INTO`. **Seeding.** `func (s *Store) Seed(root string, head string) (seededFrom string, ok bool)` picks the committed index at HEAD, or the nearest ancestor within 200 commits, copies it to `.graphlume/index.db`, and re-stamps trust. **Layout.** `.graphlume/store.json` points at the store; `clean` and `uninstall` know the layout | `TestSeededIndexIsRestamped`; `TestForeignOwnedStoreRefused`; `TestSettingsChangeMissesCommittedIndex`; `TestStorePruneKeepsBranchTips`; `TestSharedStoreOff` | Pass |
| 4.4 | G1 | `internal/cli/autoindex.go:175` (post-checkout on `worktree add`), `internal/cli/hooks.go` | A new worktree is seeded from the store, then updated incrementally. It never runs a cold build when the store has an ancestor index | `TestWorktreeAddSeedsFromStore` → `git worktree add` on a branch 50 commits away is answering within the seed copy time plus one incremental update, and its answers equal a cold build's | Bench: a new worktree on r02 is ready in under 5 s (cold build now about 23 s) |
| 4.5 | R5 | (measured in 4.2) plus `internal/pipeline` bulk threshold (`ErrBulkChange` at ≥300 files and ≥1/20 of the index) | With the cache in place, raise the bulk threshold. A cached branch switch goes through the incremental path, not a rebuild | `TestCachedSwitchStaysIncremental` | Bench recorded |
| 4.6 | GX8 | `internal/cli/init.go`, `internal/semantic/` (job runner), `internal/cli/semantic_cmd.go` (status) | The graph is committed and answering before embeddings start. Embeddings run as a resumable background job with a progress file. `search mode=semantic` returns `degraded: embeddings N% done` until it finishes | `TestGraphAnswersWhileEmbeddingPending`; `TestEmbeddingJobResumesAfterKill` | Pass; `init --all` wall time to the first answer drops (bench) |
| 4.7 | K8 | `internal/parse/` (tree retention), `internal/mcp/` (the live overlay or `didChange` path from batch 7) | `serve` keeps the last tree-sitter tree per open file, capped at 64 files (LRU). An edit that arrives as a byte range goes through `ts_tree_edit` and reparses incrementally. If the tree is missing or the edit doesn't apply cleanly, it falls back to a full parse | `TestIncrementalReparseMatchesFull` (the edited tree's symbols equal a fresh parse's); `TestReparseFallbackOnBadEdit`; `BenchmarkEditCheckOpenFile` | The benchmark's p95 is under 50 ms on a 5k-line file |
