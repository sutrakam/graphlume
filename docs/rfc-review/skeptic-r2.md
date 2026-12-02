# Skeptic rebuttal, round 2

This round answers the advocate's round-1 review (`advocate-r1.md`). It covers only the items where our verdicts or solutions differ.
- **CONCEDE** means I accept the advocate's version, with any condition stated.
- **CONTEST** means new evidence the advocate missed.

All evidence was re-checked in the repository (read-only) and in `$(go env GOROOT)`.

## Part 1. The advocate's corrected proposals, scrutinised

### P1. Diff-based `ReplaceFile` with stable symbol ids keyed on `(fqn, kind, ordinal)`

**Verdict: CONTEST.** The principle is right; I proposed the same thing in round 1. This key, however, is neither unique nor stable.

**Why the key fails**

1. **The FQN is not a qualified name.**
   - `resolveFQNs` assigns `model.DefaultFQN(path, name)` = `path + ":" + name` to every parser symbol (`pipeline/symbols.go:8-17`, `pkg/model/model.go:420`).
   - Two classes in one file that both define `save()` therefore share fqn `file:save` and kind `method`.
   - `ordinal` (order of appearance) then decides identity. Insert a new class with a `save()` above them, or reorder the classes, and the ids shift.
   - References that were bound to `A.save` now silently point at `C.save`. They stay `resolved` at the same tier, because nothing reset them. That is a **silent wrong edge**, worse than today's churn.
2. **The SCIP-FQN assumption is false.**
   - The advocate's §6 step 2 relies on "for SCIP symbols the FQN is the SCIP symbol string, so keys are stable".
   - That comment (`model.go:224-227`) is stale. `scipimport` joins positionally and "DELIBERATELY DOES NOT … insert symbols" (`resolve/scipimport/import.go:30-42`).
   - Stored FQNs are always `path:Name`.
3. **Matched-and-updated symbols keep bindings they should lose.**
   - The advocate updates the signature in place while keeping the id. The resolver reads `ParamCount`, `ReturnType`, `Exported` and flags (`Private`) (`SymbolSignature`, `registry/reresolve.go:36-52`).
   - An arity change alters `preferByArity` and overload tiers. A visibility change alters `unreachablePrivate`.
   - Rule: **match only when `SymbolSignature.Key()` is identical.** Otherwise treat the pair as delete plus insert, which keeps today's reset of references bound into it.
4. **Updating `start_line` in place can violate `UNIQUE(run, fqn, file_id, start_line)` mid-statement.** This happens when two same-fqn symbols swap positions. Use a two-phase update (negate lines first, then set them).

**What else breaks if ids survive edits.** Today the cascade cleans all of these, and stable ids keep them alive:

| Table | Problem | Required action |
|---|---|---|
| `symbol_coverage` (keyed by symbol id, `0001:919`) | Coverage from a profile of the old body would survive the edit and be reported as current. | Delete on any content change of the file. |
| `compiler_coverage` (run, file_id, `0001:871`) | If the file row is also kept, the edited file stays "compiler-checked". | Reset on any content change. |
| `symbol_embeddings` | Already keyed by text hash, so it is safe if `text_hash` is re-checked. | Re-check `text_hash`; `noteVectorChange` must still fire. |
| `defs_fts` (rowid = symbol id, contentless_delete, `0001:244-249`) | Text changes do not reach search. | Explicit `DELETE` plus re-`INSERT` with the same rowid on any text change. |
| Triggers | There is no UPDATE trigger on `symbols` (arch doc §2 "Triggers"), so `run_stats.valid` and `file_rollup_dirty` are not cleared by in-place updates. | Add UPDATE triggers in a new migration. |
| `prior_confidence` / `prior_source` on surviving incoming edges | Kept, which is fine. | None. Outgoing edges are rebuilt as today. |
| Incoming **exact** edges | They survive. That is sound only for the signature-equal match in rule 3; any signature change must drop or recheck the proof. | Covered by rule 3. |

**Acceptable key**
- Match on `(fqn, kind, owner, SymbolSignature.Key())`. The owner comes from the enclosing `CONTAINS` edge or the enclosing range; edges have a CONTAINS kind (`filelinks.go` comment at :50-52).
- Use an ordinal **only within groups that are identical on all of these**. If a group's size differs between old and new, fall back to delete plus insert for that group.
- Test: inserting a same-named method in a new class above an existing one must not move any existing binding.

### P2. "Skip fan-out unless the candidate count crosses `MaxCandidates`"

**Verdict: CONTEST.** It is closer to sound than the RFC's df>500, but not sound as stated.

The advocate claims that above the cap only the guided candidates (same file, directory, imports, receiver type; `guided.go:14-47`) can bind. `pickCapped` (`infer/resolver.go:1114-1181`) has more narrowing paths:

1. **Same-subproject narrowing** (`:1153-1165`).
   - `r.subprojectOf(fr.Path)`; if the definitions in the caller's subproject are between 1 and 8, it binds among them.
   - A new definition anywhere in that subproject can push the count from 8 to 9 or from 0 to 1. Every file in the subproject that names the symbol can then rebind.
   - Neither directory nor imports cover this.
2. **Conftest narrowing** (`:1145-1150`).
   - Python test files bind to the *nearest* `conftest.py` up the tree.
   - A new `conftest.py` changes bindings for test files in all **subdirectories**, not only the same directory.
3. **Counts are post-filter, per language and kind.**
   - `cands` reaching `pickCapped` have already lost cross-language and wrong-kind candidates (`canBind`, `unreachablePrivate`, `privateElsewhere`).
   - A raw count that goes from 10 to 11 can be a filtered count that goes from 8 to 9 for one language.
   - The rule must count per `(language family, kind class, visibility)`, not raw rows.
4. **The `DefaultPerNameLimit = 1000` window** (`registry/candidates.go:51`).
   - Candidates come back as `ROW_NUMBER() OVER (... ORDER BY f.path, s.start_line, s.start_col, s.id)` capped per name (`candidates.go:301-307`).
   - The candidates file names `get`, `of` and `toString` as names that reach 1,000 definitions (`candidates.go:30-35`).
   - Above 1,000, a new definition whose path sorts early **evicts** the 1,000th row from every caller's candidate list. Same-file and subproject narrowing over the truncated list then changes for a file the change never touched.
   - So exactly the high-df names the breaker targets are where it is unsound.
5. **T1-T5 tiers.** These run only on lists at or below the cap, so a crossing triggers them. That part is correct, and the 1→2 (T5 repo-unique) and 8→9 test cases are covered by "fan out on crossing".
6. **Receiver narrowing.** `namingHint` (`shaped.go:2136-2149`) strips `_@$`, `m_` and trailing `_`, and requires at least 3 characters. Layer B's "receiver names a type in the changed file" must use the identical normalisation, or it misses `m_user.save()`.

**Sound replacement: a per-scope crossing rule**
- For each added or removed definition `d` of name `n`, and for each narrowing scope `S`, compute the filtered count of `n` within `S` before and after. The scopes are:
  - the global repo (language-filtered);
  - `subprojectOf(d)`;
  - `dir(d)`;
  - `d`'s file;
  - the conftest chain;
  - the owner type (receiver narrowing).
- Select the referencing files inside `S` only when `S`'s count crosses the cap, or is at or below the cap and changed.
- For names at or above the window limit, either stop truncating (fetch narrowed candidates per scope with a scoped query, as `GuidedCandidates` already does) or always fan out.
- This keeps the advocate's intended saving: `get` with more than 8 definitions in each scope, before and after, selects nothing beyond the guided set.

### P3. Edges index plan (drop `conf`; replace four indexes with `(src_id, kind)` and `(dst_id, kind)`)

**Verdict: CONCEDE the shape. CONTEST two facts.**

**Facts the advocate got wrong**
1. **`idx_edges_conf` is not "safe to drop outright".** It is named in `INDEXED BY` at `registry/filelinks.go:55` (`fileLinksSQL`). Dropping it breaks file links until that query is rewritten.
2. **It is 25 `INDEXED BY` sites, not 3.**
   - `graph.go:442,445`; `neighbours.go:160-164`; `hubprune.go:196,198,334,337`.
   - `answers.go:737,740,744,760`; `contradicted.go:96`; `filecaller.go:212`; `filelinks.go:55`; `runstats.go:149`.
   - `structure.go` (11 sites); `valueuse.go:289`.
   - All must move in the same release as the index change. Gate it with an `EXPLAIN QUERY PLAN` test per site.

**Cost the advocate did not count**
- `hubprune.go:196-198` scans the whole run (`SELECT src_id … INDEXED BY idx_edges_src WHERE index_run_id = ?`). Today that is a covering scan of a run-leading index.
- With `(src_id, kind)` the run filter needs a row lookup per edge, so it is no longer covering, and during a full build two runs coexist.
- Keep the scan covering with `(src_id, kind, index_run_id)`, or rewrite the scan to the UNIQUE autoindex. That index already leads `(index_run_id, src_id, …)`, so the old `idx_edges_src` was largely redundant with it; using its autoindex name in `INDEXED BY` works but is fragile.

**Their refs-index cuts are also wrong**
- `idx_refs_run_name` is named in `INDEXED BY` at `hierarchy.go:54`, `valueuse.go:101` and `subtypedecl.go:143`.
- `idx_refs_status` is low-selectivity overall but highly selective for `resolution='pending'`. That is exactly what the "Pending" rule and `EachFilePageWithRefs` probe.

**Final plan**
- Edges: 8 B-trees become 5 (rowid, UNIQUE, `(src_id, kind, index_run_id)`, `(dst_id, kind, index_run_id)`, evidence), with `filelinks.go` rewritten before `conf` goes.
- Refs: drop nothing until a per-index `EXPLAIN QUERY PLAN` audit exists.

### P4. One read transaction per MCP call

**Verdict: CONTEST.** This is a deliberate reversal of a recorded design choice, and the advocate gives no WAL bound.

1. **The current design avoids exactly this on purpose.** The arch doc (§6, DB connection model) records it: "no long-lived WAL read snapshot, so the WAL is not pinned".
2. **The pin is long and frequent.**
   - The default tool deadline is 60 s (`mcp/usage.go:585`).
   - `context` has a measured p95 of 1.34 s at 94k symbols.
   - With 6 serve processes on pulse, overlapping read transactions make a reader-free instant rare. SQLite can then never *reset* the WAL ("checkpoint starvation"): the file grows for as long as writes continue.
3. **The advocate contradicts itself.** It blames the 200 MB WAL on "long readers" (their 5.1 item 5) while proposing to add them. My R4 point stands: no `journal_size_limit` is set anywhere, which alone explains a 200 MB high-water file.
4. **`PRAGMA data_version` cannot do the job in their 4.1.** Its value is **connection-local**: it reports whether *other* connections committed since this connection's last read. It is not a global counter, so a snapshot's stored value is meaningless on another pooled connection. `SQLITE_FCNTL_DATA_VERSION` is also per pager. Use the existing `index_runs.mutation_seq` (doc §2 schema) read inside the transaction.

**Acceptable**
- Wrap only multi-statement tools.
- Cap a read transaction's lifetime (e.g. 2 s). Past that, re-open it and mark the answer `mixed`.
- Set `journal_size_limit`.
- Add a CI gate on WAL bytes under 6 concurrent readers plus a writer.

### P5. Ticketed lock hand-off (`.graphlume/lock.waiters/<prio>-<pid>`)

**Verdict: CONCEDE**, with four conditions:
1. **Liveness.** A ticket with a dead or reused pid must be ignored. Reuse the `Owned` identity check (pid, uid, executable, argv) from `enrich` (`identity_unix.go`). On Windows, use process creation time.
2. **Non-sliceable holders.** The bulk `runIndex`, `CommitRun` and the edit refresher's unbounded `drain` (`editrefresh.go:239-376`, "no time budget") must declare a maximum hold. Otherwise the yield point never arrives.
3. **Aging,** so P2 is not starved forever.
4. **Network filesystems.** Ticket files on NFS have weak rename and lock semantics. Disable hand-off there (`netfs.go`).

With this in place, `enrichment.db` is unnecessary for D3. The advocate says so too, yet keeps it in Sprint 3. I would drop it from the plan until a measurement says otherwise.

### P6. Per-repo leader election among `serve` processes

**Verdict: CONTEST the proxying. CONCEDE an election for the writer role only.**

Proxying every session's tool calls to a leader has four problems:
1. **The leader's lifetime is one agent session.** When that session ends, every follower's in-flight call fails and the RAM state migrates.
2. **One session's 60 s call contends with every other session.**
3. **Followers from a newer binary proxy to an older leader** (version skew).
4. **The socket path.** A socket under `.graphlume/` breaks macOS's 104-byte `sun_path` in deep repositories. It must live in a per-user runtime directory, keyed by a hash of the repo path.

**Better:** elect only the **refresher/writer** with a flock lease (released by the kernel on death). Every `serve` keeps reading SQLite locally. Followers report `pending N files` from the in-DB queue. This takes 6 refreshers down to 1 with no proxy hop and no shared blast radius.

### P7. `O_APPEND` audit writes on Windows

**Verdict: CONTEST.**
- Go's Windows `syscall.Open` maps `O_APPEND` to `FILE_APPEND_DATA` without `FILE_WRITE_DATA`, which is good for atomic appends. But it opens with share mode `FILE_SHARE_READ | FILE_SHARE_WRITE` only, with **no `FILE_SHARE_DELETE`** (`$GOROOT/src/syscall/syscall_windows.go:385-395`).
- So with persistent descriptors held by N serve processes, **rotation by rename or delete fails** (sharing violation) for as long as any process is alive. `audit.max_mb`, `max_backups` and `retention_days` stop working.
- On POSIX, other processes keep appending to the renamed file after rotation, so `max_mb` is exceeded silently.

**Better:** one audit file per process (`audit-<pid>-<start>.jsonl`), each rotated by its own owner, merged at read time by `gain`/`discover`. That needs no cross-process lock, no append-atomicity assumption, and works on Windows. Alternatively, keep today's open-per-line on Windows and use a persistent descriptor only on POSIX, with a reopen when inode or size shows rotation.

## Part 2. Other items where we differ

| Item | My r1 | Advocate | r2 position |
|---|---|---|---|
| §1.2 reads sub-ms | OVER-SCOPED | ADOPT-WITH-CHANGES (3 tiers) | **CONCEDE** the graph-only tier as the end state. **CONTEST** the per-call tx (P4). |
| §1.3/1.4 slicing | FLAWED | AIMD batch; CommitRun removed by Tier 3 | **CONCEDE**. |
| R4 WAL cause | FLAWED (no `journal_size_limit`) | ADOPT, then blames readers in 5.1 item 5 | **CONTEST** (P4.3). Both agree on `journal_size_limit`. |
| R6 starvation | UNPROVEN | Lock unfairness | **CONCEDE** the mechanism (polling flock vs a re-acquiring writer). Causation for 6.9% is still unmeasured. |
| A1 | CONFIRMED | Adds a `content_hash=''` stop-gap | **CONCEDE**, verified safe. A file with an empty hash and no skip reason is never trusted (`acquire/fs/trust.go:107`), so it is re-read, mismatches and re-parses. Caveat: `cacheKey` reads content hashes (`compilerindex.go:860-929`), so a window with `''` invalidates the SCIP cache key for that project. That is acceptable. |
| A2 | FLAWED (ordering) | ADOPT | **CONTEST** the missing order: `RestoreDeferred` before `Resolve` on first index (`bulkload.go:33-42`; `INDEXED BY idx_refs_run_name` at `hierarchy.go:54`, `subtypedecl.go:143`). The advocate left "registry refuses uncommitted runs" unverified. |
| A3 | WRONG (premise) | ADOPT-WITH-CHANGES; acknowledges client calls rebound in `Resolve` | **CONCEDE** their fix (reset in `deleteFileRows`, set touched flags from row counts). Add that `BindTableAccesses` and `BindClientCalls` re-read the whole run on every pass (`dataaccess.go:93-96`, `clientcalls.go:153-158`) and should be scoped to pending rows. |
| A6 | FLAWED | Reopen with `immutable=1` on CANTOPEN/READONLY | **CONCEDE**. Better than `unix.Access`. |
| B4 | FLAWED | Relocate; SHA as defence in depth | **CONCEDE**, given relocation is mandatory. A sidecar SHA only helps against corruption, never against a committed pair. |
| B6 | CONFIRMED | No global `WriteTimeout` (SSE) | **CONCEDE**. Good catch. |
| B7 | FLAWED (seam exists) | CGO-enabled CI differential job | **CONCEDE**. |
| C2 | FLAWED (inconsistent with SCIP reattribution) | ADOPT `matchKind` | **CONTEST** the scope only. The same rule must cover `scipimport` reattribution (`import.go:779-839`, stamped exact). |
| C4 | FLAWED | 4-floor BFS | **CONCEDE**. It is better than my widest-path suggestion. |
| C6 | FLAWED (Go interfaces) | Stop at importers with an unchanged export view | **CONTEST**. Still misses structural `IMPLEMENTS` across non-importing packages: `collectImplCandidates` scans every checked package (`resolve/gotypes/implements.go`). Add "packages declaring an interface whose method names intersect the changed method set". |
| D2 refs | WRONG | Drop `idx_refs_run_name` and `idx_refs_status` | **CONTEST** (P3). |
| 5.1.d `unresolved_refs` | FLAWED | Partial index on open refs | **CONTEST**. On pulse, open = 462k ambiguous + 1.08M unresolved = 73% of 2.1M rows, so the partial index saves little. Layer C must also see resolved refs (1→2 crossing), which the existing covering `idx_refs_name_binding` (run, name, resolution, resolved_symbol_id) already serves. **No new index is needed.** |
| 5.1.e `heuristic_edges` | WRONG | v2 with columns kept | **CONTEST** the key. Ownership is by **evidence file**, and src-file ≠ evidence-file exists: Rust `impl Trait for Type` in file X makes the implementer (declared in Y) the source, and supertype edges use the header owner. A range delete on `source_file_id` misses or deletes the wrong rows. The PK must lead with `evidence_file_id`. |
| 5.1.i `proven_edges` | WRONG | Two-end freshness | **CONTEST** the keys (P1.2: there are no SCIP FQNs in the store). Negative proof (withdrawn calls, `compiler_other`) is still not carried. With stable ids (P1), proof can stay in `edges`, upgraded in place, which is simpler and keeps the one-row invariant. |
| 4.1 snapshot consistency | WRONG | `data_version` check | **CONTEST** (P4.4). |
| 4.4 audit | FLAWED | `O_APPEND` | **CONTEST** (P7). |
| 5.4 Tier 2 / manifest | FLAWED | Agrees: no drop on the live DB; stub `index.db` | **CONCEDE**. |
| 5.5 daemon | FLAWED / OVER-SCOPED | ADOPT-WITH-CHANGES, AF_UNIX on Windows | **CONCEDE** AF_UNIX on Windows 10+ over named pipes. **CONTEST** leader proxying (P6). |
| E4 Windows ctime | FILE_ID_BOTH_DIR_INFO | Watcher plus per-file ChangeTime | **CONTEST** mildly. Per-file `GetFileInformationByHandleEx(FileBasicInfo)` costs one open per file and defeats the trust rule's purpose. The directory class (`FileIdBothDirectoryInfo`) returns `ChangeTime` for a whole directory per call. Both use `x/sys/windows`. |
| §6 step 2 | WRONG | ADOPT-WITH-CHANGES | **CONTEST** (P1.2, 5.1.i). |
| §6 step 3 | WRONG | Corrected merge | **CONCEDE** the merge, with the P3 corrections. |
| §6 step 4 digest check | FLAWED | Verify the digest before flip | **CONCEDE**. Good. Note the digest covers files, symbols and edges only, so extend it first (their missing point 2). |
| Pulse 10-15 s | UNPROVEN | Target only, 30-60 s otherwise | **CONCEDE**, with their observation that today's uncommitted threshold sends this change to a full rebuild (33,428/50 = 668 < 1,563 changes). |
| 7.1-7.6 gates | WRONG for G1-G4 | ADOPT-WITH-CHANGES with the same corrections | **CONCEDE** their rewordings (end-to-end vs handler time, equivalence pairing, regression-based WAL gate, monotonic on unchanged files). They match my fixes. G5: "fuzz proving absence" should read "corpus plus fuzz finds none". |
| 7.7 plan | OVER-SCOPED | Re-sequenced, Sprint 2 doubled | **CONCEDE** the re-sequencing. **CONTEST** `enrichment.db` in Sprint 3 (see P5). |

## Part 3. The advocate's missing points

1. **Symbol identity.** Agree, with the key fix in P1.
2. **Equivalence oracle.** Agree. Also run `TestIncrementalEquivalence` with `Root` set, which brings in go/types and restore (`reresolve_equivalence_test.go:348` runs without it).
3. **Derived tables.** Agree. Add `symbol_coverage` and `compiler_coverage` staleness under stable ids (P1 table).
4. **Embedding queue.** Agree.
5. **Cross-file consistency.** Agree, but use `mutation_seq` or a generation counter, not `data_version` (P4.4).
6. **Mixed binaries.** Agree.
7. **Daemon trust list.** Agree in principle. "The trust list exists in config" is unverified by me.
8. **Daemon crash.** Agree.
9. **Branch switches via `git diff --name-only old new`.** **CONTEST in part.** Pulse's failing delta was **1,554 untracked files**, which `git diff` between commits never lists. Combine it with `git status --porcelain -uall` (subject to the index's include/exclude rules) or a walk. Use the git path only as a hint, keeping `Diff` authoritative.
10. **Network filesystems.** Agree.
11. **Disk preflight.** Agree.
12. **Feature flags and `doctor --engine` side-by-side.** Strongly agree. This is the cheapest soundness check on real repositories.
13. **Windows CI.** Agree. Add the `FILE_SHARE_DELETE` rotation and generation-GC tests (P7).
14. **Multi-repo.** Agree.
15. **Measurement first.** Agree.
16. **Determinism.** Agree.
17. **Doc drift.** Agree. Add the stale `model.go:224-227` comment (SCIP-string FQNs; "unique within a repository"), which the advocate's own §6 step 2 was built on.

**Missing from both of us until now**
- **A per-language extractor version** instead of the binary producer version. `incremental.go:171-193` re-parses every file after any upgrade; at the target scale that is about 20 minutes per release.
- **Run-wide binders scoped per pass.** `BindClientCalls` and `BindTableAccesses` reread every row on every `Resolve` round.
- **Candidate-window determinism.** Names above `DefaultPerNameLimit` have results that depend on path ordering (P2.4). That is also a latent full-build bug: a file's own definition beyond the 1,000th row cannot be rescued by same-file narrowing.

## Part 4. Final ranked top 10 changes, in implementation order

1. **Measurement and correctness oracle first.**
   - Baseline pulse with `--trace-file`, dbstat (`cli/indexsize.go`) and pprof.
   - Extend the digest to references and side tables.
   - Run equivalence with `Root` set, replayed over git history.
   - Add `doctor --engine` to compare v1 and v2 selection side by side.
   - Every later step is gated on these.
2. **Per-file atomicity and lock hygiene.**
   - The `content_hash=''`-until-references stop-gap now; one transaction per file next.
   - `RestoreDeferred` → `Resolve` → `CommitRun`; resolve after watch bulk.
   - A writer pool with `_txlock=immediate` and `MaxOpenConns(1)`; locks in `migrate`, `doctor --vacuum`, `scip import` and init/setup.
   - `RefreshRunStats` inside its transaction; `journal_size_limit=64 MiB`.
3. **Security and CI-correctness batch.**
   - B1 plus an in-place redaction migration; B2, B3, B4 (relocate the cache), B5, B6 (no global `WriteTimeout`), the B7 Setenv.
   - C1; C2 together with SCIP reattribution under one rule; C3; C5.
4. **Durable progress.**
   - An in-DB `resolve_queue` written in the same transaction as the resets.
   - A bounded `Resolve` allowlist that covers the references `ReplaceFile` made pending.
   - A per-language extractor version; the producer stamped per slice.
   - An honest `status` (`partial`, remaining work, queue depth).
5. **Freshness off the request path.**
   - A single-flight async refresher with backoff (no permanent disable); stop deleting `reindex.pending`; embeddings via a queue.
   - One flock-elected refresher per repo, with readers staying local (P6).
6. **Stable symbol identity.**
   - A diff-based `ReplaceFile` keyed on `(fqn, kind, owner, SymbolSignature.Key())`, falling back to delete plus insert on ambiguous groups.
   - Reset `symbol_coverage`, `compiler_coverage` and `defs_fts` on content change; add UPDATE triggers.
7. **Sound, bounded selection.**
   - The per-scope crossing rule (P2), with post-filter per-language counts and no truncation for names above the cap.
   - Layer B by language family, with the identical `namingHint` normalisation.
   - Run-wide binders once per pass, scoped to changed rows.
   - go/types scoped to dirty packages, reverse importers and interface-intersecting packages.
8. **Write amplification.**
   - The edge index merge (8 to 5 B-trees) after rewriting `filelinks.go:55` and all 25 `INDEXED BY` sites, with plan tests.
   - FTS through a same-database queue and an external-content `files_fts`.
   - No `refs_blob`.
9. **Fair scheduling.**
   - A ticketed hand-off with liveness, aging and maximum holds; enrichment import as P1 chunks.
   - A machine-wide flock-slot governor that works with or without a daemon.
   - Per-process audit files.
10. **Tier 3 generation files**, only after steps 1-9 are measured.
    - Manifest, old-file freeze via schema version, disk preflight, queue replay, digest-checked flip.
    - Then an mmap'd CSR per generation for cross-process sharing.
    - The per-user daemon (AF_UNIX, peer creds, version handshake) only if the targets still fail.
