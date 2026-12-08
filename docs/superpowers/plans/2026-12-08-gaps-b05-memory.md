# Batch 5: Memory and Resources Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards into full steps at batch start. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** bound memory and CPU.

| Measure | Now | Target |
|---|---|---|
| `init` peak memory on r02 | 1.6 GB | under 600 MB |
| `watch --all` across 10 repos | 517 MB | under 250 MB |
| Background builds | full priority | low priority (and capped memory) |
| Concurrent analyses | can exceed RAM together | share one admitted budget |

**Architecture:**
- **One admission controller (`internal/governor`).** It owns a process-family memory budget of 60% of the effective RAM, cgroup-aware. Parse workers, go/types and the semantic model each reserve memory from it before starting.
- **Parsing runs in byte-budget chunks of 20 MB.** Each file's result goes straight to the batch 4 parse cache, which acts as the disk-backed store, and trees are freed per chunk.

**Spec:** register §9 (R1, R3), §15 (GX6, GX7), §8 (N37), §7 (X14), §5 (L29), §13 (E4).

## Review Focus

1. **cgroup v1 vs v2 and macOS:** effective RAM must be read correctly in each case. `TestEffectiveRAMCgroupV2` uses fixture files; macOS uses `hw.memsize`.
2. **An explicit `--memory-limit` larger than the budget** is refused with a message, never silently exceeded: `TestExplicitLimitAboveBudgetRefused`.
3. **Low priority must not starve the interactive `serve` edit check:** `serve` stays at normal priority. Only hooks, `watch` slices and `enrich` are lowered: `TestServeNotLowered`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 5.1 | GX6 | `internal/governor/admission.go` (new), `internal/governor/ram_{linux,darwin,windows}.go` | `func EffectiveRAM() uint64`; `func Admit(kind string, bytes uint64) (release func(), err error)`; a family budget shared through a lock file in `~/.graphlume/governor/`, so that concurrent processes share it | `TestEffectiveRAMCgroupV2`; `TestAdmissionRefusesOverBudget`; `TestTwoProcessesShareBudget` (helper subprocess) | Pass |
| 5.2 | GX7 | `internal/pipeline/` (parse stage), `internal/parse/` | Parse in 20 MB byte chunks. A worker returns a `FileResult`, which goes to the cache or a temp pack (batch 4) and is dropped from memory, and the tree is closed. Resolution reads results back per chunk | `TestParseChunksBoundMemory` → on a 300 MB synthetic tree the heap high-water mark stays under 400 MB (`runtime/metrics`) | Bench: r02 `init` peak under 600 MB |
| 5.3 | R1 | `internal/resolve/gotypes/loader.go` (concurrency), `internal/cli/` (heap profile at peak: `--pprof heap-peak`) | Add a heap-at-peak profile flag; bound go/types package concurrency through `Admit("gotypes", est)`, where the estimate per package is file bytes × 12 (calibrate from the profile) | `TestGoTypesConcurrencyBounded` | Bench: r02 peak under 600 MB, with time within +15% of baseline |
| 5.4 | N37 | `internal/parse/heapceiling.go` | Turn the tree-sitter heap ceiling on by default (value from the profile in 5.3); a file over the ceiling becomes a text-only file with a note | `TestHeapCeilingDefaultOn`; `TestOversizedParseFallsBackToText` | Pass |
| 5.5 | X14 | `internal/cli/enrich_unix.go` (`lowerPriority` → move to `internal/governor/priority_*.go`), `internal/cli/autoindex.go`, `internal/cli/watch.go` | `func LowerPriority()` sets nice 10, plus `setpriority(PRIO_DARWIN_BG)` on macOS, plus `IOPRIO_CLASS_IDLE` on Linux. Call it in hooks, `watch` slices and `enrich`; `serve` is excluded. Apply `GOMEMLIMIT` (debug.SetMemoryLimit) from the admitted budget in `watch` | `TestServeNotLowered`; `TestWatchAppliesMemoryLimit` | Pass |
| 5.6 | L29 | `internal/cli/index.go:144-146` → persistent flags on `init`, `watch` and `resolve` | `--memory-limit` and `--workers` are accepted by every indexing command and feed `Admit` | `TestMemoryLimitFlagOnInitWatchResolve`; `TestExplicitLimitAboveBudgetRefused`; `TestDocsSync` | Pass |
| 5.7 | R3 | `internal/cli/watchall.go`, `internal/multirepo/pool.go` | Under `watch --all`, a repo idle for 5 min closes its writer connection and drops its walker caches; the next event reopens them. Measure each repo's share with a `--debug-mem` line | `TestIdleRepoReleasesWriter` | Bench: 10-repo `watch --all` under 250 MB RSS after 10 min idle |
| 5.8 | E4 | `internal/multirepo/pool.go` (LRU with a byte budget), shared with batch 13 | `type Pool struct{ … }` with `Acquire(repo) (*Runtime, release func(), error)`; LRU eviction by an estimated runtime size, not a count of 6; a per-repo concurrent-call cap (default 4) | `TestPoolEvictsByBytes`; `TestPerRepoCallCap` | Pass; the hub uses it (batch 10) and the team server reuses it (batch 13) |
