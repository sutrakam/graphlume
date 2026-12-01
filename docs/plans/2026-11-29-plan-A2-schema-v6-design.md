# A part 2. Policy rules under 100 ms: schema v6 summaries — design

Date: 2026-11-29. Status: approved by the owner on 2026-11-29 ("Approve").
Parent: `2026-11-29-perf-coverage-release-design.md` §A. Part 1 (integer
read, names on demand) brought each rule from ~1.30 s to ~0.99 s on the
on-disk 100k-symbol synthetic index; the 100 ms gate
(`BenchmarkPolicyRules100kSymbolsOnDisk`, each rule and "all", median of 5)
is not met. This part meets it.

## What the rules actually need

| Rule | Reads today | Needs |
|---|---|---|
| `acyclic_packages` | every dependency edge | per package pair: the strongest rank, over all edges and over edges whose source file is not `_test.go`; evidence only for hops of reported cycles |
| `no_new_cycles` (package level) | every dependency edge | package-pair adjacency at ≥ medium; which pairs have an edge written in a changed file; evidence only for reported hops |
| `no_new_cycles` (file level) | every dependency edge | file-pair adjacency at ≥ medium (`file_edges`); as above |
| `max_out_degree` | every dependency edge | per source symbol, distinct targets at ≥ each floor; only symbols over the limit |
| `forbid_edge` | every dependency edge | file pairs matching the globs (`file_edges`), then the edges of those pairs only |

Facts that shape the design (from the code, 2026-11-29):
- `file_edges (index_run_id, src_file_id, dst_file_id, kind, confidence, n)`
  already exists (`0001_schema.sql:822`), cross-file only, maintained by
  `internal/registry/filerollup.go`: full rebuild in `CommitRun` and
  `RefreshFileRollup` (end of resolve, scip import/pull, enrich), partial
  `UpdateFileRollup` in incremental runs. `file_rollup_dirty` is filled by
  triggers on every committed-run edge write; a `file_id = 0` sentinel marks
  a whole-run writer in progress. No reader checks it today.
- On the synthetic index file pairs are ≈190k for ≈404k dependency edges
  (only 2× fewer) and package pairs ≈9.9k; so a file-pair table with
  evidence would not meet 100 ms, and package pairs are the unit to store.
- `max_out_degree` counts same-file edges; `file_edges` does not. Distinct
  targets are not additive across ranks, so counts are cumulative per floor.
- Default floor is medium; `policy.DependencyKinds` = CALLS, EXTENDS,
  IMPLEMENTS, IMPORTS, INSTANTIATES, REFERENCES.

## Design

Migration `0006_dep_summaries.sql`:
- `dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)`,
  primary key `(index_run_id, src_dir, dst_dir)`, `WITHOUT ROWID`. Dependency
  kinds only, `src_dir <> dst_dir`, directory = `path.Dir` of the file path
  (as the rules compute it). `rank_all` = strongest edge rank;
  `rank_nontest` = strongest rank among edges whose source file does not end
  `_test.go` (0 when none).
- `dep_symbol_fanout (index_run_id, src_id, n_low, n_medium, n_high,
  n_exact)`, primary key `(index_run_id, src_id)`: distinct targets reached
  by a dependency edge of at least that rank (same-file edges included).
  Index on `(index_run_id, n_medium)`; other floors scan the narrow table.
- The migration inserts the `file_id = 0` sentinel into `file_rollup_dirty`
  for every committed run, so an upgraded index uses the old read until its
  first refresh rebuilds everything.

Maintenance: in `filerollup.go`, in the same transactions as `file_edges`:
the full rebuild rebuilds both tables for the run; the partial update
recomputes `dep_symbol_fanout` for symbols in dirty files and
`dep_dir_edges` for source directories of dirty files (dirty marks come from
both ends of every changed edge). No new triggers; no new hook in any edge
writer — every writer already ends in a rollup refresh or leaves the run
dirty.

Read path (`internal/policy/check`):
- A new optional registry interface, checked before `dependencyEdgeSource`.
  All summary reads for one evaluation run in one read transaction.
- Use the summaries only when the run has no `file_rollup_dirty` row;
  otherwise load the graph as today (correct, ~1 s). The decision is made
  once per evaluation and is visible in debug logs only.
- Evidence (`path:line`, names) is read on demand for what a rule reports,
  with the same choice rules as today (strongest then first written for
  `acyclic_packages`; changed-file first then first written for
  `no_new_cycles`; `edgeBefore` order and the 200 cap for `forbid_edge`).
- `no_new_cycles` finds "touched" pairs from edges whose evidence file is a
  changed file (`idx_edges_evidence`) plus edges with no evidence whose
  source file is changed.

Invariants:
- Every rule's violations and notes are byte-identical to the live read.
- Agent-facing output (MCP text/JSON) does not change.
- `doctor --verify-index` checks both new tables against a live recompute.

## Tests and gate

- Parity: `Evaluate` through the summaries equals `Evaluate` through the live
  read on the synthetic index, fixture repositories and randomized graphs
  (cycles, test files, all floors, globs, changed files), and again after
  incremental edits (replace/delete file) compared with a full rebuild.
- Staleness: with a dirty row or the sentinel present, the live read is used
  (test with a recording registry).
- Migration: v5 → v6 rehearsal (`schema_upgrade_test.go` pattern); upgraded
  index falls back until refreshed; `invariants_schema_test.go` updated.
- Gate: `BenchmarkPolicyRules100kSymbolsOnDisk`, each rule and "all" < 100 ms
  (median of 5). Write cost recorded: full rebuild on the synthetic index and
  a one-file incremental update (budget: the incremental update adds
  ≤ 50 ms to a one-file refresh on the synthetic index; measured, recorded).

## Rejected

- File-pair table with evidence: ≈190k rows on the synthetic index, misses
  the gate.
- Caching the graph in the MCP server: does not help CLI/CI one-shot runs,
  and `mutation_seq` is not bumped by every writer.

## Noted, not in scope

- The MCP `policy` tool renders JSON and text concurrently, loading the graph
  twice (`internal/mcp/reports.go:120-133`); cheap once summaries exist.
- `migrate`'s prune leaves dirty rows until the next incremental pass; the
  rules then use the live read (correct, slower).

## Refinements from the implementation plan (accepted 2026-11-29)

The plan (`2026-11-29-plan-A2-schema-v6.md`, "Open design points") adds a
third table `dep_file_dirs` (a deleted file's directory, and Go's exact
`path.Dir`), a cascade from `dep_symbol_fanout` to `symbols`, "fresh" =
published and no dirty row, runs the architecture/contracts callbacks before
the graph rules' read transaction (an in-memory index has one connection),
makes the synthetic fixture end with a rollup refresh so the gate does not
measure the fallback, measures the incremental write cost with a scoped probe
file, and does the doctor check in Go. Known gate risk: `forbid_edge` and
"all" on the benchmark's broad globs (≈44k out-edges per rule).
