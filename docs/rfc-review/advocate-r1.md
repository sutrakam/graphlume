# Advocate review, round 1: GraphLume Enterprise Architecture RFC

Role: advocate. I make the strongest honest case for each proposal and fix it where it is wrong.
Paths are relative to `/Users/satyendra/Documents/AI-TOOLS/graphlume` unless stated otherwise.
The library is `modernc.org/sqlite@v1.56.0` in `$(go env GOMODCACHE)` (`/Users/satyendra/go/pkg/mod/modernc.org/sqlite@v1.56.0`, written `MS/` below).
"Verified" means I read the cited code in this session. "Per arch doc" means I relied on `docs/architecture-and-implementation.md` (code-cited) without re-reading the code. "Unverified" means neither.

## 0. Five findings that change the RFC (read these first)

1. **`sqlite.OFDLocking()` and `sqlite.Fdatasync()` do not exist in modernc.org/sqlite v1.56.0.** The exported API is `NewConnector`, `Register*Function`, `RegisterConnectionHook`, `RegisterPageCache`, `Limit`, plus `conn` methods (`MS/sqlite.go`, `MS/conn.go`, `MS/fcntl.go:15-24`). The DSN keys are `_pragma`, `_busy_timeout`, `_foreign_keys`, `_journal_mode`, `_synchronous`, `_auto_vacuum`, `_query_only`, `_time_format`, `_time_integer_format`, `_inttotime`, `_texttotime`, `_timezone`, `_txlock`, `_dqs` and `_error_rc` (`MS/driver.go:72-175`). The generated C build flags have no `HAVE_FDATASYNC` and no `SQLITE_ENABLE_SETLK_TIMEOUT` (header of `MS/lib/sqlite_linux_amd64.go`). `F_OFD_*` appear only as syscall constants. **`_txlock=immediate` does exist** (`MS/driver.go:150-152`, `MS/sqlite.go:332-338`, `MS/tx.go:22-24`), and a `ReadOnly` `TxOptions` keeps a plain `begin`. Sprint 1 names a library API that is not there, so that line has to be rewritten.
2. **Layer A (interface-hash early cutoff) cannot work while `ReplaceFile` deletes and re-inserts every symbol.** `symbols.id` is `AUTOINCREMENT` (`0001_schema.sql:126`). `deleteFileRows` resets **every** reference bound into the file to `pending` and cascades every incoming edge (`internal/registry/replace.go:286-321`, verified). Re-resolve rule 1 then selects every file with pending references (`internal/pipeline/reresolve.go:258-262`). So a body-only edit to a hub file still re-resolves all of its callers. **Stable symbol identity is the missing prerequisite**: `ReplaceFile` should diff old symbols against new ones and keep the ids of matched ones. With that in place, Layer A delivers what the RFC promises. Without it, Layer A saves nothing.
3. **Layer C's "df > 500" circuit breaker can be made sound, and its threshold is 8, not 500.** The resolver already declines to bind a name by name alone above `MaxCandidates = 8` (`internal/resolve/infer/resolver.go:54`). Above that cap, only *guided* candidates can bind: the same file, the same directory, imported files, and receiver-type files (`internal/resolve/infer/guided.go:14-47`). Layer B already selects exactly that set. So for a name whose candidate count is above the language cap both before and after the change, no unguided reference can rebind, and skipping the fan-out loses nothing. Tie the breaker to the resolver's own cap, and add the boundary rule "fan out when the count crosses the cap". That turns the RFC's heuristic into a provable rule that keeps `TestIncrementalEquivalence` (invariant I5) intact.
4. **Migration step 3 ("DROP INDEX on the 5 redundant edge indexes") breaks queries in production.** `idx_edges_src` and `idx_edges_dst` are named in `INDEXED BY` hints (`internal/graph/graph.go:442,445`, `internal/graph/neighbours.go:160-164`, `internal/graph/hubprune.go:196-198`). SQLite fails a statement whose `INDEXED BY` index is missing. `idx_edges_src_fk` and `idx_edges_dst_fk` back the `ON DELETE CASCADE` from `symbols` (`0001_schema.sql:949-953`). Dropping them turns every symbol delete into a scan of the `edges` table. Only `idx_edges_conf` is safe to drop outright. The other cuts are a merge (section 6, step 3).
5. **The problem statement says reads are not slow** ("a search answers in 0.1 s. Reads are not the problem", `docs/scaling-challenges-for-architect-review.md:25`). The latency agents actually hit is the edit refresher: one mutex per process, a 2 s lock wait, then a synchronous refresh and embedding (per arch doc, `editrefresh.go:115-220`). Read code is spread over 384 `Query*Context` call sites in 112 files (`grep` count). "Zero SQLite on every read" means rewriting all of them. The RFC's sub-millisecond goal is worth having, but it ranks below the write-path fixes. The cheap version is one read transaction per MCP tool call (WAL already gives snapshot isolation) plus taking the refresher off the request path.

---

## 1. Section 1 claims

### 1.1 Reads, MCP queries and PreToolUse hooks lock-free and under 1 ms p99 via an RCU `RepoSnapshot`
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The CSR is reloaded whenever `mutation_seq` moves (`internal/graph/graph.go:174-193`, verified). The CSR already uses dense `int32` node ids mapped from `int64` symbol ids (`internal/graph/csr.go:33-47,183-194`), so the in-memory form exists. The audit writer takes `w.mu` and then a file lock with a 500 ms wait (`internal/auditfile/auditfile.go:38,135-145`, verified). Reads go through 384 `QueryContext`/`QueryRowContext` sites in 112 files, so "zero SQLite calls" is a rewrite of the whole read layer. Current read latency is 0.1 s (problem statement, line 25).
- **Best version:** Split the claim into three tiers.
  1. **Graph traversal** (callers, callees, impact, tests, BFS): served lock-free from `atomic.Pointer[RepoSnapshot]`. This is where sub-ms is cheap and the CSR already exists.
  2. **Everything else** (FTS, routes, config, infra, references): one `BeginTx(ctx, &sql.TxOptions{ReadOnly: true})` per MCP tool call on a read pool. WAL gives snapshot isolation for that transaction, which closes C7 ("no read snapshot per MCP answer") for the cost of one wrapper. The cost is one pinned WAL frame range per call, typically under 100 ms.
  3. **Freshness:** take the refresher out of the request path entirely (section 4.3). The answer reports `pending N files` and does not wait.
- **Risk:** RAM for the snapshot, and two read paths to keep equivalent. **Cheaper first step:** a per-tool-call read transaction plus an async refresher, inside the existing `serve`. That is days of work and removes the multi-second stalls.

### 1.2 Enqueue under 200 µs via a lock-free MPSC priority queue in a per-user daemon
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Today auto-index writes `reindex.pending` and exits when the lock is busy (5 s wait). Watch drops the work on a lock timeout (`internal/cli/watch.go:257-263`, verified). Events are already treated as hints, and watch re-diffs the tree (`watch.go:252-256`).
- **Best version:** The 200 µs figure is daemon-internal only. A git hook is a process `exec` of a Go binary, and that alone costs milliseconds. State the end-to-end target as "hook returns in ≤ 20 ms p99". Plain buffered Go channels per priority are enough; a hand-written lock-free MPSC adds risk and buys nothing measurable. Events are **hints**: correctness comes from `Diff` against the index, so a lost enqueue costs latency, never correctness. On daemon start, always run one `Diff`.
- **Risk:** Low. **Cheaper first step:** replace the boolean `reindex.pending` with an append-only coalescing file (paths plus a HEAD sha) written with `O_APPEND`.

### 1.3 Single-writer actor, writes in ≤ 200 ms `BEGIN IMMEDIATE` slices
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Every write transaction uses `BeginTx(ctx, nil)`, so it is DEFERRED. Writers bump `mutation_seq` first to take the lock early (per arch doc, `replace.go:125-132`). `_txlock=immediate` is supported (`MS/sqlite.go:332-338`). `CommitRun` is one transaction covering the digest, the rollup rebuild and the cascade delete of the previous run (`internal/registry/registry.go:236-374`, per arch doc). On pulse that delete is 575k edges and 2.1M reference rows, so CommitRun alone breaks a 200 ms ceiling.
- **Best version:** Make 200 ms a **measured p99 target with an adaptive batch size**, not an invariant. Batch size follows observed hold time (AIMD: double on fast commits, halve when a commit exceeds 200 ms). The one unavoidable long transaction, CommitRun, goes away with the Tier 3 file swap (5.4): the old generation is unlinked, not cascade-deleted.
- **Risk:** Reported numbers creep upward. Gate this with the lock-hold histogram in CI (7.3).

---

## 2. Root-cause table

| Row | Verdict | Evidence and correction |
|---|---|---|
| 1. Non-resumable passes | ADOPT | Verified. `StampProducer`/`MarkUpdated` run only at the end of a complete pass (`incremental.go:797-802`). The uncommitted slicing (`incremental_slices.go`) adds progress, but the backlog lives outside the database. |
| 2. Hot-path read serialisation | ADOPT-WITH-CHANGES | Audit lock verified (`auditfile.go:38,135-145`); CSR reload on every mutation verified (`graph.go:174-193`); refresher mutex per arch doc. Correction: the cost is serialisation and waiting, not query speed (0.1 s reads). Add `editrefresh.go:210-217` (synchronous embed) to the evidence. |
| 3. Textual re-resolution blow-up | ADOPT-WITH-CHANGES | Per arch doc, and verified for the backlog and Resolve-per-round (`reresolve.go:264,389-434`). **Add the missing cause**: symbol ids churn on every `ReplaceFile` (finding 2), which makes every caller of an edited file "pending". |
| 4. Eight-B-tree edge writes and inline FTS | ADOPT | Verified: table, UNIQUE, src, dst, conf, src_fk, dst_fk and evidence (`0001_schema.sql:177-207,946-957`). FTS rows go into the same transaction (`writer.go:232-238`, per arch doc). Also add: `files_fts`/`defs_fts` `optimize` after every commit (`internal/registry/analyze.go:32-33`, verified), and **no `journal_size_limit`** anywhere (grep), so the 200 MB WAL file never shrinks unless a TRUNCATE checkpoint wins. |
| 5. Non-atomic per-file writes | ADOPT | Verified: `ReplaceFile`, then `writeIncrementalAnalysis`, `AddGeneratedFrom`, `AddSchemaColumns` and `writeIncrementalReferences` as separate transactions (`incremental.go:461-483`). After a crash the new hash is stored, `Diff` says Same, and the file has no references. Rule 1 cannot pick it up because there are no pending references to find. |
| 6. Enrichment starvation | ADOPT-WITH-CHANGES | Verified: `lockIndexRetrying` takes 4 attempts and returns "busy" (`internal/cli/enrich.go:355-368`). Correction: the **indexers already run outside the lock**; only the import takes it (`enrich.go:280-292`). The root cause is an unfair lock (polling flock against a writer that holds it for 5 minutes and re-acquires), not a shared lock as such. |
| 7. Security and CI leaks | ADOPT | Verified: signatures are never redacted (`parse/signature.go`, `parse/generic.go:803`; redaction exists only in `sink.go:332` for content). `os.ReadFile` on the full path (`pipeline.go:877,896`), while incremental uses `ReadFileContained` (`incremental.go:856`). `ConfidenceLow` in policy and CI (`cli/policy.go:212`, `cli/ci.go:91`). LSP stamps `exact` by default (`lsp/bridge.go:425-426`) after name and enclosing-range fallbacks (`:305-322`). |

---

## 3. Gap analysis

### A. Integrity and durability

**A1. One transaction per file**
- **Verdict:** ADOPT
- **Evidence:** `incremental.go:461-483` (verified). Every callee (`ReplaceFile`, `AddGeneratedFrom`, `AddSchemaColumns`, `ReplaceFileReferences`) opens its own transaction.
- **Best version:** Add `registry.(*Registry).ApplyFile(ctx, tx *sql.Tx, ...)` variants that take a caller's `*sql.Tx`, then a `WithTx(ctx, func(tx) error)` that begins `IMMEDIATE`. Per file, inside one transaction: delete rows, insert the file and symbols, analysis, generated_from, schema_columns, references, and imports. **Write `content_hash` last**, so even a partial implementation fails safe. Batch N files per transaction (adaptive, 1.3).
- **Risk:** Transactions get longer, so FTS cost becomes visible. Pair with D2's FTS deferral. **Cheaper first step:** write the file row with `content_hash = ''` in `ReplaceFile`, and set the real hash in the references transaction. A crash then always re-diffs the file. That is a one-line change and closes the data-loss window today.

**A2. Resolve on the staging run before CommitRun; watch bulk must resolve**
- **Verdict:** ADOPT
- **Evidence:** `CommitRun` runs at `cli/index.go:563`, and resolve happens afterwards (`resolveAfterRebuild`, `index.go:116,842`). Watch's bulk path calls `runIndex` only (`watch.go:226-234`), so it never resolves. `pipeline.Resolve` already takes a `runID` (`pipeline/resolve.go:107-110`).
- **Best version:** In `runIndex`, call `pipeline.Resolve(ctx, reg, run.ID, ...)` after `RestoreDeferred` and before `CommitRun`. Check that the registry write paths Resolve uses do not refuse uncommitted runs (unverified). Delete `resolveAfterRebuild`.
- **Risk:** Time-to-publish grows by the resolve time. Readers keep the old, complete graph meanwhile, which is the right trade.

**A3. Orphaned staged bindings**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** `deleteFileRows` resets only `symbol_references` (`replace.go:286-317`). However, `BindClientCalls` re-reads **all** client calls of the run (`registry/clientcalls.go:153-158`), and it runs inside `pipeline.Resolve` (`pipeline/resolve.go:338`), which each re-resolve round calls (`reresolve.go:428`). So client calls are re-bound **whenever a re-resolve round runs**. The gap is a delete with no re-resolve selection, and the window in between.
- **Best version:** In `deleteFileRows`, run `UPDATE ... SET binding='pending', bound_symbol_id=NULL WHERE bound_symbol_id IN (symbols of file)` on all three tables before the cascade, in the same transaction, mirroring the references fix. Set `tableTouched`/`configTouched` and a new `clientTouched` from those row counts, so the re-bind runs exactly when something was un-bound.
- **Risk:** Small.

**A4. Unlocked writers, DEFERRED races, `RefreshRunStats`, `MarkRuledOut`**
- **Verdict:** ADOPT
- **Evidence:** Per arch doc: `migrate`, `doctor --vacuum`, `scip import` and the init schema step take no lock. `RefreshRunStats` computes before `BeginTx` (`runstats.go:32-38`). `MarkRuledOut` autocommits per chunk (`compilerproof.go:134-208`).
- **Best version:** (a) A dedicated writer `*sql.DB` with `_txlock=immediate` and `MaxOpenConns(1)`. Readers use a separate pool and `ReadOnly: true`, which keeps `begin` deferred (`MS/tx.go:22-24`). (b) Route every writer command through `lockIndex`, enforced by making `registry.Open(... Writable)` require a lock token type, so a writer cannot compile without the lock. (c) Move the `RefreshRunStats` computation inside its transaction. (d) Put each of `MarkRuledOut`/`MarkInstalledCopy` in one transaction.
- **Risk:** With `_txlock=immediate`, any code that today does `BeginTx` only to read on the writer pool takes the write lock. Audit for that.

**A5. Uncommitted slicing and backlog defects**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The backlog is loaded after pending files (`reresolve.go:258-268`), while the comment says "come first". The cap applies at round 0 only (`reresolve.go:405`). The ancestry rounds call full `Resolve` (`:428`). Auto-index constants: batch 100, budget 30 s, cap 400, 60 slices, 10-minute backstop (`cli/autoindex.go:20-43`). Memory limit 768 MiB (`cli/memlimit.go:33`).
- **Best version:** Keep the resolve queue **in the same database and the same transaction as the reset** that creates the debt. That is what makes it crash-consistent. A `dirty_files` table is **not** needed for correctness, because `Diff` recomputes it; at most it is a priority hint. Per-file `producer_version` is the right fix for the livelock. Pass a file-id allowlist into `Resolve` (`ResolveOptions.Files`), so a step's resolution, not only its resets, is bounded.
- **Risk:** A bounded Resolve must still bind references the reset made pending, or rule 1 re-selects them forever. **Cheaper first step:** stamp the producer per completed slice rather than per pass, which ends the livelock this week.

**A6. Stale run counters, unchecked `deferred_schema`, probe file on read-only open**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The probe is verified: `readOnlyLocation` calls `os.CreateTemp` in the index directory (`internal/store/sqlite.go:318-328`).
- **Best version:** Do not use `unix.Access`; it is not portable to Windows and still lies on some overlay filesystems. Open without `immutable=1`. If the open (or the first read) fails with `SQLITE_CANTOPEN` or `SQLITE_READONLY` on `-shm`, reopen with `immutable=1` when no non-empty `-wal` exists. This writes nothing and is portable. Assert in `CommitRun` that `deferred_schema` is empty. Write the counters in each incremental pass from the same transaction as `RefreshRunStats`.

### B. Security

**B1. Redact signatures and docs**
- **Verdict:** ADOPT
- **Evidence:** Verified: `declarationSignature` stores up to 240 bytes (`parse/signature.go:10-13`, `generic.go:803`) with no redaction call in `internal/parse`.
- **Best version:** Call `security.Redact` on `Signature` and `Doc` in `RegistrySink.writeFileRows` and in `ReplaceFile` (one helper used by both paths). Also redact at serve time, because existing indexes already hold secrets and the migration rule forbids a rebuild. Add a fuzz test on `def f(token="AKIA...")` in each language.
- **Risk:** False positives truncate legitimate defaults. Show `«redacted»`, never drop silently.

**B2. Contained, bounded read on the full path; hash the bytes that were parsed**
- **Verdict:** ADOPT
- **Evidence:** Verified: `pipeline.go:877,896` use `os.ReadFile`; `ContentHash` comes from the walker (`:822`). `security.ReadFileContained` already exists (`internal/security/readroot.go:56`) and is used incrementally (`incremental.go:856`).
- **Best version:** Use `ReadFileContained(root, rel, WithMaxBytes(limit))` in both places, then compute `ContentHash = sha256(src)` and overwrite `d.ContentHash`. If it differs from the walker's hash, log a "changed during index" counter. This is a small diff.

**B3. Workspace manifest path traversal**
- **Verdict:** ADOPT
- **Evidence:** Verified: `filepath.Join(absRoot, p)` with `p` read from repository YAML (`acquire/workspace/detect.go:59,77`). The manifest is read with uncapped `os.ReadFile`.
- **Best version:** `security.ContainedPath(absRoot, p)` (`security/containment.go:73`) and `ReadFileContained(..., WithMaxBytes(1<<20))`. Reject absolute paths and `..` with an error that names the entry.

**B4. SCIP cache poisoning**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Verified: `cachedIndexValid` checks the key and size only (`pipeline/compilerindex.go:1077-1085`). The cache sits at `.graphlume/scip` inside the repository (`:31`).
- **Best version:** Moving the cache out of the repository is the real fix: it makes a committed `.graphlume/scip/` irrelevant. Use `os.UserCacheDir()/graphlume/scip/<sha256(abs repo path + remote)>` (`XDG_CACHE_HOME` does not exist on macOS or Windows). The SHA-256 in the sidecar becomes defence in depth. Cost: one hash per reuse, about 1 GB/s.
- **Risk:** The cache becomes invisible to `graphlume clean`; extend `clean` to remove it.

**B5. Per-language build consent; enforce restrictions inside the indexer**
- **Verdict:** ADOPT
- **Evidence:** Verified: `AllowRepoBuild: opts.AllowBuild || cfg.RepoBuildAllowed("java")` is passed for every language (`cli/enrich.go:247`).
- **Best version:** `CompilerIndexOptions.AllowRepoBuild func(lang string) bool`. `indexer.Execute` re-checks `Restrictions` on each step, so it fails closed even if a caller forgets.

**B6. HTTP and token hardening**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Verified: the token file is read without a mode check (`cli/serve_http.go:106-111`). `http.Server` sets only `ReadHeaderTimeout` (`:291-294`).
- **Best version:** Check the token file with `Lstat` (no symlink, owner equals euid, `mode&0o077 == 0`) on Unix; on Windows check the owner via SDDL (`security/sddl.go` exists). Set `IdleTimeout` and `MaxHeaderBytes`. **Do not set a global `WriteTimeout`**: MCP streamable HTTP keeps SSE responses open, and a global write deadline would cut streams. Use per-request `http.ResponseController.SetWriteDeadline` for non-streaming routes. Rate limiting has little value on loopback; add a concurrency cap instead (a semaphore of 32 in-flight requests).

**B7. Parser supply chain, global env mutation, panic counting**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Verified: `init()` sets `GOT_PARSE_MEMORY_HARD_CEILING_MB=0` when unset (`parse/heapceiling.go:27-31`). The comment explains why the ceiling was disabled on purpose.
- **Best version:** Keep the intent, which is "no process-wide heap ceiling". Move it from `init()` to an explicit call in `main` or `parse.Init`, so library users and tests are not affected. Unverified: whether gotreesitter offers a non-env option. Differential fuzzing against C tree-sitter is possible in a **CGO-enabled CI-only job**, while the shipped binary stays pure Go. Pin and vendor gotreesitter with a checksum review on every bump.

### C. CI and edit correctness

**C1. Policy and SARIF fail CI on low-confidence edges**
- **Verdict:** ADOPT
- **Evidence:** Verified: `ConfidenceLow` passed in `cli/policy.go:212` and `cli/ci.go:91`. `sarifLevel` maps severity only (`report/sarif.go:203-212`).
- **Best version:** Add `min_confidence` to the rule, defaulting to `high` for `error`. A violation is emitted at `max(severity cap by confidence)`: low becomes note, medium becomes warning. The SARIF result carries a `properties.confidence`.

**C2. LSP fallbacks stamped `exact`**
- **Verdict:** ADOPT
- **Evidence:** Verified: `lookupTarget` falls back to a file-unique name and then an enclosing range (`lsp/bridge.go:305-322`). The edge confidence is `ConfidenceExact` for non-Python servers regardless of which fallback matched (`:425-426`).
- **Best version:** `lookupTarget` returns `(id, matchKind)`. Only `exactLine` with a unique or name-confirmed match may be `exact`; the fallbacks are `high`/`inferred`. This preserves invariant I1's spirit, "exact means the compiler proved this endpoint".

**C3. `tests` floor and `IsTestSymbol`**
- **Verdict:** ADOPT
- **Evidence:** Verified: `IsTestSymbol` returns `IsTestPath || IsTestName` (`capability/testfiles.go:128-133`), so `TestConnection()` in production code counts as a test.
- **Best version:** `kind == test || IsTestPath || (IsTestName && frameworkImported(file))`. Floor `medium`, overridable.

**C4. Rename, verify and BFS provenance**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Per arch doc (`cli/rename.go:380`, `verify.go:555-566`, `traverse.go:250-258`); not re-read.
- **Best version:** The BFS fix should be a **bottleneck-path search**, not "relax when deeper is better". Run the BFS four times with an edge floor of exact, then ≥ high, ≥ medium, ≥ low. Label each node with the highest floor at which it is reachable within the depth bound. That is O(4·(V+E)), deterministic, and exact for "best weakest link".

**C5. Resolver edge cases**
- **Verdict:** ADOPT
- **Evidence:** The candidate cache uses `DefaultPerNameLimit = 1_000` (`registry/candidates.go:51`), while `infer.MaxCandidates = 8` (`resolver.go:54`). The comment at `language.go:424-427` claims the cache is sized at `MaxCandidates+1`. Verified as drift. Typed reasons and `prior_detail` per arch doc.
- **Best version:** A typed `ResolutionReason` enum. `UpgradeEdges` should keep `detail` in a `prior_detail` column alongside `prior_confidence`/`prior_source` (`upgrade.go:99-112`). `ClearCompilerProof` restores `resolution = prior_resolution` when `resolution_source IN ('compiler_other','compiler_installed')`. Fix the comment, or the constant, then emit a truncation counter.

**C6. Empty evidence source; whole-module `CheckGoTypes`**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** `CHECK(source <> '')` cannot be added to an existing column without rebuilding the table, which would violate the migration rule. Enforce it in `Edge.Validate` (used by every path), and add the SQL CHECK only in the new `heuristic_edges` table (5.1). For go/types: re-check dirty packages plus reverse importers, **stopping at importers whose export view (interface hash) did not change**. In the standalone CLI there is no type cache, so dependencies still load. The gain is largest in the daemon, which keeps `*types.Package` cached.

### D. Scaling

**D1. Over-approximated re-resolution**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** See 5.3. The order is: stable symbol ids, then Layer A, then a guided-set Layer B, then a cap-tied Layer C. Move `BindTableAccesses`, `BindClientCalls`, mounts and `UnifyEventSymbols` out of the ancestry loop; they do not depend on ancestry. Today `Resolve` runs them every round (`pipeline/resolve.go:270-369`, `reresolve.go:428`).

**D2. Edge B-trees, FTS and reference volume**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** Stage it. (1) Drop `idx_edges_conf` (it exists only to mislead the planner; see `graph.go:427-430`). (2) Replace the four run-leading/FK indexes with two that lead with the symbol: `(src_id, kind)` and `(dst_id, kind)`. A symbol id implies its run, so `WHERE index_run_id=? AND dst_id=? AND kind=?` is still served, and the FK cascade is served too. Update the three `INDEXED BY` sites in the same migration. That takes 8 B-trees to 5 with no table rebuild. (3) Move FTS writes to a same-database queue table drained after commit (see 5.1 for why I prefer a same-DB queue to a separate file first). (4) Clustered `heuristic_edges` belongs to the v2 store (5.1). `refs_blob` is deferred (5.1).

**D3. Enrichment starvation**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** First fix fairness, not storage. Replace polling flock with a **ticketed hand-off**: a waiter writes `.graphlume/lock.waiters/<prio>-<pid>`, and the slice loop yields at its next boundary when a waiter of higher or equal priority exists. Enrichment import gets P1. Import in ≤ 200 ms chunks. Then `enrichment.db` (5.1) becomes an optimisation, not a necessity.

### E. Operations

**E1. Process and lifecycle hazards**
- **Verdict:** ADOPT
- **Best version:** Per arch doc. Use exponential backoff with a cap in place of a permanent disable (`editrefresh.go:161-164`). The refresher must never delete `reindex.pending` (`:153`). Instead, writers coalesce into it and only the drainer that processed the entries removes them. Write a PID sidecar in `lockWithin`, and lock `config.yml` with the existing `acquire/fs/flock.go`.

**E2. CLI and workspace drift**
- **Verdict:** ADOPT
- **Best version:** One `DefaultProfile` constant used by config, `init` and `setup`, with a test asserting the three agree. Fix `init --all --json`. Have `setup` call `RegisterProject`. Persist `--workspace`. Carry audit and dedup state across the no-index-to-index transition.

**E3. Dead telemetry and blind status**
- **Verdict:** ADOPT
- **Evidence:** Verified: `observe.Init(` has no caller outside tests (grep).
- **Best version:** First `status`: `state` (ready, draining, rebuilding, stuck), remaining files, the resolve queue depth (from the in-DB queue), WAL bytes, last pass outcome, and the top invalidation reasons from a `resolve_audit_log` ring of the last N passes. The same JSON goes into `index_health`. Slices that yield report `partial`, not `ok`. OTLP stays opt-in.

**E4. Machine governor; Windows change time**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Verified: rule 5 (ctime) is skipped on Windows (`acquire/fs/trust.go:49-52`).
- **Best version:** Governor, see 5.5. On Windows, **do not** use the USN journal: reading it needs a volume handle, which normally needs elevation (unverified, but it contradicts zero-install). Rely on the watcher (fsnotify uses ReadDirectoryChangesW, which reports writes regardless of a restored mtime) while the daemon runs, plus `--rehash` sweeps scheduled at idle. `GetFileInformationByHandleEx(FileBasicInfo).ChangeTime` exists per file and can be used for files whose size is unchanged in the sweep.

---

## 4. Target architecture

### 4.0 Overall picture (daemon, RCU read path, write actor, async audit and FTS)
- **Verdict:** ADOPT-WITH-CHANGES
- **Case for:** It answers C5, C7, C8 and C9 with one coherent model: one writer per repo, readers that never wait, and priorities. That is the right end state.
- **Changes:** (1) The daemon is an **optimisation layer over a standalone core**. The same `RepoActor` code runs in-process for CLI, CI and containers, so there is one write path, not two. (2) Sequence it after the write-path fixes, which are what is failing on pulse. (3) Read mechanism 1 covers graph queries; the rest use per-call SQLite read transactions.

### 4.1 RCU snapshot isolation
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** "Zero WAL pinning" is true only if nothing on that answer path touches SQLite.
- **Best version:** A snapshot carries `Gen` and the SQLite `data_version` it was built from. A tool call that needs both the graph and SQL opens its read transaction and checks that `PRAGMA data_version` (or `FileControlDataVersion`, `MS/fcntl.go:37`) matches the snapshot's. If it does not, answer from SQL alone, or mark the answer as mixed. This gives "one snapshot per tool call" honestly.

### 4.2 Copy-on-write delta overlay
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The CSR maps `int64` ids to `int32` nodes (`csr.go:183-194`). Symbol ids are `AUTOINCREMENT` and churn on every edit (finding 2), so the delta for one edited file includes every caller's edges, not just "that file's delta slice".
- **Best version:** Requires stable symbol ids. Node ids are a dense remap, never DB ids. The tombstone is per **symbol**, not per file (the per-file version hides other files' edges into the file). Compact at `|Δ| > 5%` or after N seconds idle, built off-thread and swapped.

### 4.3 Sub-millisecond PreToolUse hooks via dirty-path set
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The hook fails open with a 2.5 s wall limit and a 50 ms SQLite busy (invariant I10, per arch doc).
- **Best version:** The in-daemon check can be under 1 ms, but the hook is a new process, so the target is end-to-end ≤ 20 ms. When the daemon is absent, keep today's direct-SQLite path, which must keep failing open. The `stat(mtime,size,inode)` check must also compare the content hash when size and mtime are unchanged and the file is in the dirty set, or a restored mtime defeats it (the same reasoning as `trust.go` rule 5).

### 4.4 Lock-free async audit
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Today a line is **dropped** after a 500 ms lock wait (`auditfile.go:38,132-145`). Dropping is already a compliance gap.
- **Best version:** An audit log must not trade durability for latency silently. Use one `O_APPEND` file descriptor per process and write each line with a single `write(2)` of ≤ 4 KiB. On local POSIX filesystems that is append-atomic with respect to other appenders, so the cross-process flock is unnecessary. On Windows use `FILE_APPEND_DATA`. Batch with a ring buffer of 50 ms only behind a config flag. On overflow, block briefly (bounded) and then count drops. Rotation stays under the flock (a rare operation).

---

## 5. Engineering solution

### 5.1 Storage split, schema and hardening

**5.1.a Three-database split (index, enrichment, fts)**
- **Verdict:** ADOPT-WITH-CHANGES
- **Case for:** Separate files are the **only** way SQLite gives independent writers. Proof that survives shadow rebuilds is exactly what C8 asks for. `index.<gen>.db` makes the old run's deletion an `unlink`.
- **What the RFC misses:** (1) Transactions across attached WAL databases are atomic per file, not across files (SQLite documents this for WAL mode). Anything written to two files must tolerate a crash between them. (2) A reader that attaches three files does not get one snapshot across them. (3) All edge reads must merge proof edges from another file. (4) Today the FTS rows are written in the same transaction as the file (`writer.go:232-238`), so search is never inconsistent; an async `fts.db` makes search lag the graph.
- **Best version, staged:** (i) `enrichment.db` first, because it is the one with a real concurrency win, and proof is keyed by stable strings, so a merge-on-read is natural. (ii) FTS: first a **same-database** `fts_queue` table, drained in its own short transaction after each slice, with an `fts_lag` field in answers. Move it to `fts.db` only if measured contention remains. (iii) `index.<gen>.db` together with Tier 3 (5.4).
- **Not defined in the RFC:** `index_state`, `resolve_audit_log`, `fts_symbols`, `fts_docs` and `fts_queue` are listed but have no DDL. They must be specified before Sprint 2.

**5.1.b `files` table**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The current `files` is run-scoped (`index_run_id`, UNIQUE(run, path), per arch doc `0001:92-123`). The RFC drops `index_run_id`, which only works together with generation files.
- **Best version:** In v1.x, add nullable `interface_hash BLOB`, `producer_version TEXT` and `project_root_id INTEGER` to the existing table (additive). Keep `content_hash` as stored today. `refs_blob`: see 5.1.h. Keep `lang_id` as TEXT until a lookup table exists. In the v2 generation file, drop `index_run_id`.

**5.1.c `file_imports(target_module_hash, file_id, kind)` WITHOUT ROWID**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** `file_imports` exists, run-scoped, with `(run, path)` (per arch doc `0001:362-370`).
- **Best version:** Store the **resolved target file id(s)** as well as the textual module. An import that resolves to files is the guided set (`guided.go:33`). Use a `file_import_targets(target_file_id, importer_file_id) WITHOUT ROWID` table filled by the resolver when it resolves imports. Hashes can collide, so treat a hash match as a candidate and confirm it against text; or store text, which costs little at this size.

**5.1.d `unresolved_refs(lang, root, name_hash, file_id)`**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** The cheaper equivalent is a **partial index** on the existing table: `CREATE INDEX idx_refs_open ON symbol_references(index_run_id, name, file_id) WHERE resolution IN ('pending','ambiguous','unresolved')`. SQLite maintains it, so it cannot drift. Add `lang` and root filtering through a join to `files`. Build a separate table only if the partial index proves too slow.

**5.1.e `heuristic_edges` WITHOUT ROWID (2 B-trees, confidence 1-3)**
- **Verdict:** ADOPT-WITH-CHANGES (v2 store)
- **Case for:** Replacing a file becomes one range delete; `CHECK (confidence BETWEEN 1 AND 3)` makes "never exact" a storage fact.
- **Fixes:** (1) Keep `detail`, `source`, `evidence_col` and `prior_*`; agents and `accuracy` read them (`upgrade.go:99-112`). (2) The target-index delete must be done explicitly in `deleteFileRows`, since there is no FK; add a test for orphans. (3) The PK includes `line`, so two calls on the same line from the same symbol collapse. Add `col`, or confirm that matches the current UNIQUE (which has `evidence_line` without col: equivalent). (4) It requires stable symbol ids (finding 2), or every edit rewrites the target index for all callers. **Cheaper first step:** D2 stages 1 and 2.

**5.1.f `dirty_files`**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** Use it as a priority hint only. `Diff` is the source of truth (watch already re-diffs, `watch.go:252-256`). Key it by `(priority, enqueued_ns, path)` so the drain reads in priority order through the PK.

**5.1.g `resolve_queue`**
- **Verdict:** ADOPT
- **Best version:** This is the durable progress unit C1 asks for. Insert rows **in the same transaction** as the reset that creates the debt. Delete them in the same transaction as the resolution writes. Key: `(priority, file_id)`. `reason` should be an INTEGER enum (`ResolutionReason`, C5), so `status` can aggregate top causes.

**5.1.h `refs_blob` (packed per-file references)**
- **Verdict:** DEFER
- **Evidence:** References are queried by name, resolution, bound symbol and receiver through five indexes (`0001_schema.sql:968-993`). NameBinding, BoundSites, dead-code and re-resolve selection all depend on them. A blob removes all of that.
- **Best version:** Keep `symbol_references`. Cut the index count: `idx_refs_status` (run, resolution) is low-selectivity, and `idx_refs_run_name` is a prefix of `idx_refs_name_binding`, so it is redundant. Revisit blobs only for `unresolved` rows (1.08M on pulse) once they are known never to be read by name.

**5.1.i `proven_edges` in `enrichment.db`**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Invariant I2 (never downgrade) and the current in-place upgrade (`upgrade.go:96-113`).
- **Fixes:** (1) Freshness needs **both** ends. A proof `A→B` is stale if A's content changed, or if B's symbol key disappeared or B's interface hash changed (a new overload in B can change the compiler's binding). Add `target_path` and `target_interface_hash`. (2) Since `source` is always `'compiler'`, the column is redundant; keep `detail`, which holds the indexer and version. (3) At read time an edge's confidence is `max(heuristic, proof if fresh)`. That preserves invariant I1 because only `proven_edges` can supply 4.

**5.1 hardening item 1. Two pools per database (writer and readers)**
- **Verdict:** ADOPT
- **Evidence:** `_txlock=immediate` is valid (`MS/sqlite.go:332-338`), and `ReadOnly` transactions keep `begin` (`MS/tx.go:22-24`). Today the pool is 8 connections, or 1 (per arch doc, `sqlite.go:121-131`).
- **Best version:** The writer pool uses `_txlock=immediate` with `MaxOpenConns(1)`. The reader pool uses `mode=ro` and N = `min(4, GOMAXPROCS)`. Keep `foreign_keys(1)` on both, and keep `verifyPragmas`.

**5.1 hardening item 2. `sqlite.OFDLocking()` and `sqlite.Fdatasync()`**
- **Verdict:** REJECT (as written)
- **Evidence:** Neither exists in v1.56.0 (finding 1). The build has no `HAVE_FDATASYNC`, so SQLite's unix VFS calls `fsync`.
- **Corrected version that keeps the intent:** (a) The intent of "OFD" is "an unrelated `os.File.Close()` must not drop SQLite's POSIX locks". Enforce it by rule and a test: no code opens `index.db`, `-wal` or `-shm` through `os.Open` while a connection is open in the process. My grep found none (`os.Stat` is harmless), so add a lint check. (b) The intent of "fdatasync" is cheaper durability. `synchronous=NORMAL` in WAL already skips fsync on commit and syncs only at checkpoint, which is the real saving. (c) If either were ever needed, it would be a fork or upstream patch to modernc, not a flag.

**5.1 hardening item 3. Pragmas**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** WAL, `synchronous=NORMAL`, `temp_store=MEMORY`, `cache_size=-64000` and `foreign_keys` are already set (per arch doc, `sqlite.go:171-180`).
- **Best version:** **Add `journal_size_limit=67108864`**, which is missing (grep). That is what bounds the WAL file after checkpoints. `page_size=8192` applies only to new generation files: an existing WAL database cannot change page size without leaving WAL mode and running VACUUM. Benchmark 4096 against 8192 before choosing; larger pages increase WAL bytes per random index write.

**5.1 hardening item 4. `busy_timeout=250` on interactive connections**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** The default is 10 s (per arch doc, `sqlite.go:220-226`). modernc calls `sqlite3_interrupt` on context cancel (`MS/conn.go:712-720`). Whether an interrupt cuts a busy-handler sleep short is **unverified**.
- **Best version:** Readers in WAL almost never see BUSY, so this mainly matters for writers. 250 ms for refresher and hook writers; long timeouts for the actor, which is the only writer anyway. Add a test that a cancelled context returns within 300 ms while another process holds the write lock.

**5.1 hardening item 5. WAL checkpointing**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** `compact.go:191-216` already tries TRUNCATE with a fallback to PASSIVE (per arch doc).
- **Best version:** `wal_autocheckpoint=0` is safe only with a guaranteed explicit checkpoint; prefer **keeping autocheckpoint at a larger value (e.g. 4096 pages)** during bulk, plus `journal_size_limit`. The WAL size problem comes from long readers (C4). The per-call read transactions from 1.1 make readers short, which is what lets checkpoints finish.

### 5.2 Go data structures

**5.2.a `RepoSnapshot` (immutable, `atomic.Pointer`)**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** (1) `DirtyFiles map[string]struct{}` inside an "immutable" snapshot means a new snapshot per file event. Keep the dirty set as a separate `atomic.Pointer[dirtySet]` that is swapped independently. (2) `ProofOverlay map[uint32][]CompactEdge` for 6M edges is GC-heavy. Use CSR-form arrays (offsets plus edges) for both base and proof; maps only for the delta. (3) `CompactEdge` is 20 bytes. 575k edges × 2 directions ≈ 23 MB; 6M ≈ 240 MB, which already exceeds the 250 MB idle-daemon target in 7.1 before symbols are counted. Either memory-map an on-disk CSR file (pure Go via `syscall.Mmap` / `x/sys/windows`) or evict idle repos (5.5). (4) RoaringBitmap is pure Go (no CGO problem), but a `[]uint64` bitset suffices for symbol-dense ids.

**5.2.b `RepoActor` with p0, p1 and p2 channels**
- **Verdict:** ADOPT
- **Best version:** A `select` with strict priority plus aging (p2 gets a turn every K iterations), so a stream of saves cannot starve a bulk drain forever. Each loop iteration ends at a slice boundary, which is where the snapshot swap and lock hand-off happen. The same type runs in-process in standalone mode.

**5.2.c Byte-weighted parse-ahead semaphore**
- **Verdict:** ADOPT
- **Evidence:** The full build already has a byte budget (`r.budget.acquire(ctx, admissionWeight(d.SizeBytes))`, `pipeline.go:886-892`, verified), and `golang.org/x/sync` is already a dependency (`go.mod:30`). The uncommitted incremental parse-ahead bounds memory by window count only (per arch doc).
- **Best version:** Reuse `admissionWeight` and the same budget type in the incremental path; do not invent a second weighting. One budget per process, shared across repos in the daemon (5.5).

### 5.3 Invalidation engine

**Layer A. Early cutoff on `interface_hash`**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** (1) **Prerequisite: stable symbol ids** (finding 2). Implement `ReplaceFile` as a diff. Match old and new symbols on `(fqn, kind, ordinal among equal fqn)`. Matched ones `UPDATE` in place (lines, signature) and keep their id, so references bound to them stay `resolved` and incoming edges survive. Unmatched old ones are deleted (with the reset), and unmatched new ones are inserted. (2) Define the hash **by what the resolver reads**, not by a hand-picked list. Hash the sorted projection of the file's `registry.SymbolIndexEntry` fields excluding `ID`/`FileID` (Name, FQN, Kind, FilePath, Exported, Language, ParamCount, ReturnType, Private, Trait; `registry/references.go:396-426`), plus the file's imports and its declared supertypes. Add a test that fails when a field is added to `SymbolIndexEntry` without being added to the hash. That makes it sound by construction. (3) The "70-85%" figure is unverified. Measure it from git history replay on pulse.

**Layer B. Reverse imports and prefix-scoped markers**
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:** Select exactly the **guided set inverted**: files in the same directory, files importing the changed file (resolved, 5.1.c), files whose references have a receiver naming a type defined in the changed file (served by `idx_refs_run_receiver`), and subclasses through ancestry. The resolver's own definition of evidence is `guided.go:30-36`. For markers, use the directory prefix plus a language filter, enqueuing only files whose project root assignment actually changed. Compute the root before and after for the subtree, and select the files that differ.

**Layer C. Scoped unresolved references plus a high-frequency circuit breaker**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** `MaxCandidates = 8` (`resolver.go:54`). A per-language `MaxCandidates` is bounded by it (`language.go:421-429`). Over the cap, only guided candidates apply (`guided.go:14-47`).
- **Best version (sound):** For each name whose definition set changed in `(lang, root)`: let `c_before` and `c_after` be the candidate counts. If both exceed the language cap, select nothing beyond Layer B, because unguided resolution of that name is "ambiguous" before and after. Otherwise, select open references (5.1.d) and resolved references bound to the same name. The RFC's "df > 500" breaker is **unsound** as written: a name with 9 to 500 definitions is already unresolvable unguided, and a name crossing 8 is exactly where results change. The cap-based rule is both tighter and provable. Also cover the "unique name" and "only member" tiers, which are repository-wide claims (`guided.go:40-44`). A name going from 1 to 2 definitions must fan out to every reference bound to it.

**Pulse claim: "~10-15 s"**
- **Verdict:** ADOPT-WITH-CHANGES (as a target, not a prediction)
- **Reasoning:** 1,554 new files at the full-build rate of about 300 files/s is about 5 s of parsing. Writes at about 5-10 ms/file serial (unmeasured) are 8-15 s. Re-resolving the new files' own references is unavoidable. Callers outside `agent/` are near zero, because the tree is new and nothing imports it yet. Layer C must then mostly hit names over the cap. `CheckGoTypes` must be scoped (C6). So 10-15 s is plausible **only if** symbol ids are stable, FTS is deferred and go/types is scoped. Otherwise expect about 30-60 s. For comparison, the uncommitted threshold `max(300, files/50) = 668` would route this change to a full rebuild (about 110 s of parsing plus resolve). Unverified until measured on the pulse clone.

### 5.4 Cost model and tiers

**Cost model**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** Resolution cost scales with **references re-resolved**, not edges (`E_mut`). Use `T_res = R_sel · c_ref + E_mut · c_edge_write`, where `R_sel` is a `COUNT(*)` over the selected files, which is cheap. Calibrate `c_parse`, `c_write`, `c_ref`, `c_edge_write` and `c_bulk` from `--trace-file` spans on the pulse clone and a 3k-file repository. Store them in `index_state`, refreshed with an EWMA from each pass, so the model tracks the machine. Choose the tier by `argmin(T_tier)` with 20% hysteresis, not by fixed fractions.

**Tier 1. Fast incremental**
- **Verdict:** ADOPT
- **Best version:** Adaptive batches (1.3) and the in-DB resolve queue. A snapshot swap only in daemon mode.

**Tier 2. Bulk-assisted (drop `idx_hedges_target`, bulk apply, rebuild)**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** Dropping an index on the **live** database makes every reader query that uses it a scan, and breaks `INDEXED BY`. Only drop indexes on a staging generation file. In the live database, Tier 2 means parallel parse, resolve in RAM, then sorted batched writes (sorted by target id, so the index pages touched are contiguous).

**Tier 3. Shadow rebuild in `index.<gen+1>.db`**
- **Verdict:** ADOPT
- **Case:** It removes CommitRun's cascade delete of the old run (1.3), lets bulk load run with `synchronous=OFF` safely (the file is not live), and makes "readers never blocked" true. The existing `DeferBulkObjects`/`RestoreDeferred` already do the index deferral (`registry/bulkload.go:29-49`), so it reuses code.
- **Additions:** Check free disk space first (the footprint doubles). Keep it in its own context, not under auto-index's 10-minute cap (A5(5)). Copy `invariants` (not run-scoped; per arch doc `0005`), `coverage_files`, and `enrichment.db` references across.

**Manifest swap (`manifest.json`, temp-file rename)**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** (1) Old binaries, and hooks installed with an older binary path, open `.graphlume/index.db` directly. Either keep generation 0 named `index.db` and refuse old binaries via `schema_version` (`migrate.go` already refuses a newer schema), or leave a stub `index.db` whose schema version forces the "upgrade graphlume" message. (2) `os.Rename` over an existing file is atomic on Windows through `MoveFileEx(MOVEFILE_REPLACE_EXISTING)`, which Go uses. Deleting an old generation that a reader still holds open fails on Windows (SQLite's Windows VFS does not open with FILE_SHARE_DELETE; unverified for modernc). So GC must retry, and that is fine. (3) Readers detect a bump cheaply by `stat`ing `manifest.json` per tool call (one syscall).

### 5.5 Daemon and governor

**Per-user, socket-activated daemon**
- **Verdict:** ADOPT-WITH-CHANGES
- **Case for:** It solves C9 (6 `serve` processes on pulse, each with caches, an 8-connection pool and a refresher), and it makes the single writer real instead of contended.
- **Fixes:** (1) `$XDG_RUNTIME_DIR` does not exist on macOS. Use `os.UserCacheDir()` or `$TMPDIR` (per-user on macOS). Keep the socket path under **104 bytes** (macOS `sun_path`), for example by hashing it. (2) Authenticate the peer: socket mode `0600` in a `0700` directory, plus `getpeereid`/`SO_PEERCRED` on Unix. Go supports AF_UNIX on Windows 10+, so a Unix socket in `%LOCALAPPDATA%` with an owner-only ACL avoids named-pipe code. (3) Version handshake: a client with a newer binary tells an older daemon to drain and exit. (4) Spawn race: hold a flock on `daemon.lock` while spawning, then connect with retry. (5) "Socket-activated" in the systemd/launchd sense is not needed; self-spawn is zero-install. (6) Refuse daemon mode for an index on a network filesystem (`store/netfs.go` already detects it).
- **Cheaper first step:** **per-repo leader election among `serve` processes.** The first to take `.graphlume/serve.lease` hosts the actor and a socket; the others proxy to it. That cuts 6 refreshers to 1 with no new long-lived process. The per-user daemon then just hosts many leaders.

**Machine-wide resource governor**
- **Verdict:** ADOPT
- **Best version:** A global weighted semaphore for parse bytes, `max(2, NumCPU/2)` workers for background work, a P0 lane exempt from the background cap, 2 concurrent drains and 1 enricher (enrichers are the RAM and CPU hogs). Evict idle repos after 5 minutes: checkpoint, drop the snapshot, close handles. Without the daemon, the same caps can be approximated with a counting lock directory in the user cache (N slot files with flock).

---

## 6. Migration plan

**Step 1. Additive tables and columns (instant)**
- **Verdict:** ADOPT
- **Best version:** One migration file `0008_*.sql` through the existing checksummed runner (`store/migrate.go:143-221`). Nullable columns plus the partial index from 5.1.d. Create `enrichment.db` and `manifest.json` from Go code after the migration, idempotently. Remember that `deps`, `hooks` and `workspace` DBs have their own schema tables outside the runner (per arch doc).

**Step 2. Copy proven edges into `enrichment.db` in 10k-row chunks**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** Source rows are `edges WHERE source='compiler'`. Map `src_id`/`dst_id` to `(path, fqn)`; for SCIP symbols the FQN is the SCIP symbol string (per arch doc, `model.go:224-227`), so keys are stable. Also copy compiler reference resolutions (`symbol_references.resolution_source='compiler'`), or `MarkCompilerResolutions` work is lost. Keep the in-DB proof as the source of truth until `proof_migrated=1`, and make reads prefer `enrichment.db` only after that flag.

**Step 3. Drop the 5 redundant edge indexes; route new FTS writes**
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:** Finding 4. `INDEXED BY idx_edges_src/dst` (`graph.go:442,445`; `neighbours.go:160-164`; `hubprune.go:196-198`). FK indexes back the cascade.
- **Corrected step:** Drop `idx_edges_conf`. Create `idx_edges_src2 (src_id, kind)` and `idx_edges_dst2 (dst_id, kind)`, switch the `INDEXED BY` names in the same release, then drop `idx_edges_src`, `idx_edges_dst`, `idx_edges_src_fk` and `idx_edges_dst_fk`. Keep `idx_edges_evidence` (`deleteFileRows` deletes by `evidence_file`, `replace.go:283-284`) and the UNIQUE. Result: 8 B-trees become 5. Run `EXPLAIN QUERY PLAN` tests on the graph queries. Also drop `idx_refs_run_name` (a prefix of `idx_refs_name_binding`). Building indexes on 575k rows takes seconds, but it is a write transaction, so do it under the lock with a progress line.

**Step 4. Idle shadow repack into `index.2.db` without re-parsing**
- **Verdict:** ADOPT-WITH-CHANGES
- **Fixes:** The repack is a Tier 3 rebuild from SQL instead of parsing: `INSERT INTO new.t SELECT ... FROM old.t` per table, using ATTACH. That is fine because the source is read-only during the copy, and the actor holds back writes, or replays the resolve queue afterwards. Verify the result with the existing determinism digest (`digest.go`): the digest of the new file must equal the old one's before the manifest flips. That turns "zero-rebuild migration" into a checked claim.

---

## 7. Targets, CI gates and plan

**7.1 Hard scale targets (table)**
- **Verdict:** ADOPT-WITH-CHANGES
- **Per row:**
  - Hot read p99 ≤ 1 ms: keep it for in-daemon graph queries only. End-to-end MCP ≤ 50 ms p99, hook ≤ 20 ms p99.
  - Single-file edit p50 150 ms / p99 500 ms: plausible with stable ids and Layer A.
  - Bulk of 1,500 new files ≤ 15 s: see 5.3. Target, unverified.
  - Cold build ≤ 2.5 min: 33k files at 300 files/s is 110 s of parsing, plus resolve, which is unmeasured on pulse. Unverified.
  - Lock hold p99 ≤ 200 ms: adopt.
  - Idle daemon ≤ 80 MB on pulse (≤ 250 MB on a monorepo): the monorepo number conflicts with 5.2.a's arithmetic unless the CSR is memory-mapped.
  - Disk ≤ 500 MB: needs `refs_blob` or heavy reference-index cuts. Unverified, likely about 800 MB without blobs.
  - WAL ≤ 32 MB: adopt, with `journal_size_limit` plus short readers.
- **Missing row:** an "equivalence" target. An incremental result's digest equals a full build's (invariant I5).

**7.2 CI gate 1. Read latency ≤ 1 ms p99 during a drain**
- **Verdict:** ADOPT-WITH-CHANGES. Measure in-process (daemon handler time) and end-to-end separately. A hosted CI runner cannot hold 1 ms end-to-end, so use a ratio gate against a no-drain baseline (≤ 1.5x).

**7.3 CI gate 2. Fan-out ratio = 1.0 for body edits, < 1.05 for new subtrees**
- **Verdict:** ADOPT-WITH-CHANGES. A fan-out gate on its own **rewards unsound skipping**. Pair it with an equivalence gate: random edit sequences from git history are applied incrementally and must produce a registry digest equal to a full build plus resolve (extend `TestIncrementalEquivalence`, `reresolve_equivalence_test.go:382`). A ratio of 1.0 on body edits requires stable ids.

**7.4 CI gate 3. WAL ≤ 250 KB per 1,000 edges; p99 hold ≤ 200 ms**
- **Verdict:** ADOPT-WITH-CHANGES. 250 bytes per edge is below one page per edge. With a random-order target index, 1,000 edge inserts touch up to 1,000 distinct pages (4-8 MB of WAL). Measure today's baseline first and gate on a regression (±10%), not on an absolute figure taken from nowhere.

**7.5 CI gate 4. Enrichment proof climbs monotonically, with zero busy errors**
- **Verdict:** ADOPT. "Monotonic" must be on proven edges of unchanged files; edits legitimately invalidate proof.

**7.6 CI gate 5. Security and policy fuzzing**
- **Verdict:** ADOPT. Add a Windows job (FIFO immunity is Unix-specific; on Windows, test reparse points and junctions with `os.Root`).

**7.7 Four-sprint plan**
- **Verdict:** ADOPT-WITH-CHANGES
- **Re-sequenced:**
  - **Sprint 1, correctness and security, small diffs:** A1 (including the hash-last stop-gap), A2, A3, A4 (`_txlock=immediate` writer pool, **without** OFD/fdatasync), B1-B6, C1-C3, `journal_size_limit`, drop `idx_edges_conf`, refresher backoff, and stop deleting `reindex.pending`.
  - **Sprint 2, pulse:** **stable symbol ids**, in-DB resolve queue written in the same transaction as resets, per-file producer version, Layer A (projection hash), guided-set Layer B, cap-tied Layer C, scoped go/types, bounded `Resolve` allowlist, and the edge-index merge. Exit criterion: pulse converges and the equivalence gate is green.
  - **Sprint 3, storage:** Tier 3 generation files plus manifest, `enrichment.db`, an FTS queue, and the ticketed lock hand-off.
  - **Sprint 4, serving:** per-tool-call read transactions, then per-repo serve leader, then the daemon with snapshot and governor, then status, OTLP and E1-E4.
- Four sprints for all of this is optimistic. Sprint 2 alone is the hard core; budget two.

---

## Missing points (not in the RFC) and proposed solutions

1. **Symbol identity stability (correctness and scale).** This is a prerequisite for Layer A, the CoW delta, `heuristic_edges` locality and proof overlay joins. Solution: a diff-based `ReplaceFile` keyed on `(fqn, kind, ordinal)` (5.3 Layer A). Test: editing a function body leaves every inbound edge row's `id` unchanged.

2. **Equivalence as the correctness oracle.** Every new tier, layer and cutoff must preserve invariant I5. Solution: property-based replay of real git history (pulse plus 3 open-source repositories). After each step, compare `registry digest(incremental)` with `digest(full + resolve)`. The digest must be extended to references and side tables (today it covers only files, symbols and edges; per arch doc `digest.go`).

3. **Derived tables the RFC ignores:** `file_edges`/`file_symbols` rollups, `dep_*` summaries, `run_stats`, `compiler_coverage`, `symbol_embeddings`, and `invariants` staleness. Each needs a rule in the delta and snapshot model: update incrementally, or mark dirty and recompute lazily. Without that, the snapshot and the SQL views disagree.

4. **Semantic embeddings on the hot path.** The refresher calls embed synchronously (`editrefresh.go:210-217`, per arch doc). Solution: an `embed_queue` drained by the governor at the lowest priority; answers mark vectors as stale.

5. **Cross-file consistency of a 3-DB layout.** WAL transactions across ATTACHed files are not atomic as a whole, and readers get one snapshot per file. Solution: each derived file stores the `index` generation and `data_version`/sequence it reflects. Readers check it and label answers "proof as of gen N" or "search lags by K files". Never write the same fact to two files.

6. **Mixed binary versions.** Hooks, MCP configs and CI may pin an older `graphlume` path. Solution: a manifest version, an old-binary refusal through `schema_version` (already supported by `checkNotNewer`), a daemon version handshake, and the rule that `graphlume migrate` never runs implicitly from a hook.

7. **Daemon security and trust.** One user daemon reads every repo it is asked about. Solution: only serve repos registered via `init`/`setup` (the trust list exists in `config`). Authenticate peers by UID. Never listen on TCP from the daemon (HTTP `serve` stays a separate, opt-in process with a token). Write the audit log per repo.

8. **Crash and upgrade of the daemon.** Solution: actor state is fully derivable from SQLite (the queue table plus `Diff`). On start: `Diff`, then load the queue, then rebuild the snapshot in the background while serving SQL-only answers marked `state: warming`.

9. **Branch switches and trigger storms (C11).** The RFC classifies them by size only. Solution: the git hook passes `old_head new_head`, and the actor gets the changed paths from `git diff --name-only old new` (the `gitcli.go` path exists). That is O(changed) with no walk; a burst is coalesced into one P2 item keyed by the final HEAD.

10. **Network filesystems and containers.** WAL is unsafe on NFS/SMB (`store/netfs.go`). Solution: no daemon and no generation files on netfs; use the standalone single-process mode with a warning. In read-only containers, use the `immutable=1` path from A6 with no probe.

11. **Disk-space preflight and cleanup.** Tier 3 and repack double the footprint. Solution: `statfs` / `GetDiskFreeSpaceEx` preflight requiring ≥ 1.2× the current size, otherwise stay on Tier 2 and report it. Orphan generation GC at daemon start.

12. **Feature flags and rollback.** Solution: each phase behind a config key (`engine.invalidation=v2`, `engine.storage=gen`, `engine.daemon=on`), defaulting off for one release, with a `graphlume doctor --engine` comparison mode that runs v1 and v2 selection side by side and reports the differences (a free soundness check on real repositories).

13. **Windows test coverage.** Locks (`flock_windows.go`), rename semantics, AF_UNIX sockets, ACL checks and fsnotify behaviour differ. Solution: a Windows CI job running the store, registry, pipeline and CLI suites plus a manifest-swap-under-open-reader test.

14. **Multi-repo and workspace.** `internal/multirepo` (contracts, estate graph) reads many indexes. Solution: the daemon exposes cross-repo reads over the same snapshot API, and the governor is fair across repos (round-robin among P2 drains). Workspace scope is persisted (E2).

15. **Cost of the plan.** The RFC has no estimate or measurement plan. Solution: before Sprint 2, spend about 2 days capturing a `--trace-file` profile of a pulse pass (clone available per the problem statement, section 7). Every number in section 7 becomes "baseline, then target", and the cost-model constants come from that run.

16. **Determinism under parallel parse and snapshot.** Invariant I9 depends on ordered writes. Solution: parse in parallel, apply in sorted path order inside the actor (already the rule for the full build), and gate it with the digest test.

17. **Documentation drift.** The RFC repeats some claims the code contradicts: `graph.go:427` says GraphLume never runs ANALYZE, but `registry.go:371` does, and the candidate cache comment says the cap is `MaxCandidates+1` while the code uses 1,000. Solution: fix these in Sprint 1 so the new design is not built on wrong comments.

---

## Verdict tally (80 entries: §5.1 counts the split, 8 tables incl. refs_blob, and 5 hardening items)

- ADOPT: 28
- ADOPT-WITH-CHANGES: 50
- DEFER: 1 (refs_blob)
- REJECT: 1 (OFDLocking()/Fdatasync() as written; corrected version given)

Counted from 73 `Verdict:` lines plus the 7 rows of the section 2 table.
