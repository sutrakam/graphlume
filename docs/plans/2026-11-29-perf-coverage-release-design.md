# Performance, coverage and release fixes: design

Date: 2026-11-29. Status: design for review. Scope: six independent sub-projects
(A–F), each with its own implementation plan, built in the order below. Rules
that hold throughout: clean fixes only (no `t.Skip`, retries, longer timeouts,
`//nolint`, weakened assertions or relaxed budgets; a budget not met is
recorded as a measured limitation); output for agents (MCP text and JSON) does
not change unless a section says so; commits as Satyendra Singh, no push.

Order: **B → A → D → C → E → F**. B and A are profiled and release-blocking;
D removes noise from every later test run; C needs measurement before fixes;
E is coverage; F is last because its CHANGELOG and gate run cover A–E.

---

## B. Taint walk: memory on wide diffs

**Evidence.** `BenchmarkTaintDiffScoped` (100k-symbol synthetic index, arm64):
diff-scoped 14.6 ms; a diff reaching most entries 5.1 s and 9.2 GB allocated
per run; whole index 4.7 s, 9.1 GB. 21 of 24 GB allocated in the profile come
from `internal/taint/taint.go:486`: every queued node copies the whole path
before it (`append(append([]FlowStep(nil), cur.path...), …)`), so memory is
nodes × path length.

**Design.** Only `walk` changes; `FlowStep`, `Finding`, `Report`, `load` and
all MCP/CLI output are unchanged.

- Per source, a step arena `steps []pathStep{step FlowStep; parent int32}`,
  reset between sources.
- A queue item becomes `{id int64; at int32; depth int; conf model.Confidence}`.
  `len(cur.path)` becomes `depth`; `cur.path[len-1]` becomes `steps[at].step`.
- `pathTo(at int32) []FlowStep` follows parents and reverses; it is called only
  where a finding is added or a depth-cap blind spot names its last step.
- The walk visits nodes in the same order with the same `visited` set, so every
  report is identical.

**Tests.**
- Equivalence: the current copying walk moves to a `_test.go` file as the
  reference; on generated graphs (cycles, sanitizers, sinks by symbol and by
  call text, dynamic calls, depth caps, budget exhaustion) the new walk's
  `Report` must equal the reference's exactly.
- Memory shape: on a long chain, bytes allocated per visited node stay under a
  fixed bound (fails if allocation grows with path length).
- `BenchmarkTaintDiffScoped` keeps its three cases; before/after recorded.

**Done when.** Equivalence passes; wide-diff case allocates < 1 GB/op (from
9.2 GB); diff-scoped p95 ≤ 400 ms holds. The wide-diff time that remains is
measured and recorded as a known limitation (CHANGELOG, taint docs) with its
number.

---

## A. Policy rules: under 100 ms

**Evidence.** `BenchmarkPolicyRules100kSymbols` (in-memory synthetic, about
500k edges): every rule costs 1.29–1.39 s and allocates about 540 MB, so the
cost is loading the graph, not the rules. Profile: `DependencyEdges` (a join of
edges with both symbols and both files, returning names and paths per edge)
allocates 1.43 GB; 63% of CPU is SQLite's allocator mapping memory for the
in-memory database. On a real on-disk index (this repository, 100k edges,
12.5 MB of text) the same join takes 0.15 s including process start.

**Decision (owner: "choose the best").** The 100 ms gate is measured on the
synthetic 100k-symbol index **stored on disk**, as every real index is, and on
the real corpus once it is re-indexed. The in-memory benchmark stays and its
number is still reported; it is not the gate, because users never run on an
in-memory database.

**Design.**
- `registry.DependencyEdgeIDs(ctx, run, kinds)`: one query returning
  `src_id, dst_id, kind, confidence, src file_id, dst file_id, src is top
  level, evidence_line` (integers and two short enums) and the edge's own
  `evidence_file` (the only text column, interned on read); joined to
  `symbols` for `file_id` and not to `files`.
- `registry.FilePaths(ctx, run)`: `file_id → path`, read once; `depGraph`
  interns paths and directories from it.
- Names and start lines are read lazily, in one batched
  `SELECT id, name, start_line FROM symbols WHERE id IN (…)`, only for the
  edges a rule reports (violations, cycle members). `depEdge` keeps symbol IDs
  and resolves `srcName`/`dstName` through that lookup when a violation is
  built.
- `loadDepGraphJoined` is replaced by this path; the fallback `loadDepGraph`
  (registries without the joined read) is unchanged.
- Rules, their ordering (`edgeBefore`) and every violation's text are
  unchanged.

**Tests.**
- Parity: on the synthetic index and on fixture repositories, every rule's
  violations from the new load equal the old load's exactly
  (`TestPolicyRulesLoadParity`).
- `BenchmarkPolicyRules100kSymbols` gains an on-disk variant (the fixture
  written to a temp file); both report ns/op and B/op.
- A test that the lazy name read happens once per check, not per edge.

**Done when.** On-disk synthetic: each rule < 100 ms (median of 5) and the
"all" case < 100 ms; real corpus measured and recorded. If on-disk cannot reach
100 ms after this change, the next step (a pre-aggregated file/package edge
table written at resolve time, schema v6) is designed then — not built now.

---

## D. Tests that time out under heavy load

**Evidence.** With about 100 test packages running at once (arm64 full run),
three failed and all pass alone and in normal package runs:
`TestHooksInstalledFromLinkedWorktreeRun` (22 s; the hook recorded no target),
`TestCPPStandInIsPlannedRunCachedAndImported` (tool version read as ""),
`TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported` (tool reported not
installed). The last two share a cause shape: a stand-in tool's version probe
did not answer within the probe deadline (`probeTimeout`, 10 s).

**Design.** Find each wait that depends on wall-clock time and make the test
independent of machine load, without raising any deadline:
- Reproduce with a stress harness (`go test -count=20 -p 16` on the three tests
  beside a CPU-saturating load) and record which wait expires.
- Version probes: a probe that times out must report "timed out", not "not
  installed" or "" (today it reads as absent — a product bug as well as a test
  bug). Tests inject a probe runner whose answer does not depend on scheduling.
- The hooks test: replace the fixed wait for the background hook with a wait
  on the hook stand-in's completion marker (an atomic rename). Decided
  (owner, 2026-11-29): the wait has no deadline of its own; a hang is caught
  by the package's `go test -timeout`.

**Done when.** The stress harness runs each test 20 times under load with no
failure; no timeout value is raised; the probe states "timed out" when it does.

---

## C. Indexing and resolve speed on large repositories

**Evidence.** Real corpus (24k files indexed, 388k symbols, 1.79M references):
parse 4m05s, index 4m27s, resolve 2m42s; scip-python 4–7 min per project.
Corpus: cal.com (9k files) 207 s and 1.9 GB peak; opentelemetry-go 147 s, 1 GB — measured by the compatibility harness (`init --index --indexers`, `GOMAXPROCS=2`, `nice -n 19`), so not comparable with an unthrottled run; plan C measures both.
No profile exists for either phase on a large repository.

**Design.** Measure first, then fix what the measurement shows.
1. Profile `index --full` and `resolve --foreground` on cal.com and
   opentelemetry-go (public, pinned in `scripts/compat/corpus.tsv`) and on the
   real corpus when re-indexed, with the built-in `--trace-file` and `--pprof`,
   native arm64, GOMAXPROCS unset.
2. Write the top costs per phase (CPU, allocation, SQLite time, idle/waiting)
   into this design as an addendum, with a fix per cost and a budget per fix.
3. Out of scope: external indexers' own run time (scip-python, scip-typescript);
   GraphLume can only run them in parallel and cache them, which it already
   does. Their time is reported, not budgeted.

**Done when.** The addendum exists and is approved; then each fix has its own
plan with a measured before/after.

---

## C addendum: measured costs

Status: approved by the owner on 2026-11-29 (C1–C6 as listed; the private corpus not measured, owner decision). Raw data: `$HOME/graphlume-perf-c/out/` (not committed).
Measured with `scripts/bench/profile-phases.sh` (3 clean runs, medians; profiles from one
separate run) and `scripts/bench/top-costs.sh`.

**Conditions.** Apple M4 Pro, 14 CPUs, 24 GiB; macOS 26.5.1; graphlume
07c79063b381da119fda152e84686d9f07401c9e (branch fixes/v1.1.0; the scripts were committed on top of it as
019233e, no Go change) built `CGO_ENABLED=0 GOARCH=arm64` with go1.24.2; GOMAXPROCS unset; graphlume's default memory
limit and parse workers (7 on this machine); cold (`.graphlume` deleted before each run); throwaway HOME and
config; opentelemetry-go with its module dependencies downloaded (29 modules, 29
failed: every go.mod asks for go 1.26.0 and the local toolchain is go1.24.2 with
`GOTOOLCHAIN=local`, so the module cache stayed empty and the type check ran with 118 of
422 packages on stubbed imports — the run is what a user without the dependencies sees);
cal.com without `node_modules`; scip-typescript v0.3.14 (and scip-python 0.6.6, node v22.16.0) on PATH
from the owner's nvm install, so cal.com's resolve runs scip-typescript. Machine load
before each timed run (1-minute average): go-multimodule 1.85; ts-large 2.60 and
compatibility runs 2.75 — the machine idled at 2.3–2.8 for over an hour (WindowServer and the
Docker VM, not builds) without dropping under 2, so those runs went ahead at that load.

### Wall time and memory

| Repository (pin, files) | Step | Median wall | Range | CPUs busy | Peak RSS | Evidence in this design |
|---|---|---|---|---|---|---|
| go-multimodule (v1.47.0, 1,629 files) | index --full | 17.73 s | 17.62–17.76 s | 3.5 of 14 | 966 MB | 147 s, 1 GB for init --index --indexers |
| go-multimodule | resolve --foreground | 32.56 s | 32.50–32.76 s | 1.3 | 1,152 MB | — |
| ts-large (@calcom/atoms@1.12.1, 9,001 files) | index --full | 26.43 s | 26.30–26.82 s | 3.0 | 1,006 MB | 207 s, 1.9 GB for init --index --indexers |
| ts-large | resolve --foreground | 124.95 s | 124.49–125.57 s | 3.5 (with scip-typescript) | 2,160 MB | — |
| real corpus (not measured: owner to provide) | index --full | not measured | — | — | — | 4m27s (parse 4m05s) |
| real corpus | resolve --foreground | not measured | — | — | — | 2m42s |

`init` took 0.57 s / 112 MB (go-multimodule) and 0.60 s / 116 MB (ts-large). Peak RSS is
`/usr/bin/time -l`'s maximum resident set size, which counts the mapped database pages
and, for ts-large resolve, is the largest process in the tree (scip-typescript's node);
graphlume's own peak memory footprint was 600–640 MB (go resolve), 740–800 MB (go index),
790–850 MB (ts index) and 800–850 MB (ts resolve).

Under compatibility conditions (`GOMAXPROCS=2 nice -n 19 graphlume init --index --indexers`):
go-multimodule 60.09 s, 1,349 MB; ts-large 165.58 s, 2,166 MB. Against the evidence
(147 s / 1 GB and 207 s / 1.9 GB) that is 59% and 20.0% faster, 32% and 11% more memory: the
evidence does not reproduce on this build (go-multimodule ran without its module
dependencies here, and ts-large's run now includes scip-typescript, which the evidence's
did not). This addendum budgets against the numbers measured here.

### Where the time goes

One block per repository and step, copied from `report/`. "Top functions" are the five
largest by cumulative CPU after the cobra/cli/main wrappers; shares are of the profiled
run's CPU samples. Waits come from the block and mutex profiles (index samples one event per µs
blocked, resolve one per ms, so compare within a step only).

#### go-multimodule — index --full
- Phases (median): command 17.7 s; parse files 15.3 s; outside any main-lane phase 2.4 s
  (CPU there: `RestoreDeferred` 1.00 s, `CommitRun` 0.77 s, git `Repo.Info` 0.14 s).
- CPU by area (of 58.32 s samples in 18.90 s): scheduler-idle 30.8%, sqlite 10.7%, parsing
  9.9%, regexp 9.4%, syscalls 7.0%, gc-background 5.6%, allocation 1.4%, go-types 0%, scip-import 0%.
- Top functions: `pipeline.(*Runner).Run.func3` (parse workers) 21.0 s 36.0%; runtime
  scheduler spin (`runtime.schedule` 18.8 s, `runtime.usleep` 17.1 s flat 29.4%, `runtime.gcstopm`
  14.2 s 24.3%); `pipeline.(*Runner).processFile` 15.1 s 25.8%; `parse.(*genericParser).Parse`
  8.6 s 14.7%; `pipeline.(*RegistrySink).WriteFile` 5.9 s 10.2%.
- Top allocation sites (of 24.51 GB): gotreesitter `newNodeArena` 3.82 GB 15.6%,
  `(*nodeArena).allocRawShapeChildren` 3.05 GB 12.5%, `allocRawShape` 2.90 GB 11.8%,
  `(*gssScratch).allocNodeSlow` 2.38 GB 9.7%, `ensureExactNodeCapacity` 1.62 GB 6.6%.
- GC: 196 collections, 1% of CPU by gctrace; heap goals 130–270 MB.
- Waits: parse workers blocked on the `RegistrySink.WriteFile` mutex 39.4 s in total (7
  workers: 5.6 s each, 29.7% of the profiled run's 18.99 s); the remaining block time is
  database/sql's idle helper goroutines (`connectionOpener`, `Tx.awaitDone`).

#### go-multimodule — resolve --foreground
- Phases (median): command 32.5 s; go/types 20.9 s; bind references 9.4 s; count edges
  1.4 s; planning compiler indexers 0.5 s (scip-python skipped: no Python files); outside 0.3 s.
- CPU by area (of 37.81 s samples in 33.70 s): sqlite 55.5%, scip-import 38.1%, syscalls
  35.4%, scheduler-idle 15.1%, gc-background 6.8%, go-types 4.1%, allocation 2.3%, parsing 0%, regexp 0%.
- Top functions: `pipeline.CheckGoTypes` 15.9 s 42.0%; `scipimport.(*Importer).ImportFacts`
  14.9 s 39.4%; `registry.(*Registry).UpgradeEdges` 10.6 s 28.1% (of which SQLite's statement
  journal `_subjournalPage` 9.1 s 24.2%, its memory coming from `modernc.org/memory.mmap`
  9.5 s and `munmap` 2.3 s); `pipeline.Resolve` 7.2 s 19.1% (`EachFilePageWithRefs` 4.8 s,
  `MarkResolutions` 2.9 s); `registry.(*Registry).MarkCompilerResolutions` 3.3 s 8.8%.
- Top allocation sites (of 13.81 GB): `infer.(*Resolver).ResolveFile.func5` 5.64 GB 40.8%
  (the candidate filter, resolver.go:679 `kept = append(kept, c)`), `infer.(*Resolver).memberByName`
  4.90 GB 35.5% (shaped.go:2000 `members = append(members, s)`), `infer.(*Layout).HasDirUnderModule`
  0.22 GB 1.6%, `database/sql.driverArgsConnLocked` 0.16 GB 1.2%, `gotypes.(*extractor).use` 0.15 GB 1.1%.
- GC: 248 collections, 0% of CPU by gctrace.
- Waits: none on the main lane; block time is database/sql's idle helpers; mutex 0.1 s.

#### ts-large — index --full
- Phases (median): command 26.4 s; parse files 21.1 s; outside any main-lane phase 5.3 s
  (CPU there: `CommitRun` 1.47 s, `RestoreDeferred` 1.41 s, git `Repo.Info` 1.02 s).
- CPU by area (of 71.87 s samples in 28.59 s): scheduler-idle 24.7%, sqlite 17.0%, syscalls
  13.6%, regexp 10.9%, gc-background 10.3%, parsing 6.7%, allocation 1.5%, go-types 0%, scip-import 0%.
- Top functions: `pipeline.(*Runner).Run.func3` 27.8 s 38.6%; runtime scheduler spin
  (`runtime.schedule` 18.7 s, `runtime.usleep` 13.5 s flat 18.8%); `pipeline.(*Runner).processFile`
  16.7 s 23.2%; `Xsqlite3_step` 12.7 s 17.6%; `pipeline.(*RegistrySink).WriteFile` 11.1 s 15.5%.
- Top allocation sites (of 75.84 GB): gotreesitter `newNodeArena` 19.67 GB 25.9%,
  `allocRawShapeChildren` 13.69 GB 18.1%, `allocRawShape` 13.64 GB 18.0%, `(*gssScratch).allocNodeSlow`
  6.34 GB 8.4%, `(*glrMergeScratch).ensureMergeHotCaches` 3.61 GB 4.8%.
- GC: 790 collections, 2% of CPU by gctrace; heap goals 130–270 MB.
- Waits: parse workers blocked on the `RegistrySink.WriteFile` mutex 74.4 s in total
  (10.6 s per worker, 37.0% of the profiled run's 28.69 s).

#### ts-large — resolve --foreground
- Phases (median): command 124.9 s; planning compiler indexers 59.4 s (the main lane waits
  while 144 scip-typescript runs go four at a time, 10.1 s → 69.5 s); then 144 imports one
  after another, 51.8 s in total (median of 51.8, 51.9, 53.6), starting only after the last indexer
  exits (the repository root's own indexer is done at 49 s); bind references 9.0 s; applying
  what the compilers proved 2.4 s; count edges 0.8 s; outside 1.1 s.
- CPU by area (of 73.53 s samples in 126.79 s): sqlite 66.0%, scip-import 57.8%, syscalls
  26.7%, gc-background 7.8%, scheduler-idle 4.6%, allocation 2.1%, regexp 1.1%, parsing 0%, go-types 0%.
- Top functions: `pipeline.RunCompilerIndexers` 48.4 s 65.8%; `scipimport.(*Importer).Import`
  45.2 s 61.4%; `registry.(*Registry).MarkCompilerResolutions` 36.4 s 49.5% (called at the end of
  each of the 144 imports, each time over all compiler edges of the run; SQLite's sorter
  `_sqlite3VdbeSorterWrite` 16.6 s 22.6%, its memory from `_sqlite3MemMalloc` 23.1 s);
  `pipeline.Resolve` 8.1 s 11.0%; `scip.(*Ingester).IngestFile` 7.0 s 9.5%.
- Top allocation sites (of 12.75 GB): `scip.(*ingestRun).convert` 2.54 GB 19.9% (appends to
  `facts.Symbols`, `facts.Sites`, `facts.Relations`: 2.33 GB), `MarkCompilerResolutions` 2.50 GB
  19.6%, `reflect.unsafe_New` 1.00 GB 7.9%, `scipimport.(*Importer).run` 0.94 GB 7.4%, scip
  `(*descriptorsWriter).internalPrepareSlot` 0.79 GB 6.2%.
- GC: 120 collections, 0% of CPU by gctrace.
- Waits: block time is the indexer lanes waiting on their processes and database/sql's idle
  helpers; mutex 0.08 s. The main lane's wait is the 59.4 s planning phase above.

### External indexers (reported, not budgeted)

| Repository | Indexer | Run time (median of clean runs) | Import time (GraphLume's; median) |
|---|---|---|---|
| ts-large | scip-typescript (repository root) | 36,969 ms | 8,374 ms |
| ts-large | scip-typescript (all 144 projects, summed) | 216,417 ms of indexer time, run on 4 lanes between 12 s and 69–70 s into the command | 51,796 ms, all after the last indexer exits |
| go-multimodule | scip-python | skipped: no Python source files under the repository root | — |

### Costs, fixes and budgets

Share for a function is its cumulative CPU seconds in the profile divided by the profiled run's
wall (it runs on the main lane); for a lock wait, the blocked seconds per parse worker divided by
the profiled run's wall; for an allocation site, the step's allocation-plus-GC share of CPU
(`allocation` + `gc-background` areas) times the share of bytes the fix removes, with the
alloc_space the fix should reach given beside the wall budget. Budgets are against the median
wall measured here; C1 and C2 both shorten ts-large's imports, so each is measured alone against its own budget.

| # | Cost (step, where, evidence file) | Share | Proposed fix (one sentence: function and change) | Now | Budget | Measured by |
|---|---|---|---|---|---|---|
| C1 | ts-large resolve: `registry.(*Registry).MarkCompilerResolutions` runs at the end of each of 144 imports, each time over the whole run's compiler edges (`ts-large/report/resolve-cpu-cum.txt`); go-multimodule's single call is 3.32 s, 9.9% | 36.43 s of 126.79 s = 28.7% of wall (and 19.6% of bytes) | `scipimport.(*Importer).run`: stop calling `MarkCompilerResolutions` at the end of every import, and have `pipeline.RunCompilerIndexers` call it once after the last import | 124.95 s | 100 s | `profile-phases.sh ts-large 3`, median |
| C2 | ts-large resolve: the 144 imports run one after another only after the last indexer exits (`ts-large/clean-*/resolve.trace.json`, `report/indexers.tsv`) | 51.8 s of 124.95 s = 41.5% of wall | `pipeline.RunCompilerIndexers`: import each project's index on the main lane as soon as its indexer exits, while the other indexers are still running, instead of after the last one | 124.95 s | 90 s | `profile-phases.sh ts-large 3`, median |
| C3 | go-multimodule resolve: `registry.(*Registry).UpgradeEdges` writes each edge with its own INSERT OR IGNORE and UPDATE, and SQLite opens a statement journal per statement whose in-memory pages are mmapped and unmapped each time (`go-multimodule/report/resolve-cpu-cum.txt`); ts-large: 3.77 s, 3.0% | 10.61 s of 33.70 s = 31.5% of wall | `registry.(*Registry).UpgradeEdges`: load each batch into a temp table and apply it with one INSERT … SELECT and one UPDATE … FROM per batch (counting inserted and upgraded rows from the temp table), so SQLite journals once per batch instead of once per edge | 32.56 s | 25 s | `profile-phases.sh go-multimodule 3`, median |
| C4 | index (both): the 7 parse workers wait on `pipeline.(*RegistrySink).WriteFile`'s mutex while another file's rows are written (`report/index-block.txt`, `index-mutex.txt`) | go-multimodule 5.63 s per worker of 18.99 s = 29.7%; ts-large 10.62 s of 28.69 s = 37.0% | `pipeline.(*RegistrySink).WriteFile`: put each file's facts on a buffered channel drained by one writer goroutine, so parse workers go on parsing instead of holding or waiting for the sink mutex | go-multimodule 17.73 s; ts-large 26.43 s | go-multimodule 14 s; ts-large 20 s | `profile-phases.sh go-multimodule 3` and `ts-large 3`, median of index |
| C5 | go-multimodule resolve: `infer.(*Resolver).ResolveFile`'s candidate filter (resolver.go:679) and `infer.(*Resolver).memberByName` (shaped.go:2000) grow a new slice per reference (`go-multimodule/report/resolve-alloc-flat.txt`); ts-large: 0.23 GB, 1.8% | 10.52 GB of 13.81 GB = 76.2% of bytes; wall share 9.1% × 76.2% = 6.9% | `infer.(*Resolver).ResolveFile` and `memberByName`: filter into a per-Resolver scratch slice reused across references instead of appending into a fresh slice for each | 32.56 s; 13.81 GB | 31 s; 5.92 GB | `profile-phases.sh go-multimodule 3`, median; alloc_space of the profiled run |
| C6 | ts-large resolve: `scip.(*ingestRun).convert` grows `facts.Symbols`, `facts.Sites` and `facts.Relations` by append (`ts-large/report/resolve-alloc-flat.txt`) | 2.33 GB of 12.75 GB = 18.3% of bytes; wall share 9.9% × 18.3% = 1.8% | `scip.(*ingestRun).convert`: size `facts.Symbols`, `facts.Sites` and `facts.Relations` from the document's symbol and occurrence counts before its loops instead of growing them by append | 124.95 s; 12.75 GB | 125 s (no slower); 11.00 GB | `profile-phases.sh ts-large 3`, median; alloc_space of the profiled run |

Budget arithmetic (now × (1 − 0.75 × share), rounded up to the next 5 s over 60 s, the next 1 s
otherwise): C1 124.95 × 0.7845 = 98.0 → 100; C2 124.95 × 0.6891 = 86.1 → 90; C3 32.56 × 0.7639 =
24.9 → 25; C4 17.73 × 0.7776 = 13.8 → 14 and 26.43 × 0.7223 = 19.1 → 20; C5 32.56 × 0.9480 =
30.9 → 31 (bytes 13.81 − 0.75 × 10.52 = 5.92 GB); C6 124.95 × 0.9865 = 123.3 → 125 (bytes 12.75 −
0.75 × 2.33 = 11.00 GB).

### Not fixed

- Index allocations in gotreesitter's node arenas (`newNodeArena`, `allocRawShape*`,
  `gssScratch`, `ensureExactNodeCapacity`, and the rest of the ten largest sites, all in gotreesitter):
  72.8% of go-multimodule's 24.51 GB and 88.6% of ts-large's 75.84 GB allocated in index. They come with `DefaultDrainThreshold` (256 MiB), which drains pooled
  parsers' arenas on purpose to bound peak memory, and live in a third-party library; their CPU
  cost is small (allocation 1.4–1.5%, gc-background 5.6–10.3%), but the 196 and 790 collections at
  heap goals of 130–270 MB go with the scheduler spin above (`runtime.gcstopm` 24.3% / 7.8% of index
  CPU, `runtime.usleep` 29.4% / 18.8%) — CPU that is not on the critical path, since index keeps
  only 3.0–3.5 of 14 CPUs busy.
- Index time outside any main-lane phase: go-multimodule 2.4 s (13.5%), ts-large 5.3 s (20%);
  CPU there is split between `RestoreDeferred` (1.00 s / 1.41 s), `CommitRun` (0.77 s / 1.47 s)
  and git `Repo.Info` (0.14 s / 1.02 s), none 5% of wall alone and the rest not on CPU; the trace
  records no phase for them, so the first step is a trace phase per part, not a fix.
- go-multimodule resolve, bind references: 9.4 s (28.9% of wall; ts-large 9.0 s, 7.2%):
  `registry.(*Registry).EachFilePageWithRefs` 4.84 s (14.4%) and `MarkResolutions` 2.94 s (8.7%) of
  CPU, both mostly SQLite and its allocator; no change can yet be named for them beyond C5.
- go-multimodule resolve, `MarkCompilerResolutions`: one call, 3.32 s (9.9%), mostly SQLite's
  sorter for its ORDER BY; C1 removes repeated calls, not this one.
- Resolve uses few CPUs: go-multimodule 1.3 of 14, ts-large 3.5 of 14 counting scip-typescript.
  The ts-large planning phase (59.4 s) is external indexer time on 4 lanes and is reported, not budgeted.
- Regexp in index (`analyze` extractors): 9.4% / 10.9% of index CPU, spread over 7 workers,
  about 4.5% of wall — under the listing threshold.

---

## E. Coverage gaps

**E1. Svelte components get little compiler proof.** A `<script>`-only
mirror exists (`stageSvelteMirrors`), but `svelte2tsx` 0.7.63 — pinned in
`internal/indexer/provision.go` as if it were a command — is a library with
no command, so nothing can run it; sveltekit reaches 8%.
- Design (corrected by plan E): svelte2tsx becomes a library pin found under
  `~/.graphlume/npm` and run by a small embedded node script. Each `.svelte`
  file gets a `<name>.svelte.ts` mirror (plain TypeScript, as svelte2tsx
  0.7 emits, and what SvelteKit's tsconfig includes) with its source map;
  the `<script>`-only mirror stays as the fallback. scip-typescript runs over
  the mirror; the `.scip` file is rewritten before it is cached so mirror
  paths appear neither in documents nor in symbol names; each occurrence is
  mapped back to the component through the source map, kept only when both
  ends map and the copied text matches as a whole word, and dropped
  otherwise. A Svelte project without a tsconfig maps `$lib` to `src/lib`.
- Done when: sveltekit's compiler-proven share rises above 8%; no
  `.svelte.ts`/`.svelte.tsx` path appears in files, symbols or edges; a
  hand-labelled sample has zero misplaced edges.
- Decided (owner, 2026-11-29): svelte2tsx's peers, `svelte` and `typescript`,
  are pinned to exact versions with their own digests and installed from the
  verified tarballs (`--legacy-peer-deps`).

**E2. The compatibility run cannot say "yes" at a terminal.** `--yes` rightly
accepts only pinned, checksum-verified indexers, so the corpus never measures
offers a person accepts (rust-analyzer through rustup, toolchains).
- Design: `scripts/compat/run.sh` gains `COMPAT_TTY_YES=1`, running init in a
  pseudo-terminal that answers every offer "y" (as `scripts/first-run.py`
  already does for its interactive cases). The `--yes` rule is unchanged.
- Decided (owner, 2026-11-29): terminal mode answers "y" to every offer,
  toolchain installs included (Homebrew, rustup), knowing they install
  system-wide on the machine that runs it.
- Done when: the rust corpus repository is indexed with rust-analyzer when the
  toolchain is present, and the record says which mode each run used.

---

## F. v1.1.0 release readiness

1. **CHANGELOG.** One `[1.1.0]` section gains this session's work: the shared
   terminal output and progress standard; the five-section resolve summary;
   re-offering declined setup choices; scip-java on macOS bash 3.2; Gradle on a
   JDK it supports and compile-only Gradle builds; scip-ruby on Apple Silicon;
   indexer failure output and hints; Ctrl-C ending cleanly (exit 130);
   failed-run reporting in status; the new install channels; A–E's results and
   their known limitations with numbers.
2. **Gates** on the exact release commit: `scripts/ci-local.sh`, the full test
   suite (amd64 and arm64), race tests, the 15-repository compatibility run in
   both modes (E2), the MCP old/new diff, the public export with `--verify`.
   A readiness report records each gate's result and commit.
3. **Owner decisions**, unchanged from the roadmap: fast-forward `dev`, export,
   publish `models-v1`, tag and release, store accounts and secrets.

**Done when.** The report shows every gate passing on one commit, or names the
failing gate with its cause.

---

## Not in scope

Store accounts and secrets for the distribution channels (owner); the UI hub
being built in another session; a persistent cache of the policy graph across
calls (only if A's on-disk number requires it).
