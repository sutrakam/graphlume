# Storage and SQLite research: alternatives for the rejected and deferred items

Status: research, 2026-12-02, branch `dev`. Nothing here is implemented.
Scope: storage items in `final-review.md` §2.3, §2.4, §3.1 and §5.3, and `README.md` §2.7, §2.8 and §4.

**How this was checked**
- Library: `$GOMODCACHE/modernc.org/sqlite@v1.56.0` (`MS/` below). It bundles SQLite **3.53.3** (`MS/lib/sqlite.go`, `SQLITE_VERSION`).
- Build flags were read from the generator line in `MS/lib/sqlite_darwin_arm64.go:1`. They include `ENABLE_DBSTAT_VTAB`, `ENABLE_STAT4`, `ENABLE_SNAPSHOT`, `ENABLE_SESSION`, `ENABLE_RBU`, `ENABLE_PREUPDATE_HOOK` and `ENABLE_FTS5`. They do **not** include `HAVE_FDATASYNC`, `ENABLE_SETLK_TIMEOUT` or `DEFAULT_CKPTFULLFSYNC`.
- Compile-time defaults (`MS/lib/sqlite_g_0000000000000003.go`, string table near line 9687): `DEFAULT_JOURNAL_SIZE_LIMIT=-1`, `DEFAULT_WAL_AUTOCHECKPOINT=1000`, `DEFAULT_WAL_SYNCHRONOUS=2`, `MAX_ATTACHED=10`, `MAX_VARIABLE_NUMBER=32766`, `MAX_MMAP_SIZE=0x7fff0000`.
- Real data: a **copy-on-write clone** of the pulse index (`cp -c`, no write to the original) was analysed with `dbstat`. pulse has 33,428 files, 409,929 symbols, 574,460 edges and 2,077,272 references. The file is 1.59 GB at 4 KiB pages, and the WAL is 201 MB.
- I ran nothing that writes to this repository or to the live pulse index.

`[unverified]` marks anything I could not confirm from a primary source or from code.

---

## 0. Facts found here that change earlier rulings

| # | Fact | Evidence | Ruling it changes |
|---|---|---|---|
| F1 | **`journal_size_limit` does not cap the WAL's peak.** It truncates the file only on the first commit after a WAL **reset**, to `max(limit, size of that commit)`. A reset needs a completed checkpoint with no reader still inside the WAL. | `MS/lib/sqlite_g_0000000000000003.go:99055-99066` (`truncateOnCommit`, `_walLimitSize`), `:98938`; pragma.html | H3 and M11 still stand: set it. But "this is the real cause of the 200 MB WAL" is too strong. It bounds what is **left** on disk, not what grows. |
| F2 | **On pulse, nothing has been checkpointed into `index.db` for about 3 hours while the WAL kept growing.** `index.db` mtime is 16:38:30, `index.db-wal` mtime is 19:42:36, and the WAL header's checkpoint sequence is **1** (bytes 12-15 = `0x00000001`). Only `serve --http` (PID 43235, started 15:49) has the files open, with 7 read-only fds. A passive autocheckpoint that copies any frame writes `index.db` and moves its mtime. | `stat`, `xxd -l 32 index.db-wal`, `lsof` (read-only commands) | **Root cause 4 ("long readers pin the WAL"), ruled DISAGREE, needs re-measuring.** This pattern fits a read transaction held open since about 16:38 (for example a `Rows` never closed). If that is the cause, `journal_size_limit` alone will **not** shrink this WAL. `[unverified cause: needs the probe in §6]` |
| F3 | **`sqlite_stat1` is collected before `Resolve` and is wrong for edges.** pulse's stats say `edges` has 3,535 rows; it has 574,460. `idx_refs_bound_sites` has stat `0 0 0 0 0 0`. `Analyze` runs at the end of `CommitRun` (`internal/registry/registry.go:371`), and the resolver fills edges and bindings later. | `SELECT * FROM sqlite_stat1` on the clone | Reinforces "keep `INDEXED BY`". Removing hints and "letting ANALYZE decide" would plan with stats 160× off. |
| F4 | **ANALYZE does not refresh other pooled connections.** `_analyzeDatabase` ends in `_loadAnalysis` for its own connection only and never changes the schema cookie. lang_analyze.html: stats load "when the schema is read"; `ANALYZE sqlite_schema` forces a reload. So the comment at `internal/registry/analyze.go:50-53`, which says `PRAGMA optimize` fixes this for other connections, is wrong. | `MS/lib/sqlite_g_0000000000000154.go` (`_analyzeDatabase`); lang_analyze.html | Add to M21 (stale comments). |
| F5 | **`analysis_limit` disables `sqlite_stat4`.** The DSN sets `analysis_limit(400)` (`internal/store/sqlite.go:179`), so the STAT4 build flag buys nothing. | lang_analyze.html: "if a non-zero analysis limit is specified, the sqlite_stat4 table is not computed" | None. Context for item 2. |
| F6 | **`CommitRun` runs FTS5 `optimize` on both FTS tables after every full build** (`analyze.go:32-33`). fts5.html: optimize "reorganizes the entire FTS index". On pulse that rewrites about 184 MB (`files_fts_data` 163.7 MB plus `defs_fts_data` 19.8 MB) through the WAL. | `dbstat`; fts5.html | Adds a WAL and peak-size term the review did not list. |
| F7 | **`installIndex` swaps the file under live readers.** It renames `index.db` aside and deletes `-wal`/`-shm` (`internal/cli/index_artifact.go:983-1009`). It holds only GraphLume's writer lock (`:491`), so `serve` keeps reading the **old inode** indefinitely. Nothing detects the swap: no `os.SameFile`/inode check in `internal/`. howtocorrupt §2.5: renaming an open database file "results in behavior that is undefined". | code; howtocorrupt.html | A real gap in item 1 (locking), and prior art for item 7: rename-into-place already ships, unguarded. |
| F8 | **Two reference indexes and one symbol index are strict prefixes of others.** `idx_refs_run_name(run,name)` (39.9 MB) is a prefix of `idx_refs_name_binding`. `idx_refs_file(file_id)` (25.6 MB) is a prefix of `idx_refs_file_line`. `idx_symbols_file` is a prefix of `idx_symbols_file_name`. | `0001_schema.sql:938-993`; `dbstat` | Softens README §2.8's "refs indexes: drop nothing yet". About 65 MB and 2 B-tree writes per reference row can go, with no change in meaning. |

---

## 1. `OFDLocking()` / `Fdatasync()`: what the RFC wanted, what exists

**(a) Why we disagreed.** Neither API exists in modernc v1.56.0. The real question is whether a durability or locking gap exists.

**(b) Research**

What the RFC was reaching for:
- "OFD": `close()` on any fd drops every POSIX lock the process holds. howtocorrupt §2.2 calls this "particularly pernicious". OFD locks (`F_OFD_SETLK`) are tied to the open file description instead.
- "fdatasync": cheaper syncs.

What the library actually offers:
- **Locking.** SQLite's unix VFS uses POSIX `fcntl` locks and tracks inodes inside SQLite itself. `F_OFD_*` appear only as header constants (`MS/lib/sqlite_g_0000000000000003.go:819-825`); nothing calls them.
  - A DSN setting is not the way to change this. It would take a custom VFS: `MS/vfs/` exists, but it is a Go-side VFS for embedded data, not a lock replacement `[unverified]`.
  - `_txlock=deferred|immediate|exclusive` exists (`MS/sqlite.go:332-338`).
  - `PRAGMA locking_mode=EXCLUSIVE` in WAL drops shared memory, but locks out every other process (pragma.html). That kills `serve` plus the hook. Not usable.
- **Sync.** No `HAVE_FDATASYNC`, so `fsync()` is used. On macOS, `F_FULLFSYNC` is used only when `fullSync` is set (`:30264-30278`), which means `PRAGMA fullfsync` or `checkpoint_fullfsync`. Both default to off (pragma.html).
- **Durability today.** `synchronous(NORMAL)` + WAL (`internal/store/sqlite.go:175, 202`). pragma.html: "WAL mode is always consistent with synchronous=NORMAL, but WAL mode does lose durability". The index is derived data, so losing the last commit is acceptable.
- **Other primitives** the RFC did not name: `FileControlPersistWAL` and `FileControlDataVersion` (`MS/fcntl.go:15-24`). `data_version` is cheap change detection for readers.

Real gaps found:
1. **F7: live-file swap in `installIndex`.** This is the real locking hazard, not OFD.
2. **macOS sync ordering.** Without `F_FULLFSYNC`, macOS `fsync` does not flush the drive cache. WAL+NORMAL consistency assumes sync acts as a write barrier at checkpoint. `checkpoint_fullfsync=1` pays `F_FULLFSYNC` only at checkpoint, not per commit. Measured cost: `[unverified]`.
3. **POSIX `close()` hazard.** No code opens `index.db`, `-wal` or `-shm` with `os.Open` (grep). `svelteremap.go:467` and `compilerindex.go:1129` handle SCIP index files, not the DB. No current bug, but nothing enforces it.

**(c) Alternatives**

| Option | Gain | Cost / risk |
|---|---|---|
| A. Custom VFS with OFD locks | Immune to stray `close()` | Large; Linux-only semantics; a fork of locking code. No current bug to fix. |
| B. `checkpoint_fullfsync(1)` in the DSN on darwin | Correct ordering at checkpoint on Macs | A few ms per checkpoint `[unverified]`. Negligible on Linux (no-op). |
| C. Guard the file swap: install only under a "readers must reopen" protocol (see item 7), plus a lint test banning `os.Open*` on DB paths | Closes F7 and the `close()` hazard | Small |

**(d) Recommendation: C, then B.**
- Effort S. Risk low.
- Tests:
  1. A test that greps non-test code for `os.Open|OpenFile|ReadFile|Create` taking a path ending `.db`, `-wal` or `-shm`, outside an allowlist.
  2. An integration test: start a reader, run `installIndex`, assert the reader's next call sees the new run (fails today).
  3. A darwin-only check: `PRAGMA checkpoint_fullfsync` returns 1 on every pooled connection, using `verifyPragmas`-style sampling.

**(e) Sources**
- https://www.sqlite.org/howtocorrupt.html (§2.2, §2.5)
- https://www.sqlite.org/pragma.html#pragma_synchronous
- https://www.sqlite.org/pragma.html#pragma_checkpoint_fullfsync
- https://www.sqlite.org/pragma.html#pragma_locking_mode
- `MS/sqlite.go:332`, `MS/fcntl.go`, `MS/lib/sqlite_g_0000000000000003.go:30264, 819-825`

---

## 2. Shrinking the edge (and reference) indexes safely

**(a) Why we disagreed.** Dropping the 5 edge indexes outright breaks 25 `INDEXED BY` sites and FK cascades.

**(b) Research: where the bytes are on pulse** (`dbstat`)

Edges, 245 MB in total, 8 B-trees:

| B-tree | MB | Note |
|---|---|---|
| `edges` (table) | 90.4 | |
| `sqlite_autoindex_edges_1` (UNIQUE run,src,dst,kind,evidence_file,line) | 57.7 | `evidence_file` is TEXT, avg 64 B |
| `idx_edges_evidence` (run,evidence_file,line) | 47.5 | same TEXT |
| `idx_edges_src` / `idx_edges_dst` | 12.3 / 12.4 | |
| `idx_edges_conf` | 9.7 | only `filelinks.go:55` uses it |
| `idx_edges_src_fk` / `idx_edges_dst_fk` | 7.4 / 7.5 | FK cascades |

References, about 421 MB in total:

| B-tree | MB |
|---|---|
| table | 155.4 |
| `idx_refs_name_binding` | 69.9 |
| `idx_refs_status` | 45.0 |
| `idx_refs_run_name` | 39.9 |
| `idx_refs_file_line` | 28.1 |
| `idx_refs_resolved_fk` | 27.1 |
| `idx_refs_file` | 25.6 |
| `idx_refs_run_receiver` | 15.8 |
| `idx_refs_bound_sites` | 14.3 |

Hint counts (grep, non-test `internal/`):
- Edges: dst 14, src 7, evidence 3, conf 1.
- References: name_binding 6, run_name 3, file_line 3, bound_sites 2, run_receiver 2.
- Symbols: name 3, file 2, file_name 1.

`neighbours.go:160` builds its hint dynamically.

Planner facts:
- Without `INDEXED BY`, the planner already picks the right index on the clone's current stats (EQP: `SEARCH edges USING INDEX idx_edges_src (index_run_id=? AND src_id=?)`). But those stats are wrong (F3) and never reach other connections (F4). Hints remain the deterministic choice.
- Plan-pinning tests already exist: `resolve_plan_test.go`, `accuracy_plan_test.go`, `filelinks_test.go`, `structure_test.go`, `guided_test.go`.

Partial index rules (partialindex.html):
- The planner uses a partial index only when the query's WHERE implies the index's WHERE.
- `x = ?` implies `x IS NOT NULL`.

WITHOUT ROWID (withoutrowid.html):
- It pays off for small rows without large secondary indexes.
- Every secondary index then stores the **full PK**: here ~90 B with the TEXT `evidence_file`. That would roughly triple `src`/`dst` index size.
- Edge ids are used by `LastInsertId` (`writer.go:190`) and in-place upgrades.

**(c) Alternatives**

| Option | B-trees per edge insert | Disk saved (pulse) | Risk |
|---|---|---|---|
| A. README §2.8 merge: replace src, dst, src_fk, dst_fk, conf with `(src_id,kind,index_run_id)` and `(dst_id,kind,index_run_id)` | 8→5 | ~25 MB | 25 hint rewrites; plan tests |
| B. A + `evidence_file TEXT` → `evidence_file_id INTEGER` (FK to `files`) | 5 | A + ~60 MB est. (UNIQUE and evidence shrink ~half, table −35 MB) | Table rebuild (migration rule); every evidence read joins `files` |
| C. WITHOUT ROWID edges keyed on the UNIQUE tuple | 8→4 | −58 MB autoindex, +~40 MB on secondaries | Loses edge id; rebuild; `UpgradeEdges` rewrite |
| D. References: drop `idx_refs_run_name` and `idx_refs_file` (strict prefixes, F8); make `idx_refs_status` partial `WHERE resolution='pending'`; rewrite the 3 run_name hints to name_binding | 9→7 per reference | ~65 MB + ~45 MB | Status/coverage counts by resolution may scan name_binding (70 MB) instead of status (45 MB). Measure. |

**(d) Recommendation: D first, then A. B only with stable ids. Never C.**

Stepwise plan:
1. **Audit.** Collect every SQL string that touches `edges`, `symbol_references` or `symbols` (hinted or not). Add a test that runs `EXPLAIN QUERY PLAN` on a scale fixture and golden-files the `detail` column. This is the safety net for every later step.
2. **References (D)**, one migration `0008`:
   - `DROP INDEX idx_refs_run_name` and `idx_refs_file`.
   - `CREATE INDEX idx_refs_pending ON symbol_references(index_run_id) WHERE resolution='pending'`, then `DROP INDEX idx_refs_status`.
   - Rewrite `hierarchy.go:54`, `valueuse.go:101` and `subtypedecl.go:143` to `INDEXED BY idx_refs_name_binding`.
   - Remove the two names from `deferrableIndexes` (`bulkload.go:33-42`).
   - Watch out: `DROP INDEX` frees pages, and CREATE on 2 M rows is one sort. Run it in a writer command only (README §2.8 step 1).
3. **`filelinks.go:55`.** Replace `INDEXED BY idx_edges_conf` with `NOT INDEXED`. Today each conf-index entry needs a table probe for src_id, dst_id and kind anyway, so a rowid-order table scan reads each edge once, sequentially. With 2 runs present (staging), it scans both; acceptable, or filter by rowid range.
4. **Edges (A).**
   - Create `idx_edges_src2(src_id,kind,index_run_id)` and `idx_edges_dst2(dst_id,kind,index_run_id)`.
   - Rewrite the 21 src/dst hints plus `neighbours.go`, and update the plan goldens.
   - Then drop the old five.
   - FK cascades: SQLite needs an index whose **leftmost** column is the child key (foreignkeys.html §3). Both new indexes qualify.
5. **Statistics.**
   - Move `Analyze` to after `Resolve` (fixes F3; this falls out of A2's reorder).
   - Use `ANALYZE sqlite_schema` per pooled connection, or recycle the pool after ANALYZE (fixes F4).
   - Keep hints regardless.
6. **B (evidence_file_id)** only with the stable-ids rebuild (README §5 step 6), which rewrites `edges` anyway.

Effort: D is S, A is M, B is L. Risk: medium (plan regressions), contained by step 1.

Verification:
- EQP golden test (no `SCAN edges` or `SCAN symbol_references` except whitelisted queries).
- `dbstat` delta.
- The `scale` benchmark for traverse and callers at p50 and p99.
- Equivalence digest unchanged.
- Sink time on a full build (fewer B-trees per row).

**(e) Sources**
- https://www.sqlite.org/partialindex.html
- https://www.sqlite.org/withoutrowid.html
- https://www.sqlite.org/foreignkeys.html#fk_indexes
- https://www.sqlite.org/lang_analyze.html
- https://www.sqlite.org/eqp.html
- https://www.sqlite.org/dbstat.html
- https://www.sqlite.org/lang_indexedby.html

---

## 3. 3-DB split, `enrichment.db`, `fts.db`, `proven_edges`: getting the benefits without the split

**(a) Why we disagreed.** Cross-file commits are not atomic under WAL, negative proof gets lost, and there is no stable key to join on.

**(b) Research**

- **Atomicity under ATTACH.** lang_attach.html: multi-database transactions are atomic "assuming that the main database is not ':memory:' and the journal_mode is not WAL". Under WAL, "if the host computer crashes in the middle of a COMMIT where two or more database files are updated, some of those files might get the changes where others might not." wal.html says the same.
  - `MAX_ATTACHED=10` in this build.
  - Readers get no single snapshot across attached files (each file has its own WAL read mark) `[unverified for SQLITE_ENABLE_SNAPSHOT across schemas]`.
- **What the split was for:**
  1. Enrichment writes that do not block indexing.
  2. A smaller, hot `index.db`.
  3. FTS writes off the hot path.
- **What really blocks enrichment** is GraphLume's process-level lock and the end-of-pass apply (final-review §7: `compilerindex.go:573-591`), not SQLite page contention. SQLite allows one writer per file either way. Two files give two writers, but the proof write then needs a cross-file consistency protocol.
- **Where the bytes are:** FTS is 40% of pulse (`files_fts_content` 466 MB + `files_fts_data` 164 MB). Edges plus references are 666 MB.

**(c) Alternatives**

| Option | Isolation of enrichment | Smaller hot DB | Atomic + negative proof |
|---|---|---|---|
| A. Same DB, proof applied in short chunks under a ticketed lock (README §5 step 9) | Yes, at the lock layer: chunks of ≤200 ms interleave | No | Yes |
| B. Same DB, **staging table** `proof_staging(batch_id, …)`, filled outside the lock without contention, then `INSERT…SELECT`/`UPDATE` into `edges` in one short transaction per project | Yes: the long part (SCIP decode) holds no lock | No | Yes. Withdrawals apply in the same transaction. |
| C. `fts.db` as a **derived cache** with a generation stamp `(run_id, mutation_seq)` stored in both files. A reader checks the stamps match, else falls back to "FTS stale" or rebuilds. Not ATTACHed for writes. | n/a | Yes, −630 MB | FTS is not proof. Rebuildable. Crash-safe by construction (the stamp check). |
| D. Shrink FTS in place (item 4) | n/a | Yes, about −350 MB est. | Yes |

**(d) Recommendation: B + A for enrichment. D before considering C.**
- C only if D still leaves FTS writes dominant in the measured p99 transaction.
- Never put proof in a second file.
- Generation counters (`mutation_seq` already exists, `graph.go:125-179`) are the right tool for any derived cache. They are not a substitute for atomic proof.

Effort: B is M, D is M, C is M-L. Risk: low (B), medium (C).

Verification:
- `GRAPHLUME_CRASHPOINT` at every chunk boundary, then the digest equals a clean run.
- A withdrawn-call fixture: compiler proof removes `A→B`, crash mid-apply, then restart. `A→B` must not reappear as `high`.
- For C: delete `fts.db` mid-session; search reports "rebuilding", never wrong rows.

**(e) Sources**
- https://www.sqlite.org/lang_attach.html
- https://www.sqlite.org/wal.html (§ "Transactions that involve changes against multiple ATTACHed databases")
- https://www.sqlite.org/atomiccommit.html#_multi_file_commit

---

## 4. Write amplification: `heuristic_edges` (2 B-trees) and `refs_blob` zstd

**(a) Why we disagreed.**
- `heuristic_edges` drops columns and keys rows by source file, but ownership is by evidence file.
- `refs_blob` hides references from the 31 files that query them with SQL.
- zstd is a new dependency (M19).

**(b) Research**

- **No compression is built into SQLite.** `SQLITE_HAVE_ZLIB=1` appears in the build line, but zlib functions are a shell extension and are not registered in the library `[unverified that no SQL zlib function exists in modernc; none is registered by the Go driver]`.
- Go **stdlib** `compress/flate` is allowed under M19: stdlib only.
- **FTS content dominates.** `files_fts` is a regular FTS5 table. Its `_content` shadow holds `path`, `content` (375.6 MB) and `expanded` (67 MB). `expanded` is derivable.
  - Queries read `files_fts.content` through `files_fts_map` in about 10 places (`query.go:403,426`, `filedefs.go:54`, `gomodules.go:30,243,386`, `structure.go:715`).
  - `bm25` is used (`read.go:552`). No `snippet`/`highlight` on `files_fts` (grep).
- **Contentless-delete FTS5** needs 3.43+; we have 3.53.3. It supports DELETE. Column reads return NULL. bm25 still needs the docsize table, so keep `columnsize=1`.
- **External content** was rejected (README §3): it would serve unredacted bytes. A side table **holding the redacted text** avoids that.
- **detail=column / detail=none** shrink the index (fts5.html's example: 743 → 340 → 134 MiB) but disable phrase and NEAR queries.
- **page_size.** pulse fill is 85-97% at 4 KiB. A change needs leaving WAL plus VACUUM. Larger pages raise WAL bytes per scattered index write.

**(c) Alternatives**

| Option | Disk (pulse) | Writes per file | Risk |
|---|---|---|---|
| A. `files_fts` → `content='', contentless_delete=1`, plus `file_text(file_id INTEGER PRIMARY KEY REFERENCES files ON DELETE CASCADE, z BLOB)` holding **redacted** text, flate-compressed in Go | −466 MB of `_content`, +~120 MB blob est. `[unverified ratio, ~3-4× for source]` | Same count, fewer bytes | Rewrite about 10 read sites. FTS rebuild migration. |
| B. A, plus FTS rowid = `file_id` (drop `files_fts_map`) | −2 small B-trees | −1 insert per file | `files` ids are AUTOINCREMENT so never reused: safe |
| C. Stop `optimize` after every commit; set `automerge` (default 4) and run `('merge', -N)` in bounded chunks in idle time | 0 | −~184 MB of WAL per full build (F6) | Slightly more segments at query time |
| D. `detail=column` on `files_fts` | −~50% of `files_fts_data` est. | fewer bytes | Breaks phrase search if any caller uses quotes. Audit `search/tokenize.go`. |
| E. Edge and reference B-tree merges | see item 2 | 8→5 and 9→7 | see item 2 |

**(d) Recommendation: C now (S, trivial). Then A+B (M). E per item 2. D only after a query audit.**
- `heuristic_edges` and `refs_blob` stay rejected. The same benefits come from E plus stable ids (unchanged rows are not rewritten).

Verification:
- `dbstat` before and after.
- Search golden tests (`tests/integration/fts5_guarantee_test.go`) unchanged.
- WAL bytes per full build, from the trace.
- A redaction test: a seeded secret never appears in `file_text` after decompression.

**(e) Sources**
- https://www.sqlite.org/fts5.html (§4.4 content options, §6.9 optimize, §6.x merge/automerge, detail option)
- https://www.sqlite.org/pragma.html#pragma_page_size
- https://pkg.go.dev/compress/flate

---

## 5. `unresolved_refs` and the `files` table rewrite

**(a) Why we disagreed.**
- `unresolved_refs` cannot see resolved references (the 1→2 crossing).
- The `files` rewrite drops run scoping and AUTOINCREMENT.

**(b) Research**
- pulse references: unresolved 1,076,556 (52%), resolved 538,469, ambiguous 462,219, pending 0.
- `idx_refs_name_binding(run,name,resolution,resolved_symbol_id)` already answers "references of name N, by outcome", covering, and its stat is `401 31 31 31` (about 31 rows per name).
- `files` is 5.5 MB (`dbstat`). A rewrite saves nothing measurable.
- `ALTER TABLE … ADD COLUMN` with a constant default is a schema-only change (lang_altertable.html). No table rewrite.

**(c) Alternatives**

| Option | Notes |
|---|---|
| A. Nothing new; the per-scope crossing uses `idx_refs_name_binding` | Zero cost. Already the README §4 design. |
| B. Partial index `ON symbol_references(index_run_id, name) WHERE resolution <> 'resolved'` | ~half of `run_name`'s 40 MB. Only if a profile shows the crossing query reading resolved rows it discards. |
| C. `files`: additive nullable columns (`extractor_version TEXT`, `interface_hash BLOB`) in `0008` | Metadata-only. Serves M4 (per-language extractor version). |

**(d) Recommendation: A + C. B only if measured.**
- Effort S. Risk low.
- Tests:
  1. The `reresolve_equivalence_test.go:179-214` crossing cases.
  2. Opening a v7 golden fixture after `0008` shows the new columns NULL, and old binaries still read it (dual-readable, M13).

**(e) Sources**
- https://www.sqlite.org/lang_altertable.html#altertabaddcol
- https://www.sqlite.org/partialindex.html

---

## 6. `wal_autocheckpoint=0` during bulk, and the 200 MB WAL

**(a) Why we disagreed.** With autocheckpoint off and no guaranteed explicit checkpoint, the WAL grows without bound.

**(b) Research**

How the WAL grows and shrinks:
- Autocheckpoint (default 1000 pages) runs **PASSIVE** after a commit. PASSIVE never waits and never calls the busy handler (pragma.html).
- **The WAL resets only when a checkpoint has finished and no reader is inside the WAL.** wal.html: with overlapping readers, "no checkpoints will be able to complete and hence the WAL file will grow without bound".
- **A single transaction's frames cannot be checkpointed until it commits.** So the peak is at least the largest transaction. wal.html: "a large change to a large database might result in a large WAL file". Over ~100 MB, rollback journals can be faster; over 1 GB, WAL "may fail".
- **`journal_size_limit`** truncates only at the first commit after a reset (F1).
- **TRUNCATE checkpoint** = RESTART + truncate. It blocks writers and waits for readers via the busy handler. `compact.go:191-216` already runs it at `busy_timeout=0`, falling back to PASSIVE. That is correct.
- **wal2** (two alternating logs, solves the reset-starvation case) lives only on a branch. Its page says a wal2 DB "may only be accessed by versions of SQLite compiled from this branch". Not available in modernc.

Large transactions in this repo:
- `CommitRun` deletes the previous run in the commit transaction (`registry.go:359-363`): every page of the old run is touched.
- FTS `optimize` (F6).
- Resolver resets.

F2 suggests something on pulse other than transaction size: three hours of commits with no checkpoint progress.

**(c) Alternatives**

| Recipe | Peak WAL | Residual | Risk |
|---|---|---|---|
| A. RFC: `wal_autocheckpoint=0` during bulk, TRUNCATE at end | sum of all bulk commits | 0 if TRUNCATE wins | Unbounded if the process dies or a reader blocks the final TRUNCATE |
| B. Keep autocheckpoint (optionally raise it to ~10,000 pages for bulk), `journal_size_limit=64 MiB`, **bound transaction size** (chunked reclaim, no full `optimize`, chunked resolver resets), then PASSIVE → TRUNCATE(busy=0) at the end | ≈ largest transaction | ≤ 64 MiB once a reset happens | Low |
| C. B, plus a **reader-pinning guard**: every read transaction has a deadline (README §3 caps multi-statement tools at 2 s), plus a watchdog that logs when `wal_checkpoint(PASSIVE)` returns `checkpointed < log` with no writer active | B's peak | B's residual | Low. Finds F2's cause. |
| D. Switch to `journal_mode=DELETE` for the bulk build of a fresh file (nobody reads a staging file) | 0 WAL; journal ≈ changed pages | n/a | Only valid for a new generation file (item 7). Not on the shared `index.db`. |

**(d) Recommendation: B + C. Reject A again. D only if generation files ever ship.**
- Effort S (pragma plus watchdog), M (chunked reclaim, shared with item 7). Risk low.

Measurement first (5 minutes, read-only plus one benign PASSIVE checkpoint, with the user's consent on their pulse index):
1. `sqlite3 index.db 'PRAGMA wal_checkpoint(PASSIVE)'` while `serve` is idle.
   - `log > checkpointed` with no writer running means a reader holds a snapshot (F2 confirmed).
2. In `serve`, expose `db.Stats().InUse` and the age of the oldest open `Rows`/`Tx` in `doctor`.

Gate:
- After an edit burst with 6 readers + 1 writer, the WAL file is ≤ max(64 MiB, largest transaction) within 30 s of the last commit.
- The WAL header's checkpoint sequence advances.

**(e) Sources**
- https://www.sqlite.org/wal.html (§ "Avoiding Excessively Large WAL Files", § "Performance Considerations")
- https://www.sqlite.org/pragma.html#pragma_journal_size_limit
- https://www.sqlite.org/pragma.html#pragma_wal_checkpoint
- https://www.sqlite.org/c3ref/wal_checkpoint_v2.html
- https://sqlite.org/cgi/src/doc/wal2/doc/wal2.md
- `MS/lib/sqlite_g_0000000000000003.go:98938, 99055-99066`

---

## 7. Generation files / manifest swap, and shadow repack (DEFER)

**(a) Why we deferred.** Every reader opens `index.db` by path. A flip plus chunked reclaim may be enough.

**(b) Research**

How other tools publish atomically:
- **Rename-into-place.** POSIX `rename` is atomic for new opens. Existing fds keep the old inode (howtocorrupt §2.5: "undefined and probably undesirable" for a live DB). GraphLume already does this in `installIndex` (F7), without telling readers.
- **VACUUM INTO.** A consistent snapshot. Fsynced when the source runs `synchronous` NORMAL or FULL. The target must not exist. Not crash-atomic mid-write, so write to a temp name and rename (lang_vacuum.html). `index_artifact.go:168` already uses it.
- **Backup API.** Incremental, low CPU, page copy (lang_vacuum.html contrast). modernc exposes `NewBackup`/`NewRestore` (`MS/conn.go:1192-1206`).
- **Litestream.** Ships WAL frames by holding a long read transaction to control checkpoints `[unverified detail; https://litestream.io/how-it-works/]`. Wrong tool for a local swap.
- **RBU** is compiled in. It applies large updates through an `-oal` file and a final rename `[unverified constraints; https://www.sqlite.org/rbu.html]`. No Go binding; not worth it.

What runs today: `CommitRun` = publish + delete the old run, in one transaction (`registry.go:343-367`), then ANALYZE + FTS optimize.

**(c) Alternatives**

| Option | Publish latency | Reader change | Risk |
|---|---|---|---|
| A. **Flip + chunked reclaim** (README): `CommitRun` only flips `committed` and marks the old run `retiring`. A background loop deletes the old run's FTS rows then its `files` rows **in file-id chunks** (≤200 ms per transaction, cascade does the rest). `ReclaimAbandoned` handles a crash. | ms | none: readers already filter by the committed run id | Low. UNIQUE keys include `index_run_id`, so the two runs coexist. |
| B. Generation files + a `current` pointer file; readers re-resolve the path on each call (or when the inode changes) | ms | every opener (hooks, federation, portal, old binaries) | High (M12) |
| C. Keep `installIndex`'s rename, but add **reader reopen**: each `serve`/portal call `os.Stat`s the path and compares it with the open file's identity (`os.SameFile`), reopening the pool on change | ms | one stat per call (~µs) | Low. Fixes F7 for artifact pulls. |

**(d) Recommendation: A for builds (M), and C now for `index pull` (S). B stays deferred.**
- Shadow repack stays deferred until the per-language extractor version (M4).
- Verification:
  - Publish p99 < 50 ms on pulse.
  - Crash at every reclaim chunk, then reopen: old-run rows go to zero after `ReclaimAbandoned`, and the digest is unchanged.
  - A pull-while-serving integration test (fails today).

**(e) Sources**
- https://www.sqlite.org/lang_vacuum.html#vacuuminto
- https://www.sqlite.org/backup.html
- https://www.sqlite.org/howtocorrupt.html#_unlinking_or_renaming_a_database_file_while_in_use
- https://litestream.io/how-it-works/ `[not fetched]`
- https://www.sqlite.org/rbu.html `[not fetched]`

---

## 8. 500-row multi-value INSERT (DEFER)

**(a) Why we deferred.** It is said to break per-file SAVEPOINT rollback, and no profile shows insert overhead matters.

**(b) Research**

- **Per-file savepoints.** A multi-row INSERT **inside** one file's savepoint is fine. It breaks rollback only if a batch spans files. So the earlier objection holds only for cross-file batches.
- **Per-row ids.** `files` and `symbols` need each row's id. `RETURNING` order "is arbitrary … There is no way to cause the output rows to appear in a particular order" (lang_returning.html), so ids need a natural-key re-select. `symbol_references` and `file_imports` need no ids.
- **Statement reuse already happens.** Statements are prepared once per batch transaction (`writer.go:282-299`, `424-477`). modernc's `stmt.exec` reuses a cached `pstmt` (`MS/stmt.go:123`).
- **Hidden per-call cost in modernc.** Each `ExecContext` with a cancellable context starts a **goroutine, a channel and a mutex** to watch for cancellation (`MS/stmt.go:99-106`, `MS/sqlite.go:77-110`). Per reference row that is pure overhead. `Writer.rotate` already checks `ctx.Err()` per row (`writer.go:302-321`).
- **Limit:** `MAX_VARIABLE_NUMBER=32766`. References have 13 params, so ≤ 2,520 rows per statement.
- The B-tree work per row (9 B-trees for references) dwarfs dispatch `[unverified: needs a profile]`.

**(c) Alternatives**

| Option | Gain | Risk |
|---|---|---|
| A. Pass `context.WithoutCancel(ctx)` to the per-row `Exec`s inside a batch, and keep the per-row `ctx.Err()` check in `rotate` | Removes a goroutine per row | Cancellation granularity becomes one row (unchanged in practice) |
| B. Multi-row INSERT for `symbol_references` only, flushed at `CommitFile` (inside the savepoint) | Fewer cgo-free VM entries per row | A conflict fails the whole statement; the savepoint already handles that |
| C. Fewer B-trees per row (item 2 D) | Likely the largest win | see item 2 |

**(d) Recommendation: C, then A (S, low risk). B only if a profile after A+C still shows `stmt.exec` above ~10% of sink time.**
- Verification: `scripts/bench/profile-phases.sh` CPU profile, counting goroutine creations in `interruptOnDone`. Sink time on VS Code and pulse. Digest unchanged.

**(e) Sources**
- https://www.sqlite.org/lang_returning.html
- https://www.sqlite.org/limits.html#max_variable_number
- https://www.sqlite.org/lang_savepoint.html
- `MS/stmt.go:94-125`, `MS/sqlite.go:77-110`

---

## 9. The targets table (80 MB idle, etc.): defining baseline → target

**(a) Why we disagreed.** Several targets fail arithmetic or contradict each other.

**(b) The pulse baseline available today** (this session)

| Metric | Value | Source |
|---|---|---|
| DB size | 1.59 GB (407,437 × 4 KiB pages), freelist 0, `auto_vacuum=INCREMENTAL` | PRAGMAs on the clone |
| WAL | 201 MB, checkpoint seq 1, 3 h without a checkpoint | F2 |
| Largest objects | FTS 630 MB, references + indexes ~421 MB, edges + indexes ~245 MB, symbols ~205 MB | `dbstat` |
| Rows | 33,428 files, 409,929 symbols, 574,460 edges, 2,077,272 references | `count(*)` |
| `serve` RSS | ~87 MB live (README §2.7) | `[not re-measured]` |

**(c) How to define a target properly**

1. **Each target names its metric, scenario, percentile and fixture.**
   - Example: "`serve` RSS after 10 min idle, pulse, macOS arm64, `ps -o rss`, max of 3 runs".
2. **The target is relative to a recorded baseline,** committed as JSON under `benchmarks/baselines/`.
   - Form: `target = baseline × (1 − x)`, or an absolute bound derived from arithmetic.
   - Example: WAL residual ≤ `journal_size_limit`; WAL peak ≤ largest transaction, which is itself a target.
3. **Every target has a lower-level budget that sums to it.**
   - Example: disk = Σ dbstat objects. The item 2/4 plan gives a predicted −110 MB (refs) −25 MB (edges) −350 MB (FTS est.).
   - A target the budget cannot reach is rejected at review time.
4. **Equivalence is a target row:** incremental == full digest, 0 differences.
5. **Regression tolerance:** CI fails on >10% drift from baseline on 3-run medians. A new baseline is committed only with a stated reason.

**(d) Recommendation.** Add `graphlume doctor --baseline --json` to emit the table above (dbstat per object, WAL size and checkpoint seq, row counts, RSS, p99 transaction from the trace). Store pulse plus two public repos.
- Effort S-M. Risk none.
- Verification: two consecutive runs agree within 2% on sizes.

**(e) Sources**
- https://www.sqlite.org/dbstat.html
- README §2.9 and final-review §2.4 (targets row)

---

## Summary of recommendations

| # | Recommendation | Effort | Risk |
|---|---|---|---|
| 1 | No OFD/fdatasync. Guard the `installIndex` swap (reader reopen on inode change), ban `os.Open` on DB files, `checkpoint_fullfsync` on darwin | S | Low |
| 2 | EQP golden audit; drop the 2 prefix reference indexes and make status partial; `filelinks` → `NOT INDEXED`; edge 8→5 merge; ANALYZE after Resolve plus `ANALYZE sqlite_schema` per connection; keep hints | S→M | Med |
| 3 | No second DB for proof. Staging table + chunked apply. Shrink FTS in place; `fts.db` only as a stamped derived cache | M | Low-Med |
| 4 | Stop per-commit FTS `optimize`; contentless-delete `files_fts` + flate-compressed redacted `file_text`; rowid = file_id | S + M | Med |
| 5 | Nothing new for `unresolved_refs`; additive `files` columns | S | Low |
| 6 | Keep autocheckpoint; `journal_size_limit`; bound transaction size; **probe and fix reader pinning (F2)** | S-M | Low |
| 7 | Flip + chunked reclaim; reader reopen for pulls; generation files stay deferred | M | Low |
| 8 | Fewer B-trees first; `WithoutCancel` for per-row Exec; multi-row only for refs, within a file, after a profile | S | Low |
| 9 | Baseline JSON from `doctor --baseline`; targets as baseline deltas with budgets | S-M | None |
