# Advocate review, round 2: rebuttal to the skeptic

This round answers `skeptic-r1.md`. Items where the skeptic and I already agree are skipped. For each remaining item I either CONCEDE (with a revised solution) or CONTEST (with new evidence).

Paths are relative to the repo root. I stayed read-only. Every claim marked "verified" was re-checked in this round.

## 1. Fact-check of the skeptic's key claims

| Skeptic claim | Result | Evidence |
|---|---|---|
| About 25 `INDEXED BY` sites name edge indexes, including `idx_edges_conf` and `idx_edges_evidence` | **TRUE.** My round 1 was wrong. | `grep "INDEXED BY idx_edges_*"` over non-test, non-captest code finds `_dst` ×14, `_src` ×7, `_evidence` ×3, `_conf` ×1. That is 25, plus the concatenated forms in `neighbours.go:160-164`.<br>`idx_edges_conf` is pinned in `registry/filelinks.go:55` (the whole-graph file-link fold, plan pinned by `TestFileLinksReadsEachEdgeOnce`).<br>`idx_edges_evidence` is pinned in `answers.go:737,760` and `contradicted.go:96`.<br>Files: `structure.go` (10), `answers.go` (4), `hubprune.go` (4), `graph.go` (2), `neighbours.go` (2), plus `contradicted.go`, `filecaller.go`, `filelinks.go`, `runstats.go` and `valueuse.go`. |
| No stable cross-edit symbol key; FQN is not unique | **TRUE as stated.** A key is constructible, but that does not rescue the split. | `UNIQUE(run, fqn, file_id, start_line)`, and the heuristic FQN is `path:name` (per arch doc).<br>`(path, fqn, kind, ordinal-within-fqn)` is unique by construction, so a stable key can be *built*.<br>Negative proof (next row) is what kills the split, not the key. |
| Negative proof and withdrawn calls would be lost | **TRUE** | `withdrawContradicted` deletes heuristic calls the compiler contradicts (`resolve/scipimport/import.go:1007-1032`).<br>`incremental.go:500-502`: the type check must rerun "otherwise a call it had withdrawn would come back".<br>A separate proof DB plus heuristic re-resolution therefore resurrects withdrawn edges unless withdrawals are stored, which the RFC schema does not do. |
| Memory: pulse about 87 MB live, monorepo 500-770 MB | **TRUE** (my round 1 counted edges only, 23 MB) | 20 B `CompactEdge` × 2 directions is confirmed. Symbol strings dominate; their ~130 B per symbol estimate is reasonable.<br>The context catalogue's 1.34 s p95 at 94k symbols (`internal/context/doc.go:62-63`) supports the cold-reload concern. |
| Binary start is 20 ms | **TRUE** | `~/bin/graphlume` is 73.8 MB. `/usr/bin/time -p graphlume --version` gave `real 0.02` on 5 of 5 runs (10 ms timer resolution). |
| Any binary upgrade re-parses every file | **TRUE** | `incremental.go:171-193`. When `sameProducer` is false, every prior hash is set to `""` ("never equal, so every file re-parses"). An empty producer is treated the same way. |
| Body-edit fanout is pinned at 2 | **TRUE** | `reresolve_equivalence_test.go:432-447` (`ReResolved != 2`, want b.go and caller a.go). |
| Layer A's signature key already exists | **TRUE**, with a new finding (below) | `registry.SymbolSignature` = Name, Kind, FQN, Exported, ParamCount, ReturnType (`registry/reresolve.go:33-52`). |
| `x/sync/semaphore` blocks forever when n > size | **TRUE** | `x/sync@v0.25.0/semaphore/semaphore.go:68-72`. I had proposed reusing `admissionWeight`/`budget` and not swapping in x/sync, so there is no conflict. |
| Incremental always runs Resolve at least once | **TRUE** | Loop `for round := 0; round == 0 \|\| len(sel) > 0; round++` (`reresolve.go:388`). A delete sets `tableTouched`/`configTouched` (`incremental.go:381-382`). |
| The hook checks content hash today | **TRUE** | `hookindex/hookindex.go:161`: `fs.HashBytes(src) != f.ContentHash`. |
| The macOS watcher sweeps every 2-30 s | **TRUE** | `watch/scan.go:57-66`. |
| The parser seam and differential test already exist | **TRUE** | `parse/differential_test.go`; `go.mod:15-19` carries `tree-sitter/go-tree-sitter` and its grammars. |

**New finding, from checking Layer A.** `SymbolSignature` omits `Private` and `Trait`, but the resolver reads them.
- `resolver.go:2295` rejects a private candidate from another file.
- `inherited.go:595` and `:856` read them too.

So adding or removing `static` on a C function, or `private` on a Java member, changes what other files can bind to while the signature key stays equal. Today rule 2 (symbol-id churn) masks this for references that were *bound* into the file. It does **not** mask it for references that were *unresolved because the candidate was private* and could now bind. That is a probable existing equivalence gap.

Once ids become stable, it becomes a definite one. Fix: add `Private` and `Trait` to `SymbolSignature`, plus a test that reflects over `SymbolIndexEntry` and fails when a field is missing from the key. This is unverified as a live bug; the test needs to be written.

## 2. Items where we differed

### §1 claims

- **1.1 Lock-free sub-ms reads: CONCEDE priority, CONTEST the remedy.**
  - Concede: reads are not the problem.
  - Concede on WAL size: I attributed the 200 MB WAL to long readers. The skeptic is right that serve has no long read transactions (the only one is `LoadCSR`). With no `journal_size_limit`, the WAL stays at the high-water mark of the largest write transaction.
  - Contest: I keep one `ReadOnly` transaction per MCP tool call. It is not for speed. It gives C7 ("consistent answer per call") for the price of a wrapper, and the skeptic's own design keeps SQLite as the read path, which today has no per-answer snapshot (arch doc §9: "each query autocommits").
- **1.3 ≤200 ms slices: CONCEDE.** Add the skeptic's list of long transactions (`ResetFileResolutions`, `ResetHeuristicResolutions`, the run-wide passes in `Resolve`) to mine (`CommitRun`). The 200 ms target needs a per-transaction p99 table measured on pulse first.

### §2 root causes

- **R6 enrichment causation: CONCEDE.** Attributing proof stuck at 6.9% to the lock is unproven. `RunCompilerIndexers` installs nothing, so coverage is bounded by which indexers the user has installed. The evidence needed is the busy counts in `enrich.log` plus per-language coverage.

### §3 gaps

- **A2 resolve before commit: no real difference.** My order was already `RestoreDeferred` → `Resolve` → `CommitRun`. I CONCEDE that the cold-build target must include resolve time.
- **A3 staged bindings: CONCEDE fully.**
  - Resolve runs in round 0 of every pass (`reresolve.go:388`), and deletes set the touched flags (`incremental.go:381-382`). My "gap when no round runs" does not exist.
  - Revised: the crash window is closed by A1. The real cost is that `BindClientCalls` and `BindTableAccesses` reread every row of the run on every pass and every round (`clientcalls.go:153-158`). Scope the binders to rows of changed files plus rows bound into changed symbols, and run them once per pass.
- **A6 read-only probe: CONCEDE** the `immutable=1` risk. A directory I cannot write may still be written by someone else.
  - Revised: use `immutable=1` only when the volume is read-only. On Unix, `statfs`/`statvfs` reports `ST_RDONLY`. On Windows, `GetVolumeInformation` reports `FILE_READ_ONLY_VOLUME`.
  - Otherwise open `mode=ro` without immutable. If `-shm` cannot be created, fail with an actionable error. Never write a probe file.
- **B4 SCIP cache poisoning: CONCEDE.** A SHA-256 stored in an attacker-supplied sidecar adds nothing against a committed pair.
  - Revised: relocate the cache to `os.UserCacheDir()`. If the cache must stay in the repo, use an HMAC keyed with a per-user secret.
  - CI-pulled indexes (`compilerpull.go`) need their own provenance check.
- **B7 parser supply chain: CONCEDE.** The seam and the differential test already exist. Scope it down to running the differential fuzz in a CGO-enabled CI job, removing the `Setenv`, and counting panics.
- **C2 LSP exact stamping: CONCEDE and extend.** SCIP reattribution to the enclosing definition also stamps `exact` (skeptic: `import.go:779-839`; not re-read by me).
  - One rule for both: the compiler proves the *location*. Mapping a location to an indexed symbol carries its own confidence. Exact is allowed only when the mapping is an exact range-and-name match.
- **C4 BFS provenance: CONTEST the "unspecified" objection.** My round-1 design is specified:
  - four BFS passes with edge floors exact, ≥ high, ≥ medium, ≥ low;
  - each node labelled with the highest floor that reaches it within the depth bound;
  - O(4·(V+E)), deterministic because each pass is an ordinary BFS over sorted adjacency.
- **C6 empty source and Go type-check scope: CONCEDE both.**
  - Use a `BEFORE INSERT` / `BEFORE UPDATE` trigger (`SELECT RAISE(ABORT, ...) WHERE NEW.source = ''`). It is additive, needs no table rebuild, and is stronger than my Go-only check.
  - For go/types, structural interfaces break reverse-importer scoping. Revised scope: dirty packages, plus reverse importers, plus packages declaring an interface whose method names intersect the changed method set.
- **D2 storage and edge indexes: CONCEDE.** I retract "only `idx_edges_conf` is safe to drop" and "3 `INDEXED BY` sites"; the real figure is 25 across 10 files, `conf` and `evidence` included.
  - Revised: drop nothing until two things exist: (a) `EXPLAIN QUERY PLAN` over the query corpus, which can be automated by running the store and registry test suites with a plan logger, and (b) a dbstat breakdown from `cli/indexsize.go`.
  - The `(src_id, kind)`/`(dst_id, kind)` merge stays a candidate. It would mean editing 21 hint sites in one release with plan tests.
  - Also concede that `DROP INDEX` is not metadata-only.
- **D2 FTS external-content suggestion: CONTEST.** Measure first. `files_fts.content` is the **redacted** copy of the file, and it is read back as such:
  - `registry/query.go:403,426`
  - `filedefs.go:54`
  - `gomodules.go:30,243`

  External content pointing at disk would serve unredacted bytes and drift from the index. External content pointing at a table only moves the same bytes. The real candidates are:
  - make the derived `expanded` column contentless, by splitting it into a contentless FTS table like `defs_fts` (`0001:244-249`);
  - store `content` once compressed in a side table, if dbstat shows it dominates.
- **D3 enrichment.db: CONCEDE.** One database, one writer queue, with the enrichment import as interleaved P1 chunks (≤ 2,000 edges, the existing flush size). Combine with my ticketed hand-off for standalone mode.
- **E4 Windows ctime: CONCEDE to the skeptic's design.** It is better than mine.
  - Use `GetFileInformationByHandleEx(dirHandle, FileIdBothDirectoryInfo)`, which returns `ChangeTime` for every entry of a directory in one call.
  - The constant exists in `x/sys@v0.50.0/windows/types_windows.go:2768`. The `FILE_ID_BOTH_DIR_INFO` struct is not defined there, so it must be declared locally (layout unverified).

### §4 target architecture

- **4.0 daemon-centric target: CONCEDE** OVER-SCOPED as a first step. The daemon moves to phase 5 (see the top-10 list).
- **4.1 RCU snapshot: CONCEDE the memory arithmetic.** Revised: write an immutable `graph.<gen>.csr` file at commit and **memory-map** it in every serve process. This is pure Go: `x/sys/unix.Mmap` and `x/sys/windows.MapViewOfFile`, with `x/sys` already in `go.mod`.
  - It needs no daemon, costs O(1) to open, shares page cache across N processes, and stays outside the GC heap.
  - It replaces both my in-heap snapshot and the 5-minute idle eviction.
- **4.2 CoW delta: CONCEDE.**
  - Maps in published snapshots race unless copied.
  - Re-resolution rewrites edges in non-edited files, so the delta grows with fanout.
  - Revised: no in-RAM delta in phase 1. Regenerate the mmap CSR per committed slice. The writer can do this off-thread by patching per-file segments; cost measured first. Stable ids make each segment small.
- **4.3 hooks: CONCEDE.** `stat` alone is a downgrade from today's hash check (`hookindex.go:161`), and the macOS dirty set can be 30 s stale. Keep the hash: the hook already reads the file, and hashing ≤ 4 MiB takes milliseconds. Target end-to-end ≤ process start + 5 ms.

### §5.1 storage

- **5.1.0 3-DB split: CONCEDE** for `enrichment.db` (DEFER/REJECT). `fts.db` can be revisited only as a rebuildable derived cache with a generation stamp, after measurement. This reverses my round-1 ordering.
- **5.1.1 files table: CONCEDE** the AUTOINCREMENT point. With plain `INTEGER PRIMARY KEY` and no cross-DB FK, a reused id can alias a different file. Keep AUTOINCREMENT and run scoping.
- **5.1.2 file_imports: CONCEDE** the name collision with the existing `file_imports` (`0001:362-370`). My round-1 name `file_import_targets` avoids it. Derive it from the existing table plus the resolver's import resolution.
- **5.1.3 unresolved_refs: CONCEDE** that open references are insufficient. 1→2 crossings change *resolved* references. **CONTEST** the need for a new table: `idx_refs_name_binding (index_run_id, name, resolution, resolved_symbol_id)` (`0001:982-983`) already indexes **every** reference by name with its outcome. Layer C can query it directly. Neither my partial index nor the RFC's table is needed.
- **5.1.4 heuristic_edges: CONCEDE**, moving my verdict to REJECT. Reasons:
  - `source_file ≠ evidence_file` for supertype and impl edges;
  - non-resolver edges (config, runtime) need `source`;
  - `prior_*` is needed by `accuracy`.

  Keep `edges`. Gain the locality from stable ids instead of a new table.
- **5.1.7 proven_edges: CONCEDE**, moving my verdict to REJECT. Keep upgrade-in-place in `edges`. With stable ids plus a diff-apply of each file's edge set, a body edit no longer deletes compiler rows whose evidence line is unchanged. Proof then survives `ReplaceFile`, which was the RFC's goal.
- **H3 pragmas:** agreed that `foreign_keys` is moot for an FK-less schema. Under the revised plan the schema keeps its FKs, so it is not moot.

### §5.2 data structures

- **5.2.1 RepoSnapshot: CONCEDE.** It is superseded by the mmap CSR.
- **5.2.2 parse-ahead:** the solution is identical (reuse `memBudget`/`admissionWeight`); only the verdict label differs. No contest.

### §5.3 invalidation

- **Layer A: CONVERGED**, with additions.
  - The key already exists (`SymbolSignature`). Add `Private`/`Trait` (new finding, section 1).
  - Add the skeptic's per-fact-family change hashes for event topics, routes, client calls, tables, config keys and infra units, each driving its own scoped binder. Today these are the special-case flags `withEventRereads`, `routeMountTouched`, `tableTouched` and `configTouched`.
  - Prerequisite: stable ids. The body-edit pin then changes from 2 to 1, and the test should be updated to assert that.
- **Layer B: CONCEDE** that it must be per language: C/C++ transitive includes (`reresolve.go:733-763`), JVM and Python wildcard imports, and marker roots changing module paths outside the subtree.
  - **CONTEST** that `memberByName`-with-unknown-receiver and `TypesAreGlobal` defeat the design. Both are *name-based* candidate sets, and both are capped by `MaxCandidates`; for example `shaped.go:2090` checks `len(members) > c.spec.MaxCandidates`.
  - So they fall under the definition-count rule (Layer C), not Layer B. Under the cap, select by name. Over the cap before and after, nothing changes.
  - Layer B only has to cover locality-based narrowing.
- **Layer C: CONVERGED.** Both reviews independently arrived at a breaker keyed on definition count above `MaxCandidates`, sound by the resolver's own rules. Account for `DefaultPerNameLimit=1000` truncation when counting.
- **Pulse "10-15 s": CONCEDE** UNPROVEN. Measure it. Also concede the fixed costs: `RestoreCompilerProof` at 0.8-1.1 s (`compilerrestore.go:62`) and whole-module go/types (`incremental.go:500-506`).

### §5.4 cost model and tiers

- **Tier gap: CONCEDE** the arithmetic. At N = 300k with ΔF < 500 and 2,000 ≤ F_res < 15,000, no tier applies. My argmin-cost rule already makes the tiers total, which fixes it.
- **Tier 3 during edits: CONCEDE** that P0 edits arriving during a long shadow build need a replay (queue the diff into gen+1 before the flip).
- **Manifest swap: CONCEDE**, and replace it with a cheaper design that keeps the skeptic's "keep `index.db`":
  - Keep the in-DB staging run (today's model). Compute the digest and rollups on the staging run *before* the publish transaction; it is invisible, so there is no lock needed against readers.
  - `CommitRun` becomes just: un-commit the old run, publish the new one (milliseconds).
  - The old run's rows are deleted afterwards in ≤ 200 ms chunks of files (FTS rows, then `files`, which cascades). This reuses `deleteRunRows` (`registry.go:477-493`) and `ReclaimAbandoned` (`:426`), chunked.
  - That removes the one long transaction I cited in §1.3. It needs no new file names, works with old binaries and federation readers, and avoids Windows delete-while-open issues entirely.

### §5.5 daemon and governor

- **Daemon: CONVERGED** on phase 5, behind a flag. Accept the skeptic's alternative of reusing `serve --http` (already multi-session, `serve_http.go:179`) as the shared server, alongside my per-repo serve leader election. Pick whichever needs less code after measurement.
- **Governor: CONCEDE.** Counting slot lock files under `os.UserCacheDir()/graphlume/slots/` become the primary mechanism (every process obeys them), not my fallback.

### §6 migration

- **Step 1: CONCEDE** the name collision, the undefined tables, and "who migrates". Only explicit writer commands (`index`, `migrate`, `auto-index`) migrate. The hook and serve report `ErrSchemaOutdated` and trigger auto-index.
- **Step 2: CONCEDE**, verdict REJECT. It is dropped with `enrichment.db`.
- **Step 3: CONCEDE** (see D2).
- **Step 4: CONCEDE** the producer-version cost. Adopt a per-language extractor version: a hash of grammar version, queries and extractor code version, stored per file in `files.producer_version`. A binary upgrade then re-parses only the languages whose version moved. This is the right meaning of "zero-rebuild migration".

### §7 targets and plan

- **7.1 targets, gates G1-G4: CONCEDE.** Derive targets from a measured baseline. The equivalence gate is primary (with `Root` set, comparing reference outcomes). Gate WAL per transaction and at steady state. Proof coverage gate: monotone on unedited files, restored within X minutes for edited files.
- **G5: CONCEDE** that fuzzing proves nothing. Use a corpus test plus a scan of every persisted text column for detector hits.
- **Sprint plan: CONVERGED** on the skeptic's order, with my additions placed in the final list (section 4).

## 3. The skeptic's missing points

| # | Theirs | My reaction |
|---|---|---|
| 1 | Stable symbol identity | Agree. It was my #1 missing point too. |
| 2 | Correctness gate first | Agree. Add `Root` and reference-outcome comparison. |
| 3 | Measure before building | Agree. This is first in my order. |
| 4 | Producer-version semantics | **I missed this.** Adopted (step 4). |
| 5 | Version skew | Agree. Under my revised plan (in-DB runs, no manifest) most of it disappears; the handshake is still needed if a daemon ever ships. |
| 6 | Cross-file fact families | **I missed this.** Adopted in Layer A. |
| 7 | Go structural interfaces | **I missed this.** Adopted (C6). |
| 8 | Negative proof as first-class | **I missed this.** Adopted; it is the reason the proof split is rejected. |
| 9 | Windows specifics (Job objects, pipe DACL, AV holding `-wal`) | Agree; add them to the Windows CI job. Job-object kill applies only if a daemon ships. |
| 10 | Netfs and containers | Agree. Both reviews had it. |
| 11 | Daemon security | Agree, and it is deferred with the daemon. |
| 12 | Two sources of truth: publish RAM only after commit | Agree. The mmap CSR is generated from committed state only. |
| 13 | Rollback and downgrade fixtures | **I missed this.** Ship golden v7 index fixtures and test migrate-forward in CI. |
| 14 | Crash injection (`GRAPHLUME_CRASHPOINT`) | **I missed this.** Adopted; it is the only way to prove A1 and the in-DB queue. |
| 15 | Disk preflight and `journal_size_limit` | Agree (both reviews). |
| 16 | Run-wide binder cost | **I missed this.** Adopted (A3 revision). |
| 17 | Content-free telemetry, default off | Agree. |
| 18 | No new dependencies (roaring, zstd, xxhash) | Agree; use stdlib and `x/` only. |
| 19 | `store.Locate(root)` for every opener | Agree. Still useful even without the manifest, because federation, workspace and portal open DBs directly. |
| 20 | Digest over the logical graph | Agree. With no split it stays one DB, but extend the digest to `symbol_references` outcomes, as I raised in round 1. |

Points from my round 1 that the skeptic did not raise, and that I keep:
- the `Private`/`Trait` signature gap (new this round);
- embeddings off the refresher hot path;
- derived tables (rollups, `dep_*`, `run_stats`) in the incremental model;
- branch switches via `git diff old..new` instead of a walk;
- feature flags plus `doctor --engine` running v1 and v2 selection side by side as a soundness probe on real repos;
- a per-tool-call read transaction for C7;
- chunked background reclaim of the old run (new this round).

## 4. Top 10 changes to adopt, in implementation order

1. **Measure pulse.** `--trace-file` phase breakdown of a failing pass, `indexsize` dbstat per object, the p99 of every write transaction, and `enrich.log` busy counts. All later targets are stated as baseline → target.
2. **Correctness gates and crash harness.** Extend `TestIncrementalEquivalence` with `Root` set and reference-outcome comparison. Add a nightly random-edit replay on a pulse snapshot (digest equality), a `GRAPHLUME_CRASHPOINT` fault injector, and golden v7 fixtures for migrate-forward.
3. **Write-path atomicity and hygiene.** Write `content_hash` last immediately, then a single-transaction `ApplyFile` (A1). `RestoreDeferred` → `Resolve` → `CommitRun` (A2). A dedicated 1-connection writer pool with `_txlock=immediate`, and the lock in `migrate`, `vacuum`, `scip import` and `init` (A4). `journal_size_limit=64 MiB`. An empty-`source` trigger. Refresher backoff, and stop deleting `reindex.pending`.
4. **Security fixes.** B1 (persist plus a migration that redacts existing rows), B2, B3, B4 (relocation or HMAC), B5, B6 (with no global `WriteTimeout`), C1, C2/SCIP mapping rule, C3.
5. **Stable symbol identity plus a complete signature key.** Diff-apply `ReplaceFile` on `(fqn, kind, ordinal)`. Add `Private`/`Trait` to `SymbolSignature` with a reflection test. Diff-apply the edge set so compiler rows survive unchanged evidence. Body-edit fanout drops from 2 to 1.
6. **Sound bounded invalidation.** The definition-count breaker over `MaxCandidates` (queried through `idx_refs_name_binding`). Locality selection per language family (imports, includes, same directory, receiver types, markers with root recomputation). Per-fact-family change hashes with scoped binders run once per pass. go/types scoped by the interface rule.
7. **Durable, resumable progress inside the DB.** A `resolve_queue` written in the same transaction as the resets (with a generation column and a last-error column). A Resolve file allowlist covering reset callers. Per-language extractor version per file (ends the upgrade livelock and the full re-parse on upgrade). An argmin-cost tier choice with a disk preflight.
8. **Cheap publish and fair writers.** Precompute the digest and rollups on staging; `CommitRun` only flips; chunked background reclaim of the old run. Ticketed lock hand-off with priorities, and enrichment import as P1 chunks in the same DB.
9. **Serving without a daemon.** A per-tool-call `ReadOnly` transaction. A single-flight async refresher that answers "pending N files" instead of waiting. A memory-mapped `graph.<gen>.csr` generated from committed state and shared by all serve processes. Embeddings moved to a background queue. `status`/`index_health` with state, remaining files, queue depth, WAL bytes and top invalidation causes.
10. **Machine coordination, then the daemon only if targets still fail.** Slot-file counting semaphores in the user cache dir (2 drains, 1 enricher). Then, behind a flag, either serve leader election or a shared `serve --http`, and a per-user daemon only as the last resort: with a version handshake, peer credentials, a spawn lock and a Windows CI job.
