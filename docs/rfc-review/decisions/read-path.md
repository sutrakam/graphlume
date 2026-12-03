# Decision: read-path adjacency cache (W5 Task 21)

**Status: BUILT, overriding the DO NOT BUILD below.** See "Overruled and built" at the end. The measurements and the rule that follow are kept as they were recorded.

## Question

Does an in-process adjacency cache (an LRU of node id to its edges, keyed by `(run_id, mutation_seq)`) pay for itself?

## Data

Measured 2026-12-03 on `dev` at 6a81ac4, on a throwaway copy of this repository (a `git archive` of HEAD indexed with `graphlume init --index` under a scratch directory: 2,831 files, 28,620 symbols, 118,764 edges). No user index and nothing under `~/.graphlume` was read or written.

Method: one warm-up run, then 20 timed runs of the CLI command per row. Each time is a whole process, so it includes about 100 ms of start-up and index open and over-states the handler. p99 is the maximum of 20. Edge-read share comes from `--pprof cpu` on one run, read with `go tool pprof -top -cum -focus 'Registry..Edges(From|Into)'`.

| Tool (argument) | p50 ms | p99 ms | Time in `EdgesFrom` / `EdgesInto` |
|---|---|---|---|
| callers (`ConfidenceHigh`, 979 in-edges) | 180 | 233 | 0% |
| callers (`Symbol`) | 197 | 291 | 0% |
| callees (`ConfidenceHigh`) | 192 | 329 | 0% |
| callees (`Symbol`) | 187 | 199 | 0% |
| tests (`ConfidenceHigh`) | 103 | 139 | 0% |
| tests (`Symbol`) | 95 | 103 | 0% |
| impact (`--base HEAD~1`) | 808 | 1122 | 0% |
| context (a task naming `Symbol`) | 777 | 804 | 0% |
| status (no graph walk; start-up floor) | 577 | 1035 | n/a |

Why the share is zero: `EdgesFrom` and `EdgesInto` have a single non-test caller, the taint walk (`internal/taint/load.go` via `internal/mcp/taint.go`). The five walk tools do not read edges through them. The in-memory graph walks are fast on a 100k-symbol, 500k-edge synthetic graph (`go test ./internal/graph -bench`): impact depth 3 is 66 ms p50, a single-root depth-3 walk is 0.4 ms, and a both-direction depth-3 walk over 99,821 nodes is 1.2 s.

W0's `doctor --baseline` does not report per-tool latency, so the timings above are measured directly. W0 names three corpora; this record measures one.

## Rule

BUILD Task 21 only if some walk tool has p99 > 250 ms on some corpus and at least 50% of that tool's time is in edge reads. Otherwise DO NOT BUILD. The mmap CSR is out of scope either way.

## Decision

**DO NOT BUILD.** callees, callers, impact and context exceed 250 ms p99 as whole processes, but none spends any measurable time in edge reads, so a cache over `EdgesFrom` and `EdgesInto` could not move them. Task 21 is not executed.

## Revisit when

A corpus 3x larger, a new walk tool, or a walk tool that begins reading edges through `EdgesFrom` or `EdgesInto` (the taint walk is the only one today, and it is not on the rule's tool list).

## Overruled and built (2026-12-03)

The owner overruled the decision: build the cache, clean, with no config key or environment switch,
since fewer switches is a primary goal of the product. The rule above was right that the five walk
tools gain nothing, and that stays true: the cache serves `Registry.EdgesFrom` and `EdgesInto`, whose
only reader is the taint walk, so callers, callees, impact, tests and context are unchanged. It was
built because a long-lived MCP server re-asks the same neighbourhoods, and because a cache with no
switch costs an unread index nothing.

What it is (`internal/registry/adjacency.go`):

- per process, one (run id, mutation sequence) at a time; an entry is the edges of one definition, one direction, one set of kinds, and an id with no edges is an entry too;
- every read probes the run's `mutation_seq` first and drops everything when it moved, or when the run id differs (a run swap), the same binding a cursor carries (`internal/mcp/cursor.go`);
- a read whose sequence is older than the cache's bypasses it instead of rewinding it, and a load that ends after the cache moved on is returned and not stored;
- capped at 64 MiB of estimated heap, least recently used out first, an answer larger than the cap never kept; filled only by reads, never prebuilt;
- returns the rows and order the SQL gave, in fresh slices.

Known limit, the same as the cursor's and the CSR graph's: the sequence moves when a write transaction
that owns it commits (`ReplaceFile`, `DeleteFile`) or when a pass calls `MarkMutated` as it ends. A
reader holding a warm entry while a pass is still writing answers from the run as the entry was loaded
until the pass finishes. `graphlume upgrade` now marks the run after pruning impossible edges, which
was the one in-place edge write found that nothing marked.

Effect (VERIFICATION-runs.md, "W5 T21"): a 40-walk taint session went from 240 to 90 ms on this repository and 62 to 21 ms on go-sdk; a first read is not faster.

