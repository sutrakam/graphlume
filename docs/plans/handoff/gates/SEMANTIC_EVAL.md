# Semantic search: S8 recall harness and §8 gates

**Date:** 2026-11-27. **Branch:** `feature/semantic-search` (worktree `p10/sem`). **Machine:** Apple M4 Pro, shared with another workflow (load average 4–9 during every run; noted per number). Binaries are native darwin/arm64 builds, `CGO_ENABLED=0`.

## Verdict

| Gate | Result |
|---|---|
| Recall, **search tool** (bm25 file list vs hybrid) | **PASS** for all four models, all queries and held-out half |
| Recall, **context pack** (the engine's own lexical retrieval vs hybrid) | **FAIL** for all four models and every variant tried, on held-out queries |
| Model | **Keep `blink-code-16m-int8`.** Best or tied on the private corpus on every arm; `potion-code-16m-v2-int8` is ahead on GraphLume search only (see §3) |
| `semantic enable` wall time, private corpus | 3.99 s for 155,267 symbols |
| Index-time overhead ≤ 10 % | PASS by direct cost: embedding 155,267 symbols takes 3.86 s, 0.45 % of the 864.9 s semantic-off index + resolve. The end-to-end pair (on 784.7 s vs off 864.9 s, one run each) is inside run-to-run noise: resolve alone varied 747 s vs 679 s, driven by the SCIP indexers |
| Query p95 ≤ 20 ms (200 queries, private corpus) | semantic query 2.19 ms; hybrid `search` 18.23 ms (**108 ms before the fix in §5**) |
| Vector bytes per symbol | 328 B (256 int8 + 32 sign bits + 32 text hash + scale, stored) |
| Peak RSS | `semantic enable` 455 MB; index 1.14 GB on vs 1.11 GB off; resolve 6.08 GB on vs 6.55 GB off (SCIP indexers dominate) |
| Determinism, same machine | identical `symbol_embeddings` digests across two runs; identical rankings across two harness runs |
| Determinism, cross-arch | identical digest on darwin/arm64, darwin/amd64 (Rosetta) and linux/amd64 (Docker `golang:1.26.11`, `--cpus 2`) |

Gate misses and findings are listed in §7.

## 1. What was measured

**Corpora.**
- GraphLume itself: a copy of the worktree at `c8e9efb` in `p10/sem-eval/gl`; 17,036 embeddable symbols.
- `fixtures/payment-platform`: 10 files, 29 embeddable symbols.
- The private corpus: an rsync of the scratchpad snapshot without `.graphlume`, in `p10/sem-eval/corpus3`; 17,730 files indexed, 252,946 symbols, 155,267 embeddable. Its name and queries stay in the scratchpad.

**Query sets** (expected symbols written by reading the code, never by running the tool; each labelled `nl` = phrased without the code's words, or `ident` = uses identifier words):
- `internal/semantic/eval/testdata/graphlume.json`: 80 queries (50 nl, 30 ident).
- `internal/semantic/eval/testdata/payment-platform.json`: 32 queries (20 nl, 12 ident).
- `p10/sem-eval/corpus3.json` (not committed): 59 queries (41 nl, 18 ident).
- Every expected symbol is checked to be declared in the file named: `TestCommittedExpectationsNameDeclaredSymbols`, and `TestQuerySetNamesDeclaredSymbols` for the private set (passed).

**Arms** (harness `internal/semantic/eval/harness_test.go`, `TestRecallHarness`):
- *context*: the items of a `context` pack, in order (units: a class, a function, a table). `lexical` = `Request.Semantic` nil; `hybrid` = semantic on (shipped tuning); `semantic alone` = `SemanticIndex.SemanticSearch` top hits as symbols.
- *search*: the MCP `search` tool's files, in order, with `mode` lexical, hybrid, semantic.
- A hit counts when it is in the expected file and is the expected symbol, the unit holding it, or a member of an expected type. Search arms are scored by file.

**Metrics.** recall@5 (share of a query's expected symbols in the top 5, averaged) and MRR (first expected hit at any depth), in points. The tuning/held-out split is stratified by kind: within each kind, by ascending id, odd positions tune and even positions are held out (`Split`).

**Models.** All four assets in `p10/sem-assets` (sha256 in `SHA256SUMS`). The two pinned ones (blink-code, blink-8m) can go through `semantic enable --model-dir`; the potion assets have no pin in this build, so every model is embedded by the harness through `pipeline.EmbedRun`, the call the CLI makes. Check that the two paths agree: the CLI-enabled private-corpus index and the harness-embedded copy give the same digest, `96faf53a23e9884dda660955e0f037c09c77bbe763e6f817de1ec829dc9a9920` (155,267 rows).

## 2. Recall

#### Recall@5 / MRR, all queries

| corpus (queries) | model | context lexical | context hybrid | semantic alone (symbols) | search lexical | search hybrid | search semantic |
|---|---|---|---|---|---|---|---|
| GraphLume (80) | blink-code-16m-int8 | 40.6 / 37.2 | 43.1 / 38.6 | 44.4 / 38.3 | 37.5 / 35.0 | 52.5 / 46.1 | 51.2 / 43.8 |
| GraphLume (80) | potion-code-16m-v2-int8 | 40.6 / 37.2 | 43.1 / 40.1 | 45.0 / 39.2 | 37.5 / 35.0 | 58.8 / 49.5 | 57.5 / 47.0 |
| GraphLume (80) | blink-8m-int8 | 40.6 / 37.2 | 43.1 / 38.9 | 40.6 / 36.2 | 37.5 / 35.0 | 51.2 / 43.4 | 48.8 / 40.2 |
| GraphLume (80) | potion-base-8m-int8 | 40.6 / 37.2 | 43.1 / 38.0 | 42.5 / 37.4 | 37.5 / 35.0 | 50.0 / 44.3 | 51.2 / 42.2 |
| payment-platform (32) | blink-code-16m-int8 | 78.1 / 65.7 | 89.1 / 67.3 | 81.2 / 72.4 | 23.4 / 25.0 | 87.5 / 78.8 | 87.5 / 76.0 |
| payment-platform (32) | potion-code-16m-v2-int8 | 78.1 / 65.7 | 89.1 / 71.1 | 84.4 / 69.6 | 23.4 / 25.0 | 90.6 / 78.0 | 90.6 / 75.6 |
| payment-platform (32) | blink-8m-int8 | 78.1 / 65.7 | 89.1 / 69.6 | 71.9 / 70.3 | 23.4 / 25.0 | 85.9 / 80.8 | 85.9 / 76.3 |
| payment-platform (32) | potion-base-8m-int8 | 78.1 / 65.7 | 89.1 / 69.4 | 73.4 / 61.8 | 23.4 / 25.0 | 81.2 / 69.3 | 81.2 / 64.9 |
| private corpus (59) | blink-code-16m-int8 | 32.2 / 27.5 | 33.9 / 31.2 | 33.1 / 25.0 | 28.8 / 19.1 | 39.0 / 30.1 | 38.1 / 28.7 |
| private corpus (59) | potion-code-16m-v2-int8 | 32.2 / 27.5 | 33.9 / 31.0 | 25.4 / 21.2 | 28.8 / 19.1 | 35.6 / 27.7 | 28.8 / 23.6 |
| private corpus (59) | blink-8m-int8 | 32.2 / 27.5 | 32.2 / 29.5 | 30.5 / 25.5 | 28.8 / 19.1 | 37.3 / 28.7 | 33.9 / 29.5 |
| private corpus (59) | potion-base-8m-int8 | 32.2 / 27.5 | 32.2 / 26.3 | 23.7 / 21.7 | 28.8 / 19.1 | 33.9 / 24.1 | 33.9 / 29.0 |

#### Recall@5 by query kind (nl / ident)

| corpus (nl, ident) | model | context lexical | context hybrid | semantic alone | search lexical | search hybrid |
|---|---|---|---|---|---|---|
| GraphLume (50, 30) | blink-code-16m-int8 | 15.0 / 83.3 | 17.0 / 86.7 | 14.0 / 95.0 | 12.0 / 80.0 | 26.0 / 96.7 |
| GraphLume (50, 30) | potion-code-16m-v2-int8 | 15.0 / 83.3 | 17.0 / 86.7 | 14.0 / 96.7 | 12.0 / 80.0 | 36.0 / 96.7 |
| GraphLume (50, 30) | blink-8m-int8 | 15.0 / 83.3 | 17.0 / 86.7 | 10.0 / 91.7 | 12.0 / 80.0 | 22.0 / 100.0 |
| GraphLume (50, 30) | potion-base-8m-int8 | 15.0 / 83.3 | 17.0 / 86.7 | 12.0 / 93.3 | 12.0 / 80.0 | 20.0 / 100.0 |
| payment-platform (20, 12) | blink-code-16m-int8 | 67.5 / 95.8 | 85.0 / 95.8 | 75.0 / 91.7 | 0.0 / 62.5 | 82.5 / 95.8 |
| payment-platform (20, 12) | potion-code-16m-v2-int8 | 67.5 / 95.8 | 85.0 / 95.8 | 80.0 / 91.7 | 0.0 / 62.5 | 87.5 / 95.8 |
| payment-platform (20, 12) | blink-8m-int8 | 67.5 / 95.8 | 85.0 / 95.8 | 60.0 / 91.7 | 0.0 / 62.5 | 80.0 / 95.8 |
| payment-platform (20, 12) | potion-base-8m-int8 | 67.5 / 95.8 | 85.0 / 95.8 | 62.5 / 91.7 | 0.0 / 62.5 | 72.5 / 95.8 |
| private corpus (41, 18) | blink-code-16m-int8 | 4.9 / 94.4 | 7.3 / 94.4 | 4.9 / 97.2 | 9.8 / 72.2 | 14.6 / 94.4 |
| private corpus (41, 18) | potion-code-16m-v2-int8 | 4.9 / 94.4 | 7.3 / 94.4 | 0.0 / 83.3 | 9.8 / 72.2 | 9.8 / 94.4 |
| private corpus (41, 18) | blink-8m-int8 | 4.9 / 94.4 | 4.9 / 94.4 | 4.9 / 88.9 | 9.8 / 72.2 | 12.2 / 94.4 |
| private corpus (41, 18) | potion-base-8m-int8 | 4.9 / 94.4 | 4.9 / 94.4 | 2.4 / 72.2 | 9.8 / 72.2 | 7.3 / 94.4 |

**Ship criterion per surface and model** (gain = hybrid R@5 − lexical R@5; ident = the same on ident queries).

| surface | model | all queries: gains (GL, PP, private) | ident deltas | pass | held-out: gains | held-out ident | pass |
|---|---|---|---|---|---|---|---|
| search | blink-code-16m-int8 | +15.0, +64.1, +10.2 | +16.7, +33.3, +22.2 | yes | +22.5, +62.5, +0.0 | +13.3, +16.7, +11.1 | yes |
| search | potion-code-16m-v2-int8 | +21.2, +67.2, +6.8 | +16.7, +33.3, +22.2 | yes | +22.5, +62.5, +0.0 | +13.3, +16.7, +11.1 | yes |
| search | blink-8m-int8 | +13.8, +62.5, +8.5 | +20.0, +33.3, +22.2 | yes | +15.0, +62.5, −3.4 | +13.3, +16.7, +11.1 | yes |
| search | potion-base-8m-int8 | +12.5, +57.8, +5.1 | +20.0, +33.3, +22.2 | yes | +10.0, +56.2, −3.4 | +13.3, +16.7, +11.1 | yes |
| context | blink-code-16m-int8 | +2.5, +10.9, +1.7 | +3.3, +0.0, +0.0 | **no** | +2.5, +6.2, +3.4 | +0.0, +0.0, +0.0 | **no** |
| context | potion-code-16m-v2-int8 | +2.5, +10.9, +1.7 | +3.3, +0.0, +0.0 | **no** | +2.5, +6.2, +3.4 | +0.0, +0.0, +0.0 | **no** |
| context | blink-8m-int8 | +2.5, +10.9, +0.0 | +3.3, +0.0, +0.0 | **no** | +2.5, +6.2, +0.0 | +0.0, +0.0, +0.0 | **no** |
| context | potion-base-8m-int8 | +2.5, +10.9, +0.0 | +3.3, +0.0, +0.0 | **no** | +2.5, +6.2, +0.0 | +0.0, +0.0, +0.0 | **no** |

How to read the search pass: the bm25 search tool matches every word of a query, so a sentence-shaped query usually matches no file at all (payment-platform nl recall 0.0). Hybrid search answers those from meaning. The pass is real for the tool agents call, but most of the gain is filling empty answers, not reordering good ones. Search is also strong on `ident` queries (+16.7 to +33.3), because semantic hits rescue identifier queries whose words are spread over several lines.

**Why the context pack does not move.** The engine's lexical retrieval already counts distinct task terms and walks the graph, and the semantic signal enters only as (a) up to 4 seeds that need one corroborating task term and (b) a relevance weight on units something else found. On GraphLume, only 9 of 80 queries have an expected symbol in the semantic top 5 and not in the lexical top 5; the shipped hybrid recovers 2. The static models find few nl answers in the top 5 of 17k–155k symbols at all (semantic-alone nl recall: 14.0 on GraphLume, 4.9 on the private corpus for blink-code).

## 3. Which model

| model | mean R@5, search hybrid (GL, PP, private) | mean R@5, semantic alone (context) | private corpus: semantic alone / search hybrid |
|---|---|---|---|
| blink-code-16m-int8 | 59.7 | 52.9 | **33.1 / 39.0** |
| potion-code-16m-v2-int8 | 61.7 | 51.6 | 25.4 / 35.6 |
| blink-8m-int8 | 58.1 | 47.7 | 30.5 / 37.3 |
| potion-base-8m-int8 | 55.0 | 46.5 | 23.7 / 33.9 |

All four pass the search criterion and none passes the context criterion, so the criterion does not separate them. On the largest and only real third-party corpus, blink-code-16m-int8 leads on every arm; potion-code-16m-v2-int8 leads on GraphLume search by 6.3 points (5 queries) and on payment-platform by 3.1 (1 query). **Recommendation: keep blink-code-16m-int8 as the default.** The model-card claims in the pasted analysis were not re-measured; only the numbers above are.

## 4. Variants tried (context surface)

Principled variants, measured on all three corpora where marked; selection on the tuning half, reported on the held-out half (`Report` → "Selection on the tuning half").

- Seed count: `seeds0` (semantic only as a relevance tie-break, no seeds), `seeds2`, `seeds8`.
- Relevance weight of semantic similarity: `weight0`, `weightHalf`, `weight2x`.
- Admission: `solo1`, `solo3`, `solo5`, `solo3seeds8` — the top N semantic hits may seed with no corroborating task word (new knob `Thresholds.SemanticSoloRank`, default 0 = the two-signal rule unchanged).
- Rank-level fusion, computed after the fact from the two ranked lists (not an engine change): weighted RRF of the pack order and the semantic list, with the shipped shape weights, equal weights, lexical 2× and lexical 4×, and of the hybrid pack with semantic at lexical 2×.

#### Context variants, blink-code-16m-int8: R@5 all (tuning half / held-out half)

| arm | GraphLume | payment-platform | private corpus |
|---|---|---|---|
| lexical | 40.6 (41.2 / 40.0) | 78.1 (78.1 / 78.1) | 32.2 (33.3 / 31.0) |
| hybrid | 43.1 (43.8 / 42.5) | 89.1 (93.8 / 84.4) | 33.9 (33.3 / 34.5) |
| hybrid:seeds0 | 43.1 (43.8 / 42.5) | 82.8 (87.5 / 78.1) | 33.9 (33.3 / 34.5) |
| hybrid:weight2x | 44.4 (46.2 / 42.5) | 82.8 (81.2 / 84.4) | 33.9 (33.3 / 34.5) |
| hybrid:solo3 | 43.1 (43.8 / 42.5) | 92.2 (93.8 / 90.6) | 33.9 (33.3 / 34.5) |
| fuse:lexical+semantic:shape | 41.2 (40.0 / 42.5) | 89.1 (87.5 / 90.6) | 32.2 (36.7 / 27.6) |
| fuse:lexical+semantic:equal | 42.5 (42.5 / 42.5) | 89.1 (87.5 / 90.6) | 32.2 (36.7 / 27.6) |
| fuse:lexical+semantic:lex2x | 45.6 (46.2 / 45.0) | 89.1 (87.5 / 90.6) | 33.9 (36.7 / 31.0) |
| fuse:lexical+semantic:lex4x | 43.1 (43.8 / 42.5) | 89.1 (87.5 / 90.6) | 32.2 (33.3 / 31.0) |
| fuse:hybrid+semantic:lex2x | 43.8 (47.5 / 40.0) | 89.1 (87.5 / 90.6) | 33.9 (36.7 / 31.0) |
| hybrid:seeds2 | 43.1 (43.8 / 42.5) | 89.1 (93.8 / 84.4) | not run |
| hybrid:seeds8 | 43.1 (43.8 / 42.5) | 89.1 (93.8 / 84.4) | not run |
| hybrid:weight0 | 40.6 (41.2 / 40.0) | 82.8 (87.5 / 78.1) | not run |
| hybrid:weightHalf | 43.1 (43.8 / 42.5) | 89.1 (93.8 / 84.4) | not run |
| hybrid:solo1 | 43.1 (43.8 / 42.5) | 92.2 (93.8 / 90.6) | not run |
| hybrid:solo5 | 43.1 (43.8 / 42.5) | 92.2 (93.8 / 90.6) | not run |
| hybrid:solo3seeds8 | 43.1 (43.8 / 42.5) | 92.2 (93.8 / 90.6) | not run |

The private corpus ran the three variants that moved GraphLume or payment-platform, plus every fusion arm (the fusion arms cost no extra pack).

Selected on the tuning half and judged on the held-out half (blink-code-16m-int8): `fuse:hybrid+semantic:lex2x`, held-out gains GL +0.0, PP +12.5, private +0.0 — **fails**. For the other models the selected arm also fails on held-out (blink-8m `fuse:lexical+semantic:lex2x`: −3.4 private, +2.5 GL; potion-code `fuse:lexical+semantic:lex2x`: +2.5 GL; potion-base `solo3`: +2.5 GL). **No retrieval change is adopted.** `SemanticSoloRank` stays at 0; it is committed only so the variant numbers above can be reproduced.

## 5. Speed and size (private corpus unless noted)

| measure | value | conditions |
|---|---|---|
| `semantic enable` (CLI, `--model-dir`) | 3.99 s wall, 2.86 s user; 155,267 symbols embedded in 3.86 s (≈ 40k symbols/s, including SQLite writes) | load ≈ 8.8 |
| Harness `EmbedRun`, first pass | 4.12 s for 155,267; GraphLume 17,036 in 0.31–0.47 s | load 4–9 |
| index + resolve, semantic **off** | index 117.7 s, resolve 747.2 s (SCIP indexers dominate), total 864.9 s; peak RSS 1.11 GB / 6.55 GB | load ≈ 6 |
| index + resolve, semantic **on** | index 105.9 s, resolve 678.8 s, total 784.7 s; peak RSS 1.14 GB / 6.08 GB; afterwards `semantic status` reports 155,267 of 155,267 vectors current | load ≈ 4–6; one run each, so the −9.3 % difference is noise, not a speed-up |
| Vector storage | 155,267 vectors, 48.6 MiB, 328 B each (`semantic status`) | |
| Semantic query (`SemanticSearch`, k = 50), 200 queries | p50 1.97 ms, p95 2.19 ms, max 350.8 ms (first query loads the sign bits) | load ≈ 4.5 |
| `search` hybrid, 200 queries | p50 9.52 ms, **p95 18.23 ms**, max 23.76 ms | after the fix below |
| `search` hybrid, before the fix | p50 94.37 ms, p95 108.45 ms | load ≈ 8 |
| `search` lexical, 200 queries | p50 6.50 ms, p95 15.02 ms | |
| `context` pack hybrid vs lexical, 200 queries | p50 298.5 vs 299.2 ms; p95 523.8 vs 502.2 ms | the pack, not semantic search, is the cost |
| `semantic enable` peak RSS | 455 MB | |

**Fix (committed):** `registry.SymbolsByIDs` took 81 ms per call on the private corpus because, with `ANALYZE` statistics, SQLite chose `idx_symbols_fqn`/`idx_symbols_name` for `index_run_id = ?` and walked every symbol of the run instead of probing the 100 ids by primary key. The run filter is now `+s.index_run_id` (also in `Embeddings`); 81 ms → 0.24 ms per call, test `TestEmbeddingLookupsProbeByPrimaryKey` (failed before the fix). Rankings are unchanged.

## 6. Determinism

| check | result |
|---|---|
| GraphLume embeddings, darwin/arm64, two fresh copies | `1df07108f3224fcb5adcc9b98e7a07cc54f20f613938af5133515e3830a8fe48` both (17,036 rows) |
| same, darwin/amd64 (Rosetta) | `1df07108…a8fe48` |
| same, linux/amd64, built and run inside `golang:1.26.11`, `--cpus 2`, `--network none` | `1df07108…a8fe48` |
| private corpus, CLI `semantic enable` vs harness after a model switch | `96faf53a…9a9920` both |
| rankings, two harness runs (GL and PP, 4 models, 12 arms each) | identical scores and top-10 lists |
| `TestHybridFusionDeterministicUnderShuffle` (50 shuffles) | passes in `go test -race ./internal/context/` |

The dump is `symbol_embeddings` in symbol order: id, text hash, scale bits, int8 vector, sign bits (`TestEmbeddingDump`). The cross-arch check runs the same index file on each platform, so it tests the embedding arithmetic, not parse order.

## 7. Gate misses and findings

1. **Recall gate, context surface: FAIL** for every model and every variant on held-out queries. Best held-out GraphLume gain +2.5; private corpus +3.4 at most. The plan says that if the gate fails the feature stays behind `--experimental`; that decision depends on which surface the owner takes the gate to mean. The search surface passes.
2. **The search pass is mostly empty answers filled.** bm25 search matches every query word, so prose queries usually return nothing (payment-platform nl 0.0, GraphLume nl 12.0). A bm25 baseline with OR semantics was not measured and would narrow the gap.
3. **Query p95 was missed before the fix** (hybrid search 108 ms). Fixed in this slice; 18.2 ms after, which is close to the 20 ms budget with lexical search alone at 15.0 ms.
4. **Static models are weak on paraphrased tasks at this scale:** nl semantic-alone recall@5 is 14.0 (GraphLume) and 4.9 (private corpus) for blink-code. Semantic search mainly helps identifier-shaped queries (ident semantic-alone 95.0 and 97.2).
5. **Small samples:** 5 points is 4 GraphLume queries, 3 private-corpus queries and 2 payment-platform queries; several variant differences are one or two queries.
6. Not reached: rankings across 50 shuffled *inputs* at the harness level (the unit test covers fusion); `BenchmarkEmbedSymbol`/`BenchmarkHybridQuery100k` were not rerun in this slice.

## 8. Exact commands

Paths: `P=…/scratchpad/p10`, `EV=$P/sem-eval`, scripts in `$P/sem-tools/s8`.

```sh
# binaries (from the worktree)
cd $P/sem
CGO_ENABLED=0 GOARCH=arm64 go build -o $EV/bin/graphlume-arm64 ./cmd/graphlume
GOARCH=arm64 go test -c -o $EV/bin/eval-arm64.test ./internal/semantic/eval/

# corpora
rsync -a --exclude .graphlume $P/sem/ $EV/gl/
cp -R $P/sem/fixtures/payment-platform $EV/pp
rsync -a --exclude .graphlume $P/pulse-snap2/ $EV/corpus3/

# init + index + resolve, semantic off (isolated HOME, GRAPHLUME_OFFLINE=1), timed with /usr/bin/time -l
sh $P/sem-tools/s8/prep.sh $EV/bin/graphlume-arm64 $EV/pp $EV/logs/pp-off
sh $P/sem-tools/s8/prep.sh $EV/bin/graphlume-arm64 $EV/gl $EV/logs/gl-off
sh $P/sem-tools/s8/prep.sh $EV/bin/graphlume-arm64 $EV/corpus3 $EV/logs/c3-off1
cp $EV/corpus3/.graphlume/index.db $EV/db/c3-eval.db

# recall harness, four models each (fresh index copy per model; REUSE=1 re-embeds one copy in turn)
S=$P/sem/internal/semantic/eval/testdata
sh $P/sem-tools/s8/run_eval.sh payment-platform $EV/pp/.graphlume/index.db $S/payment-platform.json $EV/results/r2 all
sh $P/sem-tools/s8/run_eval.sh graphlume $EV/gl/.graphlume/index.db $S/graphlume.json $EV/results/r2 all
REUSE=1 sh $P/sem-tools/s8/run_eval.sh corpus3 $EV/db/c3-eval.db $EV/corpus3.json $EV/results/r2 seeds0,weight2x,solo3
GRAPHLUME_EVAL_RESULTS=$EV/results/r2 GRAPHLUME_EVAL_REPORT=$EV/results/r2-report.md \
  go test ./internal/semantic/eval/ -run TestRecallReport -count=1

# private query set checked against the corpus
GRAPHLUME_EVAL_QUERIES=$EV/corpus3.json GRAPHLUME_EVAL_SET_ROOT=$EV/corpus3 \
  go test ./internal/semantic/eval/ -run TestQuerySetNamesDeclaredSymbols -count=1

# semantic enable on the private corpus (HOME=$EV/home-on, GRAPHLUME_CONFIG_HOME=$EV/home-on/cfg, GRAPHLUME_OFFLINE=1)
cd $EV/corpus3 && /usr/bin/time -l $EV/bin/graphlume-arm64 semantic enable --model-dir $P/sem-assets
$EV/bin/graphlume-arm64 semantic status

# latency, 200 queries
GRAPHLUME_EVAL_DB=$EV/corpus3/.graphlume/index.db GRAPHLUME_EVAL_MODEL=$P/sem-assets/blink-code-16m-int8.glsm \
GRAPHLUME_EVAL_LATENCY_QUERIES=$EV/corpus3.json,$S/graphlume.json,$S/payment-platform.json \
  $EV/bin/eval-arm64.test -test.run TestQueryLatency -test.v

# index + resolve with semantic on (consent in $EV/home-on)
sh $P/sem-tools/s8/prep-on.sh $EV/bin/graphlume-arm64 $EV/corpus3 $EV/logs/c3-on1

# determinism
GRAPHLUME_EVAL_DUMP_DB=<copy of $EV/gl/.graphlume/index.db> GRAPHLUME_EVAL_MODEL=$P/sem-assets/blink-code-16m-int8.glsm \
  $EV/bin/eval-dump-arm64.test -test.run TestEmbeddingDump -test.v      # twice, and with the darwin/amd64 build
sh $P/sem-tools/s8/docker_dump.sh   # linux/amd64 inside golang:1.26.11, --cpus 2, no network
```

Logs: `$EV/logs` (`c3-off1.*`, `c3-on1.*`, `c3-enable.log`, `c3-latency.log`, `c3-latency-fixed.log`, `docker-dump.log`, `eval-*.log`). Per-query results: `$EV/results/r2/*.json`; full table: `$EV/results/r2-report.md`.
