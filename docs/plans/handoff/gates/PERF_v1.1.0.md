# Performance baselines for v1.1.0 (lane F, item 1)

Measured on 2026-11-27 with the lane binary built from `release/v1.1.0` at
`90d7c8f` (`CGO_ENABLED=0 go build -trimpath`). The machine is shared with
other lanes: the 1-minute load average was **15 to 35** for every number
here, so they are upper bounds for a quiet machine, not typical values.
Lane F's later items report their after-numbers against this file.

The budgets are PLAN §6.4 and ROADMAP §3.2. A miss is a P2 with its
measurement; no budget is relaxed.

## Corpora

| Name here | What it is | Files indexed | Symbols | Edges | Routes |
|---|---|---|---|---|---|
| **real corpus** | private copy of the service-estate snapshot (`rsync -a --exclude .graphlume`), `init`, `index`, `resolve --accuracy fast` | 17,730 | 258,180 | 475,221 | 2,744 |
| **GraphLume repo** | `git archive 90d7c8f` into a standalone repo, same steps | 1,917 | 21,850 | 48,341 | 2 |

Index on the real corpus: 223.8 s wall, 860 MB peak RSS; resolve 126.6 s,
973 MB peak RSS (load 13-35). GraphLume repo: index 30.2 s / 735 MB,
resolve 19.0 s / 253 MB.

Harness: copies of the verify agent's scripts (`bench.py`,
`handoff_bench.py`, `policy_rules.py`, `genaudit.py`, `genprompts.py` and its
prompt and policy files), driven by `measure.sh`, all under
`scratchpad/p10/lane-f-harness/` with raw JSON under `results/`.
One change to the method: a copied repository has new inodes, so git's stat
cache is stale and every git call re-reads the tree (git status 32 s and
git diff 72 s on the GraphLume copy). `measure.sh` runs
`git update-index --refresh` on each copy before serving it. The first
GraphLume handoff run, made before that, is kept as
`results/gl/handoff-off-stalegit.json` (every call 5.0 s, empty capsule,
"git diff ... context deadline exceeded").

## Real-corpus and GraphLume-repo baselines

| Path | Budget | Real corpus | GraphLume repo | Verdict |
|---|---|---|---|---|
| handoff, default serve (check-edits on), 50 scripted edits | p95 ≤ 2 s | p50 18.6 s, p95 60.5 s, max 61.0 s; **18 of 50 errors** (10 at the server's 60 s limit, reported as timeout; 8 at handoff's internal 5 s deadline, reported as cancelled); 20 calls after the edits: p50 5.3 s | p50 21.9 s, p95 47.3 s, max 57.3 s, 1 error (internal deadline, reported as cancelled); first 12 edits 0.9-3.2 s, then 13-57 s | **miss** |
| handoff, `--check-edits=false`, pristine index, same 50 edits | p95 ≤ 2 s | p50 5.47 s, p95 6.18 s, max 10.9 s, **10 of 50 errors** | p50 3.23 s, p95 5.62 s, max 8.67 s, 1 error | **miss** |
| prompt grounding warm, 200 prompts, `GRAPHLUME_PROMPT_GROUNDING=1`, 200 ms default timeout, check-edits off | p95 ≤ 250 ms | p50 195 ms, p95 271 ms, p99 366 ms; **125 of 200 grounded** (75 `timeout_fallback`) | p50 92 ms, p95 133 ms; 200 of 200 grounded | **miss** on the real corpus |
| same, default serve (check-edits on) | p95 ≤ 250 ms | p50 184 ms, p95 393 ms; 162 of 200 grounded | p50 123 ms, p95 215 ms; 191 of 200 grounded | **miss** on the real corpus |
| taint, cold (fresh server per call, as after an edit) | p95 ≤ 400 ms (diff-scoped) | 9.24, 5.64, 5.90, 5.51, 5.14 s (p50 5.64 s); RSS after 706-718 MB | 494, 473, 602, 409, 340 ms (p50 473 ms); RSS 111-114 MB | **miss** (not diff-scoped) |
| taint, warm (10 calls on one server) | | p50 19 ms, p95 3.28 s (first call cold, 5.9 s) | p50 4 ms, p95 268 ms (first call 484 ms) | cache hit only |
| policy check, all rules (median of 3, process wall) | ≤ 100 ms | 6.46 s; max_blast_radius-only baseline 2.19 s | 1.06 s; baseline 1.02 s | **miss** |
| stats, 100k lines, 41 sessions (5 runs) | ≤ 1 s, O(1) memory | 0.85, 0.75, 0.77, 0.75, 0.76 s (median 0.76 s), 52-55 MB RSS | (corpus-independent) | met |
| stats, 100k lines, distinct sessions (5 runs) | ≤ 1 s, O(1) memory | 1.00, 0.97, 0.99, 0.97, 0.99 s (median 0.99 s), 51-54 MB RSS | | met, no margin (lane target median < 0.8 s missed) |

Policy per rule on the real corpus (median of 3 `graphlume policy check
--base HEAD`, cost over the 2.19 s baseline): max_blast_radius -20 ms,
no_new_cycles +275 ms, max_out_degree +1.42 s, forbid_edge +1.31 s,
acyclic_packages +1.64 s, all together +4.28 s (6.46 s).
GraphLume repo (baseline 1.02 s, first-run noise makes single rules read
below it): max_blast_radius 770 ms, no_new_cycles 375 ms, max_out_degree
481 ms, forbid_edge 396 ms, acyclic_packages 413 ms, all 1.06 s.

## Synthetic benchmarks committed for CI

Single runs at load 15-30, `go test -run '^$' -bench <name> -benchtime Nx`:

| Benchmark | Package | Fixture | Result |
|---|---|---|---|
| `BenchmarkHandoffAfterEditRefresh` | `internal/cli` | 1,600 Python and Go files: 30 services of 20 mounted router/service pairs, a chain of 40 Go packages | 1.01 s/op and 1.60 s/op (two runs, 10x) |
| `BenchmarkPromptGroundingWarm/default_timeout` | `internal/mcp` | captest 100k symbols, 2,700 routes, text for 1,000 files | 22.7 ms/op, 0.80 grounded/op |
| `BenchmarkPromptGroundingWarm/widest_timeout` | `internal/mcp` | same | 22.7 ms/op, 0.80 grounded/op |
| `BenchmarkTaintDiffScoped/whole_index` | `internal/mcp` | same, sink called by every 50th function | 7.14 s/op, 9.58 GB/op, 23.6 M allocs/op |
| `BenchmarkPolicyRules100kSymbols/no_new_cycles` | `internal/policy/check` | captest 100k symbols, ~500k edges, real SQLite registry | 2.20 s/op, 544 MB/op |
| `.../max_out_degree` | | | 2.11 s/op |
| `.../forbid_edge` | | | 1.98 s/op |
| `.../acyclic_packages` | | | 2.33 s/op |
| `.../all` | | | 2.46 s/op, 554 MB/op |
| `BenchmarkStatsSummary100kLines/shared_sessions` | `internal/mcp` | 100k synthetic audit lines in a file | 390 ms/op, 145 MB/op allocated |
| `BenchmarkStatsSummary100kLines/distinct_sessions` | `internal/mcp` | same, one session per line | 558 ms/op, 148 MB/op allocated |

The synthetic prompt fixture does not reproduce the real corpus's cost
(22.7 ms against 195 ms p50): its text index is 1,000 files of 40 lines,
not 17,700 real files. It tracks regressions in the lookup, not the
corpus figure.

## Findings not resolved on release/v1.1.0 HEAD

From the remediation journal (the real-corpus verification and the fix pass that followed it), checked
against the code and commits at `90d7c8f`, plus what this run found:

1. **handoff p95 ≤ 2 s missed** with check-edits on and off (table above).
   The fix pass cut one refresh from 18.2 s to 6.9 s (`db574e5`) but
   deferred incremental run statistics and file-scoped derived passes.
2. **handoff's 5 s git deadline also bounds the index reads.**
   `internal/mcp/handoff.go:367` gives `handoffDiff` a 5 s context, and
   `mapHunks` reads every symbol of the run inside it
   (`Registry.Symbols`, 258k rows here). On the real corpus with check-edits
   off, 10 of 50 calls failed (8 of 50 with check-edits on) at about 5.0 s with "read the index's
   definitions: registry: list symbols: context deadline exceeded"; on the
   GraphLume repo, the alignment check timed out the same way after 50
   edits and the capsule fell back to line_mapping_unaligned.
3. **Those internal deadlines are reported as `error_code: cancelled`** with
   the hint "cancelled by the caller ... not a failure". `d7fdb91` fixed
   this for the server's 60 s defaultToolTimeout only.
4. **prompt grounding warm p95 ≤ 250 ms missed on the real corpus** (271 ms,
   393 ms with check-edits on), and only 62.5% of prompts grounded inside
   the 200 ms default. The fix pass measured p95 203 ms, 189 of 200
   grounded at load 4-18; this run is at load 19-21.
5. **taint is not diff-scoped** and loads every file, symbol and edge of the
   run per uncached call: 5.1-9.2 s cold on the real corpus, about 710 MB
   RSS. The cache (`4ed38c2`) helps only until the next edit changes the
   index stamp. On the synthetic index one walk allocates 9.6 GB.
6. **policy ≤ 100 ms missed** on both corpora (6.46 s and 1.06 s per check;
   2.0-2.5 s per rule on the synthetic 100k index, where the dependency
   graph read dominates).
7. **stats distinct-sessions median 0.99 s**: within 1 s with no margin;
   the lane target (median of 5 under 0.8 s) is not met.
8. **handoff looks up callers and tests for only the first 12 changed
   definitions** (`handoffMaxLookups`), kept deliberately with a caveat.
9. **index/resolve peak RSS** against older binaries: unattributed, no defect
   established (measurement only).

Resolved on HEAD and not re-opened: the empty capsule under check-edits
(`e967950`, this run's last capsule maps 50 changed definitions,
aligned_to_working_tree), the 60 s server timeout reported as cancelled
(`d7fdb91`), acyclic_packages Go test-only cycles (`4466e26`), skeleton and
prompt provenance (`770e379`), the serve help text's half-second claim, and
the cross-service Python misbinding (`0f78977`).
