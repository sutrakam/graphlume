# GraphLume competitive benchmark

Measured 2026-12-18 on one machine. GraphLume at `8ca0b7f7` against five local
code-graph MCP servers on five public repositories.
GraphLume re-measured 2026-12-19 at `7cd69aa0` (branch `integrate/v1.1.0`):
see "Re-measured on `integrate/v1.1.0`" below. Competitors were not re-run, and
their figures are from 2026-12-18.
Final state on `dev` at `04904ef2` (2026-12-20): see "After the regression
fixes and owner changes" below. The benchmark folder was deleted afterwards, so
none of the GraphLume or competitor figures can be reproduced without
re-cloning the corpus.

Every number is tagged:

- **[MEASURED LOCALLY]** — produced by `scripts/bench-competitive/` on the machine below.
- **[DOCUMENTED BY VENDOR]** — taken from the vendor's README, docs or package metadata; not measured here.

No vendor number appears in a measured table.

## Summary

| Area | Result for GraphLume |
|---|---|
| Call-graph accuracy (Go, vs `go/types`) | **First.** With `resolve`: recall 1.000, precision 0.974–0.994. Without it: best F1 on prometheus (0.907), second on gitleaks (0.969 vs 0.975). |
| Cross-layer questions | First on opentelemetry-demo (10/10). Fourth-equal on fastapi (8/10; three tools scored 9). |
| No-change update | **First** (0.32–0.36 s; next best 1.56 s). |
| Cold index speed | Third or fourth of six. 1.4–4.4× slower than codebase-memory-mcp. |
| `index` + `resolve` | Slowest end-to-end on prometheus and trpc (225 s, 212 s). |
| 500-file subtree update | **Fails: TIMEOUT (>120 s)** on both repos. Every other tool finished. |
| Query latency | Fourth of six at p50 (25–46 ms). p95 hits a 500 ms budget on `callers`. |
| Response size | 3× codebase-memory-mcp and graphify over the same ten questions. |
| `tools/list` size | Default profile is fourth of six (6,240 tokens). |
| Licence | Apache-2.0. GitNexus is non-commercial, repowise AGPL. |

## Re-measured on `integrate/v1.1.0` at `7cd69aa0` (2026-12-19) [MEASURED LOCALLY]

GraphLume was re-measured on the merged branch with the same harness, repos,
commits and caps as sections 1 to 4. Competitors were **not** re-run. Their
figures in sections 2 to 7 are the 2026-12-18 measurements, unchanged. Each
GraphLume cell ran **3 times**: median (min–max). The d2f9720c column is the
branch point before the fix branches, built and run the same way on the same
day. It is the before figure for this round: cold 3 runs, query and
incremental 1 run.

Conditions:

- Apple M4 Pro, macOS 26.5.1. Binaries were built with `CGO_ENABLED=0 GOARCH=arm64`
  and the grammar tags from `scripts/grammar-tags.sh`.
- Load average 6 to 8 before every cell. Nothing else heavy ran.
- Sandbox `BENCH_ROOT=/tmp/graphlume-competitive-bench/final/bench`, and
  `final/bench-old` for d2f9720c.
- Every one of the 90 GraphLume runs finished OK, with no TIMEOUT, OOM or ERROR.

**A first round of this re-measurement was discarded.** The installed Go is
the darwin/amd64 build (caveat 1), so a `go build` without `GOARCH=arm64`
produces an x86_64 binary that runs under Rosetta. The first round used such
a binary and measured cold `index` 20 to 40 % slower and the no-change update
2.5× slower. Those effects came from the build, not the code. Its files are
kept as `final/bench/*-amd64-invalid*` and are not used here.

### Cold index: wall s / peak RSS MB / index MB

| Tool | Repo | `7cd69aa0` | `d2f9720c` | 2026-12-18 (`8ca0b7f7`, 1 run) |
|---|---|---|---|---|
| `index` | gitleaks | 3.6 (3.5–3.6) / 142 / 4.3 | 3.4 (3.3–3.6) / 139 / 4.3 | 3.7 / 163 / 4.3 |
| `index` | prometheus | 21.3 (20.9–21.8) / 866 / 79.6 | 20.8 (20.8–21.0) / 977 / 79.4 | 24.9 / 916 / 79.4 |
| `index` | fastapi | 22.1 (21.0–22.1) / 580 / 58.4 | 21.8 (20.8–21.9) / 598 / 58.1 | 23.7 / 692 / 58.1 |
| `index` | trpc | 15.9 (15.8–16.0) / 592 / 32.7 | 15.2 (15.1–16.2) / 610 / 31.5 | 19.4 / 622 / 31.5 |
| `index` | otel-demo | 7.8 (7.8–8.1) / 552 / 22.8 | 7.3 (7.2–11.0) / 559 / 22.1 | 11.6 / 830 / 22.1 |
| `index` + `resolve` | gitleaks | 4.9 (4.9–5.2) / 141 / 4.9 | 4.7 (4.6–4.8) / 143 / 4.9 | 4.9 / 160 / 4.9 |
| `index` + `resolve` | prometheus | 39.0 (37.7–39.4) / 872 / 98.6 | 39.2 (38.9–43.4) / 959 / 98.2 | 225.5 / 897 / 98.2 |
| `index` + `resolve` | fastapi | 26.0 (25.3–27.4) / 587 / 64.1 | 28.5 (28.2–47.7) / 625 / 63.7 | 88.2 / 1210 / 63.6 |
| `index` + `resolve` | trpc | 23.8 (23.6–24.1) / 563 / 37.5 | 23.1 (23.1–40.3) / 649 / 36.4 | 211.7 / 1165 / 36.4 |
| `index` + `resolve` | otel-demo | 11.3 (11.2–11.8) / 568 / 24.7 | 10.3 (9.8–14.5) / 553 / 23.6 | 18.3 / 994 / 23.6 |

Against d2f9720c:

- Cold `index` is within 0.2 to 0.7 s (+1 to +7 %), inside the spread of a
  single machine at load 7.
- Peak RSS is lower on prometheus (977 → 866 MB) and trpc `+resolve`
  (649 → 563 MB).
- The indexes grew 0.2 to 1.2 MB with the new route, guard and Dart/Swift rows.
- The d2f9720c `+resolve` ranges include one slow outlier per repo (40 to 48 s);
  the medians agree.
- Against the 2026-12-18 table, `index` + `resolve` on prometheus and trpc
  stays the 5 to 9× improvement listed under "Fixes applied". Cold index is
  still 2 to 4× behind cbm (gap 3, not addressed).

### Incremental update: wall s

| Repo | Build | Cold | No change | A body | B signature | C 500 files | C peak RSS MB | C < cold |
|---|---|---|---|---|---|---|---|---|
| prometheus | `7cd69aa0` (3 runs) | 21.7 (20.3–21.7) | 0.42 (0.41–0.42) | 11.80 (11.09–12.10) | 6.54 (6.24–6.58) | 14.82 (13.82–15.95) | 895 | yes ×3 |
| prometheus | `d2f9720c` (1 run) | 21.5 | 0.32 | 12.65 | 7.45 | 16.77 | 909 | yes |
| prometheus | `8ca0b7f7` (2026-12-18) | 24.3 | 0.36 | 11.74 | 8.16 | TIMEOUT (>120 s) | 2076 | no |
| trpc | `7cd69aa0` (3 runs) | 16.0 (15.9–16.3) | 0.39 (0.39–0.39) | 1.40 (1.35–1.41) | 1.53 (1.44–1.54) | 6.77 (6.66–6.79) | 492 | yes ×3 |
| trpc | `d2f9720c` (1 run) | 15.5 | 0.29 | 1.19 | 1.32 | 7.68 | 533 | yes |
| trpc | `8ca0b7f7` (2026-12-18) | 20.5 | 0.32 | 1.27 | 1.37 | TIMEOUT (>120 s) | 2039 | no |

- The 500-file update beats a rebuild on both repositories in every run.
  It is now faster than codegraph (53.2 / 29.1 s), GitNexus and graphify, and
  still behind cbm (8.1 / 4.1 s, measured 2026-12-18).
- **Regression: the no-change update is 0.10 s slower**: 0.32 → 0.42 s on
  prometheus and 0.29 → 0.39 s on trpc. Bisected on gitleaks with three runs per
  build (0.41–0.42 s before, 0.56–0.57 s after) to `aa097ea7` "fs: the walk
  honours .git/info/exclude and core.excludesFile" on `fix/cli-e2e`. Every build
  before it measures 0.41–0.43 s, and every build from it on measures 0.56–0.61 s.
  It is still the fastest no-change update measured; the next best is cbm at 1.56 s.
  **Fixed** in `6fb478ab`: gitleaks 0.38–0.42 s (see below).
- trpc A and B are 0.2 s slower than d2f9720c's single run, and prometheus A,
  B and C are 0.9 to 2.0 s faster. The d2f9720c side is one run, so neither is
  settled.

### Query latency: ms, 20 MCP calls per repo

| Server | Repo | init | first | p50 | p95 | p99 | `callers` p50 | d2f9720c init / first / p50 / p95 / p99 (1 run) |
|---|---|---|---|---|---|---|---|---|
| minimal | gitleaks | 67 | 237 (234–237) | 5.4 (5.3–5.4) | 8 | 9 | 6.6 | 72 / 147 / 5.7 / 8 / 9 |
| minimal | prometheus | 40 | 298 (292–307) | 9.5 (9.4–9.5) | 17 | 19 | 6.3 | 41 / 216 / 9.1 / 18 / 78 |
| minimal | fastapi | 248 | 265 (263–268) | 7.8 (7.7–7.9) | 15 | 15 | 12.6 | 252 / 174 / 7.4 / 15 / 74 |
| minimal | trpc | 170 | 253 (251–253) | 8.0 (7.8–8.1) | 17 | 18 | 13.4 | 165 / 165 / 7.5 / 17 / 36 |
| minimal | otel-demo | 129 | 277 (269–281) | 15.3 (14.7–15.3) | 20 | 21 | 15.2 | 133 / 176 / 15.1 / 21 / 22 |
| standard | gitleaks | 72 | 235 | 6.3 | 11 | 13 | 6.5 | – |
| standard | prometheus | 51 | 284 | 9.9 | 23 | 25 | 7.1 | – |
| standard | fastapi | 256 | 262 | 10.3 | 32 | 34 | 13.3 | – |
| standard | trpc | 179 | 251 | 9.8 | 21 | 22 | 13.9 | – |
| standard | otel-demo | 138 | 268 | 15.7 | 19 | 22 | 15.8 | – |

- Warm p50 is 5 to 15 ms, against 25.8 to 46.1 ms on 2026-12-18. p95 is
  at most 32 ms, against up to 532 ms.
- `callers` p50 is 6 to 16 ms, against up to 530 ms. Gap 5 is closed at p95/p99.
- GraphLume's p50 is now ahead of cbm (14 to 18 ms), GitNexus and repowise, and
  behind graphify (1.6 to 2.0 ms).
- The answer text is the same size within 0.3 % (36,426 / 62,157 / 65,373 /
  68,427 / 86,807 B).
- **Regression: the first tool call after `initialize` is about 90 ms slower**:
  234 to 307 ms, against 147 to 216 ms at d2f9720c and 148 to 199 ms on
  2026-12-18. Warm calls are unaffected. Not bisected. **Fixed** in
  `6fb478ab`: gitleaks 229 → 136 ms (see below).

### Go call edges vs `go/types`, `index` + `resolve`

Scored with `score.py` (default `--literal-caller enclosing`) against the
2026-12-18 oracle files.

| Repo | Module cache for `resolve` | tp / fp / fn | Precision | Recall | F1 |
|---|---|---|---|---|---|
| gitleaks | the oracle's (`/tmp/graphlume-competitive-bench/gomod`) | 1,690 / 11 / 0 | 0.9935 | 1.000 | 0.9968 |
| prometheus | the oracle's | 28,968 / 140 / 7 | 0.9952 | 0.9997 | 0.9974 |
| prometheus | the cold suite's sandbox `HOME` (empty: 105 packages with stubbed imports) | 28,968 / 315 / 7 | 0.9892 | 0.9997 | 0.9945 |
| gitleaks, heuristic `index` only | – | 1,591 / 3 / 99 | 0.9981 | 0.9414 | 0.9689 |
| prometheus, heuristic `index` only | – | 22,864 / 1,037 / 3,345 | 0.9566 | 0.8632 | 0.9075 |

- Section 5 gave gitleaks 0.994 precision and prometheus 0.974. Prometheus with
  its dependencies present is now 0.9952.
- The cold suite does not set `GOMODCACHE`, so the timings above were taken
  with an empty module cache on both sides (d2f9720c and `7cd69aa0`). That is
  the 2026-12-18 condition too.

### After the regression fixes and owner changes (`dev` at `04904ef2`, 2026-12-20) [MEASURED LOCALLY]

Only the two regressed figures were re-measured, on gitleaks with arm64
builds. The five-repository suites above were **not** re-run.

| Figure | Before the fix (`7cd69aa0` era) | After | `d2f9720c` | Fix |
|---|---|---|---|---|
| No-change update, gitleaks, 5 runs | 0.54–0.59 s | **0.38–0.42 s** | 0.39–0.45 s | `6fb478ab`: git's exclude files cost two git runs, side by side, not five in a row |
| First MCP call after `initialize`, gitleaks | 229 ms | **136 ms** | 138 ms | `6fb478ab` (the first call's freshness check walks the tree) |

Both are back to the `d2f9720c` figures. The prometheus and trpc no-change
cells in the table above (0.42 / 0.39 s) are the measured-before-fix numbers.

Cold index:

- The five-repository cold-index figures were not re-measured after the fixes.
- The only cold-index re-measurement is outside this corpus. Humanizer, from
  the language sweep, went from a median of 23.0 to 18.7 s on a loaded machine,
  with peak RSS 1.16 → 0.96 GB and index size 127 → 62 MiB. That came from the
  translation-file change (`3900b9ab`: one `locale` symbol per file).
- Prometheus memory is still open. The Go GC target is 416 MB against 160 MB
  live, and SQLite cache and mmap account for about 320 MB. Shrinking those to
  8 MB / off gave 671 MB peak, leaving about 250 MB unexplained.

Owner changes that touch timing:

- `--check-edits=false`: first answer 115 → 163 ms.
- Default mode: first answer unchanged.
- The next answer after an edit waits 1–3 s for the re-index (`d5de9d97`).

**Go accuracy after the owner changes is unmeasured on gitleaks and
prometheus.** The oracle files went with the deleted folder. Old (`96da9d66`)
and new (`04904ef2`) binaries were compared on a fresh index of GraphLume's own
Go packages instead. Edge counts were identical at every confidence: 33,067
exact, 5,588 high, 305 medium and 360 low. After the regression fixes, and
before the owner changes, the oracle gate gave the same scores as the table
above.

**Not reproducible.** `/tmp/graphlume-competitive-bench` (54 GB, with the
clones, binaries, results and oracle files) was deleted at the owner's request
after these runs. Reproducing any figure in this report needs
`scripts/bench-competitive/setup.sh` to re-clone the corpus at the recorded
commits.

## Fixes applied after the benchmark [MEASURED LOCALLY]

Sections 2–9 below are the benchmark as first measured, at `8ca0b7f7`. This
section is the same suites re-run on the working tree after the fixes
(uncommitted). Competitors were not re-run.

| Gap | Metric | Before | After | Status |
|---|---|---|---|---|
| 2 | `resolve` on prometheus | 206.6 s | 21.3 s | fixed |
| 2 | `index` + `resolve`: prometheus / trpc / fastapi / otel-demo | 225.5 / 211.7 / 88.2 / 18.3 s | 41.8 / 23.3 / 28.9 / 10.7 s | fixed |
| 1 | 500-file subtree update, prometheus | TIMEOUT >120 s, 2,076 MB | 20.3 s, 845 MB (cold 25.3 s) | fixed |
| 1 | 500-file subtree update, trpc | TIMEOUT >120 s, 2,039 MB | 12.3–12.6 s, 419–435 MB (cold 17.5–20.6 s) | fixed |
| 5 | Query p95 / p99, fastapi | 531 / 533 ms | 110 / 112 ms | fixed |
| 5 | Query p95 / p99, trpc | 532 / 533 ms | 154 / 167 ms | fixed |
| 5 | Query p99, prometheus | 531 ms | 137 ms | fixed |
| 7 | Default `tools/list` | 24,961 B (6,240 tokens) | 22,592 B (5,648 tokens) | partly; still behind cbm's 5,484 |
| 6 | Answer text, 50 questions | 152,926 B | unchanged | not fixed |
| 3 | Cold index, prometheus | 24.9 s | 23.2 s (noise) | not fixed |
| 4 | Go single-file edit, prometheus | 11.7 / 8.2 s | 12.1 / 8.3 s | not fixed |

Go accuracy is unchanged: same edge counts, and the same precision, recall and
F1 on gitleaks and prometheus as section 5.

What changed:

- **Gap 2** — `CompilerProofDigest` (`internal/registry/compilerimports.go`) reads
  each file's edges through the per-file indexes instead of scanning the run's
  edges once per file. The digest value is identical (tested against the old
  statement, and equal on prometheus), so recorded digests still compare. No migration.
- **Gap 1** — added files weigh a quarter of a changed file against the bulk
  threshold (`internal/pipeline/incremental_slices.go`, `bulkWork`), so a new
  subtree is applied in place. Measured: 18.4 s in place against 46 s for the
  rebuild plus resolve.
- **Gap 5** — the lexical scan keeps the files it read in a 64 MB cache
  validated by size and modification time on every call, and reads misses eight
  at a time (`internal/mcp/lexical_cache.go`). File reads were its whole cost.
- **Gap 7** — the `project` and `root` argument descriptions, repeated on every
  tool, are one sentence each.

What did not get fixed, and why:

- **Gap 6.** Saying a shared reason once per answer saved 1% and broke budget
  paging, so it was reverted. The text is 40% caller rows, 32% source excerpts and
  28% trust metadata, all deliberate. The 2.7× wire overhead is
  `structuredContent`, which MCP requires of a tool that advertises an output
  schema; dropping both is a protocol decision, not a bug fix.
- **Gap 3.** The resolver is one stateful, order-sensitive stream with one
  writer. Running it in parallel needs a design that keeps results deterministic.
- **Gap 4.** The cause given in section 9 was wrong. Narrowing the type check to
  affected packages changed nothing (12.8 / 8.8 s). A profile shows a steady 8.4 s
  per Go edit, even comment-only, spread over the type-check import (2.8 s),
  re-resolution (1.6 s) and smaller steps, with no single hotspot.

Two corrections to the first measurement:

- **TypeScript single-file edits.** The 1.27 s and 1.37 s on trpc did not
  reproduce. Both the original and the fixed binary now measure 4.3 s, behind
  codegraph (1.67 s) and cbm (3.58 s). Win 5 in section 8 is withdrawn.
- Query p50 re-measured at 37–45 ms (first run 26–46 ms); treat p50 as unchanged.

Verification: `go vet ./...` clean; `internal/registry`, `internal/store`,
`internal/mcp`, `internal/graph` and `internal/pipeline` test packages pass;
cross-compiles pass for darwin/arm64, linux/amd64 and windows/amd64 with
`CGO_ENABLED=0`. Not run: the full `internal/cli` package (targeted tests
only), the race detector, and the rest of `go test ./...`.

## 1. Environment [MEASURED LOCALLY]

| | |
|---|---|
| Machine | Apple M4 Pro, 14 cores (10 performance + 4 efficiency), 24 GB RAM |
| OS | macOS 26.5.1 (Darwin 25.5.0), arm64 |
| Toolchains | Go 1.26.12 (darwin/amd64 build of Go, see caveat 1), rustc 1.99.1, Node v22.16.0, npm 11.5.2, Python 3.12 (uv-managed; system 3.9.6 unused), uv 0.14.0, git 2.39.5 |
| GraphLume | `8ca0b7f789d16f2c17f75c9545fba73f1ba89e24`, branch `audit/e2e-perf-accuracy-fixes`, built `CGO_ENABLED=0 GOARCH=arm64 go build -o /tmp/graphlume-competitive-bench/bin/graphlume ./cmd/graphlume` |

### Tools

| Tool | Version | Licence [DOCUMENTED BY VENDOR] | Install | Installed size [MEASURED LOCALLY] |
|---|---|---|---|---|
| GraphLume | HEAD `8ca0b7f7` | Apache-2.0 | one Go binary | 110 MB |
| codebase-memory-mcp (cbm) | v0.13.0 | MIT | release binary, sha256 verified | 353 MB |
| codegraph-rust | v0.57.1 | MIT | release binary, sha256 verified | 66 MB |
| GitNexus | 1.6.12 | PolyForm-Noncommercial-1.0.0 | `npm install gitnexus@1.6.12` | 1,355 MB `node_modules` + Node (106 MB) |
| graphify | 0.9.130 | Apache-2.0 | `uv tool install 'graphifyy[mcp]==0.9.130'` | 152 MB + Python (64 MB) |
| repowise | 0.64.1 | AGPL-3.0 | `uv tool install repowise==0.64.1` | 231 MB + Python (64 MB) |
| Serena | v2.1.0 | GPL-3.0-or-later app, MIT SolidLSP | not installed | feature matrix only |

graphify ran in AST mode and repowise with `--no-prose --mode fast`; LLM API keys
were stripped from every tool's environment.

### Corpus (shallow clones, depth 200)

| Repo | Commit | Tracked files | Main languages |
|---|---|---|---|
| gitleaks/gitleaks | `5f6ec56cfa6f8c67648d863582c7ae2f206d5c1c` | 454 | Go |
| prometheus/prometheus | `e4a0707fa516e4a9f7d59ac6f5d167827ef6a86e` | 1,797 | Go, TS |
| fastapi/fastapi | `be154114d8e42cb8700f6da5e674581ee45acca0` | 3,305 | Python, Markdown |
| trpc/trpc | `933338b6684c2ac1de55672384d5d0d507ee5089` | 1,916 | TypeScript |
| open-telemetry/opentelemetry-demo | `64e6e8d48ea10d91f2e221d62b727f0c74440ef8` | 660 | 12 languages, proto, YAML |

### Method

- Caps: 300 s per cold index, 120 s per incremental update, 60 s per MCP call. A run past its cap is killed and recorded `TIMEOUT`; nothing is retried.
- Each tool indexes its own fresh copy of a repo. `HOME` is a sandbox under `/tmp/graphlume-competitive-bench/`.
- Peak memory is the larger of `/usr/bin/time` and the summed resident memory of the process tree sampled at 5 Hz.
- One run per cell unless stated.

### Reproduce

```bash
scripts/bench-competitive/setup.sh
```

```bash
python3 scripts/bench-competitive/bench.py cold --tools graphlume,graphlume+resolve,cbm,codegraph,gitnexus,graphify,repowise
```

Then `incr`, `query`, `schema`, `crosslayer`, `edges` the same way; the oracle and
scoring commands are in `scripts/bench-competitive/README.md`.

## 2. Suite 1: cold index [MEASURED LOCALLY]

Wall seconds / files per second / peak RSS MB / index size MB. All 35 runs finished inside the cap.

| Tool | gitleaks | prometheus | fastapi | trpc | opentelemetry-demo |
|---|---|---|---|---|---|
| GraphLume `index` | 3.7 / 122 / 163 / 4.3 | 24.9 / 72 / 916 / 79.4 | 23.7 / 140 / 692 / 58.1 | 19.4 / 99 / 622 / 31.5 | 11.6 / 57 / 830 / 22.1 |
| GraphLume `index` + `resolve` | 4.9 / 93 / 160 / 4.9 | 225.5 / 8 / 897 / 98.2 | 88.2 / 38 / 1210 / 63.6 | 211.7 / 9 / 1165 / 36.4 | 18.3 / 36 / 994 / 23.6 |
| cbm | **2.6** / 175 / **79** / 13.2 | **8.8** / 204 / 952 / 285.1 | **6.5** / 510 / 280 / 131.1 | **4.4** / 434 / **216** / 65.6 | **5.2** / 126 / 242 / 56.8 |
| codegraph | 3.1 / 148 / 95 / 5.4 | 25.4 / 71 / **511** / 138.8 | 16.1 / 205 / **219** / **35.9** | 14.3 / 134 / 280 / 66.7 | **5.2** / 128 / **191** / **15.9** |
| GitNexus | 11.7 / 39 / 1234 / 30.9 | 43.6 / 41 / 4042 / 372.2 | 23.1 / 143 / 1929 / 147.8 | 26.4 / 72 / 1780 / 153.6 | 27.1 / 24 / 1660 / 84.2 |
| graphify | 7.5 / 60 / 349 / 6.1 | 31.6 / 57 / 2034 / 102.2 | 41.2 / 80 / 1796 / 78.6 | 26.9 / 71 / 1834 / **21.5** | 12.8 / 51 / 1073 / 16.6 |
| repowise | 23.4 / 19 / 1238 / 15.0 | 156.0 / 12 / 3311 / 284.3 | 87.4 / 38 / 1945 / 110.8 | 59.7 / 32 / 2001 / 98.9 | 30.9 / 21 / 1407 / 29.2 |

GraphLume has the smallest index on gitleaks (4.3 MB) and prometheus (79.4 MB).
Repeat runs of GraphLume `index` on prometheus: 24.2, 24.9, 25.3, 27.0 s.

cbm keeps its database under `~/.cache` keyed by path and leaves a daemon running.
Its first prometheus figure (2.6 s, 33 MB) was a no-op against a surviving index;
the runner now stops the daemon and deletes the database first, and the table
shows the corrected run (two repeats agreed within 0.3 s).

## 3. Suite 2: incremental update [MEASURED LOCALLY]

Wall seconds. A = one-file body edit, B = one-file signature edit, C = 500 new
files + 5 modified + 1 deleted. "C < cold" asks whether the update beat a rebuild.

**prometheus** (edited file: `prompb/io/prometheus/client/metrics.pb.go`)

| Tool | Cold | No change | A | B | C | C peak RSS MB | C < cold |
|---|---|---|---|---|---|---|---|
| GraphLume | 24.3 | **0.36** | 11.74 | 8.16 | **TIMEOUT (>120 s)** | 2076 | no |
| cbm | 9.9 | 1.56 | **4.84** | 8.14 | **8.10** | 964 | yes |
| codegraph | 21.3 | 1.96 | 5.39 | **3.10** | 53.20 | 774 | no |
| GitNexus | 44.7 | 2.32 | 32.34 | 31.08 | 46.69 | 4042 | no |
| graphify | 33.1 | 12.52 | 11.27 | 12.91 | 17.92 | 1188 | yes |
| repowise | 158.5 | — | N/A | N/A | N/A | — | — |

**trpc** (edited file: `www/build/content.ts`)

| Tool | Cold | No change | A | B | C | C peak RSS MB | C < cold |
|---|---|---|---|---|---|---|---|
| GraphLume | 20.5 | **0.32** | **1.27** | **1.37** | **TIMEOUT (>120 s)** | 2039 | no |
| cbm | 7.5 | 1.57 | 3.58 | 4.10 | **4.11** | 236 | yes |
| codegraph | 14.8 | 1.78 | 1.67 | 1.76 | 29.08 | 458 | no |
| GitNexus | 27.3 | 2.29 | 10.63 | 8.11 | 24.72 | 1834 | yes |
| graphify | 27.0 | 7.49 | 5.80 | 5.58 | 14.50 | 689 | yes |
| repowise | 61.9 | — | N/A | N/A | N/A | — | — |

repowise is N/A: `repowise update` works from commits and printed "Already up to
date" for uncommitted edits (5.0 s flat, no work done).

## 4. Suite 3: query latency [MEASURED LOCALLY]

20 MCP calls per repo over stdio (5 symbols × definition, callers, impact,
search). Milliseconds. Init = `initialize` round trip; first = first tool call.

| Tool | Metric | gitleaks | prometheus | fastapi | trpc | otel-demo |
|---|---|---|---|---|---|---|
| GraphLume (minimal) | init / first | 68 / 148 | 42 / 199 | 432 / 181 | 269 / 162 | 198 / 184 |
| | p50 / p95 / p99 | 25.8 / 165 / 172 | 33.5 / 119 / 531 | 26.6 / 531 / 533 | 45.9 / 532 / 533 | 46.1 / 68 / 77 |
| GraphLume (standard) | p50 / p95 / p99 | 24.8 / 141 / 143 | 28.4 / 64 / 456 | 25.5 / 532 / 532 | 25.9 / 531 / 531 | 46.1 / 64 / 68 |
| cbm | init / first | 573 / 15 | 609 / 20 | 585 / 21 | 679 / 23 | 592 / 26 |
| | p50 / p95 / p99 | 16.8 / 20 / 21 | 14.4 / 28 / 38 | 17.1 / 35 / 35 | 18.1 / 32 / 35 | 18.0 / 30 / 32 |
| codegraph (15 calls) | init / first | 36 / 591 | 39 / 4298 | 36 / 6287 | 41 / 4356 | 38 / 2116 |
| | p50 / p95 / p99 | 3.7 / 11 / 11 | 21.2 / 3048 / 3083 | 14.7 / 110 / 113 | 16.8 / 256 / 257 | 12.2 / 224 / 233 |
| GitNexus | init / first | 495 / 271 | 488 / 348 | 404 / 416 | 581 / 395 | 531 / 310 |
| | p50 / p95 / p99 | 50.8 / 73 / 105 | 44.9 / 92 / 96 | 56.7 / 72 / 78 | 50.1 / 68 / 71 | 51.3 / 70 / 72 |
| graphify | init / first | 2267 / 307 | 3230 / 290 | 3526 / 331 | 3227 / 297 | 2773 / 294 |
| | p50 / p95 / p99 | **1.6** / 4 / 6 | **1.7** / 14 / 19 | **1.6** / 31 / 64 | **2.0** / 12 / 12 | **1.8** / 7 / 9 |
| repowise | init / first | 7511 / 257 | 7602 / 246 | 7435 / 340 | 8227 / 386 | 7382 / 291 |
| | p50 / p95 / p99 | 45.2 / 268 / 278 | 77.8 / 912 / 2927 | 44.3 / 578 / 713 | 66.2 / 727 / 732 | 41.2 / 379 / 403 |

codegraph exposes no impact tool over MCP, so it answered 15 of 20 calls.
GitNexus's full-text extension could not be installed offline; its search ran without it.

GraphLume's `callers` p50 by repo: 146, 33, **529**, **530**, 49 ms. The two 530 ms
figures are the lexical-scan budget running to its limit (section 9, gap 5).

## 5. Suite 4: call-graph accuracy

### Go call edges vs a `go/types` oracle [MEASURED LOCALLY]

Ground truth: every call the Go type checker binds inside a declared function
(`scripts/bench-competitive/oracle`). gitleaks: 1,688 static + 2 interface edges.
prometheus: 24,444 static + 4,552 interface. Only edges between Go files the
oracle loaded are scored. FPR = false positives / edges reported = 1 − precision.
repowise has no edge export and is not scored.

**gitleaks**

| Tool | Edges scored | Precision | Recall | F1 | FPR |
|---|---|---|---|---|---|
| GraphLume + `resolve` (compiler) | 1,701 | 0.994 | **1.000** | **0.997** | 0.006 |
| cbm | 1,756 | 0.957 | 0.994 | 0.975 | 0.043 |
| GraphLume `index` only (heuristic) | 1,594 | **0.998** | 0.941 | 0.969 | **0.002** |
| codegraph | 1,589 | 0.978 | 0.920 | 0.948 | 0.022 |
| graphify | 1,495 | 0.997 | 0.882 | 0.936 | 0.003 |
| GitNexus | 1,962 | 0.832 | 0.966 | 0.894 | 0.168 |

**prometheus** (whole repo)

| Tool | Edges scored | Precision | Recall (static) | Recall (+interface) | F1 | FPR |
|---|---|---|---|---|---|---|
| GraphLume + `resolve`, `exact` only | 29,043 | **0.997** | **1.000** | **1.000** | **0.999** | **0.003** |
| GraphLume + `resolve`, all | 29,730 | 0.974 | **1.000** | **1.000** | 0.987 | 0.026 |
| GraphLume `index` only (heuristic) | 23,901 | 0.957 | 0.863 | 0.789 | 0.907 | 0.043 |
| cbm | 28,663 | 0.864 | 0.895 | 0.855 | 0.879 | 0.136 |
| graphify | 17,138 | 0.966 | 0.641 | 0.571 | 0.770 | 0.034 |
| codegraph | 24,804 | 0.752 | 0.715 | 0.644 | 0.733 | 0.248 |
| GitNexus | 31,863 | 0.571 | 0.658 | 0.628 | 0.612 | 0.429 |

**prometheus package subsets** (F1): `promql/` — GraphLume+resolve 0.988, heuristic
0.908, cbm 0.892, graphify 0.809, codegraph 0.805, GitNexus 0.668. `tsdb/` —
GraphLume+resolve 0.994, heuristic 0.921, cbm 0.889, graphify 0.715, codegraph
0.707, GitNexus 0.580.

Two notes on GraphLume's own numbers:

- **78 `exact` edges are outside the oracle on prometheus** (618 before
  deduplication). The sample is calls inside package-level variable initialisers
  (`DefaultGlobalConfig` → `boolPtr` in `config/config.go`). Those calls are real;
  the oracle only walks function bodies. They are an oracle limit, not proven
  false positives, and they are not proven true here either.
- cbm has higher static recall than heuristic-only GraphLume (0.895 vs 0.863 on
  prometheus, 0.994 vs 0.941 on gitleaks), paid for with 3–20× the false positives.

### Cross-layer questions [MEASURED LOCALLY]

Ten hand-verified questions per repo; a hit means the answer named the file that
holds the truth. Three calls allowed per question.

| Tool | fastapi | Missed | opentelemetry-demo | Missed |
|---|---|---|---|---|
| GraphLume | 8 | F3, F4 | **10** | — |
| cbm | **9** | F3 | 8 | O6, O7 |
| graphify | **9** | F3 | 6 | 4 |
| repowise | **9** | F3 | 9 | O10 |
| codegraph | 8 | F1, F3 | 5 | 5 |
| GitNexus | 6 | F1, F3, F4, F10 | 3 | 7 |

F3 (which dependency runs for every route of a router declared with
`dependencies=[Depends(...)]`) was missed by every tool. F4 (the `__call__` of an
`OAuth2PasswordBearer` instance used as a dependency) was missed by GraphLume and GitNexus only.

## 6. Suite 5: token efficiency [MEASURED LOCALLY]

Tokens are estimated as bytes ÷ 4; no tokenizer was run.

### `tools/list`

| Server | Tools | Wire bytes | Est. tokens |
|---|---|---|---|
| repowise | 5 | 5,355 | **1,338** |
| codegraph | 4 | 5,900 (+7,435 of server instructions) | 1,475 |
| GraphLume `compact` | 1 | 7,009 | 1,752 |
| graphify | 13 | 8,870 | 2,217 |
| cbm | 17 | 21,936 | 5,484 |
| **GraphLume `minimal` (default)** | 8 | 24,961 | **6,240** |
| GraphLume `standard` | 21 | 66,403 | 16,600 |
| GitNexus | 17 | 70,261 | 17,565 |
| GraphLume `full` | 56 | 145,318 | 36,329 |

### Ten exploration questions per repo

Definition and callers for five symbols. Baseline: `git grep -n -w <symbol>`
output plus the defining file read whole. Text bytes returned.

| Repo | Baseline | GraphLume | cbm | codegraph | GitNexus | graphify | repowise |
|---|---|---|---|---|---|---|---|
| gitleaks | 79,412 | 17,517 | 2,973 | 4,408 | 30,343 | **2,791** | 21,956 |
| prometheus | 1,052,903 | 26,960 | 8,114 | 16,632 | 34,066 | **5,147** | 55,943 |
| fastapi | 239,995 | 24,801 | **5,368** | 13,256 | 52,782 | 9,902 | 67,227 |
| trpc | 169,990 | 37,679 | **10,653** | 15,056 | 75,052 | 17,758 | 60,222 |
| opentelemetry-demo | 252,581 | 45,969 | 22,816 | 10,765 | 49,645 | **8,654** | 21,480 |
| **Total** | 1,794,881 | 152,926 | 49,924 | 60,117 | 241,888 | **44,252** | 226,828 |
| Saved vs baseline | — | 91.5% | 97.2% | 96.7% | 86.5% | 97.5% | 87.4% |

GraphLume also sends each answer twice: as text and again as `structuredContent`.
On the wire its ten answers are 51–115 KB per repo, 2.5–2.9× the text. A sampled
`callers` response was 1,861 bytes of text and 3,289 of structured content.

This suite measures size only. Answer quality is graded in section 5, where the
smallest responders (graphify, codegraph) score 5–6 of 10 on opentelemetry-demo.

## 7. Suite 6: features, security, licence

The five competitor columns and Serena are **[DOCUMENTED BY VENDOR]** unless a
measured section above says otherwise. Sources are saved in
`/tmp/graphlume-competitive-bench/results/feature-matrix.md`. GitHub figures were read 2026-12-18.

| | GraphLume | cbm | codegraph | GitNexus | graphify | repowise | Serena |
|---|---|---|---|---|---|---|---|
| Licence | Apache-2.0 | MIT | MIT | PolyForm-Noncommercial | Apache-2.0 | AGPL-3.0 | GPL-3.0+ / MIT |
| Runtime | one Go binary | one C binary | one Rust binary | Node ≥22.18 | Python ≥3.11.5 | Python 3.11+, Git | Python + language servers |
| Languages claimed | — | 165 grammars | 38 IDs | 16 | ~40 | 31 AST / 45 | 40+ via LSP |
| Compiler or LSP facts | yes: `resolve`, measured in section 5 | no; own type-resolution layer | no | no | no | no | yes, real language servers |
| Edge confidence labels | exact / high / medium / low | partial (`USAGE`, `inferred`) | `provenance` column | numeric | `EXTRACTED` / `INFERRED` | — | n/a |
| Rename tool | not checked here | not documented | not documented | yes, with dry-run | not documented | refactoring plans | yes |
| CI gates / SARIF | not checked here | experimental test selection | `check`, `affected` | `check`, `detect_changes` | `prs` dashboard | policy gates, SARIF | no |
| Auto-configured clients | not checked here | 46 surfaces | 15 clients | 8 clients | hooks | several | several |
| Visual UI | not checked here | CBM Lens (beta) | `codegraph ui` (preview) | WebGL explorer | `graph.html` | dashboard, VS Code | dashboard |
| Telemetry by default | not checked here | none; update check to GitHub | not documented | not documented | none | on (anonymous) | on |
| LLM key for core graph | none | none | none | none | none | none | none |
| Writes into the repo | `.graphlume/` | no (`~/.cache`) | `.codegraph/` | `.gitnexus/`, `AGENTS.md`, `CLAUDE.md`, `.claude/` | `graphify-out/` | `.repowise/` | `.serena/` |
| GitHub stars | — | 50,132 | 30 | 49,215 | 162,263 | 8,638 | 32,341 |

"Writes into the repo" is **[MEASURED LOCALLY]**: GitNexus's `analyze` created
agent instruction files in the working copy without being asked.

Not done: the GraphLume column's "not checked here" cells, and the optional
Serena/gopls cold timing on gitleaks.

## 8. Where GraphLume wins today [MEASURED LOCALLY]

1. **Compiler-grade Go accuracy.** With `resolve`, recall is 1.000 on both repos
   and F1 is 0.987–0.999. The best competitor reaches 0.975 (gitleaks) and 0.879 (prometheus).
2. **`exact` means what it says.** 29,043 `exact` edges on prometheus at 0.997
   precision; the remaining 0.3% are calls the oracle does not cover.
3. **Best heuristic graph on the large repo.** Without the compiler, F1 0.907 on
   prometheus against 0.879 (cbm), 0.770 (graphify), 0.733 (codegraph), 0.612 (GitNexus).
4. **No-change update in 0.32–0.36 s**, 4–35× faster than the others.
5. ~~TypeScript single-file edits~~: withdrawn; the 1.27 s did not reproduce (see "Fixes applied").
6. **Cross-layer on a polyglot repo**: 10/10 on opentelemetry-demo; next best 9.
7. **Smallest index** on gitleaks and prometheus.
8. **No query cold spike.** First call 148–199 ms; codegraph's is 0.6–6.3 s, and
   graphify and repowise take 2.3–8.2 s to initialise.
9. **Licence and footprint.** Apache-2.0 single binary; a tenth the install size of GitNexus.

## 9. Where competitors beat GraphLume

Ranked by impact. "Traced" means a CPU profile taken during this benchmark;
profiles are in `/tmp/graphlume-competitive-bench/work/prof/`.

### Gap 1 — 500-file subtree update times out (P0)

- **Measured:** TIMEOUT >120 s at ~2 GB on prometheus and trpc. cbm 8.1 s / 4.1 s, graphify 17.9 s / 14.5 s.
- **Bottleneck (traced, prometheus, 100 s profile):** the change crosses the bulk
  threshold at `internal/pipeline/incremental.go:1279-1286`, so the update becomes
  a full rebuild (13.1 s in `runIndex`) followed by `resolveAfterRebuild`
  (`internal/cli/index.go:1087`, 62.4 s and still running at the limit). Inside
  it, `CompilerProofDigest` (`internal/registry/compilerimports.go:82-99`) took
  51.0 s, 52% of all CPU.
- **Fix:** (a) fix the digest (gap 2); (b) apply an additive change — mostly new
  files — in place instead of rebuilding, since new files invalidate nothing that
  exists; (c) keep the compiler stage out of the synchronous path of `index -q`
  after a bulk rebuild, or bound it.

### Gap 2 — `resolve` takes 200 s on prometheus and trpc (P0)

- **Measured:** `index` + `resolve` 225.5 s and 211.7 s; no competitor's full build exceeds 156 s, and cbm's is 8.8 s.
- **Bottleneck (traced, prometheus, 206 s):** `CompilerProofDigest` is 168.2 s of
  192.9 s CPU (87%), called from `recordImports`
  (`internal/pipeline/compilercurrent.go:101`). The query at
  `internal/registry/compilerimports.go:82-99` runs four correlated subqueries per
  file, two of them filtering `edges_v` and `edge_withdrawals` by `evidence_file`;
  no index on `evidence_file` was found in `internal/store`. The type check itself
  (`CheckGoTypes`) is 5.5 s. trpc was not profiled.
- **Fix:** compute the digest in three grouped scans (edges by evidence file,
  withdrawals by evidence file, references by file) merged in Go, or add an index
  on `(index_run_id, evidence_file)` by forward migration. Expected: `resolve` on
  prometheus drops from ~200 s to roughly 30 s. That estimate is not measured.

### Gap 3 — cold index is 1.4–4.4× slower than cbm (P1)

- **Measured:** 24.9 s vs 8.8 s (prometheus), 23.7 vs 6.5 (fastapi), 19.4 vs 4.4 (trpc), 11.6 vs 5.2 (otel). codegraph is also faster on four of five.
- **Bottleneck (traced, prometheus):** 22.4 s of CPU over 26.5 s wall — under one
  core busy on a 14-core machine. Parsing (`processFile`) is 20%. The rest is
  serial: SQLite `step` 32%; `bindStaging` (`internal/cli/resolve_staging.go:20`)
  28%, almost all in `pipeline.Resolve` (`internal/pipeline/resolve.go:137`);
  `EachFilePageWithRefs` (`internal/registry/references.go:234`) 22%;
  `RegistrySink.writeBatch` (`internal/pipeline/sink.go:85`) 14%.
- **Fix:** resolve files in parallel and funnel results to one writer; widen the
  write batches; build secondary indexes after the bulk load, not during it.

### Gap 4 — Go single-file edit takes 8–12 s (P1)

- **Measured:** 11.74 s (body) and 8.16 s (signature) on prometheus; codegraph 5.39 / 3.10, cbm 4.84 / 8.14. On TypeScript GraphLume is fastest.
- **Bottleneck (from the audit, not re-profiled here):** each Go edit re-checks
  the whole module with `go/types` (`internal/pipeline/gotypes.go:152-220`). The
  edited file is a large generated `.pb.go`, which widens the affected set.
- **Fix:** re-check only the edited package and its reverse dependencies, and skip
  the re-check when the edit leaves the package's exported surface unchanged.

### Gap 5 — query latency: p50 25–46 ms, `callers` pinned at 530 ms (P1)

- **Measured:** graphify p50 1.6–2.0 ms, cbm 14–18 ms with p99 ≤ 38 ms. GraphLume p95/p99 ≈ 531 ms on fastapi and trpc.
- **Bottleneck:** `defaultLexicalBudget = 500 * time.Millisecond` at
  `internal/mcp/callers_lexical.go:18`; `callers` runs the lexical scan to its
  budget on Python and TypeScript repos. The 25–46 ms floor on every call kind
  was not traced.
- **Fix:** run the lexical scan only when the graph returns no callers or the
  caller asks for it; cache its result per index snapshot. Profile the per-call floor.

### Gap 6 — responses are 3× larger than cbm's and graphify's (P1)

- **Measured:** 152,926 text bytes over 50 questions vs 49,924 (cbm) and 44,252 (graphify); on the wire 2.5–2.9× more again.
- **Bottleneck:** every result carries the text and a `structuredContent` copy
  (`internal/mcp/router.go:98-110`, `internal/mcp/invoke.go:199`). Which parts of
  the text answer are the excess was not broken down.
- **Fix:** send `structuredContent` only to clients that ask for it; then cut the
  default text of `definition` and `callers` toward cbm's size and re-run section 5 to confirm no accuracy loss.

### Gap 7 — default `tools/list` costs 6,240 tokens (P2)

- **Measured:** repowise 1,338, codegraph 1,475, graphify 2,217, cbm 5,484. GraphLume `compact` is 1,752.
- **Bottleneck:** `DefaultProfile = MCPMinimal` at `internal/config/config.go:143`; eight tools average 3,120 bytes of schema each.
- **Fix:** shorten the `minimal` descriptions to about 2,500 tokens total, or make `compact` the default.

### Gap 8 — peak memory (P2)

- **Measured:** 163–916 MB cold; codegraph 95–511 MB and is lower on all five. cbm is lower on four.
- **Bottleneck:** not traced; no heap profile was taken, so no `file:line` is claimed.
- **Fix:** take a heap profile of the prometheus cold index first.

### Gap 9 — two FastAPI dependency patterns (P2)

- **Measured:** 8/10 on fastapi; cbm, graphify and repowise 9/10.
- **Bottleneck:** F4 — a callable instance used as a dependency
  (`Depends(oauth2_scheme)`) is not linked to its class's `__call__`. F3 —
  router-level `dependencies=[Depends(...)]` is not attached to the router's
  routes (no tool got this). Both belong to the Python resolver
  (`internal/resolve/infer`, `Resolver.ResolveFile`); the exact lines were not traced.
- **Fix:** add both edges with `high` confidence and a fixture for each.

### Gap 10 — smaller items (P3)

- Index size: codegraph is smaller on fastapi (35.9 vs 58.1 MB) and otel (15.9 vs 22.1), graphify on trpc (21.5 vs 31.5).
- Binary size: 110 MB vs codegraph's 66 MB.
- MCP `initialize`: 42–432 ms vs codegraph's 36–41 ms; the spread across repos was not traced.
- Heuristic-only recall: cbm finds more static edges (0.895 vs 0.863 on prometheus) at much lower precision.
- Reach [DOCUMENTED BY VENDOR]: cbm auto-configures 46 client surfaces; four competitors ship a visual UI.

## 10. Caveats

1. The installed Go toolchain is the darwin/amd64 build. A default `go build`
   yields an x86_64 binary that runs under Rosetta, so the benchmark binary was
   built with `GOARCH=arm64`. The hard rule's command was otherwise followed.
2. An endpoint security scanner runs on this machine and reacts to file writes.
   Load average before timed runs was 2.5–8.4.
3. One run per cell. Differences under about 15% should not be read as rankings.
4. Memory is sampled at 5 Hz; short peaks can be missed, mostly on runs under two seconds.
5. Tokens are bytes ÷ 4.
6. The accuracy oracle covers Go only. No compiler oracle was run for Python or TypeScript.
7. The cross-layer suite is 20 questions, written and verified by hand for this benchmark. It is small.
8. GitNexus ran without its full-text search extension (not installable offline).
9. Scenario C's 500 files are synthetic: new self-contained source files in the repo's main language.
