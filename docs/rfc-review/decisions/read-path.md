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

W0's `doctor --baseline` does not report per-tool latency, so the timings above are measured directly. W0 names three corpora; the table above is one of them. The two below were measured later (2026-12-04, `dev` @ fee08af plus the incremental fixes of that day) with the same method, so the record now covers three corpora.

### Two more corpora (2026-12-04)

Throwaway copies (a `git archive` of HEAD, a fresh `git init` with two commits so `--base HEAD~1` has a base, indexed with `graphlume init --index`); `HOME` pointed at a scratch directory, so no user index and nothing under `~/.graphlume` was touched. `portofolio` is an Astro/TypeScript site (719 files, 4,868 symbols, 9,170 edges); `aegisdb` is a Rust workspace (335 files, 5,975 symbols, 7,942 edges). Both are 3x to 6x smaller than the first corpus. Each row: the highest in-degree function of the repository for `callers` and `tests`, a highest out-degree function for `callees`.

Edge-read share is from `--pprof cpu` on one run per row, read with the same `-focus 'Registry..Edges(From|Into)'`; it is exact and does not depend on load. The times are not comparable with the first table: the machine was running two history replays and other agents' test suites (load average 15 to 20 on 14 cores), which roughly doubles the process-start floor (`status`: 1,064 to 1,366 ms here against 577 ms there). They are recorded to show the shape, not as latency figures.

| Corpus | Tool (argument) | p50 ms | max of 20 ms | Time in `EdgesFrom` / `EdgesInto` |
|---|---|---|---|---|
| portofolio | callers (`invalid`, 357 in-edges) | 338 | 830 | 0% |
| portofolio | callees (`searchAll`) | 261 | 637 | 0% |
| portofolio | tests (`invalid`) | 175 | 445 | 0% |
| portofolio | impact (`--base HEAD~1`) | 651 | 1534 | 0% |
| portofolio | context | 397 | 632 | 0% |
| aegisdb | callers (`h`, 530 in-edges) | 334 | 882 | 0% |
| aegisdb | callees (`dispatch`) | 304 | 744 | 0% |
| aegisdb | tests (`record_event`) | 451 | 779 | 0% |
| aegisdb | impact (`--base HEAD~1`) | 763 | 1351 | 0% |
| aegisdb | context | 609 | 1279 | 0% |
| tcp-server (Java, 643 symbols) | callers, callees, tests, impact, context | 215 to 537 | 416 to 2184 | 0% |

None of the 15 profiled runs (five tools on each of three further corpora, tcp-server included) spent any sampled time in `EdgesFrom` or `EdgesInto`. The first corpus's finding holds on all of them: the five walk tools do not read edges through the two methods the cache would sit over.

## Rule

BUILD Task 21 only if some walk tool has p99 > 250 ms on some corpus and at least 50% of that tool's time is in edge reads. Otherwise DO NOT BUILD. The mmap CSR is out of scope either way.

## Decision

**DO NOT BUILD.** callees, callers, impact and context exceed 250 ms p99 as whole processes, but none spends any measurable time in edge reads, so a cache over `EdgesFrom` and `EdgesInto` could not move them. Task 21 is not executed.

## Re-measured

The decision is unchanged on the two other corpora and on a third small one: the rule's second condition (at least 50% of a tool's time in edge reads) fails everywhere, at 0%. The condition that could flip the decision is still only the one under "Revisit when".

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

