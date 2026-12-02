# Skeptic review, round 1: GraphLume Enterprise RFC

Reviewer stance: adversarial. Every verdict was checked against the code on branch `dev` (working tree, including the uncommitted slicing files), the two docs, and the module cache (`modernc.org/sqlite@v1.56.0`, `golang.org/x/sync@v0.25.0`). Paths are relative to the repo root. "unverified" means I did not confirm it.

Verdict key: CONFIRMED / FLAWED (fixable) / WRONG / UNPROVEN / OVER-SCOPED.

## Headline findings (details below)

1. **The RFC names a library API that does not exist.** `sqlite.OFDLocking()` and `sqlite.Fdatasync()` are not in modernc.org/sqlite v1.56.0. Its only exported funcs are `NewConnector`, `Register*`, `MustRegister*` and `Limit`. The only "OFD" strings in the module are `F_OFD_*` constants in generated lib code (`lib/sqlite_g_0000000000000003.go:819-825`). These options look borrowed from ncruces/go-sqlite3. They are in Sprint 1.
2. **Migration step 3 ("DROP INDEX on the 5 redundant secondary indexes on `edges`") would break the product.** No index on `edges` is redundant. `idx_edges_src`, `idx_edges_dst`, `idx_edges_conf` and `idx_edges_evidence` are named in `INDEXED BY` in 25 production queries, and `INDEXED BY` a missing index is a hard "no such index" error. Examples: `graph/graph.go:442,445`, `graph/neighbours.go:160-164`, `graph/hubprune.go:196,198,334,337`, `registry/answers.go:737-760`, `registry/structure.go` (11 sites), `registry/contradicted.go:96`, `registry/filelinks.go:55`, `registry/runstats.go:149`. `idx_edges_src_fk` and `idx_edges_dst_fk` exist solely for the FK cascades (`0001_schema.sql:946-951`). Without them, every symbol delete in `ReplaceFile` scans the whole `edges` table.
3. **The invalidation engine (§5.3) is unsound against GraphLume's own resolver and fails its existing equivalence tests.**
   - Layer C queries only `unresolved_refs`. Adding a definition also changes already-*resolved* and *ambiguous* references. The pinned cases "cardinality crossing 1 -> 2 breaks repo-unique name binding" and "add a class with the same method name" (`pipeline/reresolve_equivalence_test.go:179-214`) would go stale. The df>500 "non-triggering" breaker deliberately leaves wrong edges in place.
   - Layer A's "zero external files invalidated on body edits" is false under the current data model. `ReplaceFile` deletes and re-inserts the file's symbols with new IDs, which cascade-deletes incoming edges and resets callers' refs. The existing cost test pins exactly 2 re-resolved files for a body edit (`reresolve_equivalence_test.go:433-447`).
4. **Moving compiler proof to `enrichment.db` (§5.1, §6 step 2) breaks the proof model.**
   - There is no stable cross-edit symbol key. Symbols are unique on `(run, fqn, file_id, start_line)` and FQN alone is not unique.
   - Negative proof is lost: `withdrawContradicted` deletions, `compiler_other`/`compiler_installed` ref stamps and `compiler_coverage`.
   - "Zero proof lost" is false. Proof also lives in `symbol_references.resolution_source`, `compiler_coverage` and the ruled-out refs.
   - The heuristic-rebuild path would resurrect edges the compiler withdrew.
5. **The headline targets and CI gates are invented, and several cannot be met by construction.**
   - A ≤1 ms p99 `PreToolUse` gate is impossible, because spawning the 74 MB binary alone measured 20 ms (5/5 runs of `graphlume --version`).
   - "Proof coverage climbs monotonically while files are edited" contradicts the RFC's own content-hash freshness rule.
   - The RAM targets fail the arithmetic: about 87 MB live for pulse against an 80 MB idle target, and 500-770 MB live for the monorepo against 250 MB.
   - A fanout ratio of 1.0 for body edits contradicts the data model.
   - The problem statement itself says "Reads are not the problem" (search answers in 0.1 s).

---

## §1 Executive summary claims

**1.1 Diagnosis: an architectural coupling failure, not a SQLite ceiling (12 timeouts, a 21-minute single-core stall, one serial, non-resumable, exclusive-lock pass).**
- Verdict: **CONFIRMED**
- Evidence: problem statement §2 table (12 passes, 0 successes, 304 s each, 21+ min, 106% CPU); `incremental.go:299-805`; `autoindex.go`.
- Acceptable as is.

**1.2 "Reads, MCP queries, hooks become 100% lock-free and sub-millisecond (<1 ms p99) via an immutable RepoSnapshot."**
- Verdict: **OVER-SCOPED** (and UNPROVEN)
- Evidence:
  - The problem statement says "Read latency: a search answers in 0.1 s. Reads are not the problem" (`scaling-challenges...md:25`).
  - The read stall that does exist is the refresher mutex: `editrefresh.go:115-220` holds `r.mu` across a 2 s lock wait, the diff, a 2.5 s sync reindex and a sync embed.
  - That is fixable with single-flight plus async refresh (doc §6 Q2) without an in-RAM graph.
  - Sub-ms reads give agents with multi-second LLM turns no visible benefit.
  - "Zero SQLite calls" is not achievable for most tools (see §4.1).
- Better: make refresh single-flight and non-blocking (answer from the current index with an explicit "pending N files" note). Patch or mmap the CSR (see Missing points). Keep SQLite as the read path.

**1.3 "Write ingestion (enqueue) is non-blocking, <200 µs, via a lock-free MPSC queue."**
- Verdict: **FLAWED**
- Evidence:
  - Git hooks and `hook pre-tool` are separate processes. Process start for the installed binary (`~/bin/graphlume`, 73.8 MB) measured 0.02 s on 5 of 5 runs.
  - The RFC's own sketch (§5.2) uses three Go channels (`p0`, `p1`, `p2`), which are mutex-based, not lock-free.
  - The 200 µs figure covers only the IPC hop.
- Acceptable if restated as "IPC hop <1 ms; end-to-end hook ≈ process start (~20 ms) + IPC", and if the "lock-free" wording is dropped.

**1.4 "Single-writer actor, ≤200 ms BEGIN IMMEDIATE batches, readers never blocked, enrichment never starves."**
- Verdict: **FLAWED**
- Evidence:
  - One writer in WAL is CONFIRMED.
  - Several existing operations are single transactions that cannot be cut to 200 ms without redesign:
    - `CommitRun` includes the digest, the full rollup rebuild and the cascade delete of the previous run (`registry.go:236-374`).
    - `ResetFileResolutions` (`registry/reresolve.go:422-494`).
    - `ResetHeuristicResolutions` for the whole run (`prune.go:93-121`).
    - The run-wide passes inside every `Resolve` (`resolve.go:302-376`).
  - The RFC does not say how these are sliced.
- Acceptable with a list of every write transaction, its measured p99 on pulse, and a slicing or shadow plan for each one over 200 ms.

## §2 Root-cause table

**R1. Non-resumable monolithic passes**
- Verdict: **CONFIRMED**
- Evidence: `incremental.go:299-805`; HEAD used a 5-min whole-pass timeout (doc §7 "Committed HEAD").
- Note: `autoindex.go:119-134` is the *uncommitted* 10-min backstop, not the code that produced the 5-minute failures.

**R2. Hot-path read serialization**
- Verdict: **CONFIRMED**
- Evidence: `editrefresh.go:116,141,210-217`; `auditfile.go:38,135-145`; CSR keyed by (run, mutation_seq) and rebuilt from the full edge table (`graph.go:120-193`, `csr.go:160-170`).

**R3. Textual re-resolution blow-up**
- Verdict: **CONFIRMED**
- Evidence: `reresolve.go:236-477`; rule table doc §4 (segment matching :675-691, markers :321-341, `__init__.py` gives every Python file :315-320).

**R4. 8 B-trees, inline FTS5, and "unclosed/long serve readers pin the WAL at 200 MB"**
- Verdict: **FLAWED**
- Evidence:
  - 8 B-trees is correct: rowid, UNIQUE and 6 secondary indexes (`0001_schema.sql:177-207,946-957`).
  - The WAL claim is unproven:
    - serve has no long read transactions (doc §6: no `BeginTx` in `internal/mcp`; the only read tx is `LoadCSR`, `csr.go:165`).
    - No `journal_size_limit` is set anywhere (grep of `internal/`). SQLite therefore keeps the -wal file at the high-water mark of the largest transaction between checkpoints.
    - `ResetFileResolutions` over 100k edges or `CommitRun` alone explain 200 MB.
    - `checkpointWAL` falls back to PASSIVE, which reuses but never shrinks the file (`compact.go:185-216`).
- Fix: measure with `PRAGMA wal_checkpoint` stats. Set `journal_size_limit` (e.g. 64 MiB). Then decide whether readers matter.

**R5. Non-atomic per-file writes**
- Verdict: **CONFIRMED**
- Evidence: `incremental.go:444-470`; doc §4 "Transaction and atomicity boundaries".

**R6. Enrichment starvation "freezing pulse proof at 6.9%"**
- Verdict: **UNPROVEN** (causation)
- Evidence:
  - The 4×30 s retry is real (`enrich.go:280-293,355-368`).
  - 6.9% equals 39,917 / 574,460 edges. The ceiling also depends on which languages have an installed indexer: `RunCompilerIndexers` installs nothing (`compilerindex.go:273-274`); scip-clang and rust-analyzer are user-installed.
  - No `enrich.log` busy counts are cited.
- Needed: pulse's `enrich.log` busy-error counts and per-language coverage before attributing 6.9% to lock contention.

**R7. Security and CI correctness leaks**
- Verdict: **CONFIRMED** (each sub-claim)
- Evidence:
  - No redaction in `parse/signature.go` (240 B cap at :10-12). `security.RedactFile` is used only for search content (`incremental.go:444`).
  - `os.ReadFile` at `pipeline.go:877,896`.
  - `architecture.Check(..., model.ConfidenceLow)` at `cli/policy.go:212` and `cli/ci.go:91`.
  - Name and enclosing-range fallbacks in `lsp/bridge.go:283-322`. The bridge runs only from `resolve` (`cli/resolve.go:235`).

## §3 Gap analysis

### A. Integrity

**A1. Collapse all per-file mutations into one BEGIN IMMEDIATE transaction.**
- Verdict: **CONFIRMED**
- Evidence: `incremental.go:444-470`; `ReplaceFile`, `writeIncrementalAnalysis`, `AddGeneratedFrom`, `AddSchemaColumns` and `ReplaceFileReferences` each open their own tx.
- Notes:
  - This needs a tx-passing registry API (`registry.Tx`), a real refactor of about 6 writers.
  - A cheaper interim fix is to write `content_hash` last (doc §4 Q1), so `Diff` detects partial files.
  - It is also the real fix for A3's transient window.

**A2. Run heuristic Resolve on the staging run before CommitRun.**
- Verdict: **FLAWED**
- Evidence:
  - The direction is right (doc §4 Q7; `resolve.go:248-250` comment).
  - On a first index, `DeferBulkObjects` drops `idx_refs_name_binding`, `idx_refs_run_name` and other indexes (`bulkload.go:33-42`). Production queries name them in `INDEXED BY` (`registry/hierarchy.go:54`, `subtypedecl.go:143`, `answers.go:264,755,815,823`, `structure.go:134,939`, `valueuse.go:101`), so `RestoreDeferred` must run *before* Resolve. Whether these exact queries run inside Resolve is unverified.
  - Resolve before commit lengthens time-to-first-answer, and it contradicts §7's "cold build ≤2.5 min at 250-300 files/s", which is a parse-only rate.
- Acceptable with this order: RestoreDeferred → Resolve(staging) → CommitRun. Restate the cold-build target to include resolve, or publish twice (unresolved then resolved) with an explicit `state: resolving`.

**A3. Orphaned staged bindings; "client_calls is never re-bound incrementally".**
- Verdict: **WRONG** (premise)
- Evidence:
  - `BindClientCalls` re-reads *every* client call in the run and rebinds idempotently (`registry/clientcalls.go:132-158`). It runs inside every `Resolve` (`pipeline/resolve.go:338`), and incremental always runs `Resolve` at least once (`reresolve.go:388`).
  - `BindTableAccesses` likewise reads all rows (`dataaccess.go:93-96`).
  - A deleted file sets `tableTouched` and `configTouched` (`incremental.go:381-382`), so table and config bindings are repaired in the same pass.
  - What remains is the transient window between the `DeleteFile` commit and the Bind commit (crash or cancel), plus the O(all rows) cost of the full rebind on every pass. The RFC does not mention that cost.
- Fix: A1's single transaction closes the window. Make Bind* incremental (rows whose src file changed or whose `bound_symbol_id IS NULL AND binding='bound'`) for scale.

**A4. Unlocked writers, DEFERRED races, `RefreshRunStats` outside its tx, per-chunk autocommit in `MarkRuledOut`.**
- Verdict: **FLAWED**
- Evidence:
  - The gaps are real (`commands.go:1138,2339`; `scip.go:116`; `runstats.go:32-38`; `compilerproof.go:134-208`).
  - `_txlock=immediate` exists in modernc (`sqlite.go:332`, documented at `driver.go:150-152`).
  - It is a *connector-wide* setting. On the shared 8-connection pool it would turn read transactions such as `LoadCSR`'s `BeginTx` (`graph/csr.go:165`) and `depsummary.go:54` into write-lock holders.
  - "Route all writers through the daemon" is overreach. A mandatory `reindex.lock` in `migrate`, `doctor --vacuum`, `scip import` and init/setup achieves the same.
- Acceptable: use `_txlock=immediate` only on a dedicated 1-conn writer pool and take the lock in the 4 commands.

**A5. Slicing and backlog defects; fix with SQLite durable queues keyed by run_id, per-file producer_version and a Resolve file allowlist.**
- Verdict: **CONFIRMED** (defects); fix mostly right
- Evidence: doc §4 "Uncommitted slicing work" analysis items; `incremental_slices.go:24-68,211-270`; `resolvebacklog.go`.
- Caveats:
  - A per-file `producer_version` fixes the livelock but still re-parses *every* file after any binary upgrade (`incremental.go:171-193`: a different producer sets every prior hash to "").
  - The allowlist must cover the pending references `ReplaceFile` reset into callers (doc §4: "the cap bounds resets, not resolution"), or the bound is illusory.

**A6. Stale counters, unchecked `deferred_schema`, a probe file written on read-only open; fix with `unix.Access`.**
- Verdict: **FLAWED**
- Evidence:
  - The gaps are real (`registry.go:343-350`, `sqlite.go:319-324`).
  - `unix.Access` does not exist on Windows. GraphLume targets Windows.
  - `access(W_OK)` does report EROFS, but SELinux denials may differ from an actual open.
  - `immutable=1` on a directory another process can still write is a corruption risk the RFC does not discuss.
- Fix: use `x/sys/windows` `GetFileAttributes` / a security check on Windows. Use `immutable=1` only for a genuinely read-only mount (statfs `ST_RDONLY`), not for "dir not writable by me".

### B. Security

**B1. Redact `signature` and `doc` before persistence and at serve time.**
- Verdict: **CONFIRMED**
- Evidence: `parse/signature.go` has no redaction call; `RedactFile` is used only at `incremental.go:444`.
- Missing: existing indexes already hold secrets. The migration must redact in place, since only serve-time redaction protects old rows. Add a migration that rewrites `symbols.signature`/`doc` through `security.Redact`.

**B2. `ReadFileContained` (`os.OpenRoot`, `O_NONBLOCK`, regular-file check, LimitReader) on both paths; hash the bytes parsed.**
- Verdict: **CONFIRMED**
- Evidence: `os.ReadFile` at `pipeline.go:877,896`; `go 1.26.0` in `go.mod`, so `os.OpenRoot` (Go 1.24+) is available.
- Note: `O_NONBLOCK` has no Windows meaning (no FIFOs). Gate it by build tag.

**B3. `workspace.yaml` path traversal and an uncapped read.**
- Verdict: **CONFIRMED**
- Evidence: `acquire/workspace/detect.go:59-80` (`os.ReadFile`, `filepath.Join(absRoot, p)` with no containment check).

**B4. SCIP cache poisoning: store SHA-256 of the `.scip` in `.key`; move the cache to `$XDG_CACHE_HOME`.**
- Verdict: **FLAWED**
- Evidence:
  - Validity today is key plus size (`compilerindex.go:1078-1085`).
  - The stated threat is a *committed* `.graphlume/scip/` pair. A SHA-256 stored in the attacker-supplied `.key` is attacker-controlled too, so it adds nothing against that threat.
  - Only relocation outside the repo, or an HMAC with a per-user secret, defends.
  - The CI-pulled index path (`compilerpull.go:139`) needs its own provenance check.
- Acceptable with the relocation (or HMAC) alone, plus signature verification on pulled indexes. `$XDG_CACHE_HOME` must map to `os.UserCacheDir()` on macOS and Windows.

**B5. Per-language build consent; fail-closed restrictions in `NewPlanWith` and `Execute`.**
- Verdict: **CONFIRMED**
- Evidence: `enrich.go:247`; `orchestrate.go:516,533,536`; restrictions clamped only in `cli/root.go:405-416` (doc §5 Q6-7).

**B6. Token file mode, HTTP timeouts and rate limits, a race on the per-session config.**
- Verdict: **CONFIRMED** (the race is unverified)
- Evidence: `serve_http.go:106-111,291-294`; `serve_noindex.go:331-336`.
- Note: rate limiting on a loopback, token-gated server is low value. Timeouts and the 0600 check are the substance.

**B7. Parser supply chain: isolate the parser behind an interface with differential fuzz; remove the `init()` Setenv; count panics.**
- Verdict: **FLAWED** (part already done)
- Evidence:
  - The seam and the differential test already exist. `parse/backend.go:1-32` describes the `Backend` interface and `differential_test.go`, and `go.mod` carries the official `tree-sitter/go-tree-sitter` for the cgo swap.
  - The Setenv is real (`parse/heapceiling.go:27-31`).
- Acceptable: scope this down to "run differential fuzz in CI with cgo enabled; remove Setenv; count panics".

### C. CI and edit correctness

**C1. `min_confidence` in `policy.ArchRule`; SARIF level capped by confidence.**
- Verdict: **CONFIRMED**
- Evidence: `cli/policy.go:212`, `cli/ci.go:91`; `report/sarif.go:200-212` maps only severity; "0.0-2.8% precision" pinned in `capability/impact/floor_test.go:61,253`.

**C2. Cap LSP fallback matches at high/inferred.**
- Verdict: **FLAWED**
- Evidence:
  - The fallbacks are real (`lsp/bridge.go:296-322`).
  - The RFC is inconsistent with SCIP. `scipimport` reattributes an unindexed source to the enclosing definition and "still stamps exact" (`import.go:779-839`; doc §5 Q3). That is the same class of mapping heuristic.
- Fix: one written rule for "what a compiler proved": the target location is proved, and the indexed-symbol mapping is a separate confidence. Apply it to the LSP bridge and SCIP reattribution alike.

**C3. `tests` floor at medium; `IsTestSymbol` needs a path or framework predicate.**
- Verdict: **CONFIRMED** (per the doc; not re-read by me, so unverified at line level)

**C4. `rename` via `CommitChecked`; `verify` heuristic exclusions advisory; BFS provenance relaxation.**
- Verdict: **FLAWED** (minor)
- Evidence: `CommitChecked` exists (`edit/editor.go:396`).
- The issue: "relax BFS when a deeper path yields higher confidence" turns BFS into a widest-path (max-bottleneck) search. Its cost, determinism and depth bound are unspecified.

**C5. Typed `ResolutionReason`; `prior_detail`; `ClearCompilerProof` restore; candidate truncation counters.**
- Verdict: **CONFIRMED**
- Evidence: `guided.go:407-417`; `upgrade.go:101-103`; `compilerproof.go:40-44`; `pipeline/resolve.go:160` (`DefaultPerNameLimit`).

**C6. `CHECK(source <> '')`; scope `CheckGoTypes` to dirty packages plus reverse importers.**
- Verdict: **FLAWED**
- Evidence:
  - SQLite cannot add a CHECK to an existing table without the 12-step table rebuild. On `edges` (575k rows on pulse, 6M on the target) that violates "migrations, not rebuilds". A `BEFORE INSERT/UPDATE` trigger does the same job additively.
  - Scoping go/types to reverse importers is **unsound for Go's structural interfaces**. `collectImplCandidates` gathers named types and interfaces from *every* checked package (`resolve/gotypes/implements.go`). A method-set change in package X can create or remove an IMPLEMENTS edge to an interface in package Y that never imports X.
- Fix: use a trigger for the CHECK. Scope go/types to dirty packages plus reverse importers *plus* any package declaring an interface whose method names intersect the changed method set (or recompute implements over cached type info).

### D. Scaling

**D1. Over-approximated re-resolution: the 3-layer invalidation; move run-wide binds out of the ancestry loop.**
- Verdict: **FLAWED**
- The run-wide-binds point is right: `Resolve` runs mounts, handlers, `BindClientCalls`, `bindInfra` and `UnifyEventSymbols` per round (`resolve.go:302-376`).
- The 3 layers are unsound (see §5.3).

**D2. 3-DB split, `WITHOUT ROWID` `heuristic_edges` with 2 B-trees, `refs_blob`.**
- Verdict: **WRONG**
- Evidence:
  - See §5.1 and §6 step 3 (25 `INDEXED BY` sites, FK cascades).
  - `refs_blob` packs `symbol_references` into zstd/protobuf. 31 non-test source files query `symbol_references` with SQL, from `registry/references.go`, `reresolve.go`, `answers.go` and `callgraph.go` to `capability/supplychain/reach.go` and `cli/query.go`.
  - Per-reference resolution state is mutated in place by `MarkResolutions` (`UPDATE … FROM (VALUES …)`, `references.go:519-625`) and `MarkCompilerResolutions`.
  - A blob makes every one of those a decode-modify-encode of the whole file.
  - No measurement shows where the 1.6 GB goes, although `cli/indexsize.go:65` already reads `dbstat` per object.
- Better: run `indexsize` (dbstat) on pulse first. Candidate wins with no API break:
  - drop `files_fts.content`, the full text stored twice, and switch to an external-content FTS keyed to files;
  - `journal_size_limit`;
  - partial indexes on `symbol_references` (most of the 1.08M unresolved rows never need `idx_refs_bound_sites`, which is already partial).

**D3. Independent `enrichment.db` write lock plus a query-time overlay.**
- Verdict: **FLAWED**
- Evidence:
  - The proof import must join compiler facts to the *current* symbols (`import.go:609-731`: (path, name, start line)). With symbols in another DB under a different writer, the join reads a moving target. The RFC has no cross-DB snapshot for the importer.
  - The contention can be solved with one writer: make import chunks (≤2,000 edges, already the flush size, `import.go:962`) queue items in the same writer with priority. Then nothing waits 4×30 s.
- Better: one DB, one writer queue, the enrichment import as interleaved P1 chunks.

### E. Operations

**E1. Process and lifecycle hazards; unify under the daemon; refresher backoff; lock `config.yml`; PID in `lockWithin`.**
- Verdict: **CONFIRMED** (except "unify under daemon", which is OVER-SCOPED)
- Evidence: doc §7 lock table (`clean.go:282-308`, `indexlock.go:72-108`, `editrefresh.go:153,161-164`, `watch.go:258-263`, `declined.go:122-158`).
- Every listed fix works without a daemon.

**E2. CLI and workspace drift.**
- Verdict: **CONFIRMED**
- Evidence: doc §7 risk 12; `config.go:713`, `init.go:407`, `setup.go:48`; `workspace_scope.go:23-53`.

**E3. Dead telemetry; blind `status`.**
- Verdict: **CONFIRMED**
- Evidence: no non-test caller of `observe.Init` (grep); `autoindex.go:167`.
- Add: OTLP export must default off and must not carry paths or symbol names (local-first constraint).

**E4. Machine-wide governor; Windows ctime gap; fix with NTFS USN/FileIndex or a periodic sweep.**
- Verdict: **FLAWED**
- Evidence:
  - The gap is real (`acquire/fs/trust.go:40-60`; only `ctime_darwin.go` and `ctime_linux.go` exist).
  - USN journal reads need a volume handle (`\\.\C:`), which is administrator-only in practice. The unprivileged FSCTL variant exists only on newer Windows 10 builds (unverified), and USN does not exist on FAT/exFAT or network shares.
  - A simpler pure-Go fix: `GetFileInformationByHandleEx(dir, FileIdBothDirectoryInfo)` via `x/sys/windows` (already in `go.mod`) returns `ChangeTime` for every entry of a directory in one call, the Windows equivalent of reading ctime from a directory listing.
- Fix: implement `ctime_windows.go` that way. The governor itself is fine (see §5.5).

## §4 Target architecture and the four read mechanisms

**4.0 Daemon-centric target with all reads from RAM.**
- Verdict: **OVER-SCOPED**
- The problem statement asks for convergence of updates (C1-C3), short fair writers (C5), proof scheduling (C8) and many-repo coordination (C9). Reads are explicitly not the problem.
- The design adds a second source of truth (RAM ahead of SQLite) and a second execution mode (daemon vs `--standalone`/CI), both of which must stay equivalent and be tested.

**4.1 RCU `atomic.Pointer[RepoSnapshot]`: zero locks, zero SQLite calls, snapshot isolation per tool call.**
- Verdict: **WRONG** as stated
- Evidence:
  - Tools read far more than the graph: FTS (`deftext.go:214-230`), references (31 files), signatures and docs, tables, config, infra, endpoints, `generated_from`, embeddings, source excerpts from disk, run stats.
  - The `RepoSnapshot` struct holds only edges, symbols and health, so most tools still hit SQLite (or disk) outside the snapshot. "Snapshot isolation across all queries in a tool call" therefore holds only for graph queries.
- Memory arithmetic (`CompactEdge` = 4+4+4+1+1+2 pad+4 = **20 B**; CSR stores out and in, so 40 B/edge):
  - pulse: 574,460 × 40 B = 23 MB edges, plus offsets ~3 MB. 373,101 symbols × ~130 B (two string headers 32 B, fqn "path:name" ~60 B, ids and lines ~24 B, name-index map share ~15 B) = 48 MB. Name map ~12 MB. Total **~87 MB live**, about 175 MB heap at GOGC=100, against an **80 MB idle target**.
  - Monorepo: 6M × 40 B = 240 MB. Symbols scale with edges at pulse's ratio (0.65), so 3.9M × 60-130 B = 234-507 MB. Total **~500-770 MB live** against a **250 MB idle target** and a 1.5 GB indexing peak that also has to hold parse arenas (the `budget.go` comment measured 962 MB peak heap at a 64 KB parse cap on a 2,110-file corpus) and go/types (2 GiB default ceiling, `loader.go:61-74`).
  - Idle eviction after 5 min means a cold reload. The context catalogue already measures a p95 of 1.34 s at 94k symbols (`context/doc.go:46-70`); linear extrapolation to 3.9M symbols is about 55 s. "Sub-ms p99" holds only for warm repos.
- Better: write an immutable, arena-packed `graph.<gen>.csr` file at commit and **mmap** it (`x/sys/unix.Mmap` / `x/sys/windows.MapViewOfFile`, both pure Go). N serve processes then share page cache with no heap duplication, no daemon, constant-time open, and correct RSS accounting.

**4.2 O(Δ) copy-on-write delta: `(BaseCSR, TombstoneFileBitset, DeltaAdjacency)`, a ~50 ns swap, compaction at 5%.**
- Verdict: **FLAWED**
- Evidence:
  - `DeltaOut`/`DeltaIn` are plain Go maps. A new snapshot either copies the maps, which is O(|Δ|) per edit (growing until compaction), or shares and mutates them, a data race on published snapshots. A persistent map (HAMT) or append-only per-generation delta segments are needed.
  - Symbol IDs churn on every `ReplaceFile` (AUTOINCREMENT, delete plus re-insert), so the base's incoming adjacency for an *unchanged* target still contains edges from tombstoned sources. Every lookup must filter by `FileID` and merge, which is not "contiguous slice".
  - Re-resolution rewrites edges in files that were *not* edited (rule 2 touching files), so those must be tombstoned too. Δ then grows with fanout, not edit size.
  - Compaction at 5% (30k edges on the target) is an O(E) rebuild, and it must not block the writer.
- Acceptable: persistent structures, stable symbol IDs (see Missing points), and a measured compaction cost.

**4.3 Sub-ms PreToolUse hooks via IPC, `dirtyPathSet` and `stat(mtime,size,inode)`.**
- Verdict: **WRONG**
- Evidence:
  - End-to-end hook latency is bounded below by process start, measured 20 ms.
  - Today's hook checks *content hash* equality with disk before answering (`hookindex.go:149-165, 238-288`). Replacing that with stat is a correctness **downgrade**: it misses a same-size edit within the racy window, which is exactly the case `trust.go`'s "WHY 5" guards with ctime, and which Windows cannot guard.
  - On macOS the watcher is a directory-scan backend that sweeps every 2-30 s (`watch/scan.go:57-65`), so `dirtyPathSet` can be 30 s stale.
- Acceptable: keep the hash check, or stat plus ctime plus a racy-window hash, and state latency as "≈ process start + IPC".

**4.4 Lock-free async audit: a ring buffer drained in 50 ms batches.**
- Verdict: **FLAWED** (minor)
- Evidence: a bounded ring drops lines under bursts and loses up to 50 ms on crash. Standalone processes still need `audit.lock` (multi-process rotation is pinned by `auditfile_test.go:155-337`).
- Acceptable: count drops (the existing `Dropped` counter), and keep flock for rotation in standalone mode. Moving the audit write off the request path with a channel is enough; "lock-free" adds nothing.

## §5.1 Storage split, schema, hardening

**5.1.0 Split into `index.<gen>.db`, `enrichment.db` and `fts.db`.**
- Verdict: **FLAWED**
- Evidence:
  - Transactions that span attached WAL databases are atomic per file, not across files (SQLite ATTACH semantics).
  - Every FK cascade that today keeps FTS, proof and embeddings consistent (`replace.go:267-323`) becomes hand-written cross-file cleanup.
  - The "never orphan FTS" invariant (doc §2 invariant 6) is given up for an async drain, so search serves deleted or stale symbols until the drain completes.
- Acceptable only for `fts.db`, as a derived, rebuildable cache with a generation stamp checked at query time. Not for proof.

**5.1.1 `files` (file_id INTEGER PRIMARY KEY, path UNIQUE, `interface_hash`, `producer_version`, `refs_blob`).**
- Verdict: **FLAWED**
- Evidence:
  - It silently drops run scoping (`index_run_id`, `UNIQUE(index_run_id, path)`, `0001:92-123`) and with it staging runs, `CommitRun` and the "one committed run" invariant (`0001:932`). §6 never migrates that.
  - It drops `AUTOINCREMENT`. With plain `INTEGER PRIMARY KEY`, SQLite reuses max+1 after deleting the highest id. With FTS and proof living in other DBs with no FK, a stale `fts.db` row can then point at a *different* file. Today `files`, `symbols` and `edges` are AUTOINCREMENT (`0001:93,126,178`) precisely to prevent reuse.
  - `interface_hash` is defined loosely ("exported/visible"). See §5.3.

**5.1.2 `file_imports(file_id, target_module_hash, kind) WITHOUT ROWID`.**
- Verdict: **WRONG**
- Evidence:
  - The table name collides with the existing `file_imports` (`0001:362-370`: run, file_id, path, alias, start_line; UNIQUE(file_id, path, alias)). §6 step 1 says "create file_imports". That fails, or with IF NOT EXISTS silently keeps the old shape.
  - A hash of a "normalized module path" also assumes every language has file-precise imports (see §5.3 Layer B).
- Fix: a new name (`import_targets`), derived from the existing table.

**5.1.3 `unresolved_refs(lang, root, name_hash, file_id)`.**
- Verdict: **FLAWED**
- Evidence: it covers only unresolved references. Adding a definition changes resolved (repo-unique T5, memberByName "single declaring type") and ambiguous (cardinality 8→9) references too; see §5.3 Layer C.
- Fix: index *all* references by `(lang, name_hash)`, keeping the outcome, so the selection can be sound.

**5.1.4 `heuristic_edges`, PK (source_file_id, source_symbol_id, kind, target_symbol_id, line), conf 1..3, plus `idx_hedges_target`.**
- Verdict: **WRONG**
- Evidence:
  - It drops `evidence_file`, `evidence_col`, `source`, `detail`, `prior_confidence` and `prior_source` (`0001:177-207`). That breaks the constraint "every relationship carries confidence and evidence", `graphlume accuracy` (which needs `prior_*`, per the comment at `0001:189-201`) and the `neighbours.go:160` projection.
  - Ownership today is by `evidence_file`: `deleteFileRows` deletes "edges with evidence_file = path whose endpoints are elsewhere" (`replace.go:267-323`). Supertype edges use the header owner, and `impl Trait for Type` uses the implementer (`resolver.go` "Writing edges"), so source-file ≠ evidence-file exists and keying by source file breaks replace-by-file.
  - The table holds non-resolver edges too (EXPOSES, event, infra and CONSUMES edges, with `source` in {config, runtime, …}). The table has no `source` column.
  - With no FK, the cascade from symbols must be hand-written.
- Better: keep `edges` and stop deleting and re-inserting symbols (stable IDs). Most write amplification comes from churn, not index count.

**5.1.5 `dirty_files`, `resolve_queue` in SQLite.**
- Verdict: **CONFIRMED** (good)
- Replaces `reindex.pending` and `resolve.backlog` with transactional state.
- Add: `run_id`/generation column; priority ordering index; a "last error" column for poison items.

**5.1.6 `index_state`, `resolve_audit_log`.**
- Verdict: **UNPROVEN**
- Named in the table and in §6 step 1 but never defined. `index_state` is already a column of `index_runs` (`0001:65-71`).

**5.1.7 `proven_edges` in `enrichment.db` (string keys, `source_content_hash`).**
- Verdict: **WRONG**
- Evidence:
  - No stable `source_symbol_key`/`target_symbol_key` exists. FQN is not unique (symbols UNIQUE on `(run, fqn, file_id, start_line)`, `0001:125-175`), heuristic FQN is `path:name` (`model.go:420`), and go/types facts carry no SCIP symbol (strict join on path, name and line, `import.go:411-430`).
  - Freshness is checked only on the *source* file hash. An edit to the target file that shifts lines makes the target key dangle while the overlay still serves the edge as exact.
  - Negative proof is missing: `withdrawContradicted` deletions (`import.go:992-1048`), `MarkRuledOut` / `compiler_other` / `compiler_installed` ref stamps, and `compiler_coverage`. When the heuristic layer re-resolves a file, edges the compiler withdrew come back.
  - "Never downgrade" changes meaning. Today a compiler row upgrades the heuristic row in place on a UNIQUE key that excludes confidence (`0001:189-207`, `upgrade.go:160-250`), so `callers` shows one row. The overlay must dedupe heuristic against proven at query time in every SQL query (55 non-test files read `edges`). One missed query shows a call twice or at the wrong tier.
- Better: keep proof in `edges` (upgrade in place). Make proof survive `ReplaceFile` by **not deleting rows whose evidence is unchanged** (stable symbol IDs plus diff-apply of the edge set).

**5.1.8 `fts.db` with an async drain.**
- Verdict: **FLAWED**
- Evidence: separation does not reduce total disk (§7 counts all 3 DBs). The real FTS cost is `files_fts` storing full content (not external-content, `0001:216-221`).
- Acceptable as a derived cache with staleness surfaced in the envelope. The bigger win is external-content FTS.

**Hardening H1: two pools per DB (1 writer with `_txlock=immediate`, 4 read with `mode=ro`).**
- Verdict: **CONFIRMED**
- Evidence: `_txlock` exists (`modernc sqlite.go:332`).
- Caveat: `_txlock` only on the writer connector (see A4).

**Hardening H2: `sqlite.OFDLocking()` and `sqlite.Fdatasync()`.**
- Verdict: **WRONG**
- Evidence:
  - Neither exists in modernc.org/sqlite v1.56.0. Exported funcs: `NewConnector`, `RegisterPageCache`, `Register*Function`, `RegisterCollationUtf8`, `RegisterConnectionHook`, `Limit`.
  - The OFD issue (closing any fd on the DB file drops POSIX locks) also has no trigger here: grep finds no non-SQLite `os.Open` of the DB file in `internal/`.
  - With `synchronous=NORMAL` in WAL, commits already skip fsync. Fdatasync would save nothing measurable.
- Fix: delete from Sprint 1.

**Hardening H3: pragmas (`page_size=8192`, WAL, NORMAL, MEMORY, `cache_size`, `foreign_keys=ON`).**
- Verdict: **FLAWED**
- Evidence:
  - Most are already set (`sqlite.go:171-180`).
  - `foreign_keys=ON` is meaningless for the proposed schema, which declares no FKs.
  - `page_size` changes need VACUUM outside WAL. The RFC limits it to new or repacked DBs, which is fine.
  - Missing: `journal_size_limit` (see R4).

**Hardening H4: `busy_timeout=250` on interactive connections.**
- Verdict: **FLAWED**
- Evidence: fine for daemon readers. For standalone CLI writers waiting on another writer, 250 ms produces spurious `SQLITE_BUSY`.
- Whether modernc's context cancellation interrupts a busy-handler sleep is unverified. The claim "so Go contexts are honored" needs a test.

**Hardening H5: `wal_autocheckpoint=0` during bulk, TRUNCATE at drain end or every 16 MiB.**
- Verdict: **FLAWED**
- Evidence:
  - Disabling autocheckpoint during a Tier 2 bulk on the live DB lets the WAL grow to the size of the bulk, contradicting the "WAL ≤ 32/64 MB" target.
  - TRUNCATE fails whenever any standalone reader is present, and falls back to PASSIVE (`compact.go:185-216`).
- Fix: keep autocheckpoint and set `journal_size_limit`.

## §5.2 Go data structures

**5.2.1 `RepoSnapshot`, `CompactEdge`, `RepoActor`, `LookupOutgoing`.**
- Verdict: **FLAWED**
- Evidence:
  - Go maps in an "immutable" snapshot (§4.2).
  - `uint32` IDs where the DB uses int64 AUTOINCREMENT. Each full rebuild adds ~3.9M symbol IDs on the target; no wrap check is specified (today's CSR has `checkCSRBounds`, `csr.go:55-60`).
  - `roaring` is a new dependency (not in `go.mod`) for a set that is at most 300k bits; a `[]uint64` bitset is 37 KB.
  - "Lock-free" priority queue is three channels.
  - `ProofOverlay map[uint32][]CompactEdge` keyed by uint32 contradicts the string-keyed `proven_edges`.

**5.2.2 Byte-weighted semaphore parse-ahead (`x/sync/semaphore.NewWeighted(64<<20)`, 8× weight above 512 KiB).**
- Verdict: **OVER-SCOPED** (already implemented, and the proposal is worse)
- Evidence:
  - `pipeline/budget.go` implements exactly this (`admissionWeight`, `pipeline.go:968-973`: >512 KiB weighs 8×). It deliberately **clamps** oversized files to the full budget.
  - `x/sync/semaphore.Acquire` with `n > size` blocks until ctx is done (`semaphore.go:68-72`). Swapping it in would hang on any file whose weighted size exceeds the cap.
- Fix: reuse `memBudget` in the incremental parse-ahead (`incremental_slices.go:86-168`).

## §5.3 Invalidation engine

**Layer A: early cutoff on `interface_hash`; body edits invalidate zero external files; "cuts 70-85%".**
- Verdict: **WRONG**
- Evidence:
  - The signature key already exists. `referenceableNames` compares `(Name, Kind, FQN, Exported, ParamCount, ReturnType)` (`registry/reresolve.go:36-52`), and a body edit already yields no changed names. The 70-85% has no baseline and is invented.
  - The external fanout for a body edit comes from **rule 2 (touching)**. `ReplaceFile` deletes the file's symbols and inserts new IDs, cascading incoming edges and resetting callers' refs to pending (`replace.go:287-317`). `TestIncrementalReResolvesOnlyWhatChanged` pins 2 files (the file and its caller) for a body-only edit (`reresolve_equivalence_test.go:433-447`).
  - Body edits change cross-file facts the hash does not cover: event publish/subscribe topics (`withEventRereads`, `incremental.go:577-614`), route declarations (`routeMountTouched`, :621-657), client calls, table accesses, config reads and infra units. All are bound run-wide.
  - "Exported" is wrong for languages that bind non-exported names across files: Go same-package unexported functions (`PackageIsDirectory`, `language.go:692,722,764`), `ProximityIsEvidence` languages (`language.go:674,708,731,771`), Python/JS module-level names, Ruby (no imports).
- Acceptable only with all of these:
  1. stable symbol identity across `ReplaceFile` (upsert by `(file, fqn, kind, ordinal)`, not start_line);
  2. a hash over *all* top-level and member definitions the resolver can see, with the same fields as `SymbolSignature`;
  3. separate change detectors for event, route, client, table and config facts.

**Layer B: reverse-import graph and prefix-scoped markers.**
- Verdict: **FLAWED**
- Evidence: "siblings + direct importers + transitive only for inheritance/re-exports" misses:
  - C/C++ include chains, which today are followed transitively through `passThroughExts` (`reresolve.go:733-763`).
  - `TypesAreGlobal` languages, where types are visible without imports (`resolver.go:1367-1371`).
  - `memberByName` with an unknown receiver: candidates are every type declaring that member name repo-wide (`shaped.go:1993-2095`), with no import relation at all.
  - JVM wildcard and Python star imports.
  - Go structural interface satisfaction (C6).
  - Markers: restricting to "files whose project_root_id changed" ignores importers *outside* the subtree whose module path changes when a new root is inserted (Python `extraPaths`, nested `package.json` names).
- Acceptable per language family: Layer B for languages whose `LanguageSpec` imports are file-precise, and name-based selection for the rest.

**Layer C: scoped `unresolved_refs` plus a df>500 circuit breaker ("non-triggering").**
- Verdict: **WRONG** (unsound by design)
- Evidence:
  - Fails the pinned equivalence cases "cardinality crossing 1 -> 2" (a resolved low edge must become ambiguous), "8 -> 9 crosses MaxCandidates" and "add a class with the same method name" (`reresolve_equivalence_test.go:179-214`).
  - The df breaker leaves known-wrong edges (e.g. a low `memberByName` edge to "the only type declaring `get`" after a second one appears). The problem statement asked for "soundly (provably sufficient)".
- Better: a breaker keyed on **definition count**, not reference df. If a name had >`MaxCandidates` (8, `resolver.go:38-54`) definitions before *and* after the change, unshaped bare and member outcomes stay ambiguous. Only the narrowing paths (same file, same dir, imports, receiver-type narrowing, guided retry over own dir/imports/receiver type) can change, and those are locality-scoped, so Layer B covers them. This is sound with respect to the resolver's own rules and cuts the `get`/`id`/`Open` fanout. Truncation at `DefaultPerNameLimit`=1000 must be accounted for.

**Pulse claim: "collapses invalidation … completing in ~10-15 seconds".**
- Verdict: **UNPROVEN**
- Evidence:
  - No measurement or derivation. Parse alone for 1,554 files at the full-build rate of ~300 files/s is ~5 s.
  - Resolve cost on pulse is unmeasured. The only figure, `references.go:523-534`, is ~180 s for a whole 25k-file tree, about 7 ms/file, or ~11 s for 1,554 files.
  - It excludes `CheckGoTypes`, which is whole-module (12.8 s for one unrelated trigger, `incremental.go:503-506`), `RestoreCompilerProof` (0.8-1.1 s per project) and the sound re-resolution of 1→2 crossings.
- Needed: a run on the cloned pulse index with `--trace-file`.

## §5.4 Cost model, tiers, manifest swap

**5.4.1 Cost model (`T_parse`, `T_res_live = E_mut·k_idx·c_btree`, `T_full`).**
- Verdict: **FLAWED**
- Evidence:
  - The model omits the dominant term, **resolution CPU** (candidate fetch plus rule evaluation per pending reference), and the run-wide passes per `Resolve` round.
  - Pulse failed in "reset resolutions: edges" and "heuristic inheritance", neither of which is B-tree writes.
  - No constant is measured.
- Fix: `T_res = refs(F_res)·c_resolve + rounds·c_runwide(N) + E_mut·c_write`. Fit the constants from `--trace-file` phases on 3 repos.

**5.4.2 Tier 1/2/3 thresholds.**
- Verdict: **FLAWED**
- Evidence:
  - Coverage gap: Tier 1 needs F_res < min(0.05N, 2000), which is 2,000 once N ≥ 40k. Tier 2 triggers at ΔF ≥ 500 or F_res ≥ 0.05N. At N = 300k with ΔF < 500 and 2,000 ≤ F_res < 15,000, **no tier applies**.
  - Tier 2 "drop `idx_hedges_target`, bulk-apply, rebuild" on a live DB contradicts the code's own rule that indexes are deferred only when no committed run exists (`bulkload.go:29-32` and `BulkLoadEligible`). Standalone readers get table scans or `INDEXED BY` errors.
  - Tier 3 does not say what happens to P0 edits that arrive during a 20-min shadow build (replay `dirty_files` into gen+1 before the flip). It also needs 2× disk (10-16 GB per the problem statement).
- Fix: make tiers total, e.g. by cost estimate rather than thresholds. Never drop indexes on a published DB. Specify replay and a disk-space preflight.

**5.4.3 Windows-safe atomic swap via `manifest.json` and `index.<gen>.db`.**
- Verdict: **FLAWED**
- Evidence:
  - Every existing reader opens `.graphlume/index.db` by path: `opendb.go`, the hook, `system` federation (opens member indexes, `system.go:20-75`), `workspace sync`, studio and portal, and old binaries. Committed git hooks may run a bare `graphlume` (`hooks.go:584-595`), so mixed versions are normal.
  - After the flip, old readers silently serve a frozen DB.
  - On Windows a file with open handles cannot be deleted unless opened with `FILE_SHARE_DELETE` (unverified for modernc's VFS), so GC needs reader tracking across processes, not just the daemon.
  - `-wal` and `-shm` per generation are not mentioned.
- Fix: keep the `index.db` name with in-DB run generations (today's model), or make the old file refuse (bump its `schema_migrations` so `checkNotNewer` stops old binaries, `migrate.go:144-148,352-365`) and route every reader through one resolver function.

## §5.5 Daemon and governor

**5.5.1 Per-user "socket-activated" daemon, auto-spawn, `--standalone` bypass.**
- Verdict: **FLAWED** (and OVER-SCOPED for C9)
- Evidence:
  - Not socket activation: there is no launchd, systemd or Windows service. It is spawn-on-first-use, which needs a spawn lock (two clients racing), stale-socket cleanup after crashes, and the 104-byte sun_path limit on macOS.
  - `$XDG_RUNTIME_DIR` is unset on macOS.
  - `\\.\pipe\…` needs an explicit DACL for the user SID and `PIPE_REJECT_REMOTE_CLIENTS` (named pipes are reachable over SMB). go-winio is already an indirect dependency.
  - On Windows, a child of a Claude Code session may be killed by the parent's Job object (`KILL_ON_JOB_CLOSE`); it needs `CREATE_BREAKAWAY_FROM_JOB` (unverified for Claude Code).
  - Version skew: an old daemon serving a new client. The protocol needs a version handshake and a per-binary-version socket name.
  - Per-repo trust boundaries inside one process: B6 is exactly a shared-config race. The daemon multiplies that risk across repos.
  - "~50 ms startup" is unmeasured and excludes snapshot load.
  - `serve --http` already serves many sessions from one process (`serve_http.go:179`). Reusing it as the shared server is a smaller step.
- Acceptable: phase 2, behind a flag, after the algorithmic fixes are measured, with the handshake, peer-credential check (`SO_PEERCRED`/`LOCAL_PEERCRED`), pipe DACL, spawn lock and Windows CI.

**5.5.2 Governor: 2 concurrent drains, 1 enricher machine-wide, 5-min idle eviction.**
- Verdict: **FLAWED** (the idea is good)
- Evidence: standalone and CI processes bypass it. Eviction contradicts the read-latency targets (§4.1).
- Better: machine-wide counting semaphores as N lock files under `os.UserCacheDir()/graphlume/slots/` (`flock`, pure Go, works without a daemon). Every process obeys them, daemon or not.

## §6 Migration

**Step 1: additive tables and nullable columns, empty `enrichment.db`/`fts.db`/`manifest.json`, "<1 s".**
- Verdict: **FLAWED**
- Evidence:
  - `ALTER TABLE ADD COLUMN` with a NULL default is O(1). CONFIRMED.
  - `file_imports` already exists (`0001:362`): a name collision.
  - `index_state` and `resolve_audit_log` are undefined.
  - Read-only commands never migrate; they return `ErrSchemaOutdated` (`migrate.go:371-387`). Which process migrates after a binary upgrade is unspecified (serve cannot).
  - Migrations are checksummed single-tx files (`migrate.go:143-221`). Creating *other* database files is outside that runner.

**Step 2: copy proven edges to `enrichment.db` in 10k chunks; "zero proof lost".**
- Verdict: **WRONG**
- Evidence:
  - No stable key (§5.1.7).
  - Rows that were heuristic before being upgraded must be split back into a heuristic row (from `prior_*`) and a proven row. Rows inserted directly by the compiler have no heuristic counterpart.
  - Proof also lives in `symbol_references.resolution_source='compiler'/'compiler_other'/'compiler_installed'`, `prior_resolution`, `compiler_coverage` and the SCIP cache sidecars, none of which are moved.
  - "Online background" chunks cannot be a migration in the existing runner and need a resumable state machine plus a mixed-state read path.

**Step 3: `DROP INDEX` on 5 redundant `edges` indexes ("fast metadata op"); route FTS to `fts.db`.**
- Verdict: **WRONG**
- Evidence:
  - The 25 `INDEXED BY` sites listed in the headline would error.
  - `idx_edges_src_fk`/`dst_fk` back the FK cascades (`0001:946-951`); `bulkload.go:29-32` refuses to drop them even for a first load.
  - DROP INDEX is not metadata-only: SQLite walks and frees every page of the index B-tree.
- Fix: drop nothing until a per-index usage audit (`EXPLAIN QUERY PLAN` over the query corpus) and a dbstat size breakdown exist.

**Step 4: idle shadow repack into `index.2.db` (`WITHOUT ROWID`, `refs_blob`, `page_size`), "no re-parsing", manifest flip.**
- Verdict: **FLAWED**
- Evidence:
  - "No re-parsing" holds for the repack, but the binary that performs it has a new producer version, so its next incremental marks every file Modified and re-parses (`incremental.go:171-193`), or trips `ErrBulkChange` into a full rebuild.
  - `interface_hash` is derivable from `symbols` without parsing, but "base types" come from EXTENDS edges, which are resolution output, so the cutoff would depend on resolution.
  - Old binaries keep reading `index.db` (§5.4.3).
- Fix: split "producer version" into a per-language parser-output version, so a binary upgrade re-parses only languages whose extractor changed. Freeze the old file so old binaries refuse it.

## §7 Targets, gates, plan

**7.1 Hard scale targets table.**
- Verdict: **UNPROVEN** (several contradicted)
- Evidence:
  - RAM: the idle targets fail the §4.1 arithmetic for both pulse and the monorepo. The pulse indexing peak of ≤512 MB conflicts with go/types' 2 GiB default ceiling and the measured parse heap in `budget.go`.
  - Cold build: "≤2.5 min at 250-300 files/s" is 33k/300 = 111 s of *parse only*, and A2 adds resolve to it. The monorepo "≤20 min at 250 files/s" is exactly 300k/250 = 1,200 s, which assumes zero resolve and perfect linearity.
  - Disk ≤500 MB from 1.6 GB has no dbstat breakdown.
  - Edit p99 ≤500 ms conflicts with today's fixed ~0.8-1.1 s `RestoreCompilerProof` per project and the whole-module go/types check.
- Fix: derive targets from a baseline measured on pulse and two other repos, stated as budgets per phase.

**Gate G1: p99 MCP and PreToolUse ≤1 ms during a bulk drain.**
- Verdict: **WRONG** for hooks (process start is 20 ms, measured)
- Unproven for MCP: tools that read SQLite and disk excerpts.
- Fix: gate server-side handler time per tool class, plus end-to-end hook ≤ process start + 5 ms.

**Gate G2: fanout ratio = 1.0 for body-only edits, <1.05 for new subtrees.**
- Verdict: **WRONG**
- Evidence:
  - The current model gives 2 for a body edit (the test pins it).
  - A new subtree must re-resolve existing files whose references cross a cardinality boundary (1→2, 8→9). A ratio gate rewards unsoundness.
- Fix: the primary gate is **equivalence**, incremental == full on edges *and* reference outcomes, with go/types and SCIP enabled (extend `TestIncrementalEquivalence`, `reresolve_equivalence_test.go:382`, which today runs without `Root`). Report fanout per cause; do not fix it to a ratio.

**Gate G3: WAL ≤250 KB per 1,000 mutated edges; p99 BEGIN IMMEDIATE hold ≤200 ms.**
- Verdict: **WRONG** (arithmetic)
- Evidence: 250 KB at 8 KiB pages is ≤30 distinct pages per 1,000 edges. `idx_hedges_target` is ordered by target, which is unrelated to the source file being replaced, so 1,000 edges to scattered targets touch up to 1,000 leaf pages, about 8 MB of WAL. Only the PK side clusters.
- Fix: gate WAL per transaction and as a steady-state ceiling, not per edge.

**Gate G4: under 10-file edits every 5 s, proof coverage climbs monotonically with zero busy errors.**
- Verdict: **WRONG**
- Evidence: the RFC's own freshness rule (`source_content_hash`) invalidates proof for every edited file, so coverage *must* dip on edits.
- Fix: zero busy errors, plus coverage on unedited files non-decreasing, plus proof for edited files restored within X minutes.

**Gate G5: fuzz tests "proving" zero unredacted secrets, FIFO and symlink immunity, `.scip` tamper rejection, no low-confidence CI failures.**
- Verdict: **FLAWED**
- Evidence: fuzzing cannot prove absence. Redaction is pattern-based.
- Fix: a corpus test over the redaction patterns and a scan of every persisted text column. `.scip` tamper should test the committed-pair case (B4).

**7.2 Four-sprint plan.**
- Verdict: **OVER-SCOPED**, and the sequencing is wrong
- Evidence:
  - Sprint 1 contains nonexistent APIs (H2).
  - Sprint 2 rewrites storage (3 DBs, a new edge table, `refs_blob`), invalidation and queues at once.
  - Sprint 3 adds a daemon, RCU and IPC.
  - Each of these is multi-month given 31 files on `symbol_references` and 55 on `edges`.
  - The plan has no measurement phase, although the problem statement offers the pulse index and profiles.
- Fix (order):
  1. correctness (A1-A4, A6, B1-B6, C1-C6);
  2. measure pulse with `--trace-file`, dbstat and pprof;
  3. algorithmic fixes (stable symbol IDs, definition-count breaker, Layer B per language, run-wide passes once per pass, Resolve allowlist, SQLite queues, go/types scoping with the interface rule);
  4. single-flight refresh plus a patched or mmap CSR;
  5. only if targets still fail, the daemon.

---

## Missing points (omitted or backwards), each with a proposed solution

1. **Stable symbol identity.** This is the root of write amplification, of the body-edit fanout (rule 2) and of proof loss. `ReplaceFile` deletes every symbol and re-inserts it with new AUTOINCREMENT IDs (`replace.go:267-323`).
   - Solution: diff-apply per file. Match old and new symbols on `(fqn, kind, ordinal-within-fqn)`, update lines in place and keep IDs, then delete or insert only real additions and removals.
   - Incoming edges and caller refs then survive body edits; compiler edges survive when their evidence lines are unchanged; Layer A becomes true.
2. **A correctness gate before any performance gate.** The RFC gates latency and fanout but not equivalence.
   - Solution: extend `TestIncrementalEquivalence` to set `Root` (go/types and SCIP restore) and to compare `symbol_references.resolution`.
   - Add a nightly job on a pulse snapshot: random edit scripts, then incremental vs full digest compare (`registry/digest.go`). Fail on any diff.
3. **Measure before building.** No profile, dbstat or trace is cited, although `--trace-file`, `--pprof` and `cli/indexsize.go` (dbstat) exist.
   - Solution: a one-week baseline phase on pulse, producing a per-phase time breakdown of the failing pass and a per-object size breakdown of the 1.6 GB.
4. **Producer-version semantics.** Any binary upgrade re-parses every file (`incremental.go:171-193`), which defeats "zero-rebuild" and, at the monorepo target, costs about 20 minutes per upgrade.
   - Solution: a per-language extractor version (a hash of grammar plus query plus extractor code version), stored per file. Re-parse only languages whose version moved.
5. **Version skew across processes.** Daemon vs clients, git hooks with a bare `graphlume` (`hooks.go:584-595`), npm and brew installs side by side.
   - Solution: a handshake with the binary version and schema range on every IPC and DB open, refusing or handing off on mismatch. After a storage-layout flip, freeze the old file by raising its schema version so old binaries refuse instead of serving stale data.
6. **Cross-file facts other than symbols** (events, routes, client calls, tables, config, infra, `generated_from`). These are invalidated today by special rules (`withEventRereads`, `routeMountTouched`, `tableTouched`, `configTouched`), and §5.3 ignores them.
   - Solution: a per-fact-family change hash per file (topic set, route set, client-call set, table set, config-key set). Each family has its own binder scoped to changed keys instead of run-wide rebinds (`resolve.go:302-376` runs them all on every round).
7. **Go structural interfaces and go/types incrementality** (C6, Layer B).
   - Solution: cache per-package export data (`go/types` objects serialised via `gcexportdata`, pure Go in `x/tools`, or the existing strip/stub loader). Recheck dirty packages and their reverse importers. Recompute IMPLEMENTS over all named types against changed method sets only.
8. **Negative proof as first-class data.** Withdrawn calls, ruled-out refs and coverage must survive re-resolution.
   - Solution: keep them in the same DB, keyed by stable symbol IDs (point 1). The heuristic resolver must consult `compiler_other` and withdrawn sets before re-emitting an edge.
9. **Windows specifics** beyond ctime: open-file deletion semantics for any file swap, AV scanners holding `-wal`/`-shm`, the named-pipe DACL and `PIPE_REJECT_REMOTE_CLIENTS`, daemon lifetime under Job objects, `O_NONBLOCK`/FIFO code that must be build-tagged, path-length limits for `index.<gen>.db` under deep repos.
   - Solution: a Windows CI job running the equivalence, concurrency (`edge_concurrency_test.go`) and migration suites, and a design note for each item.
10. **Network filesystems and containers.** WAL is unsafe on NFS/SMB (`store/netfs.go:13`); sockets cannot live on NFS; devcontainers and WSL have their own runtime dirs.
    - Solution: the daemon socket goes in a local runtime dir, never under the repo. Detect netfs and force standalone with `journal_mode=DELETE` (or refuse), as the warning already implies.
11. **Daemon security model.** It is a new cross-process trust boundary.
    - Solution: a 0700 socket dir; peer-credential check (`SO_PEERCRED`, `getpeereid`, `GetNamedPipeClientProcessId` plus a SID check); per-repo config and restrictions loaded immutably per request (fixes the B6 race class); a per-repo request quota so one repo cannot starve others.
12. **Two sources of truth (RAM ahead of SQLite).** The RFC never defines what a standalone CLI or CI reader sees relative to the daemon, or what survives a crash.
    - Solution: the RAM snapshot only ever reflects *committed* SQLite state (publish after commit). Read-your-own-writes comes from fast commits, not from serving uncommitted data.
13. **Rollback and downgrade.** `checkNotNewer` makes an old binary refuse a migrated index (`migrate.go:144-148`); users who roll back are stuck.
    - Solution: keep schema changes additive and dual-readable for one minor release, and document "`graphlume clean && init`" as the downgrade path with its cost. Ship golden v7 index fixtures and test migrate-forward on them in CI.
14. **Crash and fault testing.** There is no fault-injection plan for the new queues, multi-DB writes or manifest flips.
    - Solution: a test harness that kills the writer at every transaction boundary (`GRAPHLUME_CRASHPOINT=n`), then asserts that the next pass converges and equivalence holds. Run the race detector over the snapshot code.
15. **Disk-space preflight and WAL hygiene.** Shadow rebuilds need 2×; the WAL never shrinks without `journal_size_limit`.
    - Solution: a preflight in `status`/`doctor` (free bytes ≥ 1.2 × DB size, else refuse Tier 3 and fall back to sliced), and `PRAGMA journal_size_limit=67108864` on every writer.
16. **The run-wide binders' cost per incremental pass.** `BindClientCalls` and `BindTableAccesses` reread every row in the run on each pass (`clientcalls.go:153-158`, `dataaccess.go:93-96`), and `BindClientCalls` runs again in every ancestry round.
    - Solution: run each binder once per pass, scoped to rows of changed files plus rows bound into changed symbols.
17. **Default-off, content-free telemetry** (local-first).
    - Solution: `observe.Init` only on explicit user config. Attribute allowlists exclude paths, symbol names and query text.
18. **Dependency and supply-chain consistency.** The RFC flags the single-author parser but adds roaring, zstd and xxhash.
    - Solution: use stdlib and `x/` only (`hash/maphash` or FNV for name hashes, a `[]uint64` bitset). `protobuf` is already in `go.mod` if a blob format is ever justified.
19. **Multi-repo federation and workspace readers.** `system` and `workspace sync` open member `index.db` files directly, so any layout change must update them.
    - Solution: route every DB open through one `store.Locate(root)` that honours the layout version.
20. **Determinism and the registry digest.** The digest covers `files`/`symbols`/`edges` in one DB (`registry/digest.go:14-246`). Under a split, determinism checks silently cover less.
    - Solution: redefine the digest over the logical graph (heuristic plus proof plus FTS generation), and keep `TestDeterministicAcrossRuns` green before shipping any split.
