# Review of the "Production & Enterprise Engineering RFC"

Status: review outcome, 2026-12-02, branch `dev`. Not a design commitment.

**Input:** `graphlume_enterprise_architecture_engineering_rfc.md` (the RFC), reviewed against
`docs/architecture-and-implementation.md`, `docs/scaling-challenges-for-architect-review.md`
and the code.

**Method:** two independent reviewers, two rounds each.
- An **advocate** made the strongest honest case for each RFC item.
- A **skeptic** tried to break each item against the code, the library sources and arithmetic.
- In round 2 each answered the other's review item by item, conceding or contesting with new evidence.
- The final ruling on each remaining dispute is mine, made after re-checking the deciding fact in code.

The combined agree/disagree ruling for this RFC and the later open-source / SCIP / performance blueprint is in [final-review.md](final-review.md).

Raw rounds (full evidence, about 1,600 lines) are in this directory:
- [advocate-r1.md](advocate-r1.md)
- [skeptic-r1.md](skeptic-r1.md)
- [advocate-r2.md](advocate-r2.md)
- [skeptic-r2.md](skeptic-r2.md)

Legend:
- **Verdicts:** ADOPT · ADOPT-MODIFIED · DEFER · REJECT.
- **"Verified"**: the deciding fact was re-checked in code while assembling this file.

---

## 1. Bottom line

1. **The diagnosis is right; the prescription is aimed at the wrong layer first.**
   - The RFC correctly finds the causes:
     - non-resumable passes;
     - over-approximated re-resolution;
     - non-atomic per-file writes;
     - an unfair single lock.
   - It then spends most of its design on sub-millisecond reads: a RAM snapshot, a daemon and RCU.
   - The problem statement says reads already answer in 0.1 s and "are not the problem". The read stall agents actually see is the edit refresher holding a mutex across a 2 s lock wait, a sync re-index and a sync embed.
2. **Several Sprint-1 items are factually wrong** and would break the product:
   - ~~`sqlite.OFDLocking()` and `sqlite.Fdatasync()` do not exist~~ **Corrected 2026-12-02:** they exist since modernc.org/sqlite **v1.58.0** (OFDLocking, 2026-09-01) and **v1.62.0** (Fdatasync, 2026-11-07). We pin v1.56.0, which is why the local check missed them. See [final-review.md §0](final-review.md).
   - "Drop the 5 redundant edge indexes" would break 25 queries that name those indexes with `INDEXED BY`, and the FK cascades (verified).
   - Moving proof to `enrichment.db` loses negative proof, so calls the compiler withdrew come back.
3. **The invalidation engine (§5.3) is unsound as written.**
   - Layer C's "df > 500" breaker leaves known-wrong edges in place.
   - Layer A's "body edits invalidate nothing" is false while `ReplaceFile` re-inserts every symbol under a new AUTOINCREMENT id (verified).
   - Both reviewers converged on a sound replacement: stable symbol identity plus a breaker keyed on **definition count crossing `MaxCandidates` (8) per narrowing scope** (section 4).
4. **The single most important missing idea is stable symbol identity.**
   - Today every edit deletes and re-inserts the file's symbols, which cascades every inbound edge and resets every caller's references.
   - That one fact drives the body-edit fan-out, write amplification, proof loss and most of the delta-overlay complexity.
   - Neither the RFC nor the earlier proposal names it.
5. **The targets and CI gates need a baseline.**
   - Several cannot be met by construction:
     - hook p99 ≤ 1 ms, when binary start alone is 20 ms (measured);
     - fan-out = 1.0 on body edits, when the current model pins 2 (`reresolve_equivalence_test.go:432-447`).
   - Several contradict each other: proof coverage "climbs monotonically while files are edited" (see G4 in section 2.9).
   - Others fail the arithmetic: idle RAM 80 MB against about 87 MB live for pulse.
   - The primary gate must be **equivalence** (incremental == full), not latency or fan-out.

## 2. Verdict on every RFC item

"Adv" and "Skp" are each reviewer's round-2 (final) position. "Final" is the outcome.

### 2.1 §1 Executive claims

| Item | Adv | Skp | Final | Best version |
|---|---|---|---|---|
| Diagnosis: coupling failure, not a SQLite ceiling | ADOPT | CONFIRMED | **ADOPT** | As written. |
| Reads lock-free, < 1 ms p99 via RAM snapshot | ADOPT-MODIFIED | OVER-SCOPED | **DEFER** | Reads are not the bottleneck. Fix the refresher first (single-flight, async, "pending N files"). Graph-only sub-ms reads come later via a memory-mapped CSR file shared by all `serve` processes, not an in-heap snapshot. |
| Enqueue < 200 µs, lock-free MPSC | ADOPT-MODIFIED | FLAWED | **ADOPT-MODIFIED** | Restate as "end-to-end hook ≈ process start (~20 ms) + IPC". Plain channels; events are hints, and `Diff` stays authoritative. |
| Single writer, ≤ 200 ms `BEGIN IMMEDIATE` slices | ADOPT-MODIFIED | FLAWED | **ADOPT-MODIFIED** | Make 200 ms a measured p99 with adaptive batch size. List every long transaction and how each is cut: `CommitRun`, `ResetFileResolutions`, `ResetHeuristicResolutions`, and the run-wide passes in `Resolve`. |

### 2.2 §2 Root-cause table

| Row | Final | Correction |
|---|---|---|
| 1 Non-resumable passes | **CONFIRMED** | `autoindex.go:119-134` is the uncommitted 10-min backstop; HEAD had the 5-min whole-pass cap. |
| 2 Hot-path read serialisation | **CONFIRMED** | Add the sync embed (`editrefresh.go:210-217`). The cost is waiting, not query speed. |
| 3 Textual re-resolution blow-up | **CONFIRMED + missing cause** | Symbol-id churn on every `ReplaceFile` makes every caller of an edited file pending. |
| 4 8 B-trees, inline FTS, long readers pin WAL | **PARTLY WRONG** | The 8 B-trees are right. The 200 MB WAL is explained by **no `journal_size_limit` anywhere** (verified by grep), plus large write transactions. `serve` has no long read transactions. |
| 5 Non-atomic per-file writes | **CONFIRMED** | Verified, `incremental.go:444-470`. |
| 6 Enrichment starvation causes 6.9% proof | **MECHANISM RIGHT, CAUSATION UNPROVEN** | Indexers already run outside the lock; only the import waits. Coverage is also bounded by which indexers are installed. Needs `enrich.log` busy counts plus per-language coverage. |
| 7 Security and CI leaks | **CONFIRMED** | Each sub-claim verified. |

### 2.3 §3.A Integrity and durability

| Item | Final | Best version |
|---|---|---|
| A1 One transaction per file | **ADOPT** | **Now:** write `content_hash = ''` in `ReplaceFile` and set it with the references. A file with an empty hash is never trusted (`trust.go:107`, verified), so a crash forces a re-parse. **Next:** a tx-passing `ApplyFile` doing delete, insert, analysis, generated_from, columns, refs and imports in one `BEGIN IMMEDIATE`. |
| A2 Resolve on staging before `CommitRun`; watch bulk must resolve | **ADOPT-MODIFIED** | Order is `RestoreDeferred` → `Resolve(staging)` → `CommitRun`; deferred indexes are named in `INDEXED BY` by resolver-path queries. Verify registry writers accept an uncommitted run. Cold-build targets must include resolve time. |
| A3 Orphaned staged bindings; client calls never re-bound | **PREMISE WRONG, FIX USEFUL** | `BindClientCalls` already re-binds all rows inside every `Resolve` (`pipeline/resolve.go:338`, verified), and every pass runs round 0. The real issues: (a) the crash window, closed by A1; (b) **cost**: the binders re-read every row on every pass and round. Reset bindings in `deleteFileRows`; scope binders to changed rows, once per pass. |
| A4 Unlocked writers, DEFERRED races, stats outside tx, autocommit chunks | **ADOPT-MODIFIED** | `_txlock=immediate` exists but is connector-wide, so use it **only on a dedicated 1-connection writer pool**, or read transactions such as `LoadCSR` start taking the write lock. Take `reindex.lock` in `migrate`, `doctor --vacuum`, `scip import` and init/setup. Move `RefreshRunStats` inside its transaction; one transaction for `MarkRuledOut`/`MarkInstalledCopy`. No daemon needed. |
| A5 Slicing and backlog defects | **ADOPT-MODIFIED** | `resolve_queue` in the DB, written in the **same transaction as the resets** that create the debt. A `Resolve` file allowlist that also covers callers `ReplaceFile` made pending (otherwise the cap bounds resets, not work). Replace the binary producer version with a **per-language extractor version per file**, which ends the upgrade livelock and the full re-parse on every upgrade. Bulk rebuild outside the 10-min cap. |
| A6 Stale counters, unchecked `deferred_schema`, probe file on read-only open | **ADOPT-MODIFIED** | Not `unix.Access` (no Windows). Use `immutable=1` only when the **volume** is read-only (`statvfs ST_RDONLY` / `FILE_READ_ONLY_VOLUME`). Otherwise open `mode=ro` and fail with a clear error; never write a probe. Assert `deferred_schema` is empty in `CommitRun`. Write counters per pass. |

### 2.4 §3.B Security

| Item | Final | Best version |
|---|---|---|
| B1 Redact signatures and docs | **ADOPT + migration** | Redact on write in both write paths, **plus a migration that rewrites existing `symbols.signature`/`doc`**. Existing indexes already hold the secrets, and serve-time redaction alone leaves them on disk. Show «redacted», never drop silently. |
| B2 Contained, bounded read on the full path; hash the parsed bytes | **ADOPT** | `ReadFileContained` on both paths; `ContentHash = sha256(bytes parsed)`. `O_NONBLOCK` must be build-tagged (no FIFOs on Windows). |
| B3 `workspace.yaml` traversal | **ADOPT** | `security.ContainedPath` plus a 1 MiB capped read. |
| B4 SCIP cache poisoning | **ADOPT-MODIFIED** | A SHA-256 stored in an attacker-committed `.key` proves nothing. The fix is **relocating the cache to `os.UserCacheDir()`** (or an HMAC with a per-user secret). The SHA only guards against corruption. CI-pulled indexes need their own provenance check. `clean` must remove the relocated cache. |
| B5 Per-language build consent; restrictions enforced in the indexer | **ADOPT** | `AllowRepoBuild func(lang) bool`; `indexer.Execute` re-checks restrictions per step and fails closed. |
| B6 HTTP and token hardening | **ADOPT-MODIFIED** | Token file check: `Lstat`, owner, `mode & 077 == 0`; SDDL on Windows. `IdleTimeout` and `MaxHeaderBytes`. **No server-wide `WriteTimeout`**, because it would cut MCP SSE streams; use per-request deadlines. A concurrency cap instead of a rate limit on loopback. |
| B7 Parser supply chain, `init()` Setenv, panic counting | **ADOPT-MODIFIED** | The seam and differential test already exist. Scope it down: a CGO-enabled CI differential job, remove the `init()` Setenv (explicit call from `main`), count all recovered panics per pass. |

### 2.5 §3.C CI and edit correctness

| Item | Final | Best version |
|---|---|---|
| C1 Policy and SARIF fail on low-confidence edges | **ADOPT** | `min_confidence` on rules (default `high` for `error`); SARIF level capped by confidence. Verified: `cli/policy.go:212`, `cli/ci.go:91` pass `ConfidenceLow`. |
| C2 LSP fallbacks stamped exact | **ADOPT, widened** | One rule for LSP **and** SCIP reattribution (`import.go:779-839` also stamps exact): the compiler proves a *location*, and mapping it to an indexed symbol has its own confidence. Exact only for an exact range-and-name match. |
| C3 `tests` floor; `IsTestSymbol` | **ADOPT** | Floor `medium`. `IsTestSymbol` = test kind, or test path, or (test name **and** a test framework imported). |
| C4 Rename, verify, BFS provenance | **ADOPT-MODIFIED** | `rename` via `CommitChecked`. Heuristic `pack.Excluded` becomes advisory. BFS: **four floor passes** (exact, ≥high, ≥medium, ≥low), labelling each node with the highest floor that reaches it within the depth bound. O(4·(V+E)), deterministic. Both reviewers accept this. |
| C5 Typed reason, `prior_detail`, `ClearCompilerProof`, truncation | **ADOPT** | As the RFC says. Also fix the comments that claim the cache is `MaxCandidates+1`; it is 1,000 (verified). |
| C6 `CHECK(source<>'')`; scope `CheckGoTypes` | **ADOPT-MODIFIED** | A CHECK cannot be added without a table rebuild, so use a `BEFORE INSERT/UPDATE` trigger. Scoping go/types to reverse importers is **unsound for Go structural interfaces**. Scope = dirty packages + reverse importers + packages declaring an interface whose method names intersect the changed method set. |

### 2.6 §3.D and §3.E Scaling and operations

| Item | Final | Best version |
|---|---|---|
| D1 Over-approximated re-resolution | **ADOPT-MODIFIED** | See section 4. Also run the run-wide binders **once per pass**, not once per ancestry round. |
| D2 3-DB split, `heuristic_edges`, `refs_blob` | **REJECT as written** | See 2.7. Gain locality from stable ids instead. |
| D3 `enrichment.db` against starvation | **REJECT** | One database, one writer. Enrichment import as P1 chunks (≤ 2,000 edges, the existing flush size) through a **ticketed lock hand-off**. |
| E1 Lifecycle hazards | **ADOPT (no daemon needed)** | Refresher exponential backoff instead of permanent disable. The refresher stops deleting `reindex.pending`. PID sidecar written in `lockWithin`. flock on user `config.yml` writes. auto-index registers in procreg. |
| E2 CLI and workspace drift | **ADOPT** | One `DefaultProfile` constant with a test. Fix `init --all --json`. `setup` registers the project. Persist `--workspace`. Keep audit and dedup across the no-index transition. |
| E3 Dead telemetry, blind `status` | **ADOPT** | `status`/`index_health`: state (ready, draining, rebuilding, stuck), remaining files, queue depth, WAL bytes, last outcome, top invalidation causes. Yielded slice is `partial`, not `ok`. OTLP opt-in only, with no paths or symbol names in attributes. |
| E4 Governor; Windows ctime | **ADOPT-MODIFIED** | Governor = **slot lock files** under `os.UserCacheDir()/graphlume/slots/`, so every process obeys it, daemon or not. Windows ctime: **not** the USN journal (needs admin; not on FAT or SMB). Use `GetFileInformationByHandleEx(dir, FileIdBothDirectoryInfo)` via `x/sys/windows`, which returns `ChangeTime` for a whole directory per call. |

### 2.7 §4 and §5 Target architecture and engineering solution

| Item | Final | Reason and best version |
|---|---|---|
| §4 Daemon-centric target | **DEFER to last phase** | It adds a second source of truth and a second execution mode, and it solves a problem (reads) that is not the bottleneck. |
| §4.1 RCU snapshot, zero SQLite reads | **REJECT as stated** | Most tools read FTS, references, tables, config, excerpts and stats, not just the graph. Memory: about 87 MB live for pulse and 500-770 MB for 300k files, against 80 and 250 MB targets. Cold reload after eviction is tens of seconds. **Replace with an immutable, memory-mapped `graph.<gen>.csr`** built from committed state and shared through page cache. |
| §4.2 CoW delta overlay | **DEFER** | Go maps in published snapshots race unless copied. The delta grows with fan-out, not edit size. It needs stable ids. Regenerate per-file CSR segments instead. |
| §4.3 Sub-ms hooks via stat and dirty set | **REJECT** | Process start alone is 20 ms. Stat-only freshness is a downgrade from today's content-hash check (`hookindex.go:161`). The macOS dirty set can be 30 s stale. Keep the hash; target ≤ process start + 5 ms. |
| §4.4 Lock-free async audit ring | **REJECT; use per-process files** | A ring drops lines. Shared `O_APPEND` descriptors block rotation on Windows: Go opens without `FILE_SHARE_DELETE`. Use **one audit file per process**, rotated by its owner, merged at read time. |
| §5.1 Three-database split | **REJECT** (proof, FTS); **DEFER** (generations) | Cross-file transactions are not atomic in WAL. FK cascades become hand-written. FTS stops being consistent with the graph. Proof loses negative facts. |
| `files` table rewrite | **REJECT** | It drops run scoping and AUTOINCREMENT; id reuse across DBs aliases files. Add nullable columns to the existing table instead. |
| `file_imports(target_module_hash, …)` | **REJECT name, keep idea** | The name collides with the existing table. Use `file_import_targets(target_file_id, importer_file_id)` filled from resolved imports. |
| `unresolved_refs` | **REJECT** | Layer C must also see resolved refs (1→2 crossing). The existing covering index `idx_refs_name_binding(run, name, resolution, resolved_symbol_id)` already serves every reference by name with its outcome. |
| `heuristic_edges` (2 B-trees) | **REJECT** | It drops evidence, source, detail and prior columns. It is keyed by source file, but ownership is by **evidence file**: impl and supertype edges differ. It also holds non-resolver edges. |
| `dirty_files` | **ADOPT as hint** | `Diff` stays authoritative; add priority ordering, generation and last-error columns. |
| `resolve_queue` | **ADOPT** | It is the durable progress unit for C1. Written in the same transaction as the reset. |
| `index_state`, `resolve_audit_log`, `fts_*` | **UNDEFINED** | Need DDL before any sprint. |
| `proven_edges` in `enrichment.db` | **REJECT** | No stable symbol key exists: FQN is `path:name`, and SCIP does not insert symbols (the `model.go:224-227` comment is stale). Negative proof is lost. "Never downgrade" becomes a query-time merge across 55 files. Keep upgrade-in-place in `edges`; stable ids make proof survive body edits. |
| `refs_blob` | **REJECT** | 31 files query references with SQL, and resolution is mutated row by row. |
| H1 Writer and reader pools | **ADOPT** | `_txlock=immediate` on the writer only. |
| H2 `OFDLocking()`, `Fdatasync()` | **ADOPT after upgrade** (corrected) | Available in modernc v1.58.0 / v1.62.0 (we pin v1.56.0). Upgrade, then call `OFDLocking(true)` before the first open on Linux, and `Fdatasync(true)` on Linux/BSD. Both are opt-in and process-wide. Keep the `os.Open` lint ban for macOS and Windows, where OFD is unavailable. |
| H3 Pragmas | **ADOPT-MODIFIED** | Most are already set. **Add `journal_size_limit = 64 MiB`**, the real WAL fix. `page_size` only for newly created files. |
| H4 `busy_timeout = 250` | **ADOPT-MODIFIED** | Short only for hook and refresher. Test that context cancel interrupts a busy wait (unverified in modernc). |
| H5 `wal_autocheckpoint = 0` during bulk | **REJECT** | It grows the WAL without bound. Keep autocheckpoint and add `journal_size_limit`. |
| §5.2 `RepoSnapshot`, actor | **DEFER** | Superseded by the mmap CSR. `uint32` ids need wrap checks. No `roaring` dependency; use a `[]uint64` bitset. |
| §5.2 Byte-weighted parse semaphore | **ADOPT existing** | `pipeline/budget.go` (`admissionWeight`) already does this and clamps oversized files. `x/sync/semaphore` with n > size blocks forever. Reuse it in incremental parse-ahead. |
| §5.3 Layers A, B, C | **REPLACE** | See section 4. |
| §5.3 Pulse "10-15 s" | **UNPROVEN** | Treat it as a target. Plausible only with stable ids, scoped go/types and deferred FTS; otherwise 30-60 s. Note: today's uncommitted threshold (`max(300, 33428/50) = 668`) would send pulse's 1,563 changes to a full rebuild. |
| §5.4 Cost model | **ADOPT-MODIFIED** | Add the dominant term: `T_res = refs(F_res)·c_resolve + rounds·c_runwide(N) + E_mut·c_write`. Fit the constants from `--trace-file` on pulse plus two repos. |
| §5.4 Tiers 1-3 | **ADOPT-MODIFIED** | The fixed thresholds leave a gap (N = 300k, ΔF < 500, 2,000 ≤ F_res < 15,000 matches no tier). Choose by **argmin estimated cost with hysteresis**. Never drop indexes on a published DB. Tier 3 needs a disk preflight (≥ 1.2× size) and must replay edits that arrive during the build. |
| §5.4 `manifest.json` swap | **REJECT for now** | Every reader opens `index.db` by path, including old binaries, hooks, federation and portal. **Better:** compute digest and rollups on the staging run before publish; `CommitRun` becomes a millisecond flip; delete the old run in ≤ 200 ms background chunks. That removes the longest transaction with no file-layout change. |
| §5.5 Per-user daemon | **DEFER to last phase** | It needs a version handshake, peer credentials, a spawn lock, a macOS socket path under 104 bytes (no `$XDG_RUNTIME_DIR`), Windows Job-object breakaway and per-repo config isolation. First step: elect **one refresher/writer per repo** with a flock lease; all `serve` processes keep reading SQLite locally. No proxying, because a leader that is one agent session's lifetime is a shared blast radius. |
| §5.5 Governor | **ADOPT-MODIFIED** | Slot files (see E4). Idle eviction is moot without the RAM snapshot. |

### 2.8 §6 Migration

| Step | Final | Best version |
|---|---|---|
| 1 Additive tables and columns | **ADOPT-MODIFIED** | One checksummed migration (`0008_*.sql`). No `file_imports` collision. Define every table. Only writer commands migrate; hook and serve report `ErrSchemaOutdated` and trigger auto-index. |
| 2 Copy proof to `enrichment.db` | **REJECT** | Falls with `enrichment.db`. |
| 3 Drop 5 edge indexes | **REJECT; replace** | 25 `INDEXED BY` sites (verified: dst 14, src 7, evidence 3, conf 1), FK cascades, and `DROP INDEX` is not metadata-only. **Replacement, after an `EXPLAIN QUERY PLAN` audit:** rewrite `filelinks.go:55` and the 25 hint sites, then go from 8 to 5 B-trees (rowid, UNIQUE, `(src_id, kind, index_run_id)`, `(dst_id, kind, index_run_id)`, evidence). The run suffix keeps `hubprune`'s whole-run scan covering. Refs indexes: drop nothing yet; `idx_refs_run_name` has 3 hint sites and `idx_refs_status` finds pending rows. |
| 4 Shadow repack | **DEFER** | Any new binary re-parses every file today (`incremental.go:171-193`), so "zero-rebuild" first needs the per-language extractor version. Gate the flip on an extended digest. |

### 2.9 §7 Targets, gates, plan

| Item | Final | Best version |
|---|---|---|
| Targets table | **REPLACE with baseline → target** | Measure pulse first. Known contradictions: RAM against the arithmetic; cold build excludes resolve; edit p99 500 ms against 0.8-1.1 s `RestoreCompilerProof` per project. Add an **equivalence** row. |
| G1 read p99 ≤ 1 ms in a drain | **REWORD** | Server-side handler time per tool class; end-to-end hook ≤ process start + 5 ms; ratio against a no-drain baseline. |
| G2 fan-out ratio | **REWORD** | A ratio gate rewards unsound skipping. **The primary gate is equivalence**: incremental == full on edges **and reference outcomes**, with go/types and SCIP restore on (`Root` set), replayed over real git history. Report fan-out per cause. |
| G3 WAL ≤ 250 KB per 1,000 edges | **REWORD** | Arithmetically impossible for a scattered target index (~8 MB worst case). Gate WAL per transaction and at steady state, as a regression against baseline. |
| G4 proof climbs monotonically while editing | **REWORD** | Zero busy errors; coverage on unedited files non-decreasing; proof for edited files restored within X minutes. |
| G5 fuzz "proves" zero secrets | **REWORD** | A corpus test over the detectors plus a scan of every persisted text column. Tamper test for a committed `.scip` pair. Windows job (junctions, reparse points). |
| Four-sprint plan | **REPLACE** | Section 5. |

## 3. Disputes the reviewers did not settle, and the ruling

| Dispute | Advocate | Skeptic | Ruling |
|---|---|---|---|
| Stable-id match key | `(fqn, kind, ordinal)` | Not unique: FQN is `path:name`, so two `save()` methods share it. Reordering silently re-points bindings. | **Skeptic.** Key = `(fqn, kind, owner, SymbolSignature.Key())`. Use ordinal only within groups identical on all of these; if a group's size changes, fall back to delete plus insert. Reset `symbol_coverage`, `compiler_coverage` and `defs_fts` on content change, and add UPDATE triggers on `symbols`. |
| Sound fan-out breaker | Skip when the candidate count is above `MaxCandidates` before and after | Misses subproject and conftest narrowing; must use post-filter counts; the 1,000-row window is order-dependent | **Skeptic.** Use the per-scope crossing rule: global, subproject, directory, file, conftest chain, owner type. For names above the 1,000-row window, query per scope or always fan out. |
| One read transaction per MCP call | Gives a consistent answer per call (C7) | 60 s calls × 6 processes starve WAL reset; `data_version` is per connection | **Skeptic's bounded version.** Wrap only multi-statement tools, cap at 2 s and then mark the answer `mixed`, use `mutation_seq` for the consistency check, set `journal_size_limit`, and gate WAL growth under 6 readers plus 1 writer. |
| External-content FTS | Measure first; `files_fts.content` is the **redacted** copy read back by queries | Drop the duplicate content | **Advocate.** External content would serve unredacted bytes. Candidates after dbstat: a contentless `expanded` column, or compressed content in a side table. |
| Leader election | Proxy all calls to a leader | Elect the writer role only | **Skeptic.** No proxying. |
| Audit writes | One shared `O_APPEND` descriptor | One file per process | **Skeptic** (Windows rotation fails without `FILE_SHARE_DELETE`). |
| Publish cost | Precompute on staging, flip, chunked reclaim of the old run | Generation files last | **Both, in that order.** The flip plus chunked reclaim first; generation files only if measurements demand them. |
| Branch switches | `git diff old new` | Misses untracked files, which were pulse's whole delta | **Skeptic.** Git as a hint (plus `status --porcelain -uall`); `Diff` stays authoritative. |

## 4. The invalidation design both reviewers converged on

This replaces RFC §5.3. It is designed to keep invariant I5 (incremental == full).

1. **Stable symbol identity** (prerequisite).
   - `ReplaceFile` diffs old against new symbols on the key in section 3.
   - Matched symbols keep their id, so bound references stay resolved and incoming edges survive.
   - Diff-apply the file's own edge set, so compiler rows survive unchanged evidence lines.
   - Body-edit fan-out drops from 2 to 1; update the pinned test to assert it.
2. **A complete signature key.**
   - `SymbolSignature` says it holds "the fields a candidate is judged by". It omits `Private` and `Trait`, which the resolver reads (`unreachablePrivate`, `resolver.go:2294-2297`; `references.go:426`; verified).
   - Adding or removing `static` or `private` can therefore leave a reference stale. This is likely a **live equivalence gap today**; a test is needed.
   - Add both fields, plus a reflection test that fails when `SymbolIndexEntry` gains a field the key lacks.
3. **Per-scope definition-count crossing** (replaces Layer C).
   - Fan out a name only in scopes whose post-filter count crosses the cap or changes while at or under it.
   - Query through the existing `idx_refs_name_binding`, so no new table is needed.
4. **Locality per language family** (replaces Layer B).
   - Resolved import targets; transitive C/C++ includes; JVM and Python wildcards; same directory; receiver types with the identical `namingHint` normalisation; markers by recomputing project roots before and after (including importers outside the subtree).
5. **Fact-family change hashes per file.**
   - Event topics, routes, client calls, tables, config keys and infra units.
   - Each drives its own scoped binder, run once per pass.
   - These replace `withEventRereads`, `routeMountTouched` and the touched flags.
6. **go/types scope.** Dirty packages + reverse importers + interface-intersecting packages.
7. **A side-by-side soundness probe.**
   - `doctor --engine` runs v1 and v2 selection on a real repo and reports differences.
   - The cheapest soundness check available, before any default flips.

## 5. Final implementation order

Both reviewers' final top-10 lists differ only in places 5-9. This is the merged order. Each step is gated on step 1's oracle.

1. **Measure and build the oracle.**
   - Pulse baseline: `--trace-file` phases of a failing pass, dbstat per object (`cli/indexsize.go`), the p99 of every write transaction, and `enrich.log` busy counts.
   - Extend the digest to reference outcomes and side tables.
   - Equivalence tests with `Root` set, replayed over git history.
   - Crash injection at every transaction boundary (`GRAPHLUME_CRASHPOINT`).
   - Golden v7 index fixtures for migrate-forward.
2. **Write-path atomicity and lock hygiene.**
   - `content_hash = ''` stop-gap now; then single-transaction `ApplyFile`.
   - `RestoreDeferred` → `Resolve` → `CommitRun`; watch bulk resolves.
   - Writer pool with `_txlock=immediate`; locks in the four unlocked writers.
   - `journal_size_limit`; empty-source trigger.
3. **Security and CI correctness.**
   - B1 with a redaction migration; B2-B6; remove the Setenv.
   - C1; C2 with the SCIP rule; C3; C5.
4. **Durable, honest progress.**
   - `resolve_queue` in the reset transaction; `Resolve` allowlist.
   - Per-language extractor version.
   - `status` shows partial and remaining work.
5. **Freshness off the request path.**
   - Single-flight async refresher with backoff; stop deleting `reindex.pending`; embeddings queued.
   - One flock-elected refresher per repo.
6. **Stable symbol identity** with the complete signature key (section 4, items 1-2).
7. **Sound bounded selection** (section 4, items 3-6), behind a flag, with `doctor --engine`.
8. **Write amplification.**
   - Edge index merge after the `INDEXED BY` rewrite and plan tests.
   - FTS queue; dbstat-driven FTS slimming.
9. **Fair scheduling and cheap publish.**
   - Ticketed lock hand-off (dead-ticket check, maximum hold, aging, off on netfs); enrichment import as P1 chunks.
   - Slot-file governor; per-process audit files.
   - Staging precompute, flip, chunked reclaim.
10. **Only if measured targets still fail:**
    - Tier 3 generation files (old-file freeze through schema version, disk preflight, edit replay, digest-checked flip).
    - Memory-mapped CSR.
    - A per-user daemon behind a flag.

## 6. Points the RFC misses entirely

| # | Point | Proposed solution |
|---|---|---|
| M1 | Stable symbol identity | Section 4.1. The root of fan-out, write amplification and proof loss. |
| M2 | Equivalence is not a gate | Make it the primary CI gate (section 2.9, G2). |
| M3 | No measurement phase | Step 1 of section 5; every target becomes baseline → target. |
| M4 | Any binary upgrade re-parses every file | Per-language extractor version per file. |
| M5 | Cross-file facts beyond symbols | Fact-family change hashes and scoped binders. |
| M6 | Go structural interfaces | Interface-intersection scope for go/types. |
| M7 | Negative proof (withdrawn calls, ruled-out references, coverage) | Keep proof in one DB; the resolver consults it before re-emitting an edge. |
| M8 | `SymbolSignature` omits `Private`/`Trait` (verified) | Add both fields plus a reflection test; write a failing equivalence case first. |
| M9 | Candidate window of 1,000 rows is order-dependent | Also a latent full-build bug: a file's own definition past row 1,000 cannot be rescued by same-file narrowing. Per-scope queries for names above the window. |
| M10 | Run-wide binders cost O(all rows) per pass and round | Scope to changed rows, once per pass. |
| M11 | `journal_size_limit` never set | Set 64 MiB on every writer. |
| M12 | Version skew (hooks with bare `graphlume`, mixed installs) | Writer-only migration; `checkNotNewer` refusal; handshake if a daemon ever ships; one `store.Locate(root)` for every opener (federation, workspace, portal). |
| M13 | Rollback and downgrade | Additive, dual-readable schema for one release; golden fixtures; documented downgrade path. |
| M14 | Crash and fault testing | `GRAPHLUME_CRASHPOINT` harness; race detector over new concurrent code. |
| M15 | Derived tables (rollups, `dep_*`, `run_stats`, embeddings, invariants) | A rule per table: update incrementally, or mark dirty and recompute. |
| M16 | Windows | ctime via directory listing, rotation without `FILE_SHARE_DELETE`, AV holding `-wal`, path length, build-tagged FIFO code; a Windows CI job for store, registry, pipeline and CLI. |
| M17 | Network filesystems and containers | No daemon, ticket files or generation files on netfs; read-only volume detection instead of probe files. |
| M18 | Feature flags and rollback | Each phase behind a config key, off for one release, with `doctor --engine` comparisons. |
| M19 | No new dependencies | stdlib and `x/` only (no roaring, zstd, xxhash). |
| M20 | Telemetry must stay local-first | Off by default; no paths, symbols or query text in attributes. |
| M21 | Stale doc comments the design leaned on | `model.go:224-227` (SCIP FQNs), the cache "MaxCandidates+1" comments, `graph.go:427` (ANALYZE), `BusyTimeout` (5 s vs 10 s). |

## 7. Facts verified while assembling this file

| Fact | Where |
|---|---|
| `OFDLocking` added in modernc v1.58.0, `Fdatasync` in v1.62.0 (absent from the pinned v1.56.0); `_txlock` exists | modernc-org/sqlite `CHANGELOG.md`, `ofd.go`, `fdatasync.go`; `go.mod:36` |
| `INDEXED BY` on edge indexes: dst 14, src 7, evidence 3, conf 1 | grep over non-test `internal/` |
| `symbols.id` is AUTOINCREMENT | `internal/store/migrations/0001_schema.sql:126` |
| `BindClientCalls` runs inside `Resolve` | `internal/pipeline/resolve.go:338` |
| `SymbolSignature` omits `Private`/`Trait`; resolver reads `Private` | `internal/registry/reresolve.go:36-43`; `internal/resolve/infer/resolver.go:2294-2297` |
| Empty `content_hash` is never trusted | `internal/acquire/fs/trust.go:105-108` |
| Per-file incremental writes are separate transactions | `internal/pipeline/incremental.go:444-470` |
| `architecture.Check(..., ConfidenceLow)` in policy and CI | `internal/cli/policy.go:212`, `internal/cli/ci.go:91` |
| Candidate cache reads 1,000 rows per name | `internal/registry/candidates.go:51`, `internal/pipeline/resolve.go:160` |
