# Batch 3: Storage Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand each card into full steps at batch start. Task 3.1 needs a one-page design note first (`docs/design/stable-symbol-ids.md`, not exported), reviewed before code. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:**
- A one-file update writes only what changed. Symbols keep their row ids, edges from unchanged files are left alone, and a body-only edit doesn't re-resolve dependents.
- The index shrinks from 107 MB to about 60–70 MB on r02.

**Targets** (on r02, 2,276 files):

| Measure | Now | Target |
|---|---|---|
| One-file update | 3.5 s | under 500 ms in `watch` and `serve` |
| `index.db` | 107 MB | 70 MB or less |
| Search | | no ranking loss on the search golden set |

**Architecture:**

1. **Stable symbol identity.** `symbols` rows are updated in place by `stable_key` (an index on it already exists), so row ids survive. Only symbols that disappeared are deleted.
2. **Signature hashes.** Each symbol stores `sig_hash` (its signature) and `body_hash` (its body) separately. A body-only change keeps incoming edges and re-resolves only outgoing ones.
3. **Row digests per file.** Each file's resolved rows are hashed; a file whose digest is unchanged is not rewritten.
4. **Language resolution groups.** Files that can change each other's resolution without an import are invalidated together.
5. **Storage format.**
   - Search content is held in a zstd-compressed blob table, with external-content FTS5 on a code tokenizer.
   - Repeated edge text becomes integer ids.
   - Unused indexes are dropped.

**Tech stack:** Go, modernc SQLite (FTS5 external content, custom tokenizer through `fts5_tokenizer` if modernc supports registering it; otherwise pre-tokenised text in an `expanded` column, which exists today), `github.com/klauspost/compress/zstd` (check whether it is already in `go.mod`; it is a new dependency only if it isn't).

**Spec:** [gap register](../../plans/2026-12-08-gap-register.md) §14 (K1, K2, K4–K7; K3 and K8 are in batch 4), §15 (GX3, GX4), §9 (R2).

## Global Constraints

These are from the master plan. In addition:
- **Bench before and after every task.** Create `scripts/bench/multirepo.sh` in task 3.0 from `/private/tmp/claude-502/s/577320678246/scratchpad/multi/run.sh`, generalised to take a repo-list file. It records:
  - full-index time and peak RSS;
  - one-file update p50 and p95 over 20 edits;
  - the `index.db` size.
- **Answers must match.** For every query in `internal/mcp` goldens, the answers of an incremental update and a full build must be identical: `TestIncrementalEqualsFullAfterEdits`.

## Review Focus

1. **An index built by v1.0.0 opened by this build.** Task 3.1's migration must keep answering `symbol` and `callers` unchanged: `TestOldIndexStillAnswers`.
2. **A rename of a function** changes its `stable_key`: the old row is deleted and the new one inserted. Its callers must re-bind, not keep pointing at a deleted id: `TestRenameRebindsCallers`.
3. **An overload added beside an existing method** changes the old method's key in some languages (the GitNexus note on arity suffixes): `TestOverloadAddedKeepsOtherOverloadsEdges`.
4. **A body-only edit that changes a Go method's receiver type** is not body-only. `sig_hash` must include the receiver: `TestReceiverChangeIsSignatureChange`.
5. **A crash in the middle of an in-place update.** The update runs inside one write transaction: `TestCrashDuringInPlaceUpdateLeavesOldState` (uses `store/crashpoint.go`).

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 3.0 | — | `scripts/bench/multirepo.sh`, `docs/BENCHMARKING.md` | The bench script described under Global Constraints, run once for a baseline | Run `scripts/bench/multirepo.sh repos.txt`: it prints a table and writes `bench-<date>.json` | Baseline committed under `bench/results/` |
| 3.1 | K1 | `internal/registry/inplace.go`, `internal/registry/registry.go` (symbol writes), `internal/pipeline/compilerrestore.go`, a new migration (`stable_key` NOT NULL plus a unique index on `(index_run_id, stable_key)`; backfill it) | **Upsert by key.** Replace delete-and-insert of a changed file's symbols with an upsert on `(run, stable_key)` that keeps `id`. Delete symbols whose key vanished; the ON DELETE CASCADE removes only their edges. **Edges.** Outgoing edges of the changed file are re-resolved; incoming edges from unchanged files stay. **Compiler restore.** It is then needed only for symbols that were deleted and re-created. Its call is kept and normally finds nothing | `TestEditKeepsSymbolIDs` → after a body edit, every symbol in the file keeps its id; `TestEditKeepsIncomingExactEdges` → exact edges from unchanged callers keep `source=compiler` with no restore run; `TestRenameRebindsCallers`; `TestOverloadAddedKeepsOtherOverloadsEdges`; `TestOldIndexStillAnswers`; `TestCrashDuringInPlaceUpdateLeavesOldState` | Pass; one-file update p50 at least 40% lower on r02 (bench) |
| 3.2 | K7 | `internal/registry/` (symbol columns `sig_hash`, `body_hash`), `internal/parse/` (compute the hashes from the declaration and body byte ranges), `internal/resolve/` (skip re-resolving dependents when only `body_hash` changed) | `sig_hash` covers name, kind, parameters, results, receiver, type parameters, visibility and decorators. `body_hash` covers the body bytes | `TestBodyOnlyEditSkipsDependents` → editing a function body re-resolves 1 file, not its importers; `TestReceiverChangeIsSignatureChange`; `TestIncrementalEqualsFullAfterEdits` (50 random edits on 3 fixture repos, answers byte-identical) | Pass; one-file body edit p50 under 500 ms in `watch` on r02 |
| 3.3 | GX3 | `internal/registry/filerollup.go`, a new migration (`file_row_digest BLOB` on `files`) | After resolution, hash each candidate file's rows (symbols, edges, refs, sorted). If the digest is unchanged, skip writing that file | `TestUnchangedDigestSkipsWrite` → the write counter is 0 for a touch-only edit (mtime changed, bytes the same after formatting) | Pass |
| 3.4 | GX4 | `internal/resolve/infer/language.go` (a new `IncrementalGroup(path string) string` on the language table), `internal/pipeline/` (invalidation) | Java and Kotlin group by package; C# by namespace (from the file's `namespace` declaration); Go by package directory; others by file. Editing a file marks its group and its importers as candidates | `TestJavaPackageSiblingsInvalidatedTogether` → adding class `B` in package `p` re-resolves the other `p` files that referenced `B` without an import | Pass; full-versus-incremental parity holds |
| 3.5 | K5 | A new migration: `edges.evidence_file` becomes `evidence_file_id INTEGER REFERENCES files(id)`; `kind`, `confidence` and `source` become small integers with lookup tables `edge_kinds`, `edge_sources` (confidence stays TEXT if the `CHECK` constraint is simpler that way; decide in the note). Views `edges_v` keep the old column names for `graph` SQL and the docs | Readers switch to the ids; `graph` tool SQL targets `edges_v` | `TestEdgesViewMatchesOldShape` → `SELECT * FROM edges_v` has the old columns; `TestOldIndexStillAnswers` | Pass; `edges` plus its indexes are at least 40% smaller on r02 |
| 3.6 | K6 | `internal/store/migrations/*` (drop indexes); new `internal/store/indexaudit_test.go` | Run every reader query in `internal/registry` and `internal/mcp` under `EXPLAIN QUERY PLAN` on r02 and on fixtures. Keep an index only if some plan uses it, or a write path needs it for uniqueness | `TestEveryIndexIsUsed` → each `CREATE INDEX` in the latest schema appears in at least one recorded plan; the list of query texts lives in `testdata/queryplans.txt` and is regenerated with `-update` | Pass; the index pages on r02 shrink from 31.5 MB (target −10 MB); no query p95 regresses by more than 10% (bench) |
| 3.7 | K2 | A new migration: table `file_blobs(file_id PK, zstd BLOB, raw_len INT, sha256 BLOB)`; `files_fts` rebuilt as `fts5(path, expanded, content='', contentless_delete=1)`; snippets read from `file_blobs` (decompressed) | Search results and the stored-text redaction rewrite (task 1.4) read and write `file_blobs` | `TestSearchSnippetFromBlob`; `TestFTSHasNoContentCopy` → `files_fts_content` is absent, or has 0 rows; `TestReRedactRewritesOldIndexOnce` still passes | Pass; on r02, `files_fts*` plus `file_blobs` total 25 MB or less (now 38.3 MB) |
| 3.8 | K4 | `internal/search/` (the tokenizer, or `expanded` column generation) | Split identifiers on camelCase, snake_case, kebab-case and digit boundaries, keep the whole identifier as well, and drop porter stemming. Optionally add a `trigram` FTS table behind `search.substring: true` | `TestCodeTokenizerSplits` → `getUserID` gives `get user id getuserid`; `TestSearchGoldenNoRegression` → the recall@10 golden set (written from 30 real queries on r02 and graphlume itself, stored in `testdata/search_golden.json`) does not drop | Pass |
| 3.9 | R2 | `internal/resolve/gotypes/` (ImportFacts query plans), `internal/cli/watch.go`, `internal/cli/serve*.go` (keep the loaded package graph across updates) | With 3.1 and 3.2 in place: profile again, then add the missing index found by `EXPLAIN QUERY PLAN` in `ImportFacts`; keep `gotypes` loader state in long-lived processes and reuse it per update; default `gotypes_scope: affected` once `TestAffectedScopeEqualsFull` passes on the fixtures and the 10 repos | `TestAffectedScopeEqualsFull`; `BenchmarkOneFileUpdateGo` (r02-sized synthetic) | Bench: one-file update p50 under 500 ms and p95 under 1 s in `watch` on r02 |
