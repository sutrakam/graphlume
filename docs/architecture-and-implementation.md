# GraphLume: architecture and implementation, for review

Status: reference for an external reviewer, 2026-12-02, branch `dev`.
Every claim cites `file:line` in the working tree at the time of writing.
Line numbers drift; if one is off by a few lines, search for the named
function. Claims a section's author could not confirm are marked
**unverified**, and inferences are marked **(analysis)** or **(inferred)**.

Work that is **uncommitted** at the time of writing (time-sliced updates,
parse-ahead, the bulk-change threshold, the per-step re-resolve cap and its
backlog file) is labelled **(uncommitted)** wherever it appears. Section 10
lists it in one place.

Companion documents:
- `docs/scaling-challenges-for-architect-review.md`: the open scaling problem
  (challenges C1-C12, constraints, the failing "pulse" repository).
- `docs/architecture.md`, `docs/DESIGN_AND_ARCHITECTURE.md`: earlier
  product-level overviews. Where they disagree with this document, the code
  citations here win.

## Contents

1. Overview, system diagram, glossary
2. Storage and data model
3. Acquisition, parsing and analysis
4. Index pipeline: full build, incremental update, re-resolution
5. Reference resolution and compiler proof
6. Serving agents: MCP, HTTP, hooks
7. CLI orchestration, configuration and concurrency
8. Capabilities and outputs
9. Cross-cutting invariants
10. Uncommitted work
11. Known failure: the pulse repository
12. Index of reviewer questions and risks

---

## 1. Overview

GraphLume is a single pure-Go binary (`CGO_ENABLED=0`). It indexes a
repository into one SQLite file, `.graphlume/index.db`, which uses
modernc.org/sqlite in WAL mode with FTS5. The index holds files, symbols,
references, and resolved edges, each edge with a confidence tier and
evidence. AI coding agents query it over MCP (`graphlume serve`). Updates
arrive from:
- an explicit `graphlume index`;
- git hooks and auto-index;
- a file watcher;
- an agent-side "refresh before answering" check in the MCP server.

Compiler indexers (go/types built in; SCIP indexers external) raise edges to
`exact` in the background, which is called "enrichment".

### System diagram

```
                 working tree (untrusted)
                          |
     acquire/fs walker ---+--- langdetect --- parse (tree-sitter, gotreesitter)
     (ignore, trust,      |                    |
      sha256, skip         \                  analyze (api, db, config, events,
      reasons)              \                  infra, deps, generated, doclink)
                             v                 |
               pipeline.Runner (full)    pipeline.Incremental/Refresh (in place)
               parse pool -> in-order    Diff -> per-file Replace/Delete
               writer -> staging run     -> re-resolve selection -> Resolve
                     |  CommitRun swap   -> go/types -> restore SCIP proof
                     v                      |
            +----------------------------------------------+
            | SQLite index.db (WAL)                        |
            |  index_runs (one committed run)              |
            |  files, symbols, edges, symbol_references,   |
            |  imports, analysis tables, FTS5, rollups     |
            +----------------------------------------------+
               ^ resolve (heuristic, infer)    ^ enrichment (go/types, SCIP)
               |  writes edges <= high         |  upgrades to exact, never down
               |                               |
   reindex.lock (flock, one writer)   enrich.lock, scip/pass.lock
                          |
        read-only connections (8-conn pool per process)
                          |
   +----------+-----------+-------------+----------------+
   | MCP stdio| MCP HTTP  | tool call   | PreToolUse hook|
   | (1 proc/ | + REST    | (in-proc)   | (1 proc/call,  |
   |  session)|           |             |  FastReadOnly) |
   +----------+-----------+-------------+----------------+
        capabilities: impact, tests, deadcode, rename, verify, policy, ...
```

### Glossary

| Term | Meaning |
|---|---|
| Run | A row in `index_runs`. All content rows belong to one run. Readers see only the run with `committed=1`. |
| Full build | Writes a new staging run and publishes it with one `CommitRun` transaction. |
| Incremental / refresh | Rewrites changed files **in place** in the committed run; no swap. |
| Reference | A parser-recorded use of a name (`symbol_references`), with no target until resolved. |
| Resolution | The outcome of a reference: pending, resolved, ambiguous, unresolved or ignored. |
| Edge | A resolved relationship (CALLS, IMPORTS, EXTENDS, ...) with confidence, source and evidence. |
| Confidence | `exact` (compiler only), `high`, `medium`, `low`. |
| Re-resolve selection | The set of unchanged files whose references must be reset and resolved again after a change. |
| Enrichment | A background compiler pass (go/types, SCIP) that upgrades edges to exact. |
| Producer | The binary version stamped on a run. A different producer marks every file dirty. |
| Trust | Skipping the re-hash of a file whose size, mtime and ctime are settled. |
| `reindex.lock` | Advisory file lock that serialises writers across processes. |
| `reindex.pending` | Flag file folding a trigger that arrived while the lock was held. |
| Backlog **(uncommitted)** | `resolve.backlog`: files whose re-resolution was deferred past a per-step cap. |

---

## 2. Storage and data model

### Purpose
A single SQLite file (pure-Go `modernc.org/sqlite`, `internal/store/sqlite.go:15`) holds every indexed fact. It is run-scoped: every content row hangs off `index_runs` and readers only see the run with `committed=1` (`0001_schema.sql:9-12`, `internal/registry/registry.go:17-20`). The `store` package owns connection policy, migrations and compaction. The `registry` package is the only write layer: run lifecycle, the per-file incremental write path, resolution bookkeeping, rollups, stats caches and the determinism digest (`registry.go:1-27`). `pkg/model` holds the shared vocabulary, which is entity and edge kinds, confidence and provenance (`pkg/model/model.go:1-11`).

### Files and entry points

| file:line | what |
|---|---|
| internal/store/sqlite.go:60 | `Open`: DSN pragmas, pool size, corruption probe, FK verification |
| internal/store/sqlite.go:163-181 | `connectionPragmas` (full vs FastReadOnly) |
| internal/store/sqlite.go:183-218 | `buildDSN`: WAL, auto_vacuum, `mode=ro`, `immutable=1` |
| internal/store/sqlite.go:236-271 | `verifyPragmas`: 32 concurrent samples of `foreign_keys` |
| internal/store/sqlite.go:291 | `VerifyFTS5` (checks compile_options) |
| internal/store/migrate.go:143 | `Migrate`: refuses a newer schema, verifies checksums, one tx per migration |
| internal/store/migrate.go:371 | `CheckVersion` (returns ErrSchemaOutdated or ErrSchemaNewer) |
| internal/store/compact.go:138 | `Compact`: incremental_vacuum in chunks, then WAL checkpoint |
| internal/store/netfs.go:13 | `NetworkFileSystem` warning (WAL is unsafe on NFS/SMB) |
| internal/store/{workspace,hooks,deps}_schema.go:20/18/17 | Separate auxiliary DBs with their own `schema_version` tables. They do not use the migration runner. |
| internal/registry/registry.go:119,236,382,426 | `BeginRun`, `CommitRun`, `AbortRun`, `ReclaimAbandoned` |
| internal/registry/writer.go:78-478 | Batched staging `Writer` (per-file savepoints) |
| internal/registry/replace.go:67, delete.go:27 | `ReplaceFile`, `DeleteFile` (in-place path) |
| internal/registry/inplace.go:50,75,124,143 | `AllowCommittedRun`, `RestatFiles`, `MarkUpdated`, `MarkMutated` |
| internal/registry/registry.go:617,643 | `StampProducer`, `StampGitRevision` |
| internal/registry/references.go:81,111,538,1219 | `AddReference`, `ReplaceFileReferences`, `MarkResolutions`, `MarkCompilerResolutions` |
| internal/registry/reresolve.go:422 | `ResetFileResolutions` |
| internal/registry/prune.go:93 | `ResetHeuristicResolutions` (whole run) |
| internal/registry/compilerproof.go:30-208 | Compiler coverage, `MarkRuledOut`, `MarkInstalledCopy` |
| internal/registry/upgrade.go:160 | `UpgradeEdges` (raises confidence in place, never lowers it) |
| internal/registry/resolve_write.go:89 | `AddResolvedEdges` (INSERT OR IGNORE) |
| internal/registry/filerollup.go:33,53,65 | `RefreshFileRollup`, `MarkFileRollupStale`, `UpdateFileRollup` |
| internal/registry/runstats.go:31 | `RefreshRunStats` |
| internal/registry/parsesummary.go:206 | `RefreshRunHealth` |
| internal/registry/digest.go:47-230 | Registry digest |
| internal/registry/bulkload.go:71-248 | Defer and restore secondary indexes and triggers for a first load |
| internal/registry/analyze.go:30 | FTS optimize, `ANALYZE`, `PRAGMA optimize` |
| internal/registry/read.go:18,49 | `CurrentRun`, `StagingRun` |
| internal/acquire/fs/flock_unix.go:21; internal/cli/locks.go:49 | Cross-process `reindex.lock` (flock, non-blocking) |

### Connection policy (store)
- **Pragmas are set in the DSN**, so every pooled connection gets them (`sqlite.go:143-162`). The comment records an earlier bug: with an Exec-time pragma, 62 of 64 connections ran with FKs off and produced dangling rows. Full mode sets `foreign_keys(1)`, `busy_timeout`, `synchronous(NORMAL)`, `temp_store(MEMORY)`, `cache_size(-64000)`, `mmap_size(256MiB)` and `analysis_limit(400)` (`:171-180`). A writable open adds `auto_vacuum(INCREMENTAL)` before `journal_mode(WAL)` (`:195-202`, `:334`).
- **ReadOnly** adds `mode=ro`. It also adds `immutable=1` when the directory is not writable and no non-empty `-wal` exists (`:203-216`, `:315-327`). To test writability, `readOnlyLocation` creates and deletes a probe file in the index directory (`:319-324`), so a "read-only" open briefly writes to that directory.
- **FastReadOnly** forces ReadOnly and SingleConn (`:61-64`). It sets only busy_timeout, temp_store and an 8 MB cache, with **no `foreign_keys` and no mmap** (`:164-169`). It also skips the `sqlite_master` corruption probe and `verifyPragmas` (`:97-117`).
- **Pool size**: 8 connections, or 1 for SingleConn or in-memory (`:121-131`). Each in-memory DB gets a unique name so tests are isolated (`:133-141`, `:189-191`).
- **Busy timeout**: the default is **10 s** in code (`:220-226`). The `Options` doc comment says 5 s (`:28-31`), which is a stale comment.
- **Corruption handling**: a zero-byte file is reported as `ErrCorrupt` (`:67-75`). A failure of `SELECT count(*) FROM sqlite_master` is mapped to `ErrCorrupt` (`:104-110`). `IsCorrupt` matches codes 11 and 26 and two message texts (`migrate.go:322-339`).
- **Transactions** use `BeginTx(ctx, nil)` everywhere, which gives DEFERRED transactions. There is no `BEGIN IMMEDIATE` or `_txlock` (grep found none). ReplaceFile and DeleteFile therefore write first (bump `mutation_seq`) to take the write lock before they read, which avoids `SQLITE_BUSY_SNAPSHOT` (`replace.go:125-132`, `delete.go:43-47`).

### Migrations and schema versioning
- Migrations are embedded `migrations/NNNN_name.sql` files (`migrate.go:23-24`). Each is SHA-256 checksummed. An edited, already-applied migration is a hard error (`:182-191`).
- `checkNotNewer` runs before anything is written, and an index from a newer build is left untouched (`:144-148`, `:352-365`).
- Each migration and its `schema_migrations` row are written in one transaction (`:201-221`). `schema_migrations(version PK, name, checksum, applied_unix)` is at `:126-132`.
- Read-only commands do not migrate. They call `CheckVersion` and get `ErrSchemaOutdated` (fix: `graphlume migrate`) or `ErrSchemaNewer` (`:260-300`, `:371-387`).
- Current latest version is 7: 0001 base schema, 0002 semantic vectors, 0003 generated_from, 0004 schema_columns, 0005 invariants, 0006 dep summaries, 0007 relabelling Markdown headings.
- Migrations 0006 and 0007 also mutate data. 0006 marks every committed run for a full rollup sum (`0006:102-103`). 0007 relabels `package` to `heading` for Markdown files and invalidates all run_stats (`0007:14-20`).

### Schema

**index_runs** (`0001:43-90`)
- Columns: `status` CHECK in {indexing, ready, degraded, failed}; `committed` CHECK 0/1; `accuracy_mode` CHECK in {fast, auto, exact}; counters (`files_indexed`, `symbols_found`, `edges_found`, `parse_failures`); `registry_digest`; completeness (`files_discovered`, `index_state` CHECK complete/partial, `files_unaccounted`); `producer_version` ('' means unknown); `mutation_seq` (cache invalidation); `recovered_panics`.
- Index: `idx_index_runs_current` UNIQUE ON (committed) WHERE committed=1 (`:932-933`), which allows at most one published run.

**files** (`:92-123`)
- Columns: `index_run_id` FK CASCADE; `path`; `language`; `content_hash`; `size_bytes`; `mod_time_unix`; `parse_status` CHECK in {ok, partial, failed, skipped}; `parse_error`, whose leading token is a ParseReason (`pkg/model/parsestatus.go:34-51`); `detected_by`, which is excluded from the digest.
- Constraint: UNIQUE(index_run_id, path).
- Indexes: `idx_files_lang`.

**symbols** (`:125-175`)
- FKs: run CASCADE, `file_id` CASCADE.
- Columns: `kind` (no CHECK), `name`, `fqn`, start/end line and col, `signature`, `doc`, `exported`, `confidence` CHECK in 4 tiers, `source`.
- `param_count` is offset by one: 0 means unknown (`:143-151`, `model.go:185-216`).
- `return_type`. `flags` bits: 1 private, 2 trait, 4 conditional, 8 ref-impl, 16 singleton (`model.go:468-483`).
- Constraint: UNIQUE(run, fqn, file_id, start_line).
- Indexes: name, fqn, file, (file_id, name) (`:938-944`).

**edges** (`:177-207`)
- FKs: run, `src_id` and `dst_id` to symbols, all CASCADE.
- Columns: `kind` (no CHECK), `confidence` CHECK, `evidence_file/line/col`, `source`, `detail`, `prior_confidence`, `prior_source`.
- `CHECK(confidence <> 'exact' OR source = 'compiler')`.
- UNIQUE(run, src, dst, kind, evidence_file, evidence_line). The key excludes confidence, which is why the upgrade happens in place.
- Indexes: (run, src, kind), (run, dst, kind), (run, confidence), single-column `src_id` and `dst_id` FK indexes (because the composite indexes lead with run), and (run, evidence_file, evidence_line) for accuracy checks and the evidence-owned delete (`:946-957`).

**files_fts** (`:219-224`)
- FTS5 table with path, content and expanded (identifier-split) columns, `porter unicode61` tokenizer. It is not external-content and has **no FK**.
- `files_fts_map(fts_rowid PK, file_id FK CASCADE)` maps FTS rows to files (`:227-230`).

**defs_fts** (`:244-249`)
- Contentless FTS5 with `contentless_delete=1`. The rowid is the symbol id. It has no FK, so its rows are deleted explicitly (`deftext.go:351-371`).

**symbol_references** (`:262-356`)
- FKs: run and file CASCADE; `resolved_symbol_id` to symbols ON DELETE **SET NULL**.
- `resolution` CHECK in {pending, resolved, ambiguous, unresolved, ignored}.
- `resolution_source`: '' (heuristic), 'compiler', 'compiler_other' (ruled out, `compilerproof.go:15`), or 'compiler_installed' (`:24`).
- `prior_resolution` holds the resolver's verdict and is preserved on the first override.
- Other columns: `receiver`, `receiver_kind` (closed vocabulary, `model.go:428-456`), `arg_count` (offset by one), `external`, `value_line/col`, `reassigns`, `flags`.
- Indexes (`:968-993`): run+name, file, run+status, resolved FK, file+line, covering (run, name, resolution, resolved_symbol_id), partial bound_sites WHERE resolution='resolved', partial run+receiver WHERE receiver<>''.

**file_imports** (`:362-370`)
- FKs: run and file CASCADE. UNIQUE(file_id, path, alias). Indexes on run and (run, path).

**table_accesses / config_usages / client_calls** (`:380-508`)
- Staged second-pass facts. `src_symbol_id` is FK CASCADE and `bound_symbol_id` is FK SET NULL.
- `binding` CHECK in {pending, bound, unbound}. `access` deliberately has no CHECK (`:390-393`).
- config_usages has **no value column by design** (`:425-429`).
- Each table has run+key, file, binding, and both FK indexes (`:998-1015`).

**infra_units / ports / keys / env_from / limits / problems** (`:560-722`)
- Deployment facts. The header says these tables must never get a value column (`:519-540`).
- infra_units: UNIQUE(run, file, name, start_line); `symbol_id` SET NULL; partial index on build_context (`:1017-1023`).
- infra_problems stores a reason label only, with no detail column (`:717-720`).

**run_stats / run_language_stats** (`:745-771`)
- A cache with a `valid` flag. `unreferenced` = -1 means not computed. run_language_stats is WITHOUT ROWID with PK(run, language).

**deferred_schema** (`:792-797`)
- Columns: name PK, kind CHECK index/trigger, sql. These are bulk-load bookkeeping rows. A first index sets the secondary indexes and the `run_stats_*`/`file_rollup_*`/`graph_change_*` triggers aside (`DeferBulkObjects`). A full index over a published run sets aside the triggers only (`DeferTriggers`). Putting a trigger back marks the published run's figures stale (`run_stats.valid=0`, a `file_id=0` rollup row and a `file_id=0` graph change row), because a writer outside the index lock may have changed that run meanwhile.

**file_edges / file_symbols / file_rollup_dirty** (`:822-853`)
- file_edges is WITHOUT ROWID with PK(run, src_file, dst_file, kind, confidence), `n>0`, and `src_file_id<>dst_file_id`. Both file FKs CASCADE.
- file_rollup_dirty has **no FK** on purpose. `file_id=0` is a sentinel meaning "re-sum the whole run".

**graph_change_log** (migration 0041)
- WITHOUT ROWID, PK(run, seq, file_id), run FK CASCADE, no file FK. The `graph_change_*` triggers record, under the committed run's current `mutation_seq`, a file at an end of every edge written, deleted or re-pointed, and the file of every symbol deleted or moved. A long-lived reader's CSR snapshot (`internal/snapshot`, `graph.patchCSR`) built at sequence s is patched with the files of rows at seq >= s instead of reading every edge again. `file_id=0` means "load the run whole". `MarkMutated` prunes rows older than `registry.ChangeLogKeep` sequences.

**compiler_coverage** (`:871-876`)
- PK(run, file_id), CASCADE. A re-indexed file gets a new id and therefore loses its coverage row.

**coverage_imports / coverage_files / symbol_coverage** (`:892-925`)
- Test-coverage profile data. coverage_files is keyed by path, not id (`:902-906`).

**symbol_embeddings / semantic_meta** (`0002:25-40`)
- Vector keyed by symbol_id, FK CASCADE, `text_hash` CHECK length 32. semantic_meta is a global key-value table.

**generated_from** (`0003:29-40`)
- PK(file_id, ordinal), CASCADE. `marker_line>0`.

**schema_columns** (`0004:33-51`)
- `origin`, `operation` and `confidence` have CHECKs. Confidence must be high, medium or low; exact is not allowed.

**invariants** (`0005:10-40`)
- **Not run-scoped**: there is no FK, so rows survive re-indexing.
- CHECK `status<>'approved' OR approved_by` is non-empty. Title is at most 120 characters and body at most 500.
- Partial indexes WHERE status='approved'.

**dep_file_dirs / dep_dir_edges / dep_symbol_fanout / dep_file_out** (`0006:34-97`)
- dep_file_dirs has no FK to files, on purpose (`:29-33`).
- dep_symbol_fanout has a monotonic CHECK.
- dep_file_out stores a packed BLOB per file.

**Triggers** (`0001:1050-1103`)
- `run_stats_*` clears `valid` on INSERT and DELETE of files, symbols, refs and edges. It also fires on UPDATE of `files.language` and of refs `resolution` / `resolution_source`.
- There is no UPDATE trigger on `edges` or `symbols`. This does not matter for the stored figures, because the edge count query does not depend on confidence (`answers.go:483-490`).
- `file_rollup_*` records touched files only for **committed** runs, and only when the `file_id=0` sentinel is absent.

### Data model (pkg/model)
- **Confidence**: exact=4 (compiler only), high=3, medium=2, low=1 (`model.go:20-63`). SQL mirrors of the ranking live at `upgrade.go:46-51` and are tested against the Go ranking.
- **SourceType**: compiler, source_code, git, config, runtime, external, inferred (`:66-76`).
- **EntityKind**: 22 kinds including `heading` (`:81-107`). **EdgeKind**: 20 kinds (`:112-138`). Neither is CHECK-constrained in SQL.
- `Edge.Validate` checks non-zero endpoints, non-empty kind, a valid confidence, and exact implies compiler (`:312-327`). It does **not** check that kind is a known value or that `Evidence.Source` is non-empty. `Writer.AddEdge` adds the non-empty source check (`writer.go:168-171`). ReplaceFile, AddResolvedEdges and UpgradeEdges do not.
- `DependencyKinds` are CALLS, EXTENDS, IMPLEMENTS, IMPORTS, INSTANTIATES and REFERENCES (`:511`).
- **FQN rules**:
  - Default is `path + ":" + name` (`model.go:420`).
  - A SCIP symbol uses the SCIP symbol string, so exact and heuristic facts meet on one node (`:224-227`).
  - Columns are `table:<table>.<column>` (`0004:3-4`).
  - The synthetic file-caller symbol has kind `file` (`filecaller.go:34`) and is excluded from definition counts.
  - Invariant keys are `path::Symbol` (`0005:3-5`).

### Write paths

**Full index / run publish**
1. Run `ReclaimAbandoned`: delete every `committed=0` run in one transaction, then `RestoreDeferred` (`registry.go:426-466`, called at `cli/index.go:369`).
2. If no committed run exists, `DeferBulkObjects` drops 8 secondary indexes and the `run_stats_*` / `file_rollup_*` triggers. Each drop and its CREATE text are recorded in one transaction (`bulkload.go:33-49,85-157`; `cli/index.go:430-438`).
3. `BeginRun` inserts a row with status `indexing` and committed=0 (`registry.go:119-151`).
4. The `Writer` writes in transactions of at most 1000 rows (`registry.go:99`, `writer.go:302-321`).
   - Each file is wrapped in `SAVEPOINT graphlume_file`. RollbackFile discards only that file and clears the latched error (`writer.go:353-415`).
   - Edges use `ON CONFLICT DO NOTHING`, and a duplicate returns id 0 (`writer.go:182-189,447-451`).
   - The FTS row and its map row go into the same transaction (`writer.go:232-238`).
5. `RestoreDeferred` runs (`cli/index.go:552`). Then vectors are embedded (`:558`).
6. `CommitRun` runs as **one transaction** (`registry.go:236-374`):
   - read the run; it must be uncommitted and have status `indexing`;
   - `validateRun`: no exact edge without a compiler source, no edge that crosses runs, no symbol whose file is in another run (`:539-586`);
   - `countRun`; compute the `digest`; `rebuildFileRollup`;
   - un-commit the previous run, then publish the new one with status ready or degraded plus completeness;
   - `deleteRunRows(prev)`: explicit `files_fts` and `defs_fts` deletes, then `DELETE index_runs`, which cascades to everything else (`:477-493`).
7. After the commit: `Analyze` (FTS optimize, ANALYZE, PRAGMA optimize; errors ignored, `:371`), then compaction (`cli/index.go:571`).

**ReplaceFile** (`replace.go:67-260`), one transaction:
1. Validate symbols, placeholders and edges before opening the transaction.
2. Bump `mutation_seq` (this takes the write lock).
3. Check `committed`. A committed run is refused unless `AllowCommittedRun` was passed.
4. Read semantic meta and the file's prior vectors, to reuse them by fqn and text.
5. `deleteFileRows` (`:267-323`):
   - delete `files_fts` rows via the map;
   - delete `defs_fts` rows for the file's symbols;
   - delete edges with `evidence_file = path` (edges owned by this file whose endpoints are elsewhere);
   - **reset references bound into the file's symbols** to pending, clearing resolution_source and prior_resolution. This must happen before the cascade: SET NULL alone would leave `resolved` pointing at nothing (`:287-317`);
   - delete the `files` row, which cascades to symbols, incident edges in both directions, refs, imports, accesses, config uses, client calls, infra rows, rollup rows, compiler_coverage, symbol_coverage, embeddings, generated_from, schema_columns and dep_file_out.
6. Insert the file and symbols, remap negative placeholder ids to real ids, and insert edges.
7. If text was supplied, insert the FTS row, map row and defs_fts rows.
8. Write vectors and the semantic-meta delta.
9. Commit.

References, imports, analysis, generated_from and schema_columns are **not** written here. The incremental pipeline writes them afterwards in **separate transactions**: `writeIncrementalAnalysis`, `AddGeneratedFrom`, `AddSchemaColumns`, then `writeIncrementalReferences` → `ReplaceFileReferences` (`pipeline/incremental.go:444-466`; `references.go:111-148`).

**DeleteFile** (`delete.go:27-87`), one transaction: bump mutation_seq, apply the committed guard, then `deleteFileRows` and `noteVectorChange`.

**In-place incremental pass** (`pipeline/incremental.go:300-805`):
1. Deferred calls are registered first: `MarkMutated` (`:308`) and `UpdateFileRollup` (`:325`). Both run even if the pass fails.
2. Per file: DeleteFile or ReplaceFile with `AllowCommittedRun`. Content is redacted with `security.RedactFile` before `WithContent` (`:436-446`).
3. `RestatFiles` updates size and mtime for files that were touched but unchanged, and bumps mutation_seq (`inplace.go:75-103`).
4. Re-resolve. Then `BindTableAccesses` / `BindConfigUsages` if a relevant file was touched (`incremental.go:545-553`).
5. `RefreshRunHealth` recomputes status and parse_failures only (`parsesummary.go:206-224`). Then `RefreshRunStats`.
6. `StampProducer` and `MarkUpdated`, but only when the pass completed (`incremental.go:797-802`; `inplace.go:124-135`).

**Reset resolutions** (`reresolve.go:422-494`), one transaction:
1. In chunks of 500, delete resolver edges (CALLS, INSTANTIATES, EXTENDS, IMPLEMENTS, REFERENCES; `:27`) where the source is not the compiler and a reset-eligible resolved reference matches on file, line and dst.
2. Set refs back to pending, clearing source, prior and external, WHERE `resolution<>'pending' AND resolution_source<>'compiler'`.
3. `ResetHeuristicResolutions` does the same for the whole run (`prune.go:93-121`).

**Resolution writes**
- `MarkResolutions`: one transaction. Ids are sorted, and updates run as `UPDATE … FROM (VALUES …)` in chunks of 512 (`references.go:519-625`). It does not touch `resolution_source` or `prior_resolution`.
- `MarkCompilerResolutions`: one transaction using temp tables. It sets `prior_resolution` only if it is empty, and sets `resolution_source='compiler'` (`:1273-1413`).
- `MarkRuledOut` and `MarkInstalledCopy` run **one autocommit statement per chunk of 500, with no enclosing transaction** (`compilerproof.go:134-208`).
- `UpgradeEdges`: one transaction. INSERT OR IGNORE from a temp batch, then per-round UPDATEs that apply only when the incoming rank is strictly higher. `prior_confidence` / `prior_source` are captured on the first upgrade only (`upgrade.go:99-112,160-250`).

### Read paths that matter
- `CurrentRun` (`WHERE committed=1`) is the only sanctioned way to discover which run to read (`read.go:13-20`).
- `StagingRun` reports in-progress runs without exposing their rows (`read.go:49-61`). `MutationSeq` is used for cache invalidation (`:26-37`).
- `ResolutionStats` reads `run_stats` / `run_language_stats` while `valid=1`, otherwise it runs the live GROUP BY (`references.go:700-748`; `runstats.go:72-134`).
- Dependency summaries are trusted only when no `file_rollup_dirty` row exists for the run (`0006:16-21`).
- `CompilerCoverage` reports per-language checked files. Go is measured by edge detail, not by `compiler_coverage` (`compilerproof.go:228-286`).
- FTS search uses `files_fts` and `defs_fts` (`read.go:547`, `deftext.go:220`).

### Invariants the code enforces
1. **Exact requires a compiler source**:
   - edges: SQL CHECK (`0001:205`); Go `Edge.Validate` (`model.go:322`); commit gate (`registry.go:544-551`);
   - symbols: Go only (`writer.go:499-502`);
   - schema_columns: CHECK excludes exact (`0004:45`).
2. **At most one committed run**: partial unique index (`0001:932`). CommitRun un-commits the old run before committing the new one (`registry.go:305-310`).
3. **Committed runs are immutable unless the caller opts in**: NewWriter (`writer.go:87-89`), ReplaceFile (`replace.go:142-153`), DeleteFile (`delete.go:62-65`), AbortRun (`registry.go:397-399`).
4. **No cross-run edges or symbols at publish** (`registry.go:558-584`).
5. **FKs on for every pooled connection**, verified at open (`sqlite.go:236-271`). This is not verified in FastReadOnly mode.
6. **FTS rows never orphaned**: explicit deletes before the cascades (`registry.go:477-488`; `replace.go:272-282`; `deftext.go:351-371`).
7. **Bound references never point at nothing** after a file replace or delete (`replace.go:308-317`).
8. **Run_stats never served stale**: the triggers clear `valid`, and `valid=1` is written last in the same transaction (`runstats.go:57-65`).
9. **Upgrades never lower confidence, and prior provenance is written once** (`upgrade.go:101-112`).
10. **Migrations are immutable**, a newer schema is refused, and the ordering is checksummed (`migrate.go:143-199`).
11. **Digest is deterministic**:
    - The input is versioned and length-prefixed. Content columns are fully ordered. Ids and timestamps are excluded (`digest.go:14-246`).
    - It covers only `files`, `symbols` and `edges`, and only some columns. It excludes `param_count`, `return_type`, `flags`, edge `prior_*`, `detected_by`, references and all side tables.

### Concurrency and transactions
- **One transaction each**: each migration; CommitRun (everything, including deleting the old run's rows); AbortRun; ReclaimAbandoned (all runs together); each Writer batch (≤1000 rows, per-file savepoints); ReplaceFile; DeleteFile; ReplaceFileReferences; RestatFiles; MarkResolutions; MarkCompilerResolutions; UpgradeEdges; AddResolvedEdges; ResetFileResolutions; ResetHeuristicResolutions; RefreshRunStats (the write half only); RefreshFileRollup; UpdateFileRollup; DeferBulkObjects; each RestoreDeferred object; ClearCompilerProof; RecordCompilerCoverage.
- **Not one transaction**:
  - an incremental pass as a whole (by design, `inplace.go:31-40`);
  - a single file's in-place update: ReplaceFile, then analysis, generated_from, schema_columns and references, each in its own transaction (`incremental.go:444-466`). Readers can see a file's new symbols before its references and analysis rows exist;
  - `RefreshRunStats`: figures are computed before `BeginTx` (`runstats.go:32-38`);
  - `MarkRuledOut` / `MarkInstalledCopy`: per-chunk autocommit;
  - `StampProducer`, `StampGitRevision`, `MarkUpdated`, `MarkMutated` (errors ignored, `inplace.go:143-145`), `AddRecoveredPanics`, `RefreshRunHealth`;
  - `Analyze` and FTS optimize (after commit);
  - each 2048-page `incremental_vacuum` chunk (`compact.go:35-38,157-172`).
- **Single writer**: the documented rule is one Writer per DB (`registry.go:22-26`). Across processes this is enforced by the advisory `reindex.lock` flock (`cli/locks.go:49`; `flock_unix.go:21-36`). Enrichment holds a **separate** lock (`cli/enrich.go:163`). ReclaimAbandoned and RestoreDeferred assume no other writer is active (`registry.go:422-425`; `bulkload.go:199-202`).
- **Checkpoint**: TRUNCATE is tried with `busy_timeout=0` on a dedicated connection; if a reader blocks it, it falls back to PASSIVE (`compact.go:191-216`).

### Performance characteristics and known costs (as stated in code and comments)
- Writer batch size of 1000 keeps commit overhead under 1% and each transaction in the low milliseconds (`registry.go:92-99`).
- In-place updates exist because copy-on-write costs about 35k rows/s × repository size per pass (`inplace.go:14-21`).
- Bulk-load deferral roughly halves the cost of the sink stage on large trees (`bulkload.go:14-21`). The FK-supporting indexes are deliberately kept (`:29-32`).
- MarkResolutions sorting plus VALUES batching took the pass from 111 s of 180 s to about 5k statements on a 25k-file tree (`references.go:523-534`).
- UpgradeEdges batching removed a statement journal that was a quarter of resolve's CPU (`upgrade.go:139-143`).
- Planner statistics are mandatory: without them confidence filters ran about 400× slower (`analyze.go:10-29`). `INDEXED BY` / `NOT INDEXED` hints remain in places (`runstats.go:146-149`), and CROSS JOIN pins plans (`filerollup.go:166-171`).
- File rollups fall back to a full re-sum when more than 1/4 of files were touched (`filerollup.go:19-23`).
- Compaction thresholds: ≥64 MiB free **and** ≥20% of the file free, with a 3 s budget per call (`compact.go:27-44`). It is a no-op for DBs not created with INCREMENTAL auto_vacuum (`:131-133`, `sqlite.go:329-334`).
- CommitRun's single transaction includes the digest (full sorted scans of files, symbols and edges with joins), the full rollup rebuild, and the cascade delete of the previous run. On large repositories this is one long write-lock hold. No measurement is in the code (unverified).
- `files_fts` 'optimize' runs after every commit (`analyze.go:32`). Its cost on large indexes is not documented (unverified).

### Tests that pin behaviour
- **store**: `pragma_test.go` (FKs on every connection, cascade under concurrency, FastReadOnly); `migrate_test.go` (ordering and checksums, idempotence, edited-migration detection, interrupted migration, exact-requires-compiler, FK cascade, upgrade, refusing a newer schema); `migrate_latest_test.go`; `compact_test.go`; `isolation_test.go`; per-migration `*_schema_test.go`; `netfs_test.go`.
- **registry**:
  - `registry_test.go`: atomic swap, second committed run rejected, abort, crash invisible and reclaimable, provenance rejection, SQL CHECK, cross-run edge rejection, stale-edge removal on replace, concurrent readers during a write, mutation_seq;
  - `inplace_test.go`, `staging_test.go`, `writer_duplicate_test.go`, `digest_test.go`;
  - `upgrade_test.go`, `upgrade_parity_test.go`, `upgrade_reference_test.go`, `confidence_rank_test.go`;
  - `runstats_test.go`, `rollupsum_test.go`, `bulkload_test.go`;
  - `compilerresolution_test.go`, `compilerresolution_scope_test.go`, `compilerresolution_override_test.go`;
  - `prune_test.go`, `resolution_order_test.go`, `references_test.go`, `producer_test.go`, `stamp_git_test.go`, `completeness_test.go`, `parsesummary_test.go`, `deftext_edge_test.go`, `filesnotext_test.go`.

### Open questions / risks a reviewer should check
1. **Per-file atomicity is narrower than `inplace.go:26-29` claims.** On the incremental path, references and analysis rows land in later transactions (`incremental.go:444-466`). A crash between them leaves a file with symbols but no references until the next pass. Is that pass guaranteed to re-read the file? Unverified.
2. **Run summary columns go stale after in-place writes.** `registry_digest`, `files_indexed`, `symbols_found` and `edges_found` are only written by CommitRun (`registry.go:343-350`; nothing else writes them). After any incremental pass they describe the last full index. Check which UIs read them rather than `Counts()`.
3. **Staged bindings left pointing at nothing.** `deleteFileRows` resets references bound into a deleted file, but not `table_accesses`, `config_usages` or `client_calls`. Those rows keep `binding='bound'` with `bound_symbol_id` NULL until a re-bind runs. The re-bind is conditional on `tableTouched` / `configTouched` (`incremental.go:545-553`), and **no re-bind of client calls appears in that block**. Unverified whether client calls are re-bound elsewhere.
4. **Weaker checks on in-place edge paths.** `ReplaceFile` uses ON CONFLICT DO NOTHING and does not require a non-empty `Evidence.Source` (`replace.go:99-106` vs `writer.go:168`). The SQL column is `NOT NULL` but accepts ''.
5. **No SQL CHECK on `edges.kind` / `symbols.kind`.** `Edge.Validate` does not check the vocabulary (`model.go:312-327`).
6. **Deferred transactions plus read-first writers.** CommitRun, MarkResolutions and RefreshRunStats read before they write, so they can hit `SQLITE_BUSY_SNAPSHOT` if another connection writes in between. Safety relies on the flock. Enrichment's separate lock and the MCP server/watch should be checked to confirm they never write concurrently.
7. **`RefreshRunStats` computes outside its transaction** (`runstats.go:32-38`). A concurrent write in that window would be overwritten by a `valid=1` row with older figures.
8. **CommitRun does not check `deferred_schema` is empty.** Publishing with missing indexes or triggers relies on the caller (`cli/index.go:548-555`).
9. **FastReadOnly runs with `foreign_keys` off and no corruption probe** (`sqlite.go:164-169`, `:97`). This is fine for reads, but should be confirmed it is never used for writes; `mode=ro` should enforce that (`:204`).
10. **ReadOnly open writes a probe file** in the index directory (`sqlite.go:319-324`).
11. **Busy timeout default** is documented as 5 s but is 10 s in code (`sqlite.go:28-31` vs `:223`).
12. **ResetFileResolutions resets `compiler_other` / `compiler_installed` rows** (they are `<>'compiler'`) and drops those stamps until the next proof import (`reresolve.go:442-446`). Check that this is intended.
13. **`ClearCompilerProof` blanks `resolution_source` but leaves `resolution`** (`compilerproof.go:40-44`). Rows that MarkRuledOut moved from resolved to unresolved stay unresolved with their prior value preserved. Check that a later resolve re-binds them; they are not pending.
14. **No cross-process lock around `Migrate`.** Concurrent migrators would most likely fail with a constraint or "already exists" error rather than corrupt anything, but this is unverified.
15. **The digest covers only files, symbols and edges** and omits several resolver-relevant columns (`param_count`, `return_type`, `flags`). Determinism of references and side tables is not gated by it.
16. **CommitRun ignores `Analyze` errors** (`registry.go:371`). `MarkMutated` ignores its errors by design (`inplace.go:144`).

---

## 3. Acquisition, parsing and analysis

### Purpose
This layer turns a directory tree into a set of per-file facts. The walker decides which files exist, which are skipped and why, and fingerprints each one with sha256 (`internal/acquire/fs/walk.go:1-16`). `langdetect` picks a grammar for each file (`internal/langdetect/detect.go:1-37`). `parse` returns symbols plus *unresolved* references and imports; it never touches the DB, the filesystem or the network, and it never resolves anything (`internal/parse/parse.go:3-14`). `analyze` adds API, DB, config, event, dependency, doc and generated-header facts and attributes them to symbols by line containment (`internal/analyze/analyze.go:1-25`). `security` redacts text before it reaches the FTS index (`internal/pipeline/sink.go:322-333`). The design rules stated in the code are that the repository is untrusted (`walk.go:6-10`) and that output must be byte-for-byte reproducible (`walk.go:12-16`).

### Files and entry points
| file:line | what |
|---|---|
| `internal/acquire/fs/walk.go:166` | `NewWalker(root, cfg, opts...)`: resolves root symlinks, compiles include/exclude/overrides |
| `walk.go:310`, `:359`, `:327` | `Walk`, `WalkTrusting` (sorted slice), `WalkStreamTrusting` (unsorted callback) |
| `walk.go:265` | `Walker.Detect`: the same detection for the incremental path |
| `internal/acquire/fs/trust.go:78,96` | `Trust` and `unchanged`: skip re-hashing when size and mtime are unchanged |
| `internal/acquire/fs/ignore.go:353,371` | `.gitignore` / `.graphlumeignore` parsing and per-directory layering |
| `internal/acquire/fs/hidden.go:68-118,173` | rules for dotfiles and dot-directories |
| `internal/acquire/fs/flock.go:6`, `flock_unix.go:21`, `flock_windows.go:27` | `ErrLocked`, `TryLock` / `Unlock` |
| `internal/acquire/git/git.go:199`, `history.go:110,126,153`, `changes.go:55`, `head.go:32` | go-git `Open`, commit walks, `ChangedSince`, file-based `ResolveHeadSHA` |
| `internal/acquire/git/gitcli.go:136-200` | hardened fallback to the `git` binary |
| `internal/acquire/monorepo/monorepo.go:131` | `Resolve(repo, roots)`: sparse-scope members |
| `internal/acquire/workspace/detect.go:45` | `DetectWorkspace`: explicit, polyrepo or monorepo topology |
| `internal/langdetect/detect.go:176,260` | `New(overrides)`, `Detect(rel, head, neighbours)` |
| `internal/parse/parse.go:148,226,238` | `Result`, `Parser`, `Registry` |
| `internal/parse/generic.go:254,266,520` | `NewRegistry`, `ForLanguage`, `genericParser.Parse` |
| `internal/parse/langreg.go:76` | `definitionQueryText`: inferred query + supplement + hand-written query |
| `internal/parse/tiers.go:82` | `TierFor` |
| `internal/analyze/analyze.go:177,575,583` | `File`, `Wants`, `AttributeCalls` |
| `internal/security/redact.go:67,132` | `Redact`, `RedactFile` |
| `internal/search/tokenize.go:26,71` | `SplitIdentifier`, `ExpandIdentifiers` |
| `internal/pipeline/pipeline.go:34,818` | `FileFacts`, `Runner.processFile` (full path) |
| `internal/pipeline/incremental.go:814` | `reindexOne` (incremental path) |

### Per-file facts contract
`FileFacts` (`pipeline.go:34-79`) has these fields:
- `File`: a `model.File` holding path, language, content hash, size, mtime, parse status, parse error and `DetectedBy`.
- `Symbols`, `References`, `Imports`: from `parse.Result`.
- `Analysis`: an `analyze.Result`.
- `Calls []api.Call`: outbound calls. These are staged and bound in a second pass (`:48-56`).
- `Infra infra.File` and `HasInfra`: deployment manifests (`:58-71`).
- `Content`: kept only for search indexing and "not persisted as source" (`:73-76`).
- `searchText`: the redacted, expanded text prepared by `PrepareFile`.

Who fills each part:
- The walker fills `Discovered` (`walk.go:73-106`), which is copied into `File` (`pipeline.go:819-829`).
- `parse.Parser.Parse` fills Symbols, References, Imports, Status and Err (`pipeline.go:911-919`).
- `analyze.File` fills Analysis, `analyze.AttributeCalls(api.ExtractCalls(...))` fills Calls, and `infra.Parse` fills Infra, all on the same bytes (`pipeline.go:927-935`).

`parse.Result` (`parse.go:148-206`) also carries diagnostic counters: ErrorNodes, MissingTokens, FirstErrorLine, ParsedBytes, Qualifiers, MacrosMasked, BranchesBlanked, ConstructsMasked and RecoveredByShape. A `Reference` (`parse.go:68-120`) deliberately has no target. It carries Name, Kind, Receiver, ReceiverKind, ArgCount (`ArityUnknown` by default), Value, Reassigns, Block and Range. `Import` is at `parse.go:125-145`.

Analyze results use placeholder negative IDs (`analyze.go:462`). Their FQNs are namespaced: `table:` (`:122`), `path#SIG` for endpoints (`:136`), and `config:`, `dep:` and `event:` (`:405-414`).

**Two write paths implement this contract.** `processFile` (`pipeline.go:818`) is the full index. `reindexOne` (`incremental.go:814`) is the watch/incremental path. A comment says they once diverged, and that the divergence silently erased analysis rows (`incremental.go:919-933`).

### Walk and change detection
**Steps for each directory** (`walk.go:455-552`):
1. `os.ReadDir`. If a non-root directory cannot be read, it is emitted as `unreadable`. If the root cannot be read, the walk fails (`:461-472`).
2. Ignore files are layered on the parent's rules, and an ignore file is opened only if the listing names it (`ignore.go:371-389`). `.graphlumeignore` is read after `.gitignore`, so its rules win (`ignore.go:32-35`). Each ignore file is capped at 1 MiB (`ignore.go:30`), runs of `**` are collapsed (`ignore.go:110-116`), and the last matching rule decides (`ignore.go:327-334`). Git's rule that a file cannot be re-included under an excluded directory is followed (`ignore.go:336-350`).
3. For each entry, checks run in this order:
   - config exclude. A negated exclude (`!x`) in the config is discarded, so a repository cannot un-exclude `.git` (`walk.go:213-232`, `:509`).
   - the hidden-file rule. Hidden directories are opt-in through the allowlist `sourceDotDirs`. Hidden files are opt-out by scratch extension or name. `.git` and `.graphlume` are never indexed (`hidden.go:20-118`).
   - symlink (`:520`), then directory prune and descend (`:525-531`), then `.gitignore` (`:533`), then the include globs, which apply to files only (`:536`, `:822-834`).
   - regular file goes to `inspect`. Anything else is `irregular` and is never opened, because opening a FIFO would hang (`:545-550`).
4. Concurrency: `descend` takes a worker slot without blocking or recurses inline, which `walk.go:554-559` gives as the reason it cannot deadlock. There are `workers-1` slots, defaulting to `NumCPU` (`:189`, `:367-369`). Results are sorted by path (`:378`). `WalkStream` does not sort (`:317-318`).

**Symlinks** are never followed. A symlink is reported as `symlink`, as `symlink_escapes_root` if `EvalSymlinks` lands outside the resolved root, or as `unreadable` if it is broken (`walk.go:586-602`).

**inspect** (`walk.go:635-708`):
- Stat. If size > max, the file is `too_large`, or `binary` if its first 8000 bytes contain a NUL (`:647-665`, `:713-722`).
- Otherwise the trust check runs, then `hashFileHead` streams sha256 in 32 KiB pooled buffers. The binary check is git's rule: a NUL in the first 8000 bytes (`:57`, `:771-779`). The size limit is re-checked while streaming (`:788-791`). The first 8 KiB are copied for detection only when the extension needs content (`:684-688`, `:781-787`).

**Size limit**: one limit governs both walk and parse. It is 2 MiB by default (`config.go:681`), configurable between 1 KiB and 8 MiB through `index.max_file_bytes` (`config.go:689-691`, validated at `:1230`), and it also bounds the parser (`pipeline.go:370`; `generic.go:86-111`).

**Default excludes**: `.git`, `node_modules`, `vendor`, `target`, `build`, `dist`, `coverage`, `.graphlume`, `*.min.js`, `*.lock`, `**/testdata/**` (`config.go:700-704`).

**Skip reasons** are stable schema tokens: `too_large`, `binary`, `symlink`, `symlink_escapes_root`, `irregular`, `unreadable`, `data_dump`, `lfs_pointer`, `control_char_in_path` (`walk.go`). Skipped files are still recorded (`pipeline.go:834-857`).

**Trust rule** (`trust.go:13-46`, `:96-120`). A file is left unread only if all of these hold:
- it was previously recorded with a hash, or skipped as binary;
- its size matches;
- its mtime matches to the second;
- its mtime is at least 2 s before the earlier pass's `VerifiedUnix` (`RacyWindowSeconds=2`, `:63`; FAT's 2 s granularity is the stated reason);
- where the platform provides ctime (Linux, macOS), ctime is also settled (`ctime_*.go`).

The documented gaps are Windows (no ctime, so an mtime-restoring same-size edit is missed) and backward clock steps (`:48-56`). `--rehash` forces a full read (`:58`). A file that is unread keeps its old hash and is detected by name only (`walk.go:668-680`).

**File lock**: `TryLock` uses non-blocking `flock(LOCK_EX|LOCK_NB)` on Unix (`flock_unix.go:21-36`) and a 1-byte `LockFileEx(..FAIL_IMMEDIATELY)` on Windows (`flock_windows.go:27-43`). Contention maps to `ErrLocked`.

**git** (`git.go:1-63`): pure go-git, and "not a repo" is normal (`IsRepo=false`). Walks need a positive limit (`ErrUnboundedWalk`, `:93`). Limits are `MaxHistoryScan=4096` (`:118`), `renameLimit=500` (`:125`) and `MaxRecentCommits=5000` (`history.go:177`). Blame is deliberately absent at 2 s/file (`git.go:54-57`). Shallow boundaries are reported and are not errors (`history.go:69`).

The package doc says the code "must not shell out to a `git` binary" (`git.go:16-20`), but `gitcli.go` does exactly that:
- when go-git declines a repo (e.g. `extensions.worktreeConfig`);
- and for the bulk commit walk whenever a binary is on PATH (`gitcli.go:86-106`).

The binary runs with `core.fsmonitor=false`, `log.showSignature=false`, `--no-ext-diff --no-textconv`, `GIT_TERMINAL_PROMPT=0` and `GIT_OPTIONAL_LOCKS=0` (`gitcli.go:141-148`, `:230`). The commit walks are used by impact co-change (`capability/impact/fromdiff.go:1137-1143`) and `who` (`cli/who.go:440`). `ResolveHeadSHA` reads `HEAD`, loose refs and packed-refs from files and falls back to `git rev-parse` (`head.go:18-31`).

**monorepo** reads go.work/go.mod, pnpm, Maven `<modules>` and Bazel labels as text. It executes nothing, reads through `os.Root`, ignores paths outside the root, and caps each manifest at 1 MiB (`monorepo.go:1-30`, `:54`).

**workspace**: `.graphlume/workspace.yaml` is decoded strictly (`detect.go:58-63`). The checks are then ≥2 child `.git` dirs (polyrepo) and the go.work/pnpm/nx/turbo markers (`:89-120`).

### Language detection
The order is (`detect.go:10-20`, `:260-325`):
1. overrides, last match wins;
2. exact filename or compound suffix;
3. for ambiguous extensions: shebang, then ordered content rules over the first 8 KiB (`HeadBytes`, `:58`), then directory neighbours for `.h`;
4. the library's extension table;
5. shebang for unknown names.

Ambiguous extensions with rules are listed in `rules.go:261-612`: `.txt`, `.m`, `.mm`, `.h`, `.hh`, `.php`, `.fs`, `.pp`, `.v`, `.inc`, `.bb`, `.gs`, `.tl`, `.es`, `.pl`, `.ts`, `.tsx`, `.mat`, `.pro`, `.rd`, `.re`, `.lib`. An ambiguous file that no rule settles is reported as `extension_ambiguous` and is not presented as fact (`:89-95`). `Recognised` names content that has no grammar, e.g. coq (`walk.go:86-88`). Methods are stable schema tokens (`detect.go:60-95`).

Overrides are capped at 256 (`:147`). An override naming an unknown language is a hard error (`:176-202`); `none` disables parsing for the matched files (`:140`). Extra mappings include `.ipynb` to python (`:397-409`) and upper-case `.C`/`.H` to cpp (`:387-390`).

### Parsing
**Runtime**: tree-sitter, with no hand-written per-language parser. The default is the pure-Go `github.com/odvcencio/gotreesitter`, which `BACKENDS.md:9-17` says has 206 embedded grammars. A `-tags cgo_parser` build (the Linux `_cgo` release archives) adds the official C runtime with 4 grammars (go, java, python, typescript) as a fallback: a file of those languages the pure-Go runtime failed on or ran out of budget for is read by it, its definitions at medium, its calls with an opaque receiver and its imports, and the file stays partial (`backend_fallback.go`; `BACKENDS.md:73-82`). `backend.go:1-32` names gotreesitter as the largest single-point dependency risk (first published 2026-02-20, essentially one author).

**Registry**: grammars are loaded lazily per language and cached under an RWMutex (`generic.go:242-299`). `ForFile` uses the name only; callers are expected to use `ForLanguage` with the walker's detected language (`parse.go:240-249`; `pipeline.go:862-865`). Vue and Svelte go to `sfcParser`, which re-parses the `<script>` block as TS/JS (`generic.go:280-283`; `sfc.go:1-14`).

**Query composition** (`langreg.go:13-92`): the gotreesitter-inferred tags query, plus a supplement (`queries.go:1174`), plus an optional hand-written `lang_<x>.go` query (107 `lang_*.go` files), which can replace the inferred one. Inheritance patterns are appended last. If the combined query is rejected, the build retries without them, trading lost extends/implements edges for keeping the symbols (`generic.go:344-375`). If the result has no `@definition` capture, the language gets status `skipped/text_only` and its files are indexed for search only. A comment says that is more than half of grammars (`generic.go:335-342`). Name, import and tag fixers are per-language hooks (`langreg.go:94-192`). Markdown headings (ATX and setext) become `heading` symbols (`lang_markdown.go:9-26`).

**Coverage tiers** are derived from capabilities, not maintained as a table (`tiers.go:1-31`, `:82-104`):
- `parsed`: definitions only;
- `resolved`: plus an import query;
- `typed`: plus receivers and either an arity query or scope analysis (Python's `pyscope.go`).

Per-tier counts: unverified, since computing them requires running code.

**Parse flow** (`generic.go:520-760`):
- Empty file: `skipped/empty`.
- Notebooks are converted to Python.
- Size over the limit: `skipped/too_large`. This is checked before the grammar is considered.
- Lone CRs are normalised to LF.
- Same-length source masks are applied (F#, Groovy and others).
- A grammar init error is returned as a skipped result.
- One probe parse under a short wall-clock budget. For C/C++/ObjC/C#, a single masked retry (unknown macros, `#if` branches) is kept only if the guard in `cmacro.go` judges it better (`:611-660`).
- Trees nested deeper than 10,000 levels are not queried and are recorded as `partial/budget_exceeded` (`:426`, `:589-597`).
- Imports, Python scopes or shapes/receivers, arity, return types, delegations and clause arities are all read before the tree is dropped (`:672-731`).
- When there are syntax errors, a line-shape fallback recovers definitions from ERROR spans at medium confidence, for listed languages only (`fallback.go:14-40`).

**Status vocabulary** (`parse.go:42-61`; `pkg/model/parsestatus.go:28-98`):
- `ok`
- `partial`: `syntax_errors`, `budget_exceeded`, `stopped_early`
- `failed`: `unspecified`
- `skipped`: `text_only`, `grammar_unavailable`, `no_grammar`, `too_large`, `empty`, plus the walker reasons

`describeParse` sets these (`generic.go:1422-1453`). Parse failures are file-local data and never abort the run; only cancellation returns an error (`generic.go:567-584`; `pipeline.go:899-905`).

**Limits**:
- Wall-clock allowance is 4 s + 25 ms/KiB, capped at a 60 s ceiling (`generic.go:48`, `:63-66`). Haskell gets 3 s + 15 ms/KiB (`:78-80`).
- Parsers that read more than 128 KiB are not re-pooled (`:84`, `:464-478`).
- Pools are drained every 128 files (`arena.go:67`), above a heap threshold, or after a large file (`pipeline.go:670`, `:775-795`).
- gotreesitter's process-heap ceiling is turned off by setting `GOT_PARSE_MEMORY_HARD_CEILING_MB=0` in `init()`, because its `ReadMemStats` calls stopped the world (`heapceiling.go:9-31`).
- Parse cancellation uses a fresh flag per parse wired through `context.AfterFunc` (`generic.go:1278-1293`).

**Panic policy**:
- A panic in `ps.Parse` is recovered. The parser is dropped from the pool and the file is marked failed (`generic.go:1301-1305`).
- A panic in the tags query is recovered and the file is marked failed (`:1361-1363`).
- Panics in heuristic extractors (counts `:1585`, imports `:1750`, `shape.go:236`, `pyscope.go:268`, `private.go:94,259`, `returns.go:75`, and the `recoverPanic()` users) increment the process-global `RecoveredPanics` (`parse.go:25-31`).

The first two paths do **not** increment the counter. The full index stores the absolute process counter (`cli/index.go:563`); the incremental path stores a before/after delta (`incremental.go:314-319`).

### Analyzers
All are pure functions over `(path, src)`, run on the bytes already read. Attribution uses `enclosing.at(line)`, the innermost containing symbol (`analyze.go:9-17`, `:186`). Routes and config reads in test paths are dropped (`analyze.go:189-191`, `:197-200`, `:296-298`).

**api** (`api/routes.go:143`, `clients.go:136`):
- Inputs: lines of text, scanned with regexes. Each pattern requires the framework's or library's own spelling (`routes.go:135-142`).
- Route frameworks: Spring, net/http, chi/gin/echo, FastAPI, Flask, Django, Express, Nest, Next.js, C# minimal APIs, Actix, Axum, gRPC (.proto), GraphQL resolvers, WebSocket, MCP (`routes.go:117-125`).
- Outbound clients: fetch, axios, Go net/http, gateway tables, plus Python, Java, .NET, Ruby, PHP, Rust and Node clients, gRPC stubs, GraphQL, WS, MCP (`clients.go:73-76`; `clients_more.go:27-33`).
- Outputs: `Route` becomes an endpoint symbol plus an `Exposure`; an endpoint declared on a second router gets a qualified FQN (`analyze.go:192-241`). Calls keep only their literal prefix, `Dynamic` marks the unresolved part, and a call with an empty path is kept only if it is dynamic (`clients.go:178-198`).
- Whole-run mount and factory joins (`PythonRouters`, `ExpressRouters`, `GoRouters`, `ExpandPyFactory`) are called from `pipeline/routemounts.go`, `gomounts.go` and `routefactories.go`, not per file.
- HEAD and OPTIONS are omitted (`routes.go:127-133`).

**db** is a SQL *recogniser*, not a parser (`db/sql.go:1-33`):
- Access modes: READ, WRITE, READ_WRITE, DDL, UNKNOWN.
- `.sql` files are split on top-level semicolons with quote and comment tracking (`statements.go:58-63`). Prose extensions are skipped (`:34-39`). Files over 4 MiB are not scanned (`statements.go:22`).
- ORM support covers GORM, JPA, SQLAlchemy, Prisma, Django, EF Core, TypeORM, ActiveRecord, Eloquent, Sequelize, Drizzle, Mongoose and Ent (one `orm_<name>.go` each). Convention-derived table names get `Certain=false` (`db/orm.go:27-48`); `orm_prisma.go` also exists. ORM limits are 2 MiB and 400 Ki tokens (`db/lex.go:51,56`).
- `CREATE TABLE` declares the table symbol; other statements produce accesses (`analyze.go:243-272`). Column facts are produced too (`:263-270`). Module-level SQL constants credit the functions that use them (`:274-279`, `:596`).

**config** (`config/config.go:1-30`):
- Declarations come from .env, YAML, JSON, TOML and .properties. Usages come from Go, Java, Python and JS/TS.
- The package comment states "VALUES ARE NEVER READ, NEVER RETURNED, NEVER STORED", and the structs have no Value field. `IsSecretName` is advisory (`:64-76`).
- Limits: 1 MiB, nesting depth 32, 20,000 keys (`:79-92`).

**events** (`events/events.go:1-20`, `:251`):
- Brokers: Kafka, RabbitMQ, SQS/SNS, Pub/Sub, ActiveMQ, Redis, NATS, MQTT, Socket.IO, Celery, BullMQ, Temporal.
- Extensions are gated (`:257-262`). Which broker a generic send goes to is decided per file from substring hints (`:267-300`).
- A top-level publish creates a synthetic file-caller symbol (`analyze.go:357-379`).
- No size cap of its own; it inherits the file limit.

**infra** (`infra/infra.go:1-40`):
- Formats: Dockerfile, compose, Kubernetes, Helm, Terraform. Classification is by path (`:296-360`); generic YAML must prove it is Kubernetes.
- It uses a real YAML parser, but values are never emitted, and command lines go through `security.Redact` (`:20-30`).
- An unreadable manifest is returned as `Problems`, never as "absent" (`:32-39`). This also applies to a manifest the walker skipped (`pipeline.go:849-855`).
- Limits: 4 MiB, 512 docs, 2,000 units, 5,000 keys (`:276-285`).

**deps** (`deps/manifest.go:1-27`): manifests only (go.mod, package.json, pom.xml, requirements*.txt, pyproject.toml, Cargo.toml, build.gradle[.kts]) (`:94-115`). Lock files are read only for versions. No vulnerability or license inference. Limit 2 MiB (`:118`). Produces `dep:` symbols (`analyze.go:315-339`).

**generated** (`generated/generated.go:1-30`): reads the leading comment block, at most 64 lines and 8 KiB (`:42-45`), for Go "Code generated", protoc, OpenAPI, `@generated` and "DO NOT EDIT" markers, plus up to 8 `source:` paths (`:49`).

**doclink** (`doclink/doclink.go:19-58`):
- Applies to `.md`/`.markdown` files that are README or ARCHITECTURE files, or sit under `docs/`, `doc/` or `adr/`.
- Extracts backticked identifiers of 3+ characters, with a small stop list. There are no confidence or size bounds beyond the file limit.

**rpackage**: an R `DESCRIPTION` file produces a package symbol (`analyze.go:341-357`).

The remaining analyzers are **whole-graph**, not per-file, and are not attached to FileFacts:
- `cluster`: label propagation in total key order by default; Leiden is optional (`cluster/cluster.go:12-25`, `:64-101`).
- `metrics`: PageRank ignores edge weights (`centrality.go:44-49`), plus Betweenness, Tarjan SCC/cycles (`cycles.go:20-25`) and coupling.
- `licenses`: reads local caches only, with a 20 s budget and no downloads (`licenses/spdx.go:1-18`; `resolve.go:54-73`); it reads `$HOME` and module caches *outside* the repo. Text classification is SPDX line, then template, then fingerprint (`classify.go:8-31`).

### Redaction and safety
- **Redaction before storage**: `newSearchText` calls `security.RedactFile` on content before FTS and before `ExpandIdentifiers` (`sink.go:322-333`). The incremental path does the same (`incremental.go:436-445`).
- `RedactFile` (`redact.go:132-143`) suppresses a sensitive path wholesale. Those are `.env`, keys, kubeconfig, `.tfvars`, `.tfstate` and files under `secrets/` or `.ssh` (`paths.go:24-60`); `.env.example` and similar are exempt (`:92-97`). Otherwise HCL value literals are masked first (`valuemask.go:30-60`), then detectors run.
- Detectors are stdlib RE2 only, compiled at init (`doc.go:20-29`). They cover PEM keys, connection-string passwords, AWS keys and others (`patterns.go:88+`). Entropy never fires on its own (`redact.go:27-33`). Redaction is idempotent through the `[REDACTED:` prefix (`redact.go:10-18`).
- **Policy file**: `/etc/graphlume/policy.json` or `%ProgramData%`. It must be root/Administrators-owned and not group- or world-writable, is at most 64 KiB, and is refused whole on any failure (`policyfile.go:13-35`; `policyfile_unix.go:17`).
- **Contained reads**: the incremental path uses `ReadFileContained` (`os.OpenRoot`, non-blocking open, regular-file check, LimitReader of cap+1) (`readroot.go:56-103`; `incremental.go:856`).
- **Symbol signatures**: up to 240 bytes of the declaration line are stored for functions, methods, classes, interfaces and type aliases (`signature.go:10-23`; `generic.go:803`). They are **not** passed through `RedactFile`. Whether serving redacts them (`context/assemble.go`, `mcp/framing.go` call `security.Redact`) was not traced: unverified.

### Performance characteristics (as stated in code or comments)
- The trust rule exists because re-hashing on django (7,090 files) cost 1.1–4.5 s (`trust.go:6-9`).
- About 150 B of memory per source byte, so roughly 300 MB for a 2 MiB file. Admission weights files over 512 KiB at 8x against a 32 MiB budget (`pipeline.go:952-974`; `generic.go:93-104`).
- Pooled arenas reached 6.7 GB peak on 2,110 files before draining existed (`arena.go:22-23`), and pooled taggers held 3 GB (`arena.go:38-40`).
- Turning off the heap ceiling took opentelemetry-go from 18 s to 13 s (`heapceiling.go:12-19`).
- The go-git tree diff costs about 8–17 ms per commit pair. On a monorepo with many packfiles, go-git took 46 s for 200 commits; the git binary read 500 in under 2 s (`git.go:33-52`; `gitcli.go:89-95`).
- Language detection costs two map lookups for unambiguous extensions (`detect.go:34-37`).
- Redaction and expansion moved off the writer thread saved 1.5 s of the writer's 17 s on cal.com (`sink.go:335-337`).
- The full path reads each indexed file twice: once to hash in the walker, once in `processFile` (`pipeline.go:896`).

### Tests that pin behaviour
- **Walker**: gitignore semantics, symlink escape and loops, binary and oversized files, an oversized binary reported as binary, determinism, cancellation, forward slashes, non-negatable config excludes, WalkStream matching Walk (`acquire/fs/walk_test.go:77-763`; `edgecases_test.go:13,46`).
- **Trust**: the trust rule and the racy window (`trust_test.go:14,109,218`).
- **Fuzzing**: ignore patterns (`fuzz_test.go:19,113`); redaction, paths and HCL masking (`security/fuzz_test.go:30-202`).
- **File lock**: mutual exclusion (`flock_test.go:9`).
- **Language detection**: ambiguity, neighbours, shebang, overrides, determinism (`langdetect/detect_test.go:26-537`).
- **Parse budgets and cancellation**: no goroutine leak, wall-clock ceiling, cancellation, status verdicts (`parse/budget_test.go:96-536`).
- **Parse conformance**: every hand-written language has a fixture and none is registered twice (`conformance_test.go:130-229`).
- **Backend differential**: `differential_test.go:179-316`.
- **Line-shape fallback**: `fallback_test.go:89-256`.
- **Analyze**: attribution, endpoints, hostile input (`analyze/analyze_test.go:18-262`).
- **Infra**: values are never emitted (`infra/infra_test.go:535`).
- **Redaction**: idempotence, sensitive paths, entropy never firing alone (`security/redact_test.go`).
- FIFO handling is tested only in `pipeline/incremental_test.go`. There is no walker FIFO test, and no test references `RecoveredPanics`.

### Risks and questions for a reviewer
1. **Full-path TOCTOU and unbounded read.** `processFile` reads with plain `os.ReadFile` (`pipeline.go:877`, `:896`), which follows symlinks, has no size cap, and can block on a FIFO swapped in after the walk. `reindexOne` instead uses `ReadFileContained` with a cap. The parser's size limit applies only after the whole file is in memory.
2. **Stale content hash.** The full path stores the walker's `ContentHash` (`pipeline.go:822`) for bytes it re-reads later, so the hash and the parsed content can disagree if the file changed in between. The incremental path re-hashes (`incremental.go:873`).
3. **Inaccurate package docs.** "Never shell out to git" (`git.go:16-20`) contradicts `gitcli.go`. `routes.go:25-29` says GraphQL and gRPC are not covered, while `graphql.go`, `grpc.go` and `SupportedFrameworks` (`:122`) cover them. `cluster.go:12-25` describes only label propagation, but Leiden is also implemented.
4. **Panic accounting is inconsistent.** Panics in the parser and tag query are not counted. The full index stores a process-global absolute count (`cli/index.go:563`), which over-counts in a long-lived process.
5. **Process environment mutated at import time** (`heapceiling.go:27-31`).
6. **Trust-rule gaps** on Windows and with clock skew are documented (`trust.go:48-56`) and need `--rehash` to cover.
7. **Unredacted signatures** are stored for definitions (risk 7 above under Redaction): a secret in a default parameter value would persist. Serve-time redaction is unverified.
8. **workspace.yaml paths are not contained**: `filepath.Join(absRoot, p)` with no `..` check, and an unbounded `os.ReadFile` (`workspace/detect.go:59`, `:77`).
9. **Ignored symlinks are still recorded.** The symlink branch runs before the `.gitignore`/include checks (`walk.go:520` vs `:533-538`), so a gitignored symlink appears in the index as skipped. The second symlink case at `:541` is unreachable.
10. **Single upstream for parsing.** gotreesitter is the only production parser runtime, and the CGO fallback lacks references and imports (`BACKENDS.md:68-80`).
11. **Heuristic analyzers.** All analyzers are line-local regex scans. `events` picks a file's broker from substring hints (`events.go:267-300`), so a mention of e.g. "redis" or "kafka" anywhere in the file can change the result.

---

## 4. Index pipeline: full build, incremental update, re-resolution

All paths are relative to `/Users/satyendra/Documents/AI-TOOLS/graphlume`. Items marked **(uncommitted)** are in the working tree only (`git status`: `incremental.go`, `reresolve.go` modified; `incremental_slices.go`, `incremental_slices_test.go`, `resolvebacklog.go` untracked; `internal/cli/{index,autoindex,root,watch}.go` modified). I did not run any tests, because the task was read-only. Every claim below comes from reading the code. Points I inferred but did not reproduce are labelled **(analysis)**.

### Purpose
`internal/pipeline` turns a working tree into registry rows. It has two writers:
- **Full build.** Discover, parse and write into a new staging run, then publish that run in one swap.
- **Incremental update.** Diff the tree against the committed run, then rewrite the changed files in place. It then re-resolves a computed set of files so the graph matches what a full build plus `resolve` would produce (`reresolve.go:14-82`).

Resolution (`Resolve`), the Go type check (`CheckGoTypes`) and the SCIP compiler indexers (`RunCompilerIndexers`) work on the committed run in place. They are not part of the atomic swap (see "Transaction and atomicity boundaries").

### Files and entry points

| File | Entry points | Role |
|---|---|---|
| `internal/pipeline/pipeline.go` | `NewRunner` :358, `Runner.Run` :400, `processFile` :818, `WorkersFor` :241 | Full-build parse worker pool, in-order writer |
| `internal/pipeline/sink.go` | `RegistrySink.WriteFile` :48, `WriteFiles` :65, `Flush` :456, `RecordCompleteness` :440 | Adapter onto `registry.Writer` (savepoint per file or per batch) |
| `internal/pipeline/incremental.go` | `Diff` :110, `DiffWith` :121, `diffAgainst` :163, `Incremental` :299, `Refresh` :714, `reindexOne` :814, `withEventRereads` :577, `routeMountTouched` :621, `writeIncrementalAnalysis` :952, `writeIncrementalReferences` :1121 | Change detection and the in-place update |
| `internal/pipeline/reresolve.go` | `planReresolve` :109, `reresolveIncremental` :236, `changedNames` :482, `referenceableNames` :514, `layoutTokens` :583, `filesNaming` :631, `filesImporting` :698, `ancestryMembers` :832 | Which files to reset and re-resolve |
| `internal/pipeline/resolve.go` | `Resolve` :107, `ResolveOptions` :13 | Heuristic binding plus run-wide passes |
| `internal/pipeline/gotypes.go` | `CheckGoTypes` :49 | In-process go/types check that writes exact edges |
| `internal/pipeline/compilerindex.go` | `RunCompilerIndexers` :163, `stagePythonConfigs` :658 | SCIP indexers: plan, cache, run, import |
| `internal/pipeline/compilerrestore.go` | `RestoreCompilerProof` :73 | Puts back SCIP-proven edges after a file is replaced |
| `internal/pipeline/incremental_slices.go` **(uncommitted)** | `incrementalInSlices` :24, `startParseAhead` :98, `ErrBulkChange` :173, `bulkThreshold` :187, `drainResolveBacklog` :211 | Time-sliced updates |
| `internal/pipeline/resolvebacklog.go` **(uncommitted)** | `resolveBacklog.load` :38, `.save` :64 | Durable `resolve.backlog` file |
| `internal/cli/index.go` | `runIndex` :345, `tryIncremental` :176, `refreshIndex` :~708 | CLI orchestration |

### Full build algorithm (`cli/index.go:345` and `Runner.Run`)
1. `ReclaimAbandoned` removes rows left by runs that died (`cli/index.go:369`).
2. `BeginRun` inserts a run row with `committed=0` and `status='indexing'`. These rows are invisible to readers (`registry/registry.go:119`). A deferred `AbortRun` covers every failure after this point (`cli/index.go:413-421`).
3. On a first index, `DeferBulkObjects` postpones secondary indexes and triggers (`cli/index.go:428-438`).
4. `NewWriter` builds a writer that refuses committed runs (`registry/writer.go:78-92`). The writer is wrapped in a `RegistrySink`.
5. Discovery: `walker.Walk` collects all files, then sorts them by path for determinism (`pipeline.go:404-425`). Streaming mode (`WalkStream`, :677-693) is used when the previous run had more than `StreamingThreshold`=200,000 files (`pipeline.go:340`, `cli/index.go:466`). Streaming dispatches files in walk order.
6. Parse pool. The number of workers is `WorkersFor`: half the CPUs, clamped to 4..8, then capped by memory as `(limit-256MiB)/64MiB` (:241-256).
   - Dispatch is gated by a window of `workers*8` slots (:510, :616-629).
   - Each worker runs `processFile` (:818). Files discovery skipped are recorded as skipped (:834-855). Files with no grammar still get `analyze.File`/`infra.Parse` (:860-885).
   - Before reading, each file takes a memory admission weight (`admissionWeight`: files over 512 KiB count 8× their size, :968).
   - Each file is parsed, analysed, and gets call and infra extraction (:906-935). `PrepareFile` runs in the worker (:644-646).
   - Parser pools are drained every `DrainInterval` files or after a file over 256 KiB, if heap is above 256 MiB (:670-672, :767-785).
7. A single writer goroutine (:514-611) reorders results by dispatch sequence. It writes up to `writeBatchFiles`=32 consecutive files through `BatchSink.WriteFiles`, which uses one savepoint per batch and falls back to per-file on failure (`sink.go:65-104`).
   - Sink writes use `sinkCtx` (the caller's context), not the cancellable inner context. Cancelling the inner context would roll back the transaction (:456-470).
   - The first sink error cancels the run (:558-562).
8. After `wg.Wait`, the queue is closed and the writer is joined, then the final `drainPools` runs (:701-711).
9. `reconcile` computes coverage (:725). `RecordCompleteness` stores it under `WithoutCancel` (:733-737). Cancellation returns nil, and callers must read `Reconciliation.State`. A deadline returns an error (:750-753).
10. Publish (`cli/index.go:539-567`): `sink.Flush`, `writer.Close`, `RestoreDeferred` (rebuilds deferred indexes), semantic embed, then `CommitRun`.
    - `CommitRun` is one transaction (`registry/registry.go:236+`). It validates, counts, computes the digest, rebuilds the file rollup, un-commits the previous run and commits the new one.
11. **Resolve is not part of the full build.** `graphlume resolve` runs later on `CurrentRun`, the already-published run (`cli/resolve.go:~102`, `:155`). The `--full` flag text says this outright (`cli/index.go:~139`). `autoindex` runs resolve after a first build (`cli/autoindex.go:~143-152`).

### Change detection (`Diff`/`DiffWith`/`diffAgainst`)
- `DiffWith` reads the run and sets `verified = run.StartedUnix`. `Rehash` sets it to 0, which trusts nothing (`incremental.go:129-137`).
- **Producer-version rule.** `sameProducer = indexedBy != "" && indexedBy == runningAs` (:171). If they differ, every indexed path's prior hash is set to `""`. Every file present is then `ChangeModified`, and no `fs.Trust` is built (:183-193). The stamp only moves through `StampProducer` at the end of a fully successful `Refresh` (:797).
- **Trust.** When the producer matches, `fs.Trust{Files, VerifiedUnix}` lets `WalkTrusting` skip reading a file under these conditions (`internal/acquire/fs/trust.go:13-25`, `walk.go:359`):
  - size and mtime match the index;
  - mtime and ctime are at least `RacyWindowSeconds` older than the start of the previous pass.
- **Classification** (:215-243):
  - `!existed` gives `ChangeAdded`.
  - A hash mismatch gives `ChangeModified`.
  - Otherwise the file is `ChangeSame`, with `Touched=true` when the file was actually read and its size or mtime differ from the stored values (:227-230).
  - Indexed paths that were not seen give `ChangeDeleted`.
  - The output is sorted by path (:247).
- The verdict is always the content hash, never mtime (:86-99). Note that `changes` lists **every** file in the tree, not only the changed ones (comment at :503-506).

### Incremental algorithm: `Refresh` (:714), then `Incremental` (:299)
`Refresh`:
1. `started := now()`, taken before discovery (:726).
2. `BackfillDefinitionText` fills `defs_fts` from stored text, and only does so when no definition text exists yet. It is one transaction (:731, `registry/deftext.go:267`).
3. `DiffWith` (:736).
4. **(uncommitted)** Bulk check: if `countWork(changes) >= bulkThreshold`, return `ErrBulkChange`. Nothing is written (:740-744).
5. **(uncommitted)** `incrementalInSlices(... Batch, Budget)` (:750). With `batch<=0` or a small change this is exactly `Incremental`.
6. **(uncommitted)** If `Remaining==0`, `drainResolveBacklog` runs (:755-763).
7. If `Remaining>0` **(uncommitted)**: `RefreshRunHealth` and `RefreshRunStats` run only. There is no `StampProducer` and no `MarkUpdated`, so the trust anchor does not move (:764-780).
8. Otherwise: `RefreshRunHealth` and `RefreshRunStats` run when anything was added, modified or deleted (:784-793). Then `StampProducer(RunningAs)` (:797) and `MarkUpdated(started)` (:800). `MarkUpdated` sets `started_unix`/`finished_unix` (`registry/inplace.go:124`).

`Incremental` (:299), in order:
1. Deferred `MarkMutated` bumps `mutation_seq` (:308). Deferred recovered-panic accounting (:314-319). Deferred `UpdateFileRollup` runs even on failure (:324-328, `registry/filerollup.go:65`).
2. `withEventRereads` (:339, :577-614). For every Modified or Deleted file, `EventEdgeFiles` lists the other files whose event edges meet at a topic node that file holds (`registry/eventdeps.go:21`). Those files are turned into `ChangeModified` (forcing a re-read), and the search repeats to a fixpoint. Re-reads are not counted as Added or Modified (:474-480).
3. If `opts.Resolve`:
   - `planReresolve` (:351) snapshots the old state of the changed files: `SnapshotFile`, `EdgeEvidenceTouching`, `HeuristicInheritance`, and `RunFiles` when the layout moves (`reresolve.go:109-160`).
   - `routeMountTouched` (:356, :621-657) checks the old indexed text and the new disk text of each changed `.py`/JS-family file against `routeDeclPy`/`routeDeclJS`. A file that held endpoints counts as well. An unreadable file counts as touched.
4. **(uncommitted)** `startParseAhead` (:362) begins parsing Added and Modified files ahead of the writer (see "Uncommitted slicing work").
5. Per-file loop (:364-482):
   - `ChangeSame`: if `Touched`, the file's new size and mtime are queued for restat.
   - `ChangeDeleted`: `DeleteFile` runs in its own transaction (`registry/delete.go:27-83`). It sets `tableTouched` and `configTouched`.
   - `ChangeAdded`/`ChangeModified`, in this order:
     - `ahead.facts` (or `reindexOne`, :814). This applies the symlink, FIFO and size guards, then `ReadFileContained`, `walker.Detect`, parse, `analyze.File`, `AttributeCalls` and `infra.Parse`.
     - Merge parser symbols, analysis symbols and infra symbols. Then `resolveFQNs` and `collapseDuplicateDeclarations` (:414-427).
     - `ReplaceFile` runs in one transaction. Its first statement writes `mutation_seq` to take the write lock (`registry/replace.go:119-131`). It also redacts search content (:435-446). Inside, references bound into the file's symbols are reset to `pending` before the symbols are deleted (`replace.go:~290-316`).
     - `writeIncrementalAnalysis` (:452, :952): EXPOSES and event edges, `ReplaceFileAnalysis`, `ReplaceFileCalls`, `ReplaceFileInfra` and infra edges.
     - `AddGeneratedFrom` (:456), `AddSchemaColumns` (:460).
     - `writeIncrementalReferences`: `ReplaceFileReferences` inserts references as `pending` plus the imports, in its own transaction (:467, `registry/references.go:111-147`).
     - `plan.noteWritten` (:471).
6. `RestatFiles` writes all touched files in one transaction (:483, `registry/inplace.go:75`).
7. If `Resolve` is on and something was added, modified or deleted (:486):
   - **(uncommitted)** Load the backlog and `owesTypes`, and build a `resolveLimit` (the cap applies only when a backlog directory is set) (:489-494).
   - `reresolveIncremental` (:495).
8. **go/types trigger** (:507-536). `goTouched` is true if a non-Same change is `*.go`, `go.mod` or `go.work`, or if any re-resolved path is `*.go`.
   - **(uncommitted)** If `goTouched || owesTypes`: when the backlog still has files, save it with `!gotypes` set and skip the check. Otherwise run `CheckGoTypes` (only if `Root` is set), then `MountGoRouters`, then clear the backlog.
   - All errors here are ignored (`_ =`).
9. `RestoreCompilerProof(changes)` when `Root` is set (:541-544).
10. `BindTableAccesses` runs if `tableTouched` (:545-549). `BindConfigUsages` runs if `configTouched` (:550-554). The route mount passes already ran inside `Resolve`, controlled by `SkipRouteMounts`.

### Re-resolution selection rules (`reresolveIncremental`, `reresolve.go:236-477`)
The unit of reset is a whole file (`ResetFileResolutions`, `registry/reresolve.go:422`). That function sets every non-compiler reference to `pending` and deletes their resolver edges. `Resolve` then visits **only files that have a pending reference** (`EachFilePageWithRefs`, `registry/references.go:244-253`).

| Rule | Trigger condition | Selects | file:line | Worst-case blow-up |
|---|---|---|---|---|
| Pending | Any reference with `resolution='pending'` anywhere in the run | Its files | :258-262; `registry/reresolve.go:242` | A run that was never resolved (full build without `resolve`) selects every file that has references |
| Backlog **(uncommitted)** | `resolve.backlog` lists the path | Those files | :264-269 | Bounded by the backlog |
| Changed (rule 1) | Path is in `p.after` (Added/Modified, written) | Itself | :270-274 | Size of the change |
| Touching (rule 2) | Evidence file of a non-compiler resolver edge whose src or dst is in an old Modified/Deleted file | Those evidence files | :275-279; `registry/reresolve.go:172` | Every caller of a widely used file |
| Changed names (rule 3) | `referenceableNames(before, after)`: signature multiset difference over `Name, Kind, FQN, Exported, ParamCount, ReturnType` (`registry/reresolve.go:46-52`); config keys excluded (:514-522); if the language changed, all names of both versions (:483-485). Added and deleted files contribute all their names. | `filesNaming`: exact name match (`FilesReferencingNames`), case-folded match for PowerShell (:661-673), and **any receiver whose lower-cased segment equals any segment of a changed name** (:675-691) | :297-302, :353-357 | Segment matching on receivers: a changed name such as `user`/`config`/`get` matches every `this.user.x`, `config.y` and so on, across the whole repository |
| Return types | Any changed names at all, passed as candidate return types | Files with a reference bound to a symbol whose `return_type IN names` | :359-365; `registry/reresolve.go:329` | Generic type names (`Result`, `Response`) |
| Dependencies | A changed name of kind `dependency` | Imports where the path or a parent path equals it (`declares`) | :299-301, :724, :769-784 | All importers of a package |
| Import keys | Added, Deleted, or Modified with `!sameImports` | Files whose import's **last segments** contain the file stem (plus the directory name for `__init__`/`index`/`mod`/`lib`/`main`/`init`/`package`). Followed transitively through Dart files and C/C++ headers (`passThroughExts`) | :303-307, :545-557, :733-763 | Common stems (`index`, `utils`, `types`) hit every import ending in that stem. A header include chain hits whole translation-unit graphs |
| Import segments | Any changed name, token or dependency | Any import whose path or alias segments contain a segment of a changed name or a layout token | :712-727 | Same segment-match problem as receivers |
| Layout tokens | Only when files were added or deleted (`oldPaths` set) | Stems and directory base names present on one side only (:583-627). These feed `filesNaming` (receivers) and `filesImporting` | :325-327 | A new directory named `api` or `models` |
| Project markers / subtrees | An Added or Deleted base name is in `projectMarkers`, `*.csproj` or `*.sln`, and `dir != ""` | Every file under `dir/`, plus **every symbol name defined under it** added to `names` (and from there to filesNaming, returns and imports) | :321-323, :328-341, :199-209 | Adding a nested `package.json` re-resolves the subtree and every file that names anything defined in it, which can be close to the whole repository. A root-level marker is ignored (`dir != ""`) |
| Classes re-resolved whole | Added or Deleted `go.mod`/`go.work` gives `go`; `__init__.py`/`.pyi` gives `python`; changed name `apply` gives `scala` | Every file of that language | :315-320, :342-351, :185 | Adding one `__init__.py` re-resolves every Python file |
| Incremental group (rule 5) | An Added or Deleted file, or a Modified one whose `referenceableNames` is non-empty (a body-only edit never) | Every file in the same group (`infer.Specs.IncrementalGroup`): the Go, Java or Kotlin package directory; for C#, every file declaring one of the namespaces the file declared before or after (`infer.DeclaredNamespaces` over the stored text). The group's last segment is added to the import keys, so the group's importers are chosen too. Other languages group by file and add nothing | `groupSelection` | A large Go or Java package re-resolves whole on a signature change; a C# signature change reads the stored text of every C# file |
| Ancestry (rule 6) | After each round, `movedSupertypes(old, now)` over `HeuristicInheritance(paths)` is non-empty | `ancestryMembers`: the transitive supertypes of the moved supers (up to depth 32), then `NamesInFilesDefining` (every name in the files defining them, plus an FQN-substring scan over **all symbols**), then `filesNaming` | :383-460, :832-867; `registry/reresolve.go:~345-400` | Each round runs a full `Resolve`, including the run-wide passes |
| `maxAncestryRounds`=4 | Selection is still non-empty at round 4 | **Every file not yet resolved** | :86, :389-398 | The whole repository, and **(uncommitted)** this ignores `ResolveCap` |

`Resolve` runs at least once even if nothing is selected, so its run-wide passes see added and deleted files (:232-235, loop condition :388). `SkipGoMounts = !goChanged` and `SkipRouteMounts = !routesTouched` (:375-381, :428).

### Resolution and type-check
- **`Resolve`** (`resolve.go:107`) does the following in order:
  - Reads `RunLayout` and `OwnPackages`, runs `EnsureFileCallers`, and builds a bounded `CandidateCache` (per-name limit `DefaultPerNameLimit`).
  - Pages files that have pending references, 512 at a time with keyset paging (`registry/references.go:236-292`), prefetching candidate names for each page.
  - Calls `ResolveFile` per file and flushes in batches of 2000 edges or 8000 outcomes (:183-201, :453).
  - Drains `ResolveDeferred`, the inherited-dispatch pass that needs the EXTENDS edges, after the main flush (:251-268).
  - Then `PruneFileCallers`, `PruneImpossibleEdges` and `LinkExplicitImplementations`.
  - Then the route mounts (Python/Express unless skipped, Go unless skipped), `BindEndpointHandlers`, `BindClientCalls`, `bindInfra` and `UnifyEventSymbols` (:302-376).
  - The ancestry port uses **heuristic** supertypes only, so incremental and full runs agree (:395-400).
- **`CheckGoTypes`** (`gotypes.go:49`):
  - Lists Go files that are not failed or skipped, then runs `gotypes.Check` over them. This checks the whole module set every time, not just the changed packages.
  - Writes `.graphlume/scip/gotypes.json` and imports call sites through `scipimport.ImportFacts`.
  - Never returns an error; failures go into the outcome. It raises heuristic edges to exact, adds edges and retracts disproven ones (:40-48).
- **`RunCompilerIndexers`** (`compilerindex.go:163`):
  - Skipped in `accuracy fast` (:174).
  - Builds the plan with `indexer.NewPlanWith` and takes `pass.lock` with `TryLock`. A concurrent pass returns a Note (:220-229).
  - `recoverStaged` cleans leftovers. Nested Python projects are folded (:247-256). Go is skipped in favour of go/types (:262-266). Blocked, sourceless and uninstalled steps are skipped.
  - Cache key: `cacheKey(root, step, version, mode, files)`. Mode adds `+no-build-scripts` for Rust without `--allow-repo-build` and `+svelte2tsx@v` (:292-303). A valid or pulled index is reused (:304-319).
  - Staging, each recorded in a ledger before running (:356-371):
    - `stagePythonConfigs` (:658-682) writes a `pyrightconfig.json` with `O_EXCL`, so it never overwrites. It sets an exclude list, plus `extraPaths:["src"]` when `src/` is a directory.
    - Vue mirrors, Svelte shadows (after `convertSvelte`), and ipynb mirrors.
  - Execution: streamed imports (`startIndexStream`), or with `BeforeImport` (background enrichment) the code runs every indexer and then takes the write lock, skipping documents whose files changed (:433-502).
  - Imports run in step order: `Collect(proof)`, `ShareTables` and `ShareMarkScope` (:533-562). Then `proof.Apply`, `WithdrawContradictedCalls` and `PruneFileCallers` (:573-592).

### Compiler proof restore (`compilerrestore.go:73`)
- Runs only for `ChangeModified` files (Added files are ignored, :78-83) and only when a `*.key` sidecar exists.
- A project is chosen when a modified file of its language family lives under its directory (:105-122).
- Takes the same `pass.lock` and skips if it is held (:127-134).
- For each project it checks that the index size still equals the sidecar's recorded size (:148). It then calls `Importer.Restore` with `Fresh(p)`, which is true when the sidecar's recorded hash equals the registry's current hash. The restore writes edges whose source document is fresh and whose target is a definition in a stale document (:30-56, :156-162).
- Runs `WithdrawContradictedCalls` afterwards (:172-178).
- Best effort: errors go into the outcome, and `Incremental` ignores them except for `Restored` (:542-543).

### Transaction and atomicity boundaries
- **Full build:** the staging run is invisible until `CommitRun`, and that swap is one transaction (`registry/registry.go:236+`). Inside staging, the writer uses one savepoint per file or batch (`sink.go:85-133`).
- **A full build publishes an unresolved graph.** Edges come from `resolve`, which writes into the committed run in batched transactions (`resolve.go:183-201`). Readers can therefore see an unresolved or partially resolved graph. The comment at `resolve.go:248-250`, which speaks of a two-phase swap publishing resolved edges, does not match the CLI flow (`cli/index.go:563`, then `cli/resolve.go:155`).
- **Incremental:** the doc comment says it is "atomic per file" (`incremental.go:295-297`). In fact a replaced file takes several separate transactions: `ReplaceFile`, then `AddResolvedEdges`/`ReplaceFileAnalysis`/`ReplaceFileCalls`/`ReplaceFileInfra`, `AddGeneratedFrom`, `AddSchemaColumns`, and `ReplaceFileReferences` (:447-469).
  - **(analysis)** A crash, or a context cancellation (for example `autoIndexPassTimeout`), after `ReplaceFile` commits but before `ReplaceFileReferences` leaves the file with its **new content hash** and no references or analysis rows. The next `Diff` will then classify it `ChangeSame` and never repair it, short of `--full`, `--rehash`-plus-edit, or a producer change. (`--rehash` alone would not help, because the hash matches.)
- Re-resolution: `ResetFileResolutions` is one transaction (`registry/reresolve.go:422-470`). `Resolve` then commits in batches. A crash in between leaves references `pending`, which the pending rule picks up next pass, so this case self-heals.
- `MarkUpdated` and `StampProducer` happen only after a complete pass (:764-803).

### Uncommitted slicing work
- **`incrementalInSlices`** (`incremental_slices.go:24-68`). It splits non-Same changes into steps of `batch` files, in path order. Touched files are appended to the last step only.
  - Each step is a full `Incremental`, including `withEventRereads`, `planReresolve`, re-resolve, `RestoreCompilerProof` and the table/config binds.
  - The `budget` check runs only between steps, and the first step always runs (:51). `Remaining = len(work) - done`.
- **`parseAhead`** (:86-168).
  - `workers` defaults to `min(4, NumCPU)`; the window holds `workers*3` parsed-but-unconsumed files.
  - It is disabled when fewer than 2 files need parsing or `workers==1`.
  - One feeder goroutine starts `reindexOne` per file under a `running` semaphore. The consumer waits on `ready` and releases a window slot.
  - Writes stay serial and in order. `stop()` closes `quit`. Workers already started still finish their parse (the `ctx` they get is the caller's).
- **`ErrBulkChange` / `bulkThreshold`** (:173-206). The threshold is `max(BulkMin, files/BulkShare)`, where `files = len(changes)`, i.e. the whole tree. The CLI uses 300 and 50 (`cli/index.go:~836-837`).
  - **Every** non-`--full` `graphlume index` sets `g.bulkRebuild=true` (`cli/index.go:99`), so the bulk check is live for interactive runs too, not only for autoindex.
  - On `ErrBulkChange` the CLI runs `runIndex` then `resolveAfterRebuild` (`cli/index.go:101-117`). `watch` passes `nil`, so it gets no slicing and no bulk check (`cli/watch.go:332`).
- **Per-step re-resolve cap and backlog.**
  - The cap applies only when `BacklogDir` is set (`incremental.go:492-494`), and only in round 0 (`reresolve.go:400`).
  - Files past the cap are written to `resolve.backlog` (queued plus deferred) **before** any reset (:405-412). After resolving, the backlog is overwritten with `deferred`, and `!gotypes` is set if any deferred path is Go (:464-468).
  - Writes go to a temp file and are then renamed (`resolvebacklog.go:64-95`).
  - The CLI enables it only when both `refreshBatch` and `refreshResolveCap` are positive (`cli/index.go:~727-730`). Autoindex sets batch=100, budget=30s, cap=400, up to 60 slices, a 10-minute per-pass backstop, and a 300 ms lock release between slices (`cli/autoindex.go:24-42`, :~205-219).
- **`drainResolveBacklog`** (`incremental_slices.go:211-270`). It runs only after all changed files are applied. It loops `planReresolve(nil)` then `reresolveIncremental(routes=false)` until the backlog is empty or the budget (measured from `began`, shared with the slices) runs out. The first iteration always runs.
  - It returns early if nothing was resolved while the backlog is non-empty ("do not spin", :248-251).
  - When it finishes, if Go is owed or was touched, it runs `CheckGoTypes` and `MountGoRouters`.
- **Behavioural notes (analysis):**
  - **The cap bounds resets, not resolution.** `Resolve` binds every `pending` reference in the run (`registry/references.go:249-253`). References that `ReplaceFile` reset into a changed file (rule 2, the usual large set for "edit a widely used definition") are therefore all bound in the same step whatever the cap.
    - A file past the cap is resolved partially: only its pending references, without a whole-file reset, which the file comment calls unsafe (`reresolve.go:31-35`). It is then reset and resolved again in a later step.
  - **The "backlog comes first" comment is not what the code does.** The comment at :263 says files left over from an earlier step "come first of all". `ids := sel.sorted()` (:399) orders by file ID, so queued files have no priority and can be deferred again.
  - **Readers see a non-equivalent graph between steps.** Deferred files keep stale edges until a later step.
  - **`maxAncestryRounds` ignores the cap.** At round 4 it selects every unresolved file regardless of the cap.
  - **The backlog file is not tied to a run ID.** Nothing outside `pipeline` deletes it. A `--full` rebuild or `resolve` leaves it behind, and the next update re-resolves those paths and runs the owed type check.
  - **Producer-change livelock risk.** Under slicing (`Remaining>0`), `StampProducer` never runs, so after a binary upgrade every slice's `Diff` again marks *every* file Modified (`incremental.go:187-193`). Each slice restarts from the first paths in sort order.
    - It converges only if the bulk threshold fires (a rebuild) or one slice's budget covers everything. Below 300 changed files with steps slower than 30 s, it can repeat indefinitely.
    - The bulk rebuild under autoindex runs inside the 10-minute `autoIndexPassTimeout` context (`cli/autoindex.go:~127-131`). A rebuild plus resolve on a large repository that exceeds it would abort and retry on every trigger. Not measured.
  - `rebuilt` (`cli/autoindex.go:99`) is stored but never read.

### Invariants and the tests that pin them
- **Incremental equals full (edges as kind, confidence, src FQN@file, dst FQN@file).** Pinned by `TestIncrementalEquivalence` (`reresolve_equivalence_test.go:382`). It also checks that a subsequent `Resolve` moves nothing and that `ReResolved <= files`.
  - Cases (:100-242): 7a add files defining referenced names; 7b remove a Dart barrel export; 7c delete an R DESCRIPTION; 7d change a return type; 7e delete the base class (mix and j1 variants); add a base class that has its own ancestor; change which class an unchanged caller's class extends; rename a Perl package; rename a C header; delete an Objective-C category file; add a class with the same method name; edit a body only; cardinality crossing 1→2 (repo-unique binding); cardinality crossing 8→9 (MaxCandidates); edit the first of two files declaring one Scala object; edit, then delete, the file holding a topic's node; edit a file whose re-read takes another topic's node.
  - **Limits of the harness:** it calls `Incremental` without `Root`, so there is no go/types and no SCIP restore (:348). It compares edges only, not reference outcomes.
- **Repair path:** `TestReResolveRepairsEveryOutcome` (:410).
- **Cost bound:** `TestIncrementalReResolvesOnlyWhatChanged` (:433) expects `ReResolved==2` after a body-only edit.
- **Layout tokens:** `TestLayoutTokensIgnoresExistingAncestorDirs` (:450).
- **Config keys:** `TestConfigurationKeysSelectNoFilesToResolve` (`reresolve_names_test.go:13`).
- **Sliced work (uncommitted tests):**
  - `TestSlicedIncrementalEquivalence` (`incremental_slices_test.go:16`) runs the same case list with Batch=1 and Cap=1 and asserts the backlog file is removed.
  - `TestBudgetStopsBetweenStepsAndKeepsProgress` (:47).
  - `TestLargeChangeIsABulkChange` (:94), `TestBacklogRoundTrip` (:121), `TestBulkThreshold` (:145).
- **Parity:** `TestIncrementalIndexEqualsFreshIndex` and the delete variant (`parity_test.go:126`, :156).
- **Diff, trust and refresh:**
  - `TestADifferentBuildMakesEveryFileDirty` (`incremental_test.go:432`), `TestDiffIgnoresMtimeOnlyChanges` (:404).
  - `TestASameSizeEditInTheSameSecondIsNeverMissed`, `TestATouchedFileIsRestatedNotReparsed`, `TestAFailedRefreshDoesNotMoveTheRun` (`refresh_test.go:59`, :142, :235).
- **Proof preservation:** `TestIncrementalRefreshPreservesExactGoTypesEdges` (`gotypes_test.go:126`); `TestRefreshRestoresSCIPProofToAChangedDefinition` and the related tests (`compilerrestore_test.go:123-186`).
- **Full-build determinism:** `TestDeterministicAcrossRuns` (`pipeline_test.go:179`), `TestStreamingResolutionMatchesPreloadedIndex` (`resolve_equivalence_test.go:212`).
- **Symlink and FIFO safety:** `incremental_test.go:555`, :576, :624.

### Known performance costs and failure modes
- Every update calls `RunFiles`, which reads all files (`reresolve.go:244`).
- Rule 3 reads `DistinctReceivers` and `DistinctImportRows` across the whole run whenever any name, token or import key changed (:675, :708). Adding or deleting a file always produces import keys.
- `NamesInFilesDefining` scans all symbols when ancestry moved (`registry/reresolve.go:~370`).
- Each ancestry round runs a full `Resolve`, including the run-wide mounts, handlers, client calls, infra and event unification (`resolve.go:302-376`), and `EnsureFileCallers`.
- `CheckGoTypes` type-checks every Go file, not the changed packages, whenever any Go file was re-resolved (`gotypes.go:57-70`). The code notes 12.8 s caused by an unrelated trigger before the fix (`incremental.go:503-506`).
- Segment-based matching (receivers, imports, layout tokens) over-selects on common identifiers. Project markers and `__init__.py`/`go.mod` add or delete select an entire subtree or language.
- `RestoreCompilerProof` costs about 0.8-1.1 s fixed per project (`compilerrestore.go:57-68`). It ignores `ChangeAdded`, so proof into a newly added file's definitions is not restored (by design, untested).
- Writes are serial. Before parse-ahead, an update was single-core. The CLI estimates "a few files a second" against hundreds for a rebuild (`cli/index.go:~832-835`). That figure is a comment, not something I measured.
- The non-atomic per-file write and the slicing risks are listed above.

### Questions for a reviewer
1. Should the post-`ReplaceFile` writes (analysis, references, columns) go into the same transaction as `ReplaceFile`? Alternatively, should the content hash be written last, so a partial write is detectable by `Diff`?
2. The cap limits resets but not pending-reference resolution. Is the intended bound on writer-lock time actually achieved for "edit a hot definition"? Should rule 2 files be capped by keeping them out of `pending`, or should `Resolve` accept a file filter?
3. Should the backlog be ordered first (as its comment claims) and keyed by run ID, and be cleared by `--full` and `resolve --re-resolve`?
4. Under slicing, should `StampProducer` be persisted per slice, or the producer rule be evaluated per file? Without that, a version upgrade below the bulk threshold may never converge.
5. Should `maxAncestryRounds` fallback ("resolve everything") respect the cap and go into the backlog?
6. Can segment matching be narrowed by language or scope (for example, receivers only in files whose language resolves receivers by segment)?
7. Full builds publish before resolve. Should resolve run against the staging run before `CommitRun`, as the comment at `resolve.go:248-250` implies, so readers never see an edge-less revision, including after an `ErrBulkChange` rebuild?
8. The equivalence harness excludes go/types, SCIP and reference outcomes. Should it cover `Root` set and compare `symbol_references.resolution` as well?
9. Should autoindex's 10-minute backstop apply to the bulk rebuild path?

---

## 5. Reference resolution and compiler proof

All paths are relative to `/Users/satyendra/Documents/AI-TOOLS/graphlume`. Line numbers come from the current working tree.

### Purpose
This area turns the parser's unresolved references (`registry.FileRefs`) into graph edges. Each edge gets a confidence tier, and each reference gets an outcome: resolved, ambiguous, unresolved (external or not), or ignored. The heuristic resolver (`internal/resolve/infer`) never emits `exact`. `exact` comes only from compiler facts:
- the built-in Go type checker (`internal/resolve/gotypes`);
- SCIP indexes from external indexers, which `internal/indexer` runs.

Both reach the graph through one writer path: `internal/resolve/scip` builds the edges and `internal/resolve/scipimport` lands them. That writer upgrades heuristic rows in place and never downgrades them.

### Files and entry points
| Concern | File:line | Entry |
|---|---|---|
| Heuristic resolver | internal/resolve/infer/resolver.go:247,252,469 | `New`, `NewStreaming`, `Resolver.ResolveFile` |
| Shape-based call rules | internal/resolve/infer/shaped.go:197,255,898,1158,1993 | `resolveCall`, `resolveShaped`, `callBare`, `bareByName`, `memberByName` |
| Language strategy | internal/resolve/infer/language.go:184-440,1554; calltraits.go:76-102,501-557,593 | `LanguageSpec`, `Specs.For`, `CallTraits`, `canBind` |
| Second look past the cap (guided) | internal/resolve/infer/guided.go | `GuidedCandidates`, `claimsRepositoryUniqueness` (:407) |
| Inherited dispatch pass | internal/resolve/infer/inherited.go:274,795 | `ResolveDeferred`, `inheritedConfidence` |
| Candidate cache | internal/registry/candidates.go:38,51,128 | `NewCandidateCache` |
| Pipeline driver | internal/pipeline/resolve.go:150-170 | `pipeline.Resolve` |
| Go type check | internal/resolve/gotypes/loader.go:79; internal/pipeline/gotypes.go:49 | `gotypes.Check`, `pipeline.CheckGoTypes` |
| SCIP ingest and edge constructor | internal/resolve/scip/ingest.go:204; facts.go:80; calls.go:329 | `IngestFile`, `Relation.Edge`, `PromoteCalls` |
| SCIP landing | internal/resolve/scipimport/import.go:355,411,462,609 | `Import`, `ImportFacts`, `Restore`, `run` |
| Upgrade writer | internal/registry/upgrade.go:96-110,160 | `UpgradeEdges` |
| Indexer planning and running | internal/indexer/orchestrate.go:339,453,715; provision.go:201,376,712 | `NewPlanWith`, `planStep`, `Execute`, `Provisioner.Ensure` |
| Compiler pass and cache | internal/pipeline/compilerindex.go:163,860; compilerrestore.go | `RunCompilerIndexers`, `cacheKey`, `RestoreCompilerProof` |
| Background enrichment | internal/enrich/state.go; internal/cli/enrich.go:154; enrich_status.go | `runEnrich`, `enrich.State` |

### Confidence model
- **Tiers** (pkg/model/model.go:15-41):
  - `exact`: proved by a compiler.
  - `high`: an explicit import or an unambiguous receiver.
  - `medium`: several candidates, one preferred.
  - `low`: a weak signal only.
- **Ranking:** `Rank` is 4/3/2/1 (model.go:44-56). SQL repeats the same ranking (upgrade.go:46-51). `TestConfidenceRankMatchesSQL` (internal/registry/upgrade_test.go:23) keeps the two in step.
- **Who may write `exact`:** only edges with `Evidence.Source == compiler`. This is enforced in four places:
  1. `Edge.Validate` (model.go:322).
  2. A SQL CHECK: `CHECK (confidence <> 'exact' OR source = 'compiler')` (internal/store/migrations/0001_schema.sql:205).
  3. `validateRun` counts any bad rows before a run is published (internal/registry/registry.go:~545-550).
  4. `UpgradeEdges` validates every edge before writing (upgrade.go:170-177).
- **Who builds exact edges:** the only constructor is `scip.Relation.Edge` (facts.go:80-93), which hard-sets `ConfidenceExact` and `SourceCompiler`. The heuristic resolver always writes `SourceSourceCode` (resolver.go:616). Its package doc forbids exact (resolver.go:23-24), and `TestNeverClaimsExact` (resolver_test.go:245) checks it.
- **Upgrade history:** when an upgrade overwrites a row, the row's prior `(confidence, source)` is kept in `prior_confidence`/`prior_source`. Only the first upgrade sets them (upgrade.go:96-110; schema 0001:188-201). `detail` is overwritten and has no prior column (upgrade.go:101-103).
- **`--min-confidence`:** this flag (`Options.MinConfidence`) drops heuristic bindings below the threshold; the default is low (resolver.go:253-255).

### Heuristic resolver algorithm
**Per file** (`ResolveFile`, resolver.go:469-991):
1. Pick the language spec once (`Specs.For`, language.go:1554). Unknown languages get the fallback spec plus `callTraitsFor`.
2. Build the file's import set. Re-export expansion runs where `ReExports` is set (:486-488). Reach graphs load for Nim/D, GDScript and HCL (:489-493). Transitive imports apply where `TransitiveImports` is set (:495-497).
3. Fetch candidates for every name the file mentions in one batch (`AppendNames`, :507).
4. Where `FoldNames` is set (PowerShell, CMake, Fortran: language.go:1211,1372,1398), a name with no exact-case candidates borrows those of the other spellings, ordered by path (`foldCandidates`, resolver.go:2367-2403).
5. For each reference, `resolveRef` (:639) runs these steps in order:
   - **a. Renamed import.** A name the file imported under another name is decided by `viaRenamedImport` alone (:657-669).
   - **b. Impossible candidates removed** (the only filter applied before the tiers):
     - cross-language or wrong-kind candidates (`canBind`, calltraits.go:593-607);
     - candidates private to another file (`unreachablePrivate`, resolver.go:2294);
     - `privateElsewhere`.
     The drops are counted in `CrossLanguageDropped` (:692-707).
   - **c.** Macros are removed for non-macro calls (:713-715). Type uses keep only class/interface/alias candidates (:719-721). A supertype reference loses its own enclosing type (:727-736). A qualified supertype goes through `qualifiedSupertype` and may become external or unresolved (:740-754).
   - **d.** An indirect call through a local value is unresolved (:759-762). HCL references go to `resolveHCL` (:767-787).
   - **e.** Python value receivers try `callReturned` first (:798-807).
   - **f. Shaped path** (`ReceiverKind != ""`, `!QualifiedMembers`). This covers every language whose parser records call shape. It runs `resolveCall`, which is `resolveShaped` plus `capVariants`, plus `capConditionalTwins` (:809-826). The resulting verdict maps to bind, external, unresolved or ambiguous.
   - **g. Qualified-members languages** (Python-style static path, static.go): a receiver that names an outside module is external (:832-835); `reachableFrom` applies scoping (:839-843); a type use with no candidates is ignored (:845-853); a reference with no candidates is unresolved (:854-861); a statically known receiver class goes to `pickOwned`, otherwise to `deferStatic` with a name-only fallback (:866-894).
   - **h.** Otherwise `pickCapped` then `pick`. An index with no recorded call shape is capped at `low` and its reason says to re-index (:896-907). A failed reference is parked for the inherited pass and recorded as ambiguous (:908-916).
6. **Guided retry** (:920-988). This runs only when the first pass returned ambiguous, the raw candidate count is above the cap, and the source supports `GuidedCandidates`. The reference is re-run over the definitions in its own file, its directory, its imports and its receiver's type. Stats and outcomes are snapshotted so a failed retry restores the first-pass record exactly. During the retry, a binding whose reason claims repository-wide uniqueness is refused (:552-559; guided.go:407-417).

**`pick` tiers for unshaped references** (resolver.go:1235-1396):
- Qualified-members languages go to `pickQualified` instead.
- **T1:** exactly one same-file candidate gives high.
- **T2:** a receiver that is an import alias (`pickAliased`, :1887-1924) gives high if one candidate, medium (arity-preferred) if several. Otherwise `receiverMatches` gives high for one match, medium for several.
- **T3/T4:** order depends on the language. Where `PackageIsDirectory` (Go/Java/Kotlin), same directory comes first; elsewhere imports come first (:1338-1361). `pickImported` gives high for one match (deepest import suffix wins) and medium for several (:1936-1963). `pickSameDir` gives high where the directory is the package, medium elsewhere, and nothing unless `ProximityIsEvidence` (:1971-2001). A C++ base class found only by adjacency is downgraded to low (:1350-1358).
- **T5:** exactly one candidate in the repository gives low ("unique name in repository"). It is refused if the candidate is not exported or the name is generic (`IsGenericName`, :1366-1391). `TypesAreGlobal` languages get high instead (:1367-1371).
- Anything else is no binding.

**`resolveShaped` dispatch** (shaped.go:255-373): constructor delegation, then macro, GDScript, file-module languages (Nim/D), construction (`callNew`), Elixir, MATLAB, CMake, and modular languages (Erlang/Clojure/Julia). After that it switches on `ReceiverKind`:
- **Bare → `callBare`** (:898-1018). Core syntax is external. Reach = non-member definitions plus visible locals. Then:
  - `importedBare` (JVM single-type import → high; an import from outside the repository's layout → external; :568-604);
  - the innermost local or same-file definition → high, with medium or low for overloads, redefinitions and Ruby edge cases;
  - for `ImplicitSelf` languages, members of the enclosing and outer types (`bindMember`), then `callBareObject`, then the inherited pass with the `bareBeyondType` fallback;
  - otherwise `bareByName`.
- **`bareByName`** (:1158-1283):
  - Rust named-import binding.
  - Import mode `ImportsNameModules` (Python/ECMAScript): `scriptQualifier` (qualifier.go:282) maps the name to an alias or member import. An external module gives external; otherwise `bindInModule` gives high.
  - Import mode `ImportsNameClasses` (JVM/PHP/Groovy): `staticImport` gives high, or low if overloaded.
  - Object-literal members are dropped. An empty reach is external for builtin types, otherwise unresolved. Core functions are unresolved.
  - `PackageIsDirectory`: one in the package gives high; several give medium (arity-preferred).
  - `NoFreeFunctions` (Java/C#) gives ambiguous.
  - Reach above `MaxCandidates` gives ambiguous and counts as a cap drop.
  - Then: class import, `pickImported`, `pickSameDir` (tier capped by `Measured.neighbour`), a single global type gives high, a single exported non-generic non-test-helper candidate gives low, else ambiguous.
- **Self/this → `callSelf`** (:1342-1364): a member of the enclosing type, else the inherited pass with a low `memberByName` fallback.
- **Super → `callSuper`:** inherited pass only; there is no fallback.
- **Stated type → `callTyped`** (:1378-1429): `typeNamed` resolution order is local, class import, same directory, wildcard import, JVM package tail, module import, then repo-unique (weak, :410-534). A qualifier mismatch is unresolved. A type that is not found is external if imported from outside or a builtin, ambiguous if several exist, unresolved otherwise.
- **Name → `callNamed`** (:1476-1528): `ImportsNameDirectories` (Go) uses `goModule`, then `qualifiedBy`. `ImportsNameModules` uses `scriptQualifier`, then `qualifiedBy` or `ownedByImported` or `namespaceBeneath`. Otherwise `callOnTypeOrValue`, which tries package, object, a named type's member, `new`, and the inherited pass. Capitalised names of unknown types are unresolved. Anything else goes to `memberByName` at high.
- **Scope/path → `callScoped`/`callPath`.**
- **Value:** a JS `require` binding is treated as `callNamed`; otherwise `callReturned`, then `memberByName` (limit high).
- **Default:** `memberByName` with limit low.

**`memberByName`** (:1993-2095) handles a receiver of unknown type.
- Members are callable candidates owned by a type (`memberOwner`, static.go:303) or object-literal members.
- None found: `extensionFunction` (Kotlin), else unresolved.
- The candidate the call is written in is excluded and the limit drops to low.
- A receiver named like a type (`namingHint`, length ≥ 3) picks that owner at the `Measured.namedAfterType` tier, capped at medium for Ruby, PHP and Rust hints (:2160-2169).
- A single declaring type gives `Measured.unknownReceiver` capped by the limit (default low per calltraits.go comments), ambiguous if the name is generic or a core member, unresolved if it is a test helper.
- Above the cap counts as a cap drop. Otherwise ambiguous.

**Tier helpers:**
- `bindMember` (shaped.go:772-831) grades a member it found:
  - high by default;
  - low for overloads arity could not settle, cross-kind Ruby methods, and DynamicSelf redefinitions;
  - `Measured.uniqueTypeName` for weakly identified types;
  - medium (low for Ruby) for a member found in another directory.
- `capVariants` (:213-252) lowers bindings under preprocessor conditionals or among same-file twins to low.
- `preferByArity` (resolver.go:1477) only reorders among candidates that are already medium. It never filters and never reaches high (doc :1398-1476; `TestPreferByArityRequiresExactlyOne`).
- Inherited bindings: high if static, medium at depth 1, low deeper (inherited.go:795-803).

**Writing edges:** the source is the enclosing symbol, or the file's synthetic caller (`callerOf`, resolver.go:2311). Supertypes use the header owner, and `impl Trait for Type` uses the implementer. A call bound to a class becomes `INSTANTIATES` (:597-604).

### Ambiguity and cardinality rules
- `MaxCandidates = 8` is the package ceiling (resolver.go:38-54). Specs may lower it but not raise it (`TestSpecsRespectCandidateCap`, language_test.go:138). All specs set it to the ceiling (language.go:678,712,...).
- `pickCapped` (resolver.go:1114-1181): above the cap, it tries to narrow through same-file definitions (bare or self calls only), `resolveMember`, Python conftest, `narrowByReceiver` (gated on `ReceiverDenotesType`), and the same subproject. If none narrows it, the reference counts as `CapDropped` and is ambiguous.
- Ambiguous is a recorded outcome and writes no edge. `CapExceeded`, `CapDropped` and `CapGuided` separate "too common" from "no evidence" (resolver.go:103-130; `TestCapDropsAreCounted`).
- Repo-unique binding: `pick` T5 gives low; `bareByName` gives low; `memberByName` gives the measured tier. All are refused for generic names, and refused during the guided retry.
- External: decided from the qualifier's `presenceExternal` status (qualifier.go:33-35,136-142), `importedFromOutside`, `hasExternalRoot`, builtins, and layout `HasDirEnding`. External outcomes are a subset of `Unresolved` (resolver.go:82-88).
- Recorded design history: filters A18/A19 and the type environment A3 were measured and rejected because shrinking candidate sets converts honest ambiguity into wrong high-confidence edges (resolver.go:341-457; `TestMisInferredReceiverYieldsNoEdge`, receiver_test.go:387).

### Go type check
- **No subprocess:** `gotypes.Check` uses only go/parser, go/build and go/types (loader.go:79-167; doc.go). Defaults are a 5-minute timeout and a 2 GiB heap limit, past which further dependencies become stubs (loader.go:61-74).
- **Packages:** modules come from every go.mod, plus go.work (`loadWorkspace`, :141). Files are filtered by the host `build.Context` (GOOS/GOARCH and constraints). Dependencies and the standard library use a cgo-off context (:128-131).
- **Variants:** each directory is checked up to three ways: the package, the package plus in-package tests, and the external `_test` package against the test-augmented package, with dependants rebuilt (:264-270,504-528,839-865).
- **Import order:** repository unit, then lazy units for packages that are not indexed, then GOROOT and its vendor directory, the repository vendor directory, and the module cache at the required version with replace directives honoured. Anything else becomes a stub: an empty, complete package (:765-787,883-897). Dependency bodies are stripped before parsing (strip.go).
- **Guards** (guard.go; doc.go):
  - a promotion through a stub or invalid embedded field is withheld;
  - a package with an unparseable file is skipped (:582-590);
  - a file that dot-imports a stub is skipped;
  - implementations are kept only if every type in them is known;
  - generic uses map to their origin declaration;
  - `//line` directives are ignored (`PositionFor(p,false)`, :501).
  - Panics in the checker are recovered (:647-658).
- **Facts:** a `Use` carries `Call`/`Construct` flags read from the syntax tree. `Rel()` maps them to CALLS, INSTANTIATES or REFERENCES (result.go:51-87). The package stamps no confidence. `Detail = "go/types (built in)"` (result.go:15).
- **Landing:** `pipeline.CheckGoTypes` (pipeline/gotypes.go:49-100) runs after the heuristic pass. It calls `ImportFacts` in strict mode: a match needs path, name and line, with no by-name fallback (import.go:411-430). Three effects follow:
  - heuristic edges are upgraded in place where they agree;
  - missing edges are inserted;
  - stale `go/types` edges are retracted (`RetractStaleNoting`, import.go:906-916).
- **Contradictions:** `withdrawContradicted` deletes a heuristic CALLS edge only when every same-named call on that line was resolved by the compiler, none of them to that target, and both files were checked (import.go:992-1048). A failure never fails resolve (gotypes.go:41-48). The SCIP compiler pass skips Go steps (compilerindex.go:262-266). The `scip-go` pin exists (provision.go:202-210) but is not used by resolve.

### SCIP import and upgrade rules
- **Ingest** streams one document at a time (scip/doc.go). Size caps: `DefaultMaxBytes` 8 GiB and `DefaultMaxMessageBytes` 256 MiB per submessage (ingest.go:34,40). Document paths are reconciled by explicit prefix, project root, document path or a unique suffix match; an ambiguous suffix is refused (paths.go:15-43). Local symbols are prefixed with the document path (ingest.go:735-740).
- **Edge kinds from occurrences:** IMPORTS or REFERENCES only (kinds.go:208-213). Implementation relationships become IMPLEMENTS.
- **Two passes** (import.go:609-937):
  1. Join compiler definitions to indexed symbols by `(path, name, start line)`. If that misses, fall back to a name that is unique in the file. The fallback is disabled in strict mode and for local symbols (:185-245,668). An index that matches nothing is an error, with diagnoses for an empty index or one from another commit (:711-731). Symbols are never inserted (:36-42).
  2. Resolve relations and write edges. A relation whose source is not indexed is reattributed to the enclosing indexed definition or the file caller, but only at lines where the parser also recorded a reference, and still stamped exact (:779-839). File-anchored relations are counted and dropped.
- **CALLS promotion** (calls.go:303-443): a compiler REFERENCES edge becomes CALLS only when the parser recorded a call with the same name on that line, the name is not that call's receiver, and occurrences pair one-to-one with call columns. Otherwise it stays REFERENCES. A CALLS edge to a class becomes INSTANTIATES (import.go:857-861).
- **Upgrade rule:** `UpgradeEdges` inserts or ignores on the key `(run, src, dst, kind, file, line)`. It then updates only where the incoming rank is strictly greater than the stored rank. Downgrades are impossible and a re-import is a no-op (upgrade.go:82-110,160-250; `TestImportNeverDowngrades`, `TestReimportIsANoOp`). A heuristic REFERENCES row and a compiler CALLS row differ in `kind`, so they do not merge.
- **Proof** (proof.go:13-80; `Apply`): files the compiler covered, plus references ruled out because the compiler resolved them outside the repository, are written after the last import. Positions resolved against an installed copy of the repository's own library are marked rather than ruled out. User-supplied indexes are not collected into the proof.
- **After the pass:** `WithdrawContradictedCalls` rebinds references, and `PruneFileCallers` removes callers left empty (compilerindex.go:573-592).

### Compiler indexer planning, provisioning, running, caching
- **Detection** stats marker file names and never opens them (detect.go:66-105). Skipped directories include node_modules, vendor, build output and fixtures; maximum depth is 8 (:108-135).
- **Language to indexer** (provision.go:25-37,201-394):

| Language | Indexer | Pin |
|---|---|---|
| Go | scip-go v0.2.10 | go install, checksum DB; not run by resolve |
| TypeScript/JS | scip-typescript 0.3.14 | whole closure pinned by SHA-512 in `npmManifests`, installed natively by default (`npm ci` from it under `npm_install: npm` or `npm-ci`); node image digest in a container |
| Python | scip-python 0.6.8 | whole closure pinned by SHA-512 in `npmManifests`, installed natively by default (`npm ci` from it under `npm_install: npm` or `npm-ci`); node image digest in a container |
| Java | scip-java 0.14.1 | standalone release SHA-256 plus image digest; image JDK ≤ 25 |
| C# | scip-dotnet 0.2.16 | NuGet SHA-256 |
| Ruby | scip-ruby 0.5.1 | darwin/arm64 and linux/amd64 only |
| C/C++ | scip-clang 0.4.1 | standalone release SHA-256 where an asset exists for the platform (releasepins.go); user-installed (`ChannelUser`) elsewhere |
| Rust | rust-analyzer 2026-11-16 | the rustup copy, then PATH, then the standalone release (SHA-256, releasepins.go) where an asset exists; user-installed elsewhere |
| Svelte support | svelte2tsx 0.7.63 | whole closure (svelte, typescript and their dependencies) pinned by SHA-512 in `npmManifests`; installed natively by default, by `npm ci` from that closure under `npm_install: npm` or `npm-ci` |

  clangd is not used; I found no reference to it.
- **`NewPlanWith`** (orchestrate.go:345-431) is read-only: it probes tools and versions (10 s probe timeout, toolchain.go:36), and folds Cargo workspace members into the workspace step.
- **`planStep`** (:453-620) blocks a step for any of:
  - no pin;
  - language excluded by user config (marked `Excluded`);
  - Android;
  - missing toolchain;
  - `projectBlock`;
  - container release mismatch;
  - C/C++ or C# without `AllowRepoBuild`;
  - native Java without the build opt-in or per-repo consent;
  - a probe timeout;
  - a user-channel tool that is absent;
  - provision policy `never`;
  - downloads forbidden;
  - no recorded digest.
  Rust is not blocked: it runs with build scripts and proc macros disabled and `CARGO_NET_OFFLINE` set (run.go:357-378).
- **`Ensure`** (provision.go:700-789) checks, in order: already available, policy `never`, offline mode, restrictions, digest present, consent (`auto` from user config, a prompt, or `--yes`), then install. `exact` mode fails the whole plan (`Plan.Err`, orchestrate.go:243-278; enforced in `Execute` at :749).
- **Run limits:** default timeout 10 minutes per indexer (runner.go:23; compilerindex.go:35); captured output capped at 1 MiB per stream (runner.go:34); optional parallelism via `MaxParallel` (parallel.go).
- **`RunCompilerIndexers`** (compilerindex.go:163-594):
  - fast mode does nothing;
  - takes the non-blocking `.graphlume/scip/pass.lock`; if another pass holds it, it leaves a note and returns (:216-229);
  - recovers staged files left by an interrupted pass;
  - installs nothing: a step that needs provisioning is skipped (:273-274);
  - folds nested Python projects into the one above (:247-256);
  - stages Python configs, Vue/Svelte/ipynb mirrors and inferred tsconfigs, and removes them afterwards;
  - imports in step order through a shared Proof, `SharedTables` and `MarkScope`;
  - forces `sub.Accuracy = AccuracyAuto` (:373).
- **Cache:** `.graphlume/scip/<slug>.scip` plus a `.key` sidecar. `cacheKey` (:860-929) hashes:
  - key version "3", indexer, version, runner mode (`+no-build-scripts`, `+svelte2tsx@v`), language and directory, and image;
  - content hashes of the project's source files from the index;
  - build inputs in the project directory and every ancestor up to the root (lock files, tsconfig*, csproj, Gemfile, and so on, read up to 8 MiB);
  - the mtime of node_modules/.venv/venv;
  - the tsconfig `extends` chain.

  An index is reused when the key matches and the file size equals the sidecar size (:1078-1085). A probe timeout falls back to the version recorded in the sidecar when the binary fingerprint matches (:278-290). A CI-pulled index is adopted if it fully matches (compilerpull.go:139). The documented blind spot is a package changed in place inside node_modules (:858-859).
- **`RestoreCompilerProof`** (compilerrestore.go): after an incremental refresh, it re-imports cached indexes. A document counts as fresh only if its content hash matches the sidecar. Only edges into definitions of stale documents are restored, and it uses the same `pass.lock`.

### Background enrichment lifecycle and locking
- **When:** `resolve` defers indexers to the background when at a TTY, not in CI or a container, not on a network file system, not `--json`, not `--foreground`, and config does not force foreground. `GRAPHLUME_ENRICH` overrides this (enrich.go:55-78). The spawn happens after the report while `resolve` still holds `reindex.lock` (resolve.go:90-94,547-548). The child runs `graphlume enrich --detached` with `Setsid` (enrich_unix.go:14), lowered priority, and output to `.graphlume/logs/enrich.log`, rotated at 4 MiB (enrich.go:389-455).
- **Single instance:** guarded by `enrich/enrich.lock` (`TryLock`). A second invocation writes a `rerun` marker and exits (:163-177).
- **State:** `state.json` is written atomically (temp file, fsync, rename) with mode 0600, and rejected on load if it is a symlink, larger than 1 MiB, or the wrong version (state.go:86-150). Fields:
  - PID, Executable, BinaryVersion;
  - Started, Heartbeat (every 5 s, enrich.go:194-210), Finished;
  - BaseRun, Phase, Steps (status, code, diagnostic, documents, PeakRSS, ImportMS);
  - Changed, Error, Announced.
- **Phases:** running → importing (`BeforeImport`) → done, failed or stopped. Interrupted means a non-terminal state whose process is dead (state.go:27-37,165-169).
- **Locking:** indexers run with no index lock held. `BeforeImport` takes `reindex.lock` through `lockIndexRetrying`: 4 attempts of up to 30 s each (enrich.go:280-293,355-368; indexlock.go:27,47). It re-reads the current run. Documents of files whose content changed since the pass began are skipped (compilerindex.go:476-502). Up to 3 passes rerun changed projects after a 5 s settle (enrich.go:231-348). Figures are refreshed under the lock (:372-385).
- **Stop:** `enrich stop` signals only a PID that passes `Owned` (same uid, a graphlume executable with `enrich` in its argv; identity_unix.go). `Announced` makes a bad ending get reported exactly once, on the next command (enrich_status.go:226-252).

### Invariants and the tests that pin them
| Invariant | Tests |
|---|---|
| Exact requires compiler source | `TestEveryEdgeIsExactAndCompiler`, `TestExactEdgeCheckCanFail` (scip/ingest_test.go:202,255); `TestUpgradeEdgesRefusesUnprovenExact` (upgrade_test.go:68); `TestSQLCheckAlsoRejectsExactNonCompiler` (registry_test.go:477) |
| Heuristic never exact | `TestNeverClaimsExact` (infer/resolver_test.go:245) |
| No downgrade; re-import no-op; batch equals per-edge | `TestImportNeverDowngrades`, `TestReimportIsANoOp`, `TestSupersedesNeverDowngradesCompilerEvidence`, `TestUpgradeEdgesMatchesPerEdge` |
| Tier ordering | `TestImportBeatsProximityWhereAModuleIsAFile`, `TestProximityBeatsImportWhereADirectoryIsThePackage`, `TestAdjacencyWithoutAnImportIsNotHighConfidence` (tiers_test.go) |
| Guided retry | `TestAGuidedSetNeverClaimsTheNameIsUniqueInTheRepository` (guided_test.go:110) |
| CALLS promotion | `TestPromoteCalls*` (scip/calls_test.go), `TestImportDeclinesAReceiver` |
| Go type check | `TestPromotionThroughAnUnknownEmbeddedTypeIsWithheld`, `TestBuildConstraintsAreAppliedAndReported`, `TestDeterministic` (gotypes_test.go) |
| Repository cannot steer the plan; fail-closed digests | `TestRepoCannotInfluenceThePlan` (indexer/trust_test.go:105), `TestProvisionRefusesWithoutRecordedDigest` |
| Cache and pass lock | `TestCacheKeyMovesWithWhatTheIndexerReads`, `TestCompilerPassRunsOneAtATime` |
| Background import | `TestBackgroundImportSkipsFilesChangedWhileIndexing` |
| Enrich state and identity | `TestAForgedPidIsNotOwned`, `TestConcurrentReadersNeverSeeHalfAState`, `TestASecondEnricherDoesNotStart` |

### Performance costs and limits
- **Candidate cache** (candidates.go:20-51): `DefaultCandidateBudget` = 500,000 rows (about 90 MB, LRU by row count). `DefaultPerNameLimit` = 1,000 rows per name; the pipeline passes this rather than MaxCandidates+1 so that receiver narrowing can still rescue names (pipeline/resolve.go:128-160).
- **Resolver:** one batched candidate query per file; scratch slices are reused across references (resolver.go:188-199). It is not safe for concurrent use.
- **gotypes:** 5-minute and 2 GiB ceilings; bodies stripped from dependencies.
- **SCIP import:** two streaming reads of each index, edges flushed every 2,000 (import.go:962); scoped settlement noted as saving 36 s of 125 on 144 TypeScript projects (:259-264).
- **Indexers:** 10 minutes each by default, 1 MiB output per stream, Node heap limited by `NodeHeapMB`, image pulls up to 1 hour (provision.go:1354).

### Questions for a reviewer
1. **Stale contract docs.** `MaxCandidates` (resolver.go:49-53, language.go:424-427) and `NewCandidateCache` (candidates.go:117-123) both say the pipeline sizes the cache at MaxCandidates+1. It actually uses `DefaultPerNameLimit` = 1,000 (pipeline/resolve.go:160). Names with more than 1,000 definitions are silently truncated before narrowing.
2. **Fragile uniqueness check.** The guided retry decides whether a binding claims repository uniqueness by matching reason-string prefixes (guided.go:407-417). `bindMember`'s weak-type reason (`rule + ", the only type of that name"`, shaped.go:803) and `typeNamed`'s repository-unique fallback (shaped.go:529-532) do not match those prefixes, so they could be accepted from a guided set. This is unverified in tests.
3. **Reattributed edges.** When SCIP names a source the index does not hold, the edge is stamped exact but starts from the index's own enclosing definition (import.go:779-839). Is that source attribution part of what "a compiler proved"?
4. **Lost rule detail.** An upgrade overwrites `detail` with no prior column (upgrade.go:101-103). Per-rule precision of resolver edges the compiler later confirmed can no longer be grouped by rule.
5. **Exact mode on the resolve path.** `RunCompilerIndexers` forces `Accuracy=auto` (compilerindex.go:373), so the fail-closed `Plan.Err` never runs from `resolve` or `enrich`. How does `accuracy: exact` surface gaps on that path? Unverified.
6. **Consent scope.** `enrich` sets `AllowRepoBuild: opts.AllowBuild || cfg.RepoBuildAllowed("java")` (enrich.go:247). That single flag also unblocks C/C++, C# and Rust build scripts in `planStep` (orchestrate.go:516,533,536), so per-repository Java consent appears to widen to every language's build.
7. **Restriction enforcement depends on the caller.** `planStep` reads the unclamped `opts.AllowRepoBuild` for C++ and C#, and the scip-clang and scip-dotnet commands do not check it at execution (run.go:345-387). Org restrictions are enforced only by the CLI's `clampRepoBuildFlag` (cli/root.go:405-416). Any non-CLI caller bypasses them.
8. **Misleading provisioning comment.** provision.go:192-200 says the npm and container digests are "deliberately empty", but they are filled in.
9. **Cache-validity check is weak.** An index is accepted when the key matches and the file size matches, with no content hash of the .scip file itself (compilerindex.go:1078-1085). The cache directory lives inside the repository's `.graphlume/`. Can a committed `.graphlume/scip/*.key` plus `*.scip` pair inject "exact" edges? The key depends on the local tool version and the runner, which lowers the risk, but this is unverified.
10. **Retraction semantics.** For an edge that was heuristic and then upgraded to `go/types`, does `RetractStaleNoting` delete the row or restore the prior confidence and source? Unverified.
11. **Lock held across the spawn.** `resolve` holds `reindex.lock` until after it spawns the enricher (resolve.go:94,548). That is benign today because the enricher does not import immediately, but its `BeforeImport` retries are bounded (4 × 30 s) and can fail with "busy" behind long writers.
12. **Go facts are host-platform only.** Edges that only exist on other platforms stay heuristic. Does `withdrawContradicted`'s "declared in a checked file" guard cover methods selected by build tags inside a file that was checked?

---

## 6. Serving agents: MCP, HTTP, hooks

All paths are relative to `/Users/satyendra/Documents/AI-TOOLS/graphlume`. I read every `file:line` cited below. Where I inferred something, I marked it "(inferred)" or "unverified".

### Purpose
This layer exposes the committed SQLite index to coding agents in four ways:
1. **MCP over stdio**, one process per agent session.
2. **MCP over Streamable HTTP**, which also serves a REST/JSON API on the same listener.
3. **`graphlume tool call`** from a shell, using the same server in-process.
4. **A Claude Code `PreToolUse` hook.** It rewrites noisy Bash commands, and it answers some Read and Grep calls from the index by denying the call with an outline or a definitions list in the deny reason.

The design rules are: read-only agent connections; bounded, framed answers; an explicit trust boundary between GraphLume's own text and repository text; a first-line reliability verdict; and failing open everywhere in the hook.

### Files / entry points

| Concern | File:line |
|---|---|
| `serve` command, flags, transport choice | `internal/cli/serve.go:21-347` (flags 326-345) |
| Shared server builder for serve, REST and `tool` | `internal/cli/agentserver.go:76-188` |
| DB open policy | `internal/cli/opendb.go:44-124`, `internal/store/sqlite.go:60-226` |
| MCP server, profiles, `addTool`, `respond` | `internal/mcp/server.go:302-1019` |
| Per-call middleware (timeout, panic, usage, audit) | `internal/mcp/usage.go:585,632-722` |
| Refresher contract | `internal/mcp/refresh.go:21-127` |
| Edit refresher implementation | `internal/cli/editrefresh.go:43-435` |
| Envelope, bounds, rendering | `internal/mcp/framing.go:49-64,419-450,559-592,647,1404-1501` |
| Reliability levels and lead words | `internal/mcp/signal.go:29-97` |
| Verdict | `internal/mcp/verdict.go:244-308` |
| Cursors | `internal/mcp/cursor.go` |
| Session dedup | `internal/mcp/dedup.go` |
| Audit | `internal/mcp/audit.go:352-389`, `internal/auditfile/auditfile.go` |
| Stdio framing | `internal/cli/stdioframing.go` |
| HTTP | `internal/cli/serve_http.go`, `serve_team.go` |
| No-index serving | `internal/cli/serve_noindex.go` |
| Project root discovery | `internal/cli/root.go:337-351,667-687` |
| Process registry | `internal/procreg/procreg.go`, `internal/cli/ps.go` |
| Hook | `internal/cli/hook.go`, `hook_wrap.go`; `internal/hookrouter/*`, `internal/hookindex/hookindex.go`, `internal/hookledger/ledger.go`, `internal/tee/*`, `internal/discover/*`; `cli/gain.go`, `cli/discover.go` |
| Context, search, semantic, graph | `internal/context/*`, `internal/search/rrf.go`, `internal/semantic/*`, `internal/graph/graph.go:120-193` |
| Front ends (summary only) | `internal/restapi/restapi.go:99-108`, `internal/portal/portal.go:1-9`, `internal/uihub/catalog.go:1-9`, `internal/studio/studio.go:1-8` |

### Request lifecycle of one MCP tool call (stdio)

1. **Start-up.** Flags are validated: HTTP-only flags are refused without `--http` (`serve.go:135-150`). `PersistentPreRunE` picks the root: `--project`, otherwise the working directory walked upward with `nearestIndexedRoot`, which runs only for `serve` and `ui` (`root.go:337-351,667-687`). If `.graphlume/index.db` is missing and stdin is a pipe, a placeholder server is used instead (`serve.go:181-190`; `serve_noindex.go:66,90-157`).
2. **Building the server.** `openAgentServer` opens the DB read-only (`agentserver.go:95`), then builds:
   - `registry.New` and `graph.New(db, graph.WithCSR())` (`:107-108`)
   - semantic searchers (`:119-120`), the deps service (`:121`) and the `editRefresher` when `--check-edits` is on, which is the default (`:123-127`, `serve.go:328`)
   - estate and history (`:128-144`), the audit writer (`:150-180`), then `devmcp.New` (`:182`)

   `newServer` creates the per-server caches (assembler, capDeps, hotspot cache, cursor HMAC key) and registers every tool through `addTool` (`server.go:337-428`).
3. **Registration.** The process registers itself for `ps` (`serve.go:237`). The stdio transport is `sdk.IOTransport`, with stdin wrapped by `newSessionFilter` and stdout by `sessionWriter` (`serve.go:303-307`).
4. **Framing.** Each line is checked with `json.Valid`. Invalid lines get a JSON-RPC -32700 or -32600 reply and the session continues. Request ids are tracked, and on EOF the filter waits up to `drainTimeout = 2m` until every tracked request has an answer (`stdioframing.go:56,187-200,230-262,330-378`).
5. **Middleware.** The SDK dispatches `tools/call` to `usageMiddleware` (`usage.go:632`). It adds a 60 s deadline if the client set none (`:585,643-650`) and recovers panics into `IsError` results (`:657-670`).
6. **Wrappers from `addTool`** (`server.go:630-641`). Unless the tool is `handoff` or `prompt` (`refresh.go:48`), the call goes through `Refresher.Refresh(ctx)`, whose outcome is stored in the context (`withRefresh`). Then `withRunRead` attaches a slot that records (run_id, mutation_seq).
7. **The handler.** It calls `s.currentRun` (`server.go:690-724`), which:
   - reads the committed run, or staging, to tell `errIndexing` apart from `errNotIndexed`
   - reads `ResolutionStats` to build a stamp
   - calls `capDeps.Freshen(stamp)` so the in-place-mutated run invalidates the symbol cache
   - records run metadata (bounded to 2 entries, `:733-745`) and the mutation seq for cursors (`cursor.go:237-247`)

   A missing index returns a *success-shaped* guide result, never `isError` (`server.go:753-781`).
8. **`respond`** (`server.go:822-883`) runs these steps in order:
   1. attach a staging note and an enrichment note (`:823-830`)
   2. attach provenance: built SHA, fresh HEAD via go-git, refresh outcome (`:918-955`)
   3. attach invariants
   4. check the cursor against the current mutation seq (`:845-850`)
   5. attach the weak-confidence note, then `Bound`
   6. loop over `gradeSelf`, lead, re-`Bound` until stable (`:861-873`)
   7. session dedup (`:875-877`, `:895-909`), then `noteCitations`
   8. `RenderText`
9. **Accounting.** Back in the middleware, the call is classified (ok, tool error, protocol error), counted per session, recorded as an escalation, and written to the audit log synchronously (`usage.go:691-721`).
10. **Shutdown.** EOF ends the session and the process exits 0 (`serve.go:317-320`).

### Tools and profiles

| Profile | Tools (source) |
|---|---|
| `minimal` | context, overview, search, symbol, definition, references, callers, explore (`server.go:461-475`) |
| `standard` | minimal plus tests, impact, coverage, rename, endpoints, tables, config, outline, diff, plan, blindspots (`:482-500`) |
| `full` | `nil`, meaning no filter (`:591-592`). Adds `fullOnlyTools`: changes, patch, owners, busfactor, callees, implementations, trace, deadcode, hotspots, communities, graph, structure, stats, prompt, handoff, taint, skeleton, precheck, scope, stacktrace, dependency (`:519-547`). Also adds conditional tools: estate plus 12 report tools (`:558-560`, `reports.go:63-65`) |
| `compact` / `frontdoor` | One tool, `graphlume`, with an `action` enum of 29 actions, including edit actions replace_body/insert_after/safe_delete (`server.go:587-588`, `frontdoor.go:11-72`) |

Notes on profiles:
- **Team tokens.** A token's scope can only narrow the profile, never add to it (`scope.go:33-47`).
- **Output schema.** Every tool gets the compact output schema to save about 2.7 KB of tools/list per tool (`server.go:608-623`).
- **Full does not include the front door.** `registerFrontdoor` returns early when `allowed == nil` (`frontdoor.go:66-67`), so `full` has no `graphlume` tool.
- **The default differs by entry point:**
  - config default is `minimal` (`config/config.go:713`)
  - `init --profile` defaults to `compact` (`cli/init.go:407`)
  - `setup --profile` defaults to `standard` (`cli/setup.go:48`)
- **Comment drift.** The `conditionalTools` comment lists 9 report tools; the code lists 12.

### Answer envelope and confidence filtering

- **Rendered sections** (`framing.go:1404-1501`):
  - `=== SYSTEM METADATA ===`: summary, `index_revision`/status, outcome, truncated, next_cursor, notes, invariants
  - `=== INFERRED ===`: one row per item. A `[confidence= source=]` tag shared by every row is printed once.
  - `=== SOURCE EVIDENCE ===`: an untrusted-content preamble (`:62-64`), then excerpts.
  - Elision back-references are placed on the metadata side, not inside evidence (`:483-492`).
- **Lead word.** `Response.lead()` (`framing.go:419-450`) maps `Reliability.Level` to a first word:
  - none → `UNKNOWN`
  - low → `UNRELIABLE`
  - unverified → `UNVERIFIED`
  - incomplete → `INCOMPLETE`
  - Withheld rows (paging or omission) force `INCOMPLETE` if no other word applies (`:437-442`).
  - `AMBIGUOUS` and direct `UNKNOWN` summaries for selector failures come from `select.go:536,549-563`.
  - Levels and their ranks are at `signal.go:32-71`. The coverage floor is `capability.CoverageFloor` (`signal.go:114`).
- **Verdict.** `gradeSelf` runs only when items carry a confidence, always after `Bound`. It is softened when HEAD ≠ build SHA and becomes "breaks build" for compile errors (`verdict.go:244-308`).
- **Confidence floors:**
  - `parseMinConfidence`: empty means `low`, an unknown value is an error (`tools.go:155-165`)
  - `impact`/`changes`: empty means the zero value, so medium applies downstream (`:175-180`)
  - `context`: defaults to `medium` (`:187-192`)
  - Dropped counts produce `floorNote` (`:213-220`); `atLeastConfidence` drops ungraded rows under any explicit floor (`:273-284`); `belowFloorOnly` is kept separate from the not-found answer (`:292-298`).
  - Any medium or low item adds a "Pass min_confidence='high'" advisory, recomputed after every bound (`:225-265`).
- **Limits** (`framing.go:559-570`): 50 items, 20 lines / 2,000 bytes per excerpt, `MaxTotalBytes = 24 KiB` (chosen to stay under the host's roughly 25k inline cap). Tools that take `max_tokens` are bounded at tokens×4, up to 64k tokens (`:590-592`).
- **Cursors** are HMAC'd with a per-process key and bound to (run, mutation_seq, question hash). They are refused as stale once the index mutates (`cursor.go:1-17,252-260`).

### Freshness: edit refresher algorithm and limits
`editRefresher.Refresh` (`editrefresh.go:115-220`) runs under `r.mu`, so every call in one server process is serialised behind a running check.

1. **Disabled.** If `r.disabled` is set, report it and stop (`:118-120`). It is set **permanently** on the first failure of `open()` (`:161-164`). That includes a schema mismatch, and from the code also any transient open error (inferred). The server must be restarted to re-enable checks.
2. **Background drain in progress.** Report `Pending` or the finished files (`:123-127`).
3. **Throttle.** Skip the check unless `Invalidate()` set `dirty` (edit tools call it, `refresh.go:52-56`) or `interval` has elapsed. `interval = clamp(10 × lastCheckDuration, 2 s, 30 s)` (`:76-80,180`). It drops to 2 s while `.graphlume/reindex.pending` exists (`:128-136`).
4. **Lock.** Take `.graphlume/reindex.lock` within `lockWait = 2 s`, polling every 25 ms (`:141,415-431`). On timeout, return `Busy` and double the interval up to 30 s (`:143-150`).
5. **Pending flag.** Delete `reindex.pending` (`:153`). This consumes another writer's (auto-index / watch) folded trigger.
6. **Writable handle.** Open lazily with `openWritableCurrent`, which never migrates (`opendb.go:114-124`; `editrefresh.go:379-394`).
7. **Diff.** `pipeline.DiffWith` compares size/mtime and hashes only what differs, *as the producer version* (`:177`).
8. **Nothing changed.** Return without writing, so caches are not invalidated (`:195-199`).
9. **More than `maxFiles = 20` changed** (`:87,201-208`): `refreshInBackground` re-indexes 5 files, then sizes further steps against `syncBudget = 2.5 s` (`:255-282`). It then hands the lock to `drain`, which works in chunks of 100 (`:97,324-376`). `drain` stamps the producer and `MarkUpdated` only when finished, and it keeps `bgPending ≥ 1` until then (`:348-352`).
10. **Otherwise.** Run `pipeline.Refresh` synchronously, followed by a **synchronous `semanticRuntime().embed`** (`:210-217`).

What the agent sees: `applyRefresh` writes the re-indexed files (at most 10 listed), `EditsCheckedAt`, `IndexBusy` and a caveat into provenance (`refresh.go:95-143`).

Limits:
- Unsaved editor buffers are never seen.
- `handoff` and `prompt` skip the check (`refresh.go:34-48`).
- The comment in `serve.go:97-100` cites about 7 s for one edited file on a 17.7k-file repo.
- Every write moves `mutation_seq` / the fingerprint, which forces reloads of:
  - the CSR graph (`graph.go:174-193`)
  - the context catalogue (`context/cache.go:29-34`)
  - the capability symbol index (`server.go:715-719`)

### DB connection model and transactions held by serve

- **Agent connection.** Read-only: `mode=ro`, plus `immutable=1` when the directory is not writable (`sqlite.go:203-215`). It is checked with `CheckVersion` and never migrated (`opendb.go:44-54`).
- **Pool.** 8 open connections and 4 idle (`sqlite.go:92-94,121-131`).
- **Per-connection pragmas:** foreign_keys, busy_timeout, `cache_size(-64000)` (about 64 MB each), `mmap_size(256 MB)` (`:171-180`).
- **Busy timeout.** The default is **10 s** (`:220-226`). The Options comment says 5 s (`:28-31`).
- **Refresher.** A second, writable pool, opened lazily (`editrefresh.go:383`).
- **Deps.** `deps.db` is opened separately (`agentserver.go:121`).
- **Transactions.** I found no explicit read transaction in `internal/mcp`. `BeginTx` appears only in registry write paths, plus one read-only tx in `depsummary.go:54`. So each tool call's queries autocommit separately:
  - Good: no long-lived WAL read snapshot, so the WAL is not pinned against checkpoints.
  - Bad: a single answer is not snapshot-consistent if a writer (watch, git hook, a concurrent HTTP call's refresh) commits mid-call. Only paging detects this, through the cursor's mutation_seq.
- **Hook connection.** A single connection with `FastReadOnly`, 8 MB cache and `busy_timeout = 50 ms` (`opendb.go:65-78`, `hook.go:28`).

### Hook pipeline, budgets and fallbacks

**Registration.** The hook is registered as matcher `Bash|Read|Grep`, running `graphlume hook pre-tool` (`claudeconfig/hooks.go:15-16`). It runs as one process per tool call and skips the root's config pre-run (`hook.go:46`).

**Budgets** (`hook.go:18-32`):

| Constant | Value | Meaning |
|---|---|---|
| `hookWallLimit` | 2.5 s | Whole invocation; set before reading stdin (`:89`) |
| `hookInputWait` | 1.5 s | Wait for Claude Code's input (`:194-210`) |
| `hookDecide` | `min(1 s, remaining)` | Decision runs in a goroutine; on timeout the call passes through (`:104-171`) |
| `hookIndexBusy` | 50 ms | Read-only index open waiting on a SQLite lock |
| `hookRecord` | `min(250 ms, remaining)` | Ledger write after output; ledger busy timeout is 5 ms (`:172-190`; `hookledger/ledger.go:38`) |

**Fallbacks.** Panics are recovered into a passthrough (`hook.go:91-95,117-120`). Every error is a passthrough; the package documents "never allows anything" (`hookrouter/types.go:1-9`).

**Root.** `hookRoot` is `--project`, or the nearest ancestor that has a `.graphlume` *directory*, refusing home or the filesystem root (`hook.go:214-244`). `serve` instead looks for the index *file* (`root.go:680`).

**Routes** (`router.go:57-92`):
- **Bash** (`:101-133`). Wrap commands listed in `wrap_commands` and `git diff`. Skip when the command is longer than 8 KiB, runs in the background, is compound, interactive or machine-readable, or when the user's permission rules would judge the rewrite differently (`permissions.go`). The output is `updatedInput` with no permission decision (`types.go:93-96`). `hook wrap` runs through `/bin/sh` (`hook_wrap.go:149-161`). It shortens output to `MaxOutputTokens = 1200` (`hookrouter/config.go:37`) and tees failures to `.graphlume/tee`.
- **Read** (`:287-338`). Only a whole-file read (no offset, limit or pages), with ReadGuard on and `ReadMinLines = 250`. With `PrecheckRead`, it refuses secret-bearing paths and contained-reads at most 4 MiB (`hookindex.go:26`). It then requires the indexed size and content hash to equal disk (`hookindex.go:149-165`). The answer is a **deny** carrying an outline of at most 8 KiB, used only if the outline is smaller than the file (`router.go:333-337,375-394`).
- **Grep** (`:403-468`). Only a bare identifier `^[A-Za-z_][A-Za-z0-9_]{2,127}$`, with no `-i`, multiline, glob, type or count mode, at the repository root. `Lookup` returns at most `maxDefinitions = 5` with `maxCallers = 6` each (`:25-26`). It returns *nothing* if any defining or caller file's hash changed (`hookindex.go:238-288`). The answer is a deny listing definitions and callers, plus a hint to use `\bX\b` for a text search.

**Ledger.** `.graphlume/hooks.db` keeps a hash, a route and byte counts for 90 days (`ledger.go:24-43,160-167`). `gain` and `discover` report from it plus the audit log (`discover/gain.go`).

### Search, semantic, context assembly

- **Context.** `context.Assembler` (`assemble.go:19-65`) runs: normalise the task → seeds (names + FTS) → bounded graph expansion → structural completion → admission gate → weighted rank → compression → budget stop at the marginal value.
  - Weights: name 3.0, graph 2.2, test 1.2, data 1.0, lexical 0.9, semantic 0.9, expansion 0.54; modifiers are centrality, affinity and recency (`rank.go:277-317,470-504`).
  - Admission requires name, graph, test or data evidence, ≥ 2 lexical terms, or semantic plus 1 term (`rank.go:516-541`).
  - The default pack is 8,000 estimated tokens (`budget.go:54`).
  - Measured p95 is 1.34 s at 94k symbols; the catalogue load dominates (`doc.go:46-70`).
  - The catalogue cache holds a single entry keyed by (registry pointer, content fingerprint) (`cache.go:29-49`).
  - Unverified: whether recency reads clock or mtime in a way that breaks the "byte-identical" determinism claim in `doc.go:30-36`.
- **Lexical search.** FTS5 `bm25` over `defs_fts` / `files_fts` (`registry/deftext.go:214-230`, `read.go:552`). Fusion uses integer weighted RRF with k = 60 (`search/rrf.go:13-29`).
- **Semantic search** (`context/semantic.go:122-236`):
  - Sign-bit Hamming shortlist, then int8 dot re-rank, integer-only.
  - The bit matrix is reloaded whenever run or generation changes, under a mutex.
  - It is consent-gated and fails open (`cli/semantic_runtime.go:20-30,97-135`).
  - Only `semantic/fetch` may touch the network, and `internal/mcp` cannot import it (`fetch.go:1-17`; enforced in `tests/architecture/layering_test.go`).
  - `serve` builds **two** `SemanticIndex` instances, one for search and one for packs (`agentserver.go:119-120`). Whether two matrices end up in memory is unverified.
- **Graph.** A CSR snapshot is keyed by (run, mutation_seq) and rebuilt from the full edge table when either moves (`graph.go:120-193`).
- **Pre-warming.** `PrewarmIndex` exists (`mcp/prewarm.go`), but only Studio calls it (`cli/studio.go:159-160`). `serve` pays every cold load on the first call that needs it.

### Process model

- **One process per session.** Each stdio MCP session is its own `graphlume serve`: "Every agent runs its own `graphlume serve`" (`auditfile.go:4-6`). N concurrent Claude Code sessions in one repo therefore mean N servers, each with:
  - an 8-connection read pool
  - a lazy writable refresher pool
  - its own catalogue, CSR, symbol-index and semantic caches
  - its own refresher competing for `reindex.lock`
- **Other processes.** `--http` serves many sessions from one process; the HTTP session timeout is 30 m (`serve_http.go:179`). `--watch` adds an in-process watcher (`serve.go:197-212`). Each hook call is a short-lived process.
- **Discovery.** Each long-running process writes `~/<userconfig>/run/<pid>.json` atomically and removes it at exit (`procreg.go:53-86`). `List` drops entries whose PID is not this user's GraphLume running that command (`:90-129`). `ps` filters by `RepoRoot` unless `--all` (`ps.go:36-46`).
- **No index yet.** The pending server answers every call with build instructions, then opens the real server on the first call that finds an index, retrying every 2 s (`serve_noindex.go:239-267`).

### Invariants and tests

| Invariant | Tests |
|---|---|
| Edit refresh: next answer includes the edit; unchanged tree not rewritten; busy is reported, not waited on; large edit goes to background | `cli/editrefresh_test.go:80,112,142`, `editrefresh_bg_test.go:20`; `mcp/refresh_pending_test.go`, `handoff_refresh_test.go` |
| Profiles name only registered tools; schema token budget | `mcp/profiles_test.go:24`, `profilebudget_test.go:20` |
| Byte caps and confidence caps | `mcp/bytecap_test.go`, `confidence_cap_test.go:154` |
| Server deadline reads as a timeout | `timeout_code_test.go:15,55` |
| Cursor invalidation and tamper | `cursor_test.go:70,119,197` |
| Dedup off in stateless mode | `dedup_fresh_test.go:97` |
| Audit stores no raw arguments; multi-process rotation | `audit_test.go:28-314`; `auditfile_test.go:155-337` (6-process rotation) |
| Hook: changed files not answered; deny rules honoured; fails open under write lock | `cli/hook_test.go:128,157,165,253` |
| HTTP token, host and origin checks | `serve_http_test.go:124-312` |
| Framing survives hostile input | `stdioframing_test.go:12-65` |
| No-index serving | `serve_noindex_test.go` |
| Process registry | `procreg_test.go:9,30` |

### Performance costs and risks

1. **Refresh blocks every call in the process.** `r.mu` is held across up to a 2 s lock wait, the diff, up to 2.5 s of sync re-index *and* synchronous embedding (`editrefresh.go:116,141,210-217`). Under HTTP, every concurrent call queues behind it.
2. **Each refresh invalidates whole-index caches.** CSR, catalogue and symbol index then reload on the next call. That is O(edges + symbols) per edit per server process, multiplied by the number of serve processes.
3. **Audit write is in the hot path.** It is synchronous under `AuditLog.mu`, with a cross-process flock wait of up to 500 ms (`audit.go:363`, `auditfile.go:38,135-145`). Each line is an open, stat, write and close.
4. **Memory per server.** Up to 8 × 64 MB page cache plus a 256 MB mmap, and caches duplicated per process. There is no shared daemon.
5. **Permanent refresher disable.** One `open()` failure turns off edit checks until restart (`editrefresh.go:161-164`).
6. **Pending trigger consumed.** The refresher deletes `reindex.pending` (`:153`) that another writer folded in. The next diff should catch the work (inferred).
7. **Session dedup is lost after the index appears.** In no-index mode, calls are routed through `NewInvoker("stdio")`, which registers them as a front end, so dedup is skipped (`serve_noindex.go:258`, `invoke.go:102`, `server.go:900`). The placeholder server has no audit log (`serve_noindex.go:115-122`), although the comment at `:423-425` says it is "written to the audit log".
8. **Possible data race (unverified).** `resolveRootFromSession` mutates the shared `p.g.Project` and `p.g.cfg` under `p.mu` only (`serve_noindex.go:331-336`).
9. **Comment/code drift in framing.** The comment says an oversized line "is passed through untouched" (`stdioframing.go:277-281`). The code drops it with -32700 (`:309-318,333-341`). The cap is 16 MiB (`:295`).
10. **`--reuse-token` does not check permissions.** It reads `.graphlume/mcp-token` without checking its mode (`serve_http.go:106-111`). The HTTP server sets only `ReadHeaderTimeout` (`:291-294`).
11. **Hook Read denial can surprise agents.** The guard denies the Read and the agent must re-issue it with offset/limit. Freshness relies on a hash match against the index, and up to 4 MiB of each file named is hashed inside the 1 s budget. This includes caller files in the Grep route.
12. **No pre-warm in `serve`.** The first impact or context call on a large repo pays the cold-start cost (`prewarm.go`, used only by studio).
13. **Answers are not snapshot-consistent.** There is no read transaction per call.

### Questions for a reviewer

1. Should multiple agents on one repo share one daemon (with the HTTP transport, or a socket that stdio clients attach to) instead of N servers that each have their own caches and refreshers?
2. Should `Refresh` run outside the per-call critical path? For example, a single-flight shared result so concurrent calls don't serialise, and embedding moved to the background.
3. Should a tool call wrap its reads in one `BEGIN` read transaction for snapshot consistency, and what would that do to WAL checkpointing given long `context` calls?
4. Is a permanent `disabled` state right for transient open errors?
5. Which profile is the product default: minimal, compact or standard? Three entry points disagree.
6. Should audit records be written asynchronously through a bounded channel?
7. Can incremental edits patch the CSR and catalogue instead of reloading them in full?
8. Is denying Read/Grep (versus `additionalContext`) the intended UX, and is it measured by `gain` against re-issued reads?

---

## 7. CLI orchestration, configuration and concurrency

**Scope and labels.** Everything here comes from reading the code at the repo root, with file:line for each claim. Code labelled **[UNCOMMITTED]** is in the working tree but not in HEAD. `git diff --stat` shows those changes in `internal/cli/autoindex.go`, `index.go`, `root.go` and `watch.go` (one line), plus `internal/pipeline/incremental.go` and `reresolve.go`. Three pipeline files are untracked: `incremental_slices.go`, `incremental_slices_test.go` and `resolvebacklog.go`. `internal/cli/activity.go` is committed (392f1ed). Pipeline internals belong to another section; they are covered here only where the CLI depends on them.

### Purpose
`internal/cli` builds a single cobra tree. It does four jobs:
- Resolves the project root and the layered configuration once per process.
- Serialises every writer of `.graphlume/index.db` behind one advisory file lock, `reindex.lock`.
- Keeps the index current without a person present: git hooks run `auto-index`, `watch` follows file events, the MCP server's edit refresher catches agent edits, and a detached `enrich` adds compiler proof.
- Reports state: `status`, `doctor --locks`, `upkeep`, the `reindex.status` file and the logs.

### Files and entry points
| Concern | File:line |
|---|---|
| Root, `Global`, persistent flags, setup | `internal/cli/root.go:36-93` (Global), `:156-314` (newRoot), `:316-398` (setup) |
| Background clone | `root.go:97-119` `cloneForBackground` (slice fields `:113-117` [UNCOMMITTED]) |
| Exit codes, Ctrl-C, trace and pprof flush | `root.go:534-594` |
| Help groups | `groups.go:38-80` |
| Delayed spinner | `activity.go:13,18-26,155-193` |
| Index lock | `indexlock.go:27,47-81` (lockIndex), `:84-108` (lockHolder); `editrefresh.go:415-432` (lockWithin) |
| `doctor --locks` | `locks.go:31-82` |
| index | `index.go:27-146`, tryIncremental `:176-297`, runIndex `:345+`, refreshIndex `:705-745`, resolveAfterRebuild `:842-851` [UNCOMMITTED] |
| auto-index | `autoindex.go:20-233` |
| Git hooks | `hooks.go:40-68,107-148,359-435,584-595` |
| watch | `cli/watch.go:21-340`; `internal/watch/watch.go:53`, `scan.go:57-65` |
| Edit refresher (inside serve) | `editrefresh.go:43-110,115-220,239-376` |
| enrich | `enrich.go:41-83,154-466`, `enrich_unix.go:14,17` |
| init / setup | `init.go:25-424`, `setup.go:53-217` |
| status / doctor | `commands.go:53+,280-361,947-1201,2387-2433` |
| clean / uninstall | `clean.go:29-271,282-375,427-490`; `uninstall.go:11-51` |
| Memory limit, pprof, profiling | `memlimit.go:33-119`, `pprof.go:26-70`, `profile.go:14-20`, `resolve_profile.go:18` |
| Configuration | `internal/config/config.go:698-835,1085-1148`, `declined.go`, `workspace.go`, `semantic.go`, `restrictions.go` |
| Multi-repo | `internal/multirepo/registry.go:26-28,235-393`, `cli/system.go`, `cli/workspace*.go` |
| Observability | `internal/phasetrace/phasetrace.go`, `internal/observe/*`, `internal/autorun` |

### Root, `Global` and setup
- **Persistent flags** (`root.go:195-202`): `--json`, `-v/--verbose`, `-q/--quiet`, `--project`, `--pprof cpu|heap|heap-peak|block|mutex`, `--pprof-out`, `--trace-file`. `--workspace` is per-command, added by `addWorkspaceFlag` (`index.go:144`, `watch.go:51`, `init.go:408`).
- **PersistentPreRunE** (`root.go:179-192`) runs in this order: set the download ledger, `phasetrace.Enable` when `--trace-file` is given, `startPprof`, then `g.setup`.
- **`setup()`** (`root.go:316-398`):
  1. `checkLimitFlags`.
  2. Builds the logger: warn level, debug under `-v`, with a human handler on a colour terminal.
  3. Root is `--project`, else the working directory. For `serve` and `ui` only, it walks up to the nearest indexed root (`:344-350`, `:669-687`).
  4. `refuseBroadRoot` refuses home, the parent of home, or `/` for `init`, `setup`, `install`, `index`, `resolve`, `watch` and `auto-index` (`:621-653`).
  5. `config.LoadWith` with the OS policy. On failure only `status`, `doctor`, `policy explain` and `version` fall back to defaults (`:421-427`).
  6. Prints config warnings, applies `--workspace`, and clamps `--allow-repo-build` (`:405-416`).
- **Hidden state on `Global`:**
  - `noExternalCompilers` and `backgroundWorkers` (`:71-74`).
  - [UNCOMMITTED] slice control (`:75-92`): `refreshBatch`, `refreshBudget`, `refreshResolveCap`, `refreshBulk *atomic.Bool`, `bulkRebuild`, `refreshRemaining *atomic.Int64`.
  - `cloneForBackground` copies the fields but not `sync.Once`.
- **Spinner:** `addActivity` wraps every leaf command except those in `noActivity`. The spinner starts after 600 ms, only on a colour terminal without `--json`/`--quiet`, and stops before the first byte written to stdout or stderr (`activity.go:112-150,170-189`). Commands built inside other commands (for example `newIndexCmd(g)` called from init) are never wrapped, because the wrapping happens once at tree build (`activity.go:155-192`).

### Command flows

**init** (`init.go:80-390`)
1. Validates `--semantic` against `--no-semantic` and `--ide`. `--all` turns on index, agents, rules and indexers (`:96-101`).
2. If an index exists and `--force` is not set, `setAsideIfCorrupt` runs. A damaged index is moved aside. A healthy one with no action flags makes init print next steps and return (`:118-139`). With `--force` it deletes `index.db`, `-wal` and `-shm` (`:140-147`).
3. Creates `.graphlume/` with `.gitignore` `*`, opens the store, verifies FTS5 and migrates the schema (`:149-183`). No `reindex.lock` is taken here.
4. Registers the project in `~/.graphlume/registry.json` with mode `single_repo` and watch policy `auto_lru` (`:185-200`).
5. `--claude` installs the PreToolUse hook (`:203-207`).
6. **Under `--json` it emits a document and returns at `:209-228`, before indexing, agent registration or rules.** So `init --all --json` does not index. Whether that is intended is unverified.
7. Guided indexer setup (`runGuidedSetup`, `indexer_setup.go:133`) runs when the index is new, forced, or `--indexers` was given, and either `--indexers` was set or this is `--index` at a terminal (`:261-269`). Declined offers are written to user config `accuracy.indexers.declined` (`indexer_setup.go:373-378`, `config/declined.go:24-40`).
8. Semantic prompt (`runInitSemantic`, `:443+`). A previous decline is offered again only at a terminal on recheck (`:455-465`).
9. With `--index`, it runs `newIndexCmd(g).RunE`, then `newResolveCmd(g).RunE` as separate steps, each taking the lock on its own (`:288-312`).
10. With `--agents`, it installs MCP clients with args `--project <root> serve --profile compact --audit-log .graphlume/audit.jsonl` (`:316-347`).
11. With `--rules`, it injects AGENTS.md guidance (`:350-357`).
12. `refreshAfterOwnFiles` re-runs `index` silently so the files init just wrote are indexed (`:363-371,415-424`).
13. Prints setup hints, a non-git note, a quality summary and `NextSteps` (`:373-389`).

**setup** (`setup.go:53-217`)
- Migrates the schema without taking the lock (`:83-98`), installs clients with **profile default `standard`** (`:48,104-111`, unlike init's `compact`), injects rules, optionally adds a SessionStart hook, then runs index and resolve (`:142-158`).
- It does **not** call `RegisterProject`; there is no call in `setup.go`.

**index** (`index.go:63-129`)
1. Validates `--accuracy` and `--workers`, builds the memory limiter, and rejects `--full` with `--rehash` (`:68-85`).
2. Requires an existing `index.db`, then `lockIndex` (`:89-97`).
3. Without `--full`:
   - [UNCOMMITTED] sets `g.bulkRebuild = true` (`:99`), then `tryIncremental`.
   - **[UNCOMMITTED] bulk fallback:** on `pipeline.ErrBulkChange` it sets `refreshBulk`, calls `runIndex` (a full rebuild), then `resolveAfterRebuild`, which runs resolve under `withIndexLockHeld` (`:101-116,842-851`).
   - The threshold is `max(300, files/50)` changed files (`index.go:836-837`, `incremental_slices.go:187-196`).
   - Otherwise, if no committed run exists, it falls through to `runIndex` (`:126-128`).
4. `tryIncremental` (`:176-297`):
   - Calls `limiter.Discovered(1, 1<<20)`, which applies the 768 MiB default (`:182`).
   - Opens the database writable. `ErrNoCommittedRun` returns false.
   - The walker uses `backgroundWorkers` when `--workers` is 0 (`:208-216`).
   - Calls `refreshIndex`, which goes to `pipeline.Refresh`. [UNCOMMITTED] options `Batch`, `Budget`, `ResolveCap` and `BacklogDir` are set only when `refreshBatch>0 && refreshResolveCap>0`; `BulkMin`/`BulkShare` only when `bulkRebuild` (`:705-745`).
   - Calls `updateProjectRegistry` (`:258`) and reports `files_remaining` [UNCOMMITTED] (`:157-159,285-288`).
5. `runIndex` (`:345+`):
   - `ReclaimAbandoned`, `BeginRun`, parse, embed, `CommitRun`, compact, `updateProjectRegistry` (`:627`).
   - Does **not** resolve: the help text says `--full` "discards resolved edges; re-run 'graphlume resolve'" (`:141`).
   - The memory limit comes from GOMEMLIMIT, then `--memory-limit`, then `GRAPHLUME_MEMORY_LIMIT`, then the deferred 768 MiB default, which applies only when discovered source is ≤64 MiB (`memlimit.go:33,42,63-119`).

**resolve** (`resolve.go:78-330`)
1. Announces enrichment, takes `lockIndex` (`:89-94`), reads the current run, validates flags, and marks file rollups stale (`:127`).
2. Runs the heuristic pass, the optional LSP bridge, and the built-in `CheckGoTypes` (`:232-257`).
3. Decides where compiler indexers run: `background = !g.noExternalCompilers && backgroundEnrichment(g, foreground)` (`:263`).
4. `backgroundEnrichment` (`enrich.go:55-66`) works as follows:
   - `GRAPHLUME_ENRICH=foreground` means false.
   - `GRAPHLUME_ENRICH=background` means true unless `--foreground`, CI/container, or a network filesystem.
   - Otherwise false under `--foreground`, `--json`, or user config `accuracy.enrichment: foreground`.
   - Otherwise it is `setupInteractive() && !CI && !NFS`. CI is detected through `CI`, `GRAPHLUME_IN_CONTAINER` or `/.dockerenv` (`:72-78`).
5. Foreground: `RunCompilerIndexers` runs inline under the lock (`:268-314`). Background: indexers are left to `spawnEnricher`. Background passes (hooks) set `noExternalCompilers`, so they run neither (`:268`).

**status** (`commands.go:53+`)
- Read-only. The report fields are at `commands.go:280-361`:
  - `enrichment`: the `enrich.State` from `.graphlume/enrich/` (`:405-407`).
  - `changed_since_index`: a diff walk bounded by `statusWalkBudget` of 1.5 s, -1 when it runs past (`:2387-2433`).
  - `kept_current_by_hooks`, `index_status`, schema and expected schema, counts, `parse`, `deferred_schema`, `last_indexed`.
  - `last_auto_index` from `reindex.status` (`:258`).
  - storage, accuracy, `go_types`, `compiler_checked`, `suggested_indexers`, MCP profile, semantic, scope breakdown.
- Enrichment rows come from `announceEnrichment` and `writeEnrichSteps` (`enrich_status.go:103-130,226`).
- **Neither `resolve.backlog` nor files remaining after a yielded slice are reported.**

**doctor** (`commands.go:947-1201`)
- Modes: `--bundle`, `--claude`, `--locks` (`inspectLocks`, a non-blocking probe of `reindex.lock` and `enrich/enrich.lock` plus WAL size, `locks.go:31-63`) and `--size`. Otherwise it runs the checks.
- `--vacuum` opens the database writable and runs `VACUUM` **without `reindex.lock`** (`:1138-1148`). It relies only on SQLite's busy_timeout, 10 s by default (`store/sqlite.go:220-224`).
- Exit codes: 0, 1 with `--strict`, 2 when blocking.

**clean / uninstall**
- `clean` (`clean.go:140-262`):
  1. `--processes`/`--all`: `pgrep -x graphlume`, SIGTERM, wait 2 s, then kill (`:310-375`). A default clean stops only this project's procreg entries (`:282-308`).
  2. Unregisters agents.
  3. Cleans the project: `RemoveAll .graphlume`, `UninstallCommitHook`, guidance blocks, `UnregisterProject` (`:427-490`).
  4. `--all` cleans every project in the registry, then `~/.graphlume`, then `--self`.
- `uninstall` is `clean --all` (`uninstall.go:28-46`).
- **`auto-index` is not in procreg.** `registerProcess` is called only by serve, ui, watch and enrich (`serve.go:237`, `ui.go:231`, `watch.go:44`, `enrich.go:179`). A default project clean can therefore remove `.graphlume/` under a running hook pass.

### Lock and wait table
| Lock / resource | Holders | Waiter: wait | On timeout | file:line |
|---|---|---|---|---|
| `.graphlume/reindex.lock` (flock, LOCK_EX\|LOCK_NB, released when the process dies) | index, resolve, semantic, snapshot, scip/index pull (lockIndex); auto-index; watch; edit refresher; enrich (import and figures only) | `lockIndex`: one try, then 30 s (`indexLockWait`), polling every 25 ms, with a "Waiting for…" spinner | Error naming the holder: "another index is running (pid…, cmd, running for…)" | `indexlock.go:27,47-69`; `editrefresh.go:415-432`; `fs/flock_unix.go:21-36` |
| same | auto-index | 5 s | Writes `reindex.pending`, exit 0 ("folded") | `autoindex.go:176-183` |
| same | edit refresher (MCP tool call) | 2 s (`lockWait`) | Returns `Busy`; check interval doubles, 2 s→30 s | `editrefresh.go:77-80,141-150` |
| same | watch incremental and bulk | 2 min (`watchLockWait`) | Logs a warning; **writes no pending flag**, so the batch waits for the next event or pending | `watch.go:228,257-263,299-320` |
| same | enrich `lockIndexRetrying` | 4 × lockIndex, so about 4 × 30 s | Error "busy: …" for that import | `enrich.go:49-51,355-368,280-293,372-385` |
| same, held in-process | auto-index's nested index/resolve; resolveAfterRebuild | none (`withIndexLockHeld` context bypass) | n/a | `indexlock.go:31-36,48-50`; `autoindex.go:136`; `index.go:845` [UNCOMMITTED] |
| same, handed to a goroutine | edit refresher `drain` holds it for an unbounded number of 100-file steps | — | Released on finish or Close | `editrefresh.go:239-376` |
| `reindex.lock.pid` sidecar | written only by `lockIndex` (pid, cmd, start) | read by `lockHolder` | Falls back to the content of `reindex.lock`, which is empty, giving "holder unknown". auto-index, watch and the refresher write no sidecar | `indexlock.go:72-80,84-108` |
| `reindex.pending` (flag) | written by auto-index when locked out or at the slice cap | consumed by auto-index (start of each pass), watch (1 s ticker, `lockedRefresh`), edit refresher (shortens throttle) | Interactive `index` does not consume it | `autoindex.go:181,189,198,212`; `watch.go:178-205,337`; `editrefresh.go:128-153` |
| `.graphlume/enrich/enrich.lock` | `enrich` for its whole run | `TryLock`, no wait | Touches `rerun`; the running enricher repeats, up to `enrichPasses=3` | `enrich.go:41-47,163-178,231-348` |
| `audit.lock` | serve audit writer | 500 ms, exponential poll up to 10 ms | Line dropped, `Dropped` counted | `auditfile/auditfile.go:37-43,135-175` |
| `hooks.db` (SQLite) | `graphlume hook` ledger | busy 5 ms | Row dropped (`hookRecord` 250 ms bound) | `hookledger/ledger.go:37-38,116`; `hook.go:18-31` |
| index read from hook / auto-index probe | — | SQLite busy 50 ms; hook wall 2.5 s, under Claude Code's 5 s | Hook passes the call through | `hook.go:26-31`; `autoindex.go:54` |
| `~/.graphlume/registry.lock` | RegisterProject, RecordIndexed, UnregisterProject | 5 s, 50 ms poll | Error; init warns, index ignores | `multirepo/registry.go:235-284` |
| SQLite default | every pooled connection | busy_timeout 10 s | SQLITE_BUSY | `store/sqlite.go:220-224` |
| Other TryLocks (not this area) | `pass.lock` (compiler restore/index), deps.db, semantic fetch | no wait | — | `pipeline/compilerrestore.go:127`, `compilerindex.go:220`, `deps/store.go:136`, `semantic/fetch/fetch.go:326,359` |

**Writers that do not take `reindex.lock`:**
- `migrate` (`commands.go:2339-2346`)
- `doctor --vacuum` (`commands.go:1138-1148`)
- `scip import` (`scip.go:116`)
- the init/setup schema step (`init.go:164-183`, `setup.go:83-98`)

### Background work model

**Git hooks.**
- `hooks install` writes marker-delimited blocks into `post-commit`, `post-merge` and `post-checkout`, never clobbering existing content and inserting before a terminal `exit` (`hooks.go:40,357-435`). `post-checkout` runs only when `$3 == 1`, a branch switch (`:55-57`).
- The body is `(<bin> --project "$(git rev-parse --show-toplevel)" auto-index >/dev/null 2>&1) &` (`:64`). This is a backgrounded subshell, not setsid. The worktree comes from git (`:61-63`).
- `<bin>` is the resolved absolute executable, or bare `graphlume` when the hooks directory is committed in the work tree (`:584-595`).
- **Neither init nor setup installs git hooks.** The only caller of `InstallCommitHook` is `hooks.go:117`.

**auto-index** (`autoindex.go`)
- Hidden command. Logs to `.graphlume/logs/auto-index.log`, rotated at 5 MiB to a single `.1` backup (`:84,235-243`).
- `autoG = cloneForBackground(min(4, max(1, NumCPU/2)), noExternalCompilers=true)` (`:45-47,97`).
- [UNCOMMITTED] slicing parameters (`:20-43,98-101`): batch 100 files, budget 30 s, resolve cap 400, at most 60 slices.
- Per-step backstop `autoIndexPassTimeout` is 10 min, applied only when a committed run exists (`hadRun`). A first build gets no timeout (`:119-134`).
- Committed HEAD instead used a 5-minute timeout on the whole pass (diff, `-autoIndexPassTimeout = 5 * time.Minute`).
- **One pass** (`:106-169`):
  1. Runs `newIndexCmd(autoG).RunE` with `withIndexLockHeld`.
  2. If there was no prior run, it also runs resolve: heuristic plus go/types only (`:145-157`).
  3. Writes `reindex.status` with `timestamp`, `duration_ms` and `status=ok|<error>` (`autorun.go:39-47`).
  4. [UNCOMMITTED] returns `yielded = (failure == nil && remaining > 0)` (`:168`).
- **Loop** (`:174-229`):
  - Takes the lock within 5 s. If locked out, it writes pending and exits 0.
  - Inner loop: removes pending, runs `pass()`. [UNCOMMITTED] If the pass yielded, it breaks without counting a pass (`:190-196`). Otherwise `passes++`, and it repeats while pending exists, up to `maxAutoIndexPasses=3`.
  - Unlocks. [UNCOMMITTED] After a yield it increments `slices`, sleeps 300 ms so a waiter (polling every 25 ms) can take the lock, and re-acquires. At 60 slices it writes pending and exits (`:208-219`).
  - Finally it re-checks pending in case a trigger arrived just as the lock was released (`:221-227`).
- [UNCOMMITTED] **Pipeline side.**
  - `Refresh` diffs, then `incrementalInSlices`. Each 100-file step is its own committed `Incremental`. No new step starts after the budget, but at least one runs (`incremental_slices.go:24-67`).
  - The re-resolve cap writes overflow paths to `.graphlume/resolve.backlog` before the step runs (`resolvebacklog.go:11-35`, `reresolve.go` diff). The backlog is drained by `drainResolveBacklog` while budget remains (`incremental.go:755-763`).
  - A partial pass refreshes health and stats but does not call `StampProducer`/`MarkUpdated` (`incremental.go:764-780`).
  - The bulk check runs before slicing (`incremental.go:740-744`). **In auto-index, any change of at least `max(300, files/50)` files therefore skips slicing entirely.** It becomes `runIndex` plus `resolveAfterRebuild`, both inside the single 10-minute `passCtx` (`autoindex.go:130`, `index.go:103-116`).
  - The `rebuilt` atomic flag is stored (`index.go:110-112`) but never read in `autoindex.go`: it is written at `:99,101` and nothing reads it.

**watch** (`cli/watch.go`; `internal/watch`)
1. Opens the database writable, builds the walker, and starts the watcher. Debounce defaults to 300 ms (`watch.go:49`, `internal/watch/watch.go:53`). On macOS a directory-scan backend sweeps at least every 2 s, adapting so a sweep uses about a twentieth of one core, capped at 30 s (`scan.go:57-65`).
2. Catch-up `lockedRefresh` (`:142-157`) is unbudgeted and has no bulk check, because it passes a nil `g` (`:332`).
3. A 1 s ticker consumes `reindex.pending` (`:179-205`).
4. A batch with more than 200 events (`watchBulkThreshold`) goes to `bulkReindex`: the lock for up to 2 min, then `runIndex(..., nil limiter)`. **No resolve follows**, so the committed run is left with unbound references (`:226-250,293-306`).
5. Smaller batches use `lockedRefresh` (`:257-286`).

**Edit refresher** (inside `serve`)
- Throttled checks: floor 2 s, ceiling 30 s, 10× the last check's duration (`editrefresh.go:76-80`).
- Re-indexes at most 20 files or about 2.5 s inline (`:87-97,255-282`).
- Anything beyond goes to a `drain` goroutine that owns the lock and works in 100-file steps with no time budget (`:285-294,324-376`).

**enrich**
- `spawnEnricher` re-executes the binary as `enrich --detached --project <root>` (plus `--allow-repo-build`), with `Setsid`, lowered priority (`governor.LowerPriority`: nice 10, plus the background band on macOS and the idle I/O class on Linux; the same call lowers `auto-index` and `watch`, never `serve`, and `watch` also takes a soft memory limit the size of the admitted budget, `internal/cli/background.go`), and output to `.graphlume/logs/enrich.log`, which is reset past 4 MiB and refuses symlinks (`enrich.go:389-455`, `enrich_unix.go`).
- Runs indexers with no index lock. It takes the lock only for import (`BeforeImport`) and figure refresh.
- Writes a 5 s heartbeat to its state file. Re-runs projects whose files changed or when the `rerun` marker is set, up to 3 passes with a 5 s settle between them (`:194-210,231-348`).
- `enrich status|wait|stop` subcommands (`enrich_status.go:71,149,186`).

**upkeep** is a hidden, read-only JSON report for the portal: enrichment state, hook installation, watchers from procreg, Claude MCP and status-line checks, and the estate (`upkeep.go:67-134`). Mode is one of `hooks`, `watch`, `hooks+watch` or `none`. It considers only `post-commit` (`:107`).

### Configuration surface
**Precedence** (`config.go:760-835`): settings go defaults, then user config (trusted), then `GRAPHLUME_PROMPT_GROUNDING`, then `.graphlume.yml` (untrusted, `KnownFields(true)`, size-bounded, `:870-905`). Restrictions run separately: OS policy, then environment, then user, then repo, each only tightening (`restrictions.go`; keys at `security/restrict.go:132-136`). The user config path is `$GRAPHLUME_CONFIG_HOME/config.yml`, else `os.UserConfigDir()/graphlume/config.yml` (`:837-852`).

| Key (layer) | Effect | Default |
|---|---|---|
| `project.name` (repo) | Project name | basename of the root (`root.go:388`) |
| `index.include` (repo) | **Replaces** the defaults | `**` |
| `index.exclude` (repo) | **Appended** to the defaults | `.git`, `node_modules`, `vendor`, `target`, `build`, `dist`, `coverage`, `.graphlume`, `*.min.js`, `*.lock`, `testdata` (`:701-705`) |
| `index.language_overrides` (repo) | Glob→grammar, ≤256 entries, last match wins | — (`:269-301`) |
| `index.max_file_bytes` (repo) | Bounded by Validate | `DefaultMaxFileBytes` |
| `index.auto_compact` (repo) | Return free pages after writes | true |
| `languages`, `capabilities` (repo) | Filters | `[code]` |
| `context.max_*` (repo) | Context budgets | 20 files, 100 symbols, 5000 lines, depth 3 |
| `mcp.profile` (repo) | minimal, standard, full, compact or frontdoor | `minimal` (`:713`). The agent args written by init use `compact` (`init.go:319-329`); setup uses `standard` (`setup.go:48`) |
| `architecture`, `policy`, `workspaces`, `estate`, `restrictions` (tighten only), `deps` (lower only) (repo) | Declarative | — |
| `semantic:` (repo) | Ignored, with a warning | (`:1140-1142`) |
| `accuracy.mode` (user) | fast, auto or exact | `auto` |
| `accuracy.enrichment` (user) | background or foreground resolve | background (`enrich.go:62`) |
| `accuracy.indexers.provision` (user) | never, prompt or auto | `prompt` |
| `.runner`, `.containers`, `.repo_builds`, `.languages`, `.timeout`, `.max_parallel`, `.node_heap_mb`, `.container_memory`, `.container_cpus`, `.mount_local_artifacts`, `.declined` (user) | What may execute | native, 10 min, `clamp(NumCPU/2, 2, 4)` (`:716-745`) |
| `semantic` consent, `serve.stateless`, `audit.max_mb`/`max_backups`/`retention_days`, `prompt_grounding.*`, `allow_edits`, `estate`, `workspaces[].repo`, `deps` (user) | — | audit 100 MB |

**Environment variables:**
- `GRAPHLUME_ENRICH`, `CI`, `GRAPHLUME_IN_CONTAINER` (enrichment decision)
- `GRAPHLUME_MEMORY_LIMIT`, `GOMEMLIMIT` (memory limit)
- `GRAPHLUME_PROFILE_DIR` (`profile.go:14`), `GRAPHLUME_RESOLVE_PROFILE` (`resolve_profile.go:18`)
- `GRAPHLUME_CONFIG_HOME`

User config writes (declined, consent, container languages, repo builds) go through a yaml.Node round-trip with temp-file and rename (`declined.go:122-158`). There is **no inter-process lock** on this read-modify-write, so two concurrent inits could lose an entry (unverified in practice).

### Multi-repo and workspace model
- **Home registry** `~/.graphlume/registry.json`, guarded by `registry.lock` (5 s) and written atomically (`multirepo/registry.go:26-28,165-284`).
  - `RegisterProject` is called by init (`init.go:187`) and the ui hub (`ui_hub.go:89`).
  - `RecordIndexed` runs after every incremental and full index (`index.go:258,627,789-802`).
  - `UnregisterProject` is called by clean (`clean.go:463`).
  - `clean --all` iterates over the registry.
- **Federation:** `system` opens member indexes read-only and joins outbound HTTP calls to endpoints and shared tables. Nothing is merged. Exit 2 when a member is missing (`system.go:20-75`, `multirepo/doc.go`).
- **`workspace`:** `detect`, `list`, `links`, and `sync`, which exports member facts into `<root>/.graphlume/workspace.db` (`workspace.go:20-87`, `workspace_sync.go:29-31,113-211`).
- **`--workspace <name>`** (monorepo sparse scope) only appends excludes for sibling members (`workspace_scope.go:23-53`). It is not persisted in the index: neither the index path nor auto-index records it (searching `internal/cli/index.go`, `autoindex.go`, `watch.go`, `editrefresh.go` and `internal/registry` finds no persistence).

### Observability
- **`--trace-file`:** `phasetrace.Enable(cmd.CommandPath())` in pre-run. Written in the `executeRoot` defer whether the command succeeded or failed (`root.go:183-185,537-543`). The lock wait is a phase (`indexlock.go:52`) and resolve phases are traced (`resolve.go:245,324`). The disabled path is one atomic load (`phasetrace.go:5-10`).
- **`--pprof`:** cpu, heap, heap-peak, block or mutex profiles go to `graphlume-<kind>.pprof` and are flushed on exit; heap-peak samples the live heap (`/gc/heap/live:bytes`) every 20 ms and keeps the heap profile of its largest value (`pprof.go:26-70`, `root.go:544-548`).
- **`observe`:** an slog logger at warn level, debug under `-v`, JSON under `--json`; the human handler is used on a terminal (`root.go:322-335`). The OTLP/stdout telemetry is off by design (`observe/telemetry.go` header). **`observe.Init` has no caller outside tests anywhere in the repo**, so metrics and spans are never exported from the CLI.
- **State files:** `reindex.status`, `enrich/state`, `logs/auto-index.log` (5 MiB, one backup), `logs/enrich.log` (4 MiB), procreg entries under the user config `run/` directory (`procreg.go:42-47`).

### Invariants and their tests
| Invariant | Test |
|---|---|
| One writer; a second index/resolve refuses or serialises | `index_safety_test.go:31,94` |
| Readers answer while the write lock is held; the lock wait honours cancellation; a writer/reader storm leaves a valid index | `edge_concurrency_test.go:56,102,122` |
| The holder is named | `locks_test.go:13` |
| Incremental converges with a full build | `convergence_test.go:84` |
| Sliced incremental equals unsliced; the budget keeps progress; bulk threshold; backlog round-trip | `pipeline/incremental_slices_test.go:16,47,94,121,145` [UNTRACKED] |
| auto-index runs index and resolve, and status reports the last pass | `autoindex_test.go:20,44,85` |
| A large edit finishes in the background | `editrefresh_bg_test.go:20` |
| Watch bulk holds the lock | `watch_bulk_test.go:16` |
| Background enrichment only where a process can outlive the command; a second enricher does not start | `enrich_test.go:18,87`; `detached_test.go` |
| The spinner never writes to non-terminal output | `activity_test.go:14,38` |

**Gap:** no CLI test references `maxAutoIndexSlices`, `autoIndexBudget`, `refreshBatch`, `bulkRebuild`, `resolveAfterRebuild`, `files_remaining` or `reindex.pending` (searched with grep over `*_test.go`).

### Failure modes and risks
1. **Non-convergence, committed HEAD.** The whole auto-index pass ran under a 5-minute timeout. A larger update was cancelled and rolled back, and every trigger started it again from the beginning. The uncommitted slicing fixes this for medium changes.
2. **Non-convergence moved, uncommitted.** Changes at or above `max(300, files/50)` go to the bulk path. There, `runIndex` and resolve run inside a single 10-minute `passCtx` (`autoindex.go:130`). On a large repository, a branch switch whose rebuild exceeds 10 minutes is cancelled, the run aborted (`index.go:416-420`), and the same thing happens on every trigger. Slicing never engages for those changes.
3. **Status reports success while work is left.** A yielded slice writes `status=ok` (`autoindex.go:167`, `autorun.go:40-45`). `status` shows neither remaining files nor `resolve.backlog`, and the run's `MarkUpdated` is withheld (`incremental.go:764-780`).
4. **Remaining work stalls until the next trigger.** If a slice cannot re-take the lock within 5 s (for example enrichment import, which can wait 4 × 30 s, or an interactive index), auto-index writes pending and exits. Only watch, serve and auto-index consume pending; interactive `index` does not. Without a watcher or server, the remainder waits for the next git event. The slice cap (60, about 30 minutes) has the same effect.
5. **The resolve backlog is honoured only by sliced runs.** `BacklogDir` is set only when `refreshBatch>0` (`index.go:728-731`). `index`, `watch` and the edit refresher ignore `resolve.backlog`, so it is drained only by a later auto-index. Whether `runIndex` clears it is unverified.
6. **Watch bulk path leaves references unbound.** More than 200 events triggers `runIndex` with no resolve (`watch.go:226-234`). A watch incremental that times out on the lock writes no pending flag (`:258-263`).
7. **Memory limit after the bulk fallback, uncommitted.** `tryIncremental` has already applied 768 MiB (`index.go:182`, `memlimit.go:84-99`). The following `runIndex` cannot lift it for source above 64 MiB, even though the measurements in `memlimit.go:35-42` show about +11% wall time with no lower peak at that size.
8. **Lock holder reporting.** No `.pid` sidecar is written by auto-index, watch or the refresher's drain, so `doctor --locks` says "holder unknown". After a crash the sidecar is stale and names the wrong pid.
9. **Unlocked writers.** `migrate`, `doctor --vacuum`, `scip import` and the init/setup schema step write without `reindex.lock`.
10. **Clean can remove a running pass.** `auto-index` is not in procreg, so a project clean can `RemoveAll .graphlume` under it.
11. **`--workspace` is not persisted.** A hook-driven auto-index uses the full exclude set, so it may re-add every excluded member, which would trigger a bulk rebuild of the whole repo. This is inferred from the code, not reproduced.
12. **Smaller inconsistencies:**
    - `init --json` exits before doing any work.
    - setup does not register the project and defaults to profile `standard`; init uses `compact`; the config default is `minimal`.
    - The `rebuilt` flag is never read.
    - The refresher's drain holds the lock with no budget.

### Questions for a reviewer
1. Should the bulk-rebuild path inside auto-index run without the 10-minute backstop, or be refused in favour of slicing? As it stands, slicing covers only about 101–299 changed files on repositories under 15k files.
2. Should a yielded slice record `status=partial` with a remaining count in `reindex.status` and `status`, and should `resolve.backlog` be visible there?
3. Should every holder of `reindex.lock` write the `.pid` sidecar, possibly by moving it into `lockWithin`?
4. Should `migrate`, `doctor --vacuum` and `scip import` take `reindex.lock`?
5. Should watch's bulk reindex run resolve, and should a lock timeout in watch write `reindex.pending`?
6. Should interactive `index` drain `resolve.backlog` and consume `reindex.pending`?
7. Should `--workspace` be persisted (in the run or config) so that background passes keep the same scope?
8. Should auto-index register in procreg so that `clean` and `ps` see it?
9. Should the default MCP profile be one value across init, setup and the config default?
10. Is `observe.Init` meant to be wired to a flag, or should the exporters be removed?

---

## 8. Capabilities and outputs

All paths are relative to `/Users/satyendra/Documents/AI-TOOLS/graphlume/internal/`. Every claim comes from code I read. Anything I did not confirm is marked "unverified".

### Purpose

`internal/capability` holds the query layer: it answers the questions an agent asks of the index. It "neither parses, nor writes, nor owns a schema" (capability/capability.go:1-8). Capabilities get two narrow read interfaces:
- `Registry`: `FindSymbolsByName`, `LoadSymbolIndex`, `ResolutionStats` (capability.go:52-56).
- `Graph`: `Traverse`, `Neighbours` (capability.go:64-68).

None of them implements its own BFS (capability.go:58-63). `capability.Deps` memoises the hydrated symbol index per run ID, and `Freshen(stamp)` invalidates it after an in-place incremental update (capability.go:105-148).

Each report includes a `Completeness` block built by `NewCompleteness`. That constructor always appends the lower-bound caveat and the dynamic-dispatch caveat, plus a sentence on resolution counts. A run with zero references is reported as unknown coverage, not as 100% (completeness.go:148-187).

Confidence tiers are exact, high, medium and low. In graph traversal they cost 1, 2, 5 and 13. An unknown or empty confidence costs the same as low (graph/cost.go:35-61).

### Capability table

| Capability | Question | Reads | Trusted tiers (default) | Entry (file:line) |
|---|---|---|---|---|
| impact | What breaks if I change X? | Incoming CALLS/INSTANTIATES/REFERENCES/DEPENDS_ON/READS/WRITES; IMPLEMENTS/EXTENDS walked separately as dispatch | ≥ medium (`DefaultMinConfidence`); low is counted in `LowConfidenceHidden` | capability/impact/impact.go:548, 591 |
| impact.AnalyzeDiff | Blast radius of a git diff | Changed paths to seed symbols, then impact per seed; stale-index unknowns | ≥ medium; at most 200 seeds | capability/impact/fromdiff.go:26, 295 |
| tests | Which tests cover X? | Incoming CALLS/INSTANTIATES/REFERENCES/TESTED_BY, plus dispatch, naming and co-location | **No floor**: `withDefaults` leaves MinConfidence empty | capability/tests/tests.go:288-296, 317 |
| testgap | Which reached symbols are untested? | impact report joined with tests per symbol | impact floor; examines at most 200 | capability/testgap/testgap.go:56, 198 |
| deadcode | What has no caller? | `UnreferencedSymbols`: no incoming non-CONTAINS, non-self edge of **any** confidence; plus an FTS text check | Not graded on edges; `likely` or `possible` | capability/deadcode/deadcode.go:320; registry/structure.go:115, 175 |
| hotspots | Which files are churned and large; which co-change without an edge? | git history, file sizes | n/a (history) | capability/hotspots/hotspots.go:107-110, 184 |
| ownership | Who has context on the blast radius? | impact.Report, git authorship per reached file | inherits impact | capability/ownership/ownership.go:69-70, 344 |
| knowledge | Bus factor per directory | git history | n/a | capability/knowledge/knowledge.go:132-135, 286 |
| communities | File clusters by relationships | file-to-file links (label propagation in analyze/cluster) | ≥ medium; at most 250k links | capability/communities/communities.go:79-97, 283 |
| coverage | Parse a coverage profile | Go cover, LCOV, Cobertura, JaCoCo | n/a | capability/coverage/coverage.go:44-266 |
| architecture | Does the code obey declared components and rules? | All edges, `arch.Model` globs; data-reachability walk | Caller's choice. **CI and policy pass `low`** | capability/architecture/architecture.go:160; data.go:66-69 |
| dryrun | What does this in-memory patch break? | Parsed patch vs. indexed definitions; incoming CALLS ≥ medium; optional Go typecheck with overlay | ≥ medium | capability/dryrun/patch.go:66, 287-298; typecheck.go:40 |
| move | Can this Go declaration move file-to-file safely? | Go AST only | n/a (syntactic, refuses otherwise) | capability/move/move.go:144 |
| rename | Where must a rename edit, and may it? | Incoming edges of every kind, no floor, plus the definition | Edits only at exact (default) or high (minimum) | capability/rename/rename.go:23-42, 141, 227 |
| partition | Can targets be worked on independently? | Same file, CALLS and WRITES (fetched at low; only exact/high couple) | Couples on exact/high; weaker edges mark `independence_unproven` | capability/partition/partition.go:161, 300-315 |
| planchange | Ordered refactor plan | impact, tests; at most 24 caller probes | ≥ medium | capability/planchange/planchange.go:79-90, 97; dryrun.go:123 |
| redirect | Generated file to its source | generated-file headers (migration 0003) | path matching; ambiguity listed | capability/redirect/redirect.go:123 |
| reviewbrief | Review order of changed symbols | exact direct callers, churn, tests at floor, policy violations; lexicographic, no weights | exact for callers | capability/reviewbrief/reviewbrief.go:107, 154 |
| runtime | What actually ran? | OTel spans vs. endpoints, symbols, tables; match kinds `code-attribute`/`route`/`table`/`name` | heuristic, labelled per match | capability/runtime/runtime.go:47-54, 101 |
| supplychain | SBOM; are advisories affected and reachable? | manifests, lockfiles, user-supplied OSV, import sites, references | Exact mapping needed to claim `not_imported` | capability/supplychain/report.go:169; reach.go:16-31, 530 |
| tracelookup | Stack trace to symbols and tests | parsed frames, longest path-suffix match, Java via class | Ambiguous matches left unresolved | capability/tracelookup/tracelookup.go:188-197 |
| missed | Blindspots | unresolved calls, untested critical code, unmapped endpoints, orphan tables, missing config, unparsed files, runtime routes; at most 50 per kind | mixed | capability/missed/missed.go:20-31, 50, 167 |

### impact

Code: capability/impact/impact.go.

1. Split `opts.Kinds` into caller kinds and subtype kinds (IMPLEMENTS/EXTENDS) (790). Defaults are depth 3, 2000 nodes, 200 evidence-bearing direct callers, floor medium (133-162).
2. Run one incoming `graph.Traverse` over the caller kinds. Depth 1 goes to Direct and depth ≥2 to Indirect, in cost-first order with no re-sort (614-678). A node ID with no symbol row is kept as `symbol#N` rather than dropped (650-657).
3. `expandDispatch` (854) lists implementers in a separate `Dispatch` list. It never puts them in Direct, and it merges its truncation into the report's.
4. `collectUnknowns` (1127) emits these kinds (355-404): dynamic_dispatch, unexpanded_frontier, unresolved_references, below_confidence_floor, unbound name, name elsewhere, stale_index, unindexed_changes, vendored_changes, path_space.
5. `countHiddenByFloor` (1229) re-walks without the floor to count what the floor hid. This roughly doubles cost (documented at 81-92).
6. Risk score (risk.go:102-121), in points:
   - exported: 25
   - direct callers: 5 each, capped at 25
   - indirect: 1 per 5, capped at 20
   - no tests: 20
   - convention-only tests: 10
   - tests present: −10
   - truncated: 10
   - dynamic unknown: 10
   - dispatch reach: 10
   - moderate at ≥25, high at ≥60
   
   `observed_tests` counts any test symbol in the reached set at any depth (risk.go:269-279).

### tests

Code: capability/tests/tests.go.

Signals, strongest first: `graph` > `interface_dispatch` > `naming_convention` > `co_location` (82-103). The steps:
1. Incoming traverse over CALLS/INSTANTIATES/REFERENCES/TESTED_BY, depth 4, 5000 nodes (63-72, 300-310, 360-397). Reached nodes that pass `capability.IsTestSymbol` become graph hits. The confidence recorded is the path minimum.
2. `addDispatchHits` (742): tests that reach a supertype method, up to 3 supertype hops (718).
3. `addNamingHits` (496): ten prefix probes, at most 50 hits each (73). The match is low confidence, or medium for an exact conventional name in a test path (510-520).
4. `addColocationHits`: only the sibling test file, always low (522-560).
5. An accumulator merges these per test symbol, so a test found by several signals counts once (352). An empty result sets `Untested`.

### deadcode

Code: capability/deadcode/deadcode.go.

1. Page through `UnreferencedSymbols`, 2000 per page with a 200k-row scan budget (303-311). "Unreferenced" means no incoming edge of **any** confidence except CONTAINS and self-edges (registry/structure.go:115, 160-172). A low edge therefore keeps a symbol alive. That errs toward missing dead code (false negatives), not toward false dead-code findings.
2. Languages that record definitions but no references are skipped rather than judged (343-358).
3. `grade` (676-711): any of these reasons demotes a candidate to `possible`: exported, export status unknown, an unbound reference with the same name, overrides, partial parse, route-handler name, event consumer.
4. Keep the top N, where the shortlist is min(max(limit×40, 400), 4000) (543-550).
5. `verifyAgainstText` (575): a candidate whose name appears outside its own definition becomes `possible` (`name_appears_elsewhere`). Nothing is ever `exact`.
6. The test-only finding is opt-in and separate (testonly.go).

### Rename and move editing safety

**rename** (capability/rename/rename.go)
- `Collect` (141) gathers every incoming edge with no floor, plus the definition site.
- `Refusals(floor)` (227-257) raises any floor below `MinFloor` (high) up to high. The default floor is exact (23-27). It refuses when:
  - references were truncated (more than 2000 sites);
  - a collision exists;
  - any site is below the floor;
  - any file is not in the index.
- Any one refusal blocks the whole rename.

**edit** (edit/editor.go, the only package that writes source)
- `Prepare` compares `HashBytes(file)` with the indexed `ContentHash` (around 196) and locates each site.
- `locateIn` takes a lone whole-word occurrence on the line. With several occurrences it needs a column hint where byte and UTF-16 offsets agree, otherwise it returns `ErrAmbiguous` (locate.go:205-245).
- `CommitChecked` (396):
  - takes an `O_EXCL` lock file `.graphlume-edit.lock`, which is never stolen (`ErrLocked`, 445-462);
  - writes an `O_EXCL` temp file and fsyncs it;
  - re-reads the target right before rename and requires bytes equal to the prepared "before", otherwise `ErrStale` (506-552);
  - renames, fsyncs the directory, and rolls back every prior file on error or on a failed `check`.
- Files over 8 MiB are refused (25). Symlinks and paths outside the root are refused (tests at editor_test.go:140, 226, 402).
- The CLI rename uses plain `Commit` with no post-write build check (cli/rename.go:380). Afterwards it runs `FindLeftovers` (up to 50 hits in 500 files), and the user must review those by hand (cli/rename.go:418-444; rename/leftovers.go:31-34).

**move** (capability/move)
- Purely syntactic, Go only, within one package. It refuses on: methods, iota groups, init functions, cgo or generated files, differing build constraints, init-order risk (move.go:1-20).
- `selfcheck.go` re-tokenises all four files and proves the only difference is the planned one.
- The CLI typechecks pre-write via `go build -overlay` and re-checks with `CommitChecked` (cli/move.go:98, 277-285).

### verify and compile (task contracts)

**compile.CompileWith** (compile/compile.go:243). No model, no network, no clock (18-48).
1. Rank pack items with a total order: relevance, path, name, kind. Cut to 12 items; config keys get at most a quarter of the slots (195, 290-330).
2. `gatherReach` through the optional Impact port.
3. Emit Scope, OutOfScope (from `pack.Excluded`), Constraints (architecture port), Acceptance, Risks, Unknowns, BlastRadius, Tests and ImpactFloor/Hidden. Anything without evidence is dropped at the exit filter.
4. A failed port is a hard error, never a thinner contract (240-242).

**verify.Verify** (verify/verify.go:451) answers four contract questions plus four diff questions A–D (318-327).
- Standing is **fact** only for exact confidence or for directly observed facts (`standingFor`, 1054-1058). Everything else is a **lead**.
- Disposition values (103-140): `fail` (any fact, exit 1), `advisory` (leads only, exit 0), `unverified` (nothing to check, exit 2), `pass`.
- `WithMinConfidence` can only raise the floor (410-418).
- An edit to an out-of-scope file is a fact with high severity (555-566).
- A policy violation in the diff is a fact only if it is error-severity **and** exact (diffcheck.go:604-608).
- At most 200 reach lookups (diffcheck.go:263).
- `prewrite.go` runs a Go syntax check; other languages come back `unverified_language` (32-42).

### Policy and SARIF

**Rules** (policy/policy.go:56-62): `max_blast_radius`, `no_new_cycles`, `architecture`, `contracts`, `max_out_degree`, `forbid_edge`, `acyclic_packages`. Severity defaults to error (44-51).

The config is treated as untrusted: it is data only, with repo-relative paths (policy.go:12-20).

**Evaluation** (policy/check/check.go:124). `Failed()` is true for any error-severity violation, whatever its confidence (84).
- `no_new_cycles` reports every cycle that has at least one dependency evidenced in a changed file. This is a documented superset of "new", since there is no base index. Floor medium, at most 20 cycles (cycles.go:19-24, 60-80).
- `forbid_edge` and `acyclic_packages` default to a medium floor (rules.go:380, 455).
- `max_blast_radius` filters on the floor; truncation can prove a fail but never a pass (blast.go:20-33).

**SARIF** (report/sarif.go:122-212). Output is sorted for determinism. The level is mapped from **severity** only: high→error, medium→warning, anything else→note. Confidence goes into `properties.confidence`. Findings with no location are reported as a run-level notification. The policy CLI maps error→"high" and warning→"medium" (cli/policy.go:410-438).

### Supply chain

Code: capability/supplychain. No network and no embedded advisory data (doc.go:1-20).
1. Read declared components from manifests and lockfiles. Each gets a version state: pinned, locked, range, unpinned or unresolved (declared.go).
2. Match OSV records. A comparison that cannot be made is `could_not_compare`, never "not affected" (match.go:20-28). Gradle components match Maven advisories (match.go:10-19).
3. Reachability (reach.go:530-586):
   - No import sites: `not_imported` is claimed only when the ecosystem has importable indexed files **and** the package-to-import mapping is exact. Otherwise the state is `import_use_unknown`.
   - Import sites exist: Go advisories narrow to the vulnerable packages (`reachGoPackages`, 673). Python (780) and Rust (840) bind symbols. Everything else is `imported_symbol_use_unknown`.
4. For gating, unknown ranks the same as imported (reach.go:33-35).

### Other output packages

- **graph primitives**: `Traverse` (graph/traverse.go:164) is a level-synchronous BFS. Each node records its minimum path confidence and path cost. Only a route at the same depth can improve a node's provenance (240-275). Results are truncated with a reason on node cap, depth limit and hub pruning (277-318). Other limits:
  - Default depth 3 and 1000 nodes (traverse.go:18-21).
  - `NeighboursDetailed` caps at 50k (neighbours.go:57-103, 181).
  - `Paths`: default 10, node cap 100k, at most 4 waypoints (paths.go:14, 22, 232).
  - Hub pruning is off by default; the minimum hub degree is 50 (hubprune.go:34).
  - The CSR in-memory variant mirrors this (csr.go:356-518).
- **diffgraph**: compares two runs by content identity, never row IDs. Symbol identity is (path, fqn, kind, ordinal); edge identity is (src, dst, kind). Position is an attribute, so a symbol that moves is not "removed and added" (diffgraph/doc.go). Up to 200 per section and 3 evidence sites (diff.go:16-18).
- **diffguard**: tree-sitter rules AST001–AST005 (diffguard.go:25-29). AST004 flags in-degree ≥5 with no test changed (527-535). Whether that in-degree is confidence-filtered is unverified.
- **taint** (taint/taint.go): finds CALLS paths from bound handlers or ServeHTTP to name-matched sinks, cut by sanitizer name prefixes (69). Path confidence is capped at high (`Ceiling`, 196); text-matched sinks are capped at medium (496). Defaults: depth 8, 2000 states per source, 1000 sources (147-156, 247). I found no edge floor in the walk, so low edges look traversed (unverified).
- **stacktrace**: parsers for Go, Java/Kotlin, Python and V8; 256 KiB input cap (stacktrace.go:40).
- **trace**: OTLP-JSON or Jaeger-UI export; at most 500k spans; no sampling (trace.go:195-269).
- **lsp**: `RunLSPBridge` (lsp/bridge.go:75) asks language servers for definitions and rewrites heuristic CALLS/REFERENCES edges to exact (Python: pyright gives high, others medium) (425-436). At most 1000 queries with a 45s timeout (80-85). Multiple locations downgrade to medium (502). Repo-build servers need `--allow-repo-build` (139-142).
- **export**: DOT, GraphML, JSON, CSV, SVG (export.go:34-38). Direction comes from From/To. A format that cannot hold confidence declares itself `Lossy()` (12-18, 48-51).
- **docs**: deterministic, cited diagrams; at most 96 nodes (diagrams.go:79).
- **compress**: deterministic output shortener (pipeline.go).
- **prune / slice**: strip function bodies; slice adds do-not-read classification with a 250 KiB fixture cap (slice/denylist.go:32).
- **deps**: deps.db of signatures for directly pinned, imported third-party packages (deps/doc.go).
- **diffmini**: compacts a unified diff for agent prompts.

### Invariants and the tests that pin them

- Confidence is the minimum along the path and never resets; a cheaper proven path outranks a shorter guess: graph/traverse_test.go:257, 283, 309, 456; cost_test.go:9-45.
- Truncation is always declared: traverse_test.go:122, 140, 155; impact/certainty_test.go:22.
- The floor is applied by default, stated in the report, and decided in one place: impact/floor_test.go:67, 119, 172, 247.
- Dispatch stays separate from callers and respects the floor: impact/dispatch_test.go:46, 153, 205.
- Deadcode grading and text demotion: deadcode_test.go:95, 283, 344, 441.
- Rename floor defaults to exact and never goes below high: rename_test.go:97, 117.
- Edit safety (stale-file rollback, symlinks, lock not stolen, size limit): editor_test.go:165, 287, 368, 402, 600, 646.
- Move has fuzz and sweep tests (move/fuzz_test.go, sweep_test.go). captest drives the real SQLite schema, not fakes (captest/captest.go:1-22).

### Risks and questions for a reviewer

1. **The policy architecture rule fails CI on low-confidence edges.** `cli/policy.go:212` and `cli/ci.go:91` call `architecture.Check(..., model.ConfidenceLow)`. `policy.ArchRule` has no MinConfidence field (policy.go:163-165). `archViolations` assigns the policy severity, error by default, whatever the edge confidence (policy/check/check.go:262-276). `Failed()` ignores confidence (check.go:84). So an edge that docs/accuracy.md puts at 0–2.8% precision (impact.go:47-50) can fail a build, which contradicts verify's fact/lead rule.
2. **SARIF level ignores confidence.** A medium or low edge can show as SARIF `error` (sarif.go:203-212; cli/policy.go:421-431). Confidence is only a property, which code-scanning UIs do not use for gating.
3. **tests has no floor by default** (tests.go:288-296). A test reached only through low edges is still labelled `graph`, the strongest signal (rank 4), with low confidence attached. Any consumer that keys on `Strongest == graph` overstates coverage. testgap's proven/convention split depends on this signal (testgap.go doc).
4. **`IsTestSymbol` accepts a name match alone** (testfiles.go:128-133). A production function named `TestConnection` in a non-test file that is reached in the graph would count as a covering test and also earn the risk −10 (risk.go:269-279).
5. **LSP marks its own heuristic matches as exact.** `lookupTarget` falls back to a unique name in the file, then to an enclosing range (bridge.go:283-320). The resulting edge is still marked exact with source=compiler. This promotes edges into the tier that rename (unattended edits) and verify (CI fail) trust. How the column is chosen for each query is unverified.
6. **Rename has no post-write compile check** (cli/rename.go:380 uses `Commit`, not `CommitChecked`). Unbound references are not sites, so they are surfaced only by the leftover text scan after the write. Also, a lone whole-word match on a site line is taken without checking the column (locate.go:210-212).
7. **verify's "fact" for out-of-scope edits rests on `pack.Excluded`.** That list comes from the context engine's ranking, which is heuristic. Is it right to block CI with exit 1 on a heuristic exclusion?
8. **impact's floor-hidden count costs a second traversal** (about 2×). The `observed_tests` factor counts tests reached at any depth through medium edges.
9. **taint** appears to walk low edges (unverified). Its sinks and sanitizers are matched by name, so a function named `validate…` silently cuts a real path (taint.go:69).
10. **Deadcode** depends on an FTS text check covering every file. Files the index holds no text for are a gap; whether `likely` rows account for them is unverified.
11. **Traversal provenance favours the first route to reach a node.** A node first reached at a shallow depth by a weak edge keeps that weak confidence, even when a deeper proven path exists (traverse.go:250-258). The report can therefore look weaker or stronger than the best evidence, and depth beats cost across levels.

---

## 9. Cross-cutting invariants

These invariants span more than one section. Each row names the code that
enforces it and the test that pins it. The detailed citations are in the
sections listed.

| # | Invariant | Enforced by | Pinned by | Sections |
|---|---|---|---|---|
| I1 | `exact` only with a compiler source | SQL CHECK (`0001_schema.sql:205`), `Edge.Validate` (`model.go:322`), commit gate (`registry.go:~545`), `UpgradeEdges` validation; only constructor `scip.Relation.Edge` (`scip/facts.go:80-93`) | `TestSQLCheckAlsoRejectsExactNonCompiler`, `TestNeverClaimsExact`, `TestUpgradeEdgesRefusesUnprovenExact` | 2, 5 |
| I2 | Confidence is never lowered by an upgrade; prior provenance written once | `upgrade.go:96-112` | `TestImportNeverDowngrades`, `TestReimportIsANoOp` | 2, 5 |
| I3 | Readers see exactly one committed run | partial unique index (`0001:932`), `CurrentRun` | `registry_test.go` atomic swap tests | 2, 4 |
| I4 | One writer at a time | `reindex.lock` flock (`indexlock.go`, `flock_unix.go:21-36`); SQLite single writer | `index_safety_test.go:31,94` | 2, 7 |
| I5 | Incremental update equals a full build plus resolve (edges) | re-resolve selection (`pipeline/reresolve.go`) | `TestIncrementalEquivalence` (`reresolve_equivalence_test.go:382`); sliced variant **(uncommitted)** | 4 |
| I6 | A reference bound into a replaced or deleted file never points at nothing | reset before cascade (`replace.go:~287-317`) | `registry_test.go` stale-edge removal | 2, 4 |
| I7 | Repository content is untrusted | walker (no symlink following, FIFO refusal), strict config decode, redaction before FTS, SOURCE EVIDENCE framing | walker, fuzz, redaction, framing tests | 3, 6 |
| I8 | Failure is reported, not hidden | `UNKNOWN`/`UNRELIABLE`/`INCOMPLETE` lead words, `Completeness` block, declared truncation | `bytecap_test.go`, `traverse_test.go:122-155` | 6, 8 |
| I9 | Output is deterministic | sorted walk, ordered writer, registry digest (`digest.go`) | `TestDeterministicAcrossRuns`, `digest_test.go` | 2, 3, 4 |
| I10 | The hook fails open | every error is a passthrough (`hookrouter/types.go:1-9`), 2.5 s wall limit | `hook_test.go:253` | 6 |

### Consistency boundaries (where a reviewer should look first)

| Boundary | What is atomic | What is not |
|---|---|---|
| Full build | Publishing the staging run (`CommitRun`, one transaction) | Resolution happens **after** publish (`cli/resolve.go`), so readers can see an edge-less run between `index --full` and `resolve`. The comment at `pipeline/resolve.go:248-250` says otherwise. |
| Incremental, per file | `ReplaceFile` alone | Analysis, generated_from, schema_columns and references are separate transactions (`incremental.go:444-470`, verified). A crash in between leaves the new content hash with no references, and the next `Diff` sees the file as unchanged **(analysis)**. |
| Incremental, per pass | Nothing | `StampProducer`/`MarkUpdated` only at the end of a complete pass. |
| Re-resolve | `ResetFileResolutions` | `Resolve` commits in batches; a crash leaves `pending`, which self-heals. |
| MCP tool call | Nothing: each query autocommits | No read snapshot per answer. Only cursors detect a mutation between pages. |
| Enrichment | Each `UpgradeEdges` / `MarkCompilerResolutions` transaction | `MarkRuledOut`/`MarkInstalledCopy` autocommit per chunk of 500. |

### Lock and wait summary

| Waiter | Wait on `reindex.lock` | On timeout |
|---|---|---|
| `index`, `resolve` (lockIndex) | 30 s | Error naming the holder |
| auto-index | 5 s | Writes `reindex.pending`, exits 0 |
| MCP edit refresher | 2 s | Answers stale with `Busy` |
| watch | 2 min | Logs a warning; no pending flag |
| enrich import | 4 x 30 s | "busy" error for that import |
| hook | none (SQLite busy 50 ms) | Passthrough |

Writers that do **not** take `reindex.lock`: `migrate`, `doctor --vacuum`,
`scip import`, and the init/setup schema step (section 7).

---

## 10. Uncommitted work (working tree, not in HEAD)

The user has not yet decided on the scaling approach. This work is described
so a reviewer can judge it; it is not a shipped design.

| Piece | Where | What it does | Reviewer concerns (from sections 4 and 7) |
|---|---|---|---|
| Time-sliced update | `pipeline/incremental_slices.go:24-68` (`incrementalInSlices`) | Splits non-Same changes into steps of `Batch` files; stops starting steps after `Budget`; reports `Remaining` | Each step is a full `Incremental` with its own re-resolve; readers see a non-equivalent graph between steps; producer stamp withheld until done (livelock risk after a binary upgrade) |
| Parse-ahead | `incremental_slices.go:86-168` | Up to `min(4, NumCPU)` parse workers, window `workers*3`; writes stay serial and ordered | Memory bound by window size |
| Bulk-change threshold | `incremental_slices.go:173-206`; `cli/index.go:99-116,836-851` | `countWork >= max(300, files/50)` returns `ErrBulkChange`; CLI rebuilds then resolves | Live for interactive `index` too; under auto-index runs inside one 10-minute context, so a large rebuild can loop forever |
| Per-step re-resolve cap and backlog | `pipeline/reresolve.go` (`resolveLimit`, ~:396-468), `pipeline/resolvebacklog.go` | Round 0 selection over the cap is written to `.graphlume/resolve.backlog` before resets; `!gotypes` header defers the type check | Cap bounds resets, not resolution (all `pending` are bound); backlog is not first despite the comment (`reresolve.go:263` vs `:399`, verified); not keyed by run; `maxAncestryRounds` ignores the cap |
| Backlog drain | `incremental_slices.go:211-270` | After all files are applied, re-resolves the backlog within the remaining budget | Only auto-index sets `BacklogDir`; `index`, watch and refresher ignore it |
| auto-index slicing | `cli/autoindex.go:20-43,174-229` | Batch 100, budget 30 s, cap 400, 60 slices, 10-minute per-step backstop, 300 ms lock hand-off | Status reports `ok` while work remains; `rebuilt` flag never read |
| CLI plumbing | `cli/root.go:75-92,113-117`; `cli/index.go:705-745`; `cli/watch.go:332` | Global slice fields; `refreshIndex(..., g)` nil-safe; watch passes nil | No CLI tests for the new knobs |

Tests: `pipeline/incremental_slices_test.go` (equivalence with Batch=1, Cap=1;
budget keeps progress; bulk threshold; backlog round-trip). The pipeline,
registry and store suites passed in this session; the CLI suite and a real
measurement on the pulse repository were **not** run.

---

## 11. Known failure: the pulse repository

The full table is in `docs/scaling-challenges-for-architect-review.md` section 2.

| Fact | Value |
|---|---|
| Files / symbols / edges | 33,428 / 373,101 / 574,460 (6.9% compiler-proven) |
| References | 2.1M (538k resolved, 462k ambiguous, 1.08M unresolved) |
| `index.db` | 1.6 GB, WAL 200 MB |
| Pending change | 1,554 untracked files, 8 modified, 1 deleted |
| Auto-index | 12 passes, 0 successes, each cancelled at the 5-minute cap in `reset resolutions: edges` or `heuristic inheritance` |
| Unbounded update | Still running after 21 minutes, single core |

Root cause in terms of this document:
1. One pass is one unit of work with no durable progress (section 4,
   "Transaction and atomicity boundaries"), so a cancelled pass restarts
   from nothing.
2. Re-resolve selection over-approximates (section 4, rule table: segment
   matching, project markers, whole-language classes, ancestry rounds).
3. The incremental path was serial (section 4; parse-ahead is
   **uncommitted**).
4. Every waiter competes for one lock (section 7, lock table), so
   enrichment starves and proof stays low (section 5).

---

## 12. Index of reviewer questions and risks

Each section ends with its own detailed list. The items below are the ones
with the largest effect on correctness or scale, with the section that holds
the evidence. "Verified" means the claim was re-checked against the code
while assembling this document.

### Correctness
1. **Per-file incremental writes are not atomic.** `ReplaceFile` commits before references and analysis rows are written (verified, `incremental.go:444-470`). Should the hash be written last, or everything in one transaction? (S2 Q1, S4 Q1)
2. **A full build publishes before resolve.** Should resolve run on the staging run before `CommitRun`? (S4 Q7)
3. **Staged bindings left bound to NULL.** `table_accesses`, `config_usages`, `client_calls` after a file delete; client calls are not re-bound in the incremental block. (S2 risk 3)
4. **The architecture policy fails CI on low-confidence edges** (verified: `cli/policy.go:212`, `cli/ci.go:91` pass `ConfidenceLow`). SARIF level ignores confidence. (S8 risks 1-2)
5. **The LSP bridge stamps name-fallback matches as exact.** (S8 risk 5)
6. **`tests` has no confidence floor; `IsTestSymbol` accepts a name match.** (S8 risks 3-4)
7. **The guided retry's uniqueness check matches reason prefixes**; two reason strings do not match. (S5 Q2)
8. **The candidate cache reads 1,000 rows per name** (verified, `pipeline/resolve.go:160`), while two doc comments say MaxCandidates+1. (S5 Q1)
9. **Watch's bulk path rebuilds without resolve** (verified, `watch.go:~233`). (S7 risk 6)
10. **A cached `.scip` is accepted on key plus file size, not a content hash**; could a committed `.graphlume/scip/` inject exact edges? (S5 Q9)
11. **Consent scope:** Java repo-build consent also unblocks C/C++, C# and Rust builds. (S5 Q6-7)

### Concurrency and freshness
12. **Writers outside the lock:** `migrate`, `doctor --vacuum` (verified: no lock around `VACUUM`, `commands.go:~1147`), `scip import`, init/setup schema. (S7 Q4)
13. **The edit refresher serialises every tool call in a process** and disables itself permanently on the first open failure (verified, `editrefresh.go:162`). (S6 risks 1, 5)
14. **The refresher deletes `reindex.pending`** written by other writers (verified, `editrefresh.go:153`). (S6 risk 6)
15. **No read snapshot per MCP answer.** (S6 Q3)
16. **Lock holder is unknown** unless the holder came through `lockIndex`. (S7 risk 8)
17. **`RefreshRunStats` computes outside its transaction.** (S2 risk 7)

### Scale
18. **Re-resolve selection is textual and over-selects** (segment matching, markers, `__init__.py`, ancestry rounds that run full `Resolve`). (S4 rule table, Q6)
19. **`CheckGoTypes` checks the whole module set** whenever any Go file is re-resolved. (S4 performance)
20. **N serve processes per repository**, each with its own caches, 8-connection pool and refresher; whole-index caches reload after every write. (S6 Q1, Q7)
21. **`CommitRun` is one long write transaction** that includes the digest, the rollup rebuild and the cascade delete of the previous run; not measured. (S2 performance)
22. **Uncommitted slicing:** the cap bounds resets but not resolution; bulk rebuild under a 10-minute backstop can loop; `status` hides remaining work. (S4, S7, section 10)

### Documentation drift found while writing this document
- `store.Options.BusyTimeout` comment says 5 s; code defaults to 10 s (verified, `sqlite.go:28-31` vs `:221-223`).
- "Backlog comes first" comment vs ordering by file ID (verified, `reresolve.go:263` vs `:399`).
- `git.go` "never shells out" vs `gitcli.go`; `routes.go` says GraphQL/gRPC are not covered but they are.
- `provision.go:192-200` says digests are deliberately empty; they are filled.
- `inplace.go:26-29` and `incremental.go:295-297` claim per-file atomicity.
- `stdioframing.go:277-281` says oversized lines pass through; they are dropped.
- Default MCP profile differs: config `minimal`, `init` `compact`, `setup` `standard`.
- `observe.Init` has no non-test caller; telemetry exporters are unreachable.
