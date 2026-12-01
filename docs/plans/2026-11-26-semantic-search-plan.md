# Opt-in local semantic search: plan, implementation and test cases

**Date:** 2026-11-26

**Branch:** `feature/semantic-search`, cut from `remediation/a33fc3e`; rebased onto it once the v1.0.1 workflow finishes.

**Release:** decided by the recall gate (§8). If that gate fails, the feature does not ship as on-by-consent and stays behind `--experimental`.

## 1. Problem and goal

**What exists:**
- `context`, `search` and prompt grounding use SQLite FTS5 with bm25, ranked by distinct-term coverage and then expanded over the graph.
- Identifiers are split before indexing (`handleCallback` becomes `handle callback`).

**The gap is vocabulary.** "Where do we charge the card" should find `capturePayment`, but the two share no word.

**Goal:**
- Close that gap with a local, pure-Go, opt-in embedding model.
- Use it only to find seed symbols. Everything reached from a seed comes from the graph with its own edge confidence.

## 2. Invariants (non-negotiable)

1. **No network by default.** The model is fetched only on explicit consent: a terminal prompt answered yes, `--yes`, `--semantic`, or `semantic enable`. A repository's `.graphlume.yml` can never enable it.
2. **No agent can trigger a download.** No MCP tool enables semantic search or fetches a model.
3. **Discovery, not confidence.** A semantic hit is a discovery mode (`discovery_mode: semantic_seed`). It is never a confidence tier and never `exact`.
4. **Pure Go, CGO off.** The default build cross-compiles as today. The model weights are not embedded in the binary.
5. **Deterministic.** Vectors and rankings are byte-identical across runs and across amd64/arm64.
6. **Fail open.** A missing, corrupt or mismatched model means one diagnostic, then lexical-only results. Never an error that blocks `index`, `context` or `search`.
7. **Schema discipline.** Every new table ships with a migration, a schema_version bump and up/down tests.
8. **Measured numbers only.** Every quality or speed claim cites a run on a named corpus.

## 3. Model choice

**Default: a static (Model2Vec-style) embedding model trained on code.** The choice is `minishlab/blink-code-16M`, pinned at upstream commit `2ffade466e57c827b49480cdb20aa69569467f6d`. It replaces the earlier choice, potion-code-16M-v2.
- **License:** MIT.
- **Shape:** 62,500 × 256, uncased BERT WordPiece with 4 added tokens, normalize = true.
- **Size:** float32 source 64 MB; our int8 asset is about 16–17 MB.
- **Provenance:** distilled from CodeRankEmbed, then contrastive training with mined hard negatives and weight averaging.
- **Results on its model card (nDCG@10):**

  | Benchmark | blink-code-16M | BM25 alone | potion-code-16M-v2 |
  |---|---|---|---|
  | CoIR mean | 46.82 | 42.31 | 40.67 |
  | CodeSearchNet | 53.59 | 40.86 | 46.34 |
  | Text2SQL | 55.45 | 24.94 | 44.12 |
  | RTEB(Code) | 34.67 | 29.90 | 29.21 |
  | CodeEditSearch | 49.58 | 44.39 | 46.50 |

  Combined with BM25 (min-max fusion): CoIR 49.36, CodeEditSearch 54.71.
- **Caveats on the card:**
  - It claims "better on every benchmark", but CosQA is 24.34 against 24.39 for potion-code-16M-v2, and BM25 still wins some CoIR tasks.
  - The potion-code-16M-v2 page itself lists CoIR 39.08 and says nothing about being superseded.
- **Why we convert from float32 instead of using the upstream int8 variant:** the upstream variant does not document its quantisation scales. Converting ourselves keeps our per-row int8 + scale scheme and lets us check parity against the float32 reference.
- **Eval compares all four** on our corpora:
  - blink-code-16M (default);
  - potion-code-16M-v2 (`e9d2a44`);
  - blink-8M (`593ed55`): a 30k-vocabulary general-English static model trained contrastively, about 8 MB as an asset. It is the small fallback, and its card has no CoIR numbers.
  - potion-base-8M (`bf8b056`).

  The recall gate in §8 decides; the card numbers do not.
- **License and provenance (checked 2026-11-27):**
  - **The weights:** MIT, per the blink-code-16M card metadata at `2ffade4`. The Hugging Face repository contains **no LICENSE file**, and the card names **no copyright holder** for the weights; it credits the Minish team, Stephan Tulkens and Thomas van Dongen.
  - **The model2vec library:** its LICENSE reads "Copyright (c) 2024 Thomas van Dongen", but it covers the library, not the weights.
  - **What ships with the asset:** the full MIT text, the upstream declaration, the attribution, and the repository URL and commit. **No invented copyright line.**
  - **Upstream sources:** the teacher CodeRankEmbed is MIT on its card, and the cornstack datasets are Apache-2.0.
  - **blink-8M is eval-only and never hosted:** one of its training datasets (lightonai/embeddings-pre-training-curated) is marked "not openly licensed" on its card.
- **Vector size, measured:** 328 B per symbol: 256 int8, 32 B of sign bits, an 8 B scale and a 32 B text hash. The 288 B figure stated earlier was wrong.
- **How embedding works:** WordPiece-tokenise, look up each token's row, average, L2-normalise.
- **Cost:** about 100 lines of Go plus a tokenizer, and microseconds per symbol.
- **Reference parity:** the `model2vec` 0.7.0 and `tokenizers` 0.22.2 Python packages are used only to generate golden tokenisations and vectors. The Go implementation must match them; Python is never needed at test time.

**Why not a transformer by default:**
- MiniLM or BGE in pure Go likely costs milliseconds per symbol. That is minutes of extra indexing on a 500k-symbol repository, plus `watch` CPU.
- The ONNX runtime requires CGO.

**Kept open:** an `Embedder` interface, so a transformer backend can be added if §8 shows the static model is not good enough.

**Asset format `glsm/1`** (GraphLume static model), produced by a pure-Go converter at `scripts/release/semanticmodel`:
- **Converter input:** upstream `model.safetensors` and `tokenizer.json` at a pinned upstream commit.
- **Asset contents:** a JSON header (`model_id`, upstream repo and commit, dim, vocab size, normaliser settings, license), then the vocabulary, then an int8 row matrix with a float32 scale per row.
- **Size:** about 8 MB, against about 30 MB for the float32 source.
- **Determinism:** the converter is deterministic. Anyone can rebuild the asset and compare SHA-256.

## 4. Distribution, consent and opt-in at any time

**Hosting:**
- An immutable release tag, `models-v1`, on `sutrakam/graphlume`, holding asset `potion-base-8m-int8.glsm` and its LICENSE.
- The binary pins the URL, SHA-256, size and model ID.
- Publishing the asset is an origin action, done only when the owner asks. Until then, every test runs against `httptest`.

**Download path:**
- Reuse the indexer provisioning download: resume, temp file, SHA-256 verify, atomic rename.
- The cache is the same per-user cache as the indexers.

**Overrides:**
- `GRAPHLUME_MODEL_MIRROR` points at a base URL; the checksum still applies.
- `--model-dir DIR` points at pre-seeded weights for air-gapped machines.
- `GRAPHLUME_OFFLINE=1` means never touch the network; the cache only, and fail clearly otherwise. It is honoured by indexer provisioning too.

**Consent:** recorded in user config (YAML), never in the repository:
```yaml
semantic:
  enabled: true
  model: potion-base-8m-int8
  consented_sha256: <pinned sha>
  max_symbols: 300000
```
A change of pinned SHA-256 in a new GraphLume version asks again (or, under `--yes`, accepts the new pinned asset).

| Surface | Behaviour |
|---|---|
| `init --all` (terminal) | Wizard step naming the model, size, source and SHA-256. Defaults to yes. |
| `init --all --yes` (no terminal) | Downloads: it is small, pinned and verified, the same class as the indexers `--yes` accepts. |
| `init --all` (no terminal, no `--yes`) | Skips, printing one line saying how to enable it. No network. |
| `init --semantic` | Downloads with no prompt; the flag is the consent. |
| `init --all --no-semantic` | Everything except the model. |
| `semantic enable [--yes] [--model-dir DIR]` | Opt in at any time. Download if needed, verify, record consent, embed the existing index without re-indexing. |
| `semantic status [--json]` | Enabled or not, model and source, embedded and eligible counts, vector bytes, whether vectors are current with the index run. |
| `semantic disable [--purge-model]` | Clears consent and deletes vectors. `--purge-model` also removes the cached model. |
| Repo `.graphlume.yml` `semantic:` key | Ignored, with a warning: a clone never enables a download. |

## 5. Storage

**Migration `0002_semantic.sql`** (schema_version 1 → 2):

```sql
CREATE TABLE symbol_embeddings (
  symbol_id INTEGER PRIMARY KEY REFERENCES symbols(id) ON DELETE CASCADE,
  text_hash BLOB NOT NULL,     -- sha256 of the embedded text
  scale     REAL NOT NULL,     -- int8 dequantisation factor
  vec_int8  BLOB NOT NULL,     -- dim bytes
  vec_bin   BLOB NOT NULL      -- dim/8 bytes, sign bits, for the Hamming shortlist
);
CREATE TABLE semantic_meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);  -- model_id, dim, sha256, run_id
```

The real foreign key and cascade semantics follow how `symbols` rows are replaced on re-index; the implementer checks this.

**What gets embedded:**
- **Eligible symbols:** functions, methods, types, classes, interfaces and route handlers.
- **Capped:** at `max_symbols`. Above the cap it is exported/top-level first, and `status` names the cap.
- **The text:** split name + split container + signature + first doc line.
- **Incremental:** only symbols whose `text_hash` changed are re-embedded.
- **Model change:** a different `model_id` or SHA-256 in `semantic_meta` invalidates every vector.

**Locking and snapshots:**
- Writes happen under the existing index lock, in the same write path as resolve and incremental, so readers never see a half-embedded run.
- Snapshot `VACUUM INTO` carries the vectors.

## 6. Retrieval

1. Embed the query: split identifiers, WordPiece, average, normalise, quantise.
2. **Shortlist:** Hamming distance on `vec_bin`, keeping the top 200, with a stable tie-break on `symbol_id`.
3. **Re-rank:** int8 dot product, accumulated as integers, keeping the top K.
4. **Fuse:** weighted RRF exactly as specified in **§11 (addendum, authoritative)**: integer scores, weights by query shape, structural multiplier, no confidence changes. Summary: reciprocal rank fusion (k = 60) with the bm25 list. Agent query expansion (`expand`) is a separate signal; see **§12 (authoritative)**.
   - Results found only by semantic search are tagged `semantic_seed`.
   - Seeds then expand over graph edges exactly as lexical seeds do.
   - The admission test (§`retrieve.go` `admit`) treats a semantic seed as one corroborating signal, not two.
5. **Wiring:**
   - `context` retrieval;
   - MCP `search` gains `mode: lexical|hybrid|semantic`, with the default `hybrid` when enabled and `lexical` otherwise;
   - prompt grounding.
6. **Speed budget:** query p95 ≤ 20 ms on the pulse snapshot. Measured, never asserted.

## 7. Implementation slices

| # | Slice | Files (expected) |
|---|---|---|
| S1 | `glsm/1` format, loader, WordPiece tokenizer, static embedder, int8/bin quantisation, deterministic maths | `internal/semantic/` |
| S2 | Converter (pure Go safetensors reader) and model registry pin | `scripts/release/semanticmodel/`, `internal/semantic/registry.go` |
| S3 | Download via the provisioning path, mirror, offline, model-dir, cache, purge | `internal/indexer` (shared download), `internal/semantic/fetch.go` |
| S4 | Consent in user config; repo-config refusal | `internal/config` |
| S5 | Migration 0002, embedding writer in pipeline and incremental, meta and invalidation, cap | `internal/store/migrations`, `internal/pipeline`, `internal/registry` |
| S6 | Shortlist, re-rank and fusion in `context`, `search` and grounding | `internal/context`, `internal/mcp/search.go` |
| S7 | CLI: `init --semantic/--no-semantic`, `--all` wizard step, `semantic enable/disable/status`; `status` line; docs | `internal/cli`, docs |
| S8 | Query sets and recall harness; benchmarks | `internal/semantic/eval`, scratchpad corpora |

## 8. Gates (feature-specific, in addition to gates 1–8 of the v1.0.1 plan)

**Recall gate (ship criterion):**
- Query sets of natural-language task → expected symbols:
  - GraphLume itself, ≥ 60 queries, in the repo;
  - fixtures/payment-platform, ≥ 30, in the repo;
  - pulse, ≥ 50, in the scratchpad only and never committed.
- Measure recall@5 and MRR for bm25 alone, semantic alone, and hybrid.
- **Ship if:** hybrid recall@5 ≥ bm25 + 5 points on at least two corpora, **and** no corpus loses more than 1 point on its identifier-style queries.

**Speed and size gates:**
- embedding throughput;
- `semantic enable` wall time on pulse;
- index-time overhead ≤ 10% of `index` + `resolve` on pulse;
- query p95 ≤ 20 ms;
- vector bytes per symbol;
- peak RSS.

**Determinism gates:**
- the same asset and repository give identical `symbol_embeddings` bytes on darwin/arm64 and linux/amd64 (the Docker mirror);
- rankings are identical across 50 shuffled-input runs.

## 9. Test cases

**Consent and network:**
- `TestInitNonInteractiveDefaultsOffAndMakesNoRequest`: no terminal, no `--yes`. The `httptest` server sees 0 requests.
- `TestInitAllYesDownloadsPinnedModel`: verify, atomic rename, consent recorded in user config only.
- `TestInitAllNoSemanticSkipsModel`.
- `TestInitSemanticRejectsBadChecksum`: one corrupt byte. The temp file is removed, consent is not recorded, and the exit is non-zero for `--semantic` but zero for `--all` (warn and continue).
- `TestSemanticDownloadResumesAfterCut` and `TestSemanticDownloadCancelledLeavesNoPartial`.
- `TestOfflineUsesCacheAndNeverDials` and `TestOfflineWithoutCacheFailsClearly`.
- `TestMirrorOverrideStillVerifiesChecksum`.
- `TestModelDirAirGapped`.
- `TestRepoConfigCannotEnableSemantic`: `.graphlume.yml` sets `semantic.enabled: true`. It is ignored with a warning, and no request is made.
- `TestNoMCPToolCanEnableSemantic`: walks every registered tool.
- `TestPinnedShaChangeAsksAgain`.

**Opt in and out at any time:**
- `TestSemanticEnableOnExistingIndexEmbedsWithoutReindex`: the run ID is unchanged and the counts match the eligible symbols.
- `TestSemanticDisableDropsVectorsAndConsent`, plus `--purge-model` removing the cache.
- `TestSemanticStatusReportsStaleVectors`: after an index change before re-embedding.
- `TestEnableTwiceIsIdempotent`.

**Correctness and determinism:**
- `TestWordPieceMatchesReference`: golden tokenisations from the upstream tokenizer, checked in as test data; no Python at test time.
- `TestGLSMRoundTripAndHeaderValidation`: bad magic, wrong dim, truncated matrix, huge declared sizes are refused (with a fuzz target).
- `TestQuantisationBoundsAndSymmetry`.
- `TestEmbeddingBytesIdenticalAcrossRuns`, plus the cross-arch check in the Linux mirror gate.
- `TestHybridFusionDeterministicUnderShuffle` (50 runs).
- `TestSemanticSeedIsDiscoveryModeNotConfidence` and `TestSemanticNeverClaimsExact`.
- `TestIncrementalReembedsOnlyChangedText`.
- `TestModelChangeInvalidatesAllVectors`.
- `TestMaxSymbolsCapPrefersExportedAndIsReported`.

**Fail-open:**
- `TestMissingModelFallsBackToLexicalWithOneDiagnostic`.
- `TestCorruptCachedModelFallsBack`.
- `TestDimMismatchBetweenMetaAndModelFallsBack`.

**Schema:**
- `TestMigration0002UpDown`.
- `TestSymbolDeleteCascadesEmbedding`.
- `TestSnapshotCarriesVectors`.
- `TestOldBinaryRefusesNewerSchemaClearly`, if the store already has this behaviour; otherwise it is documented.

**Concurrency and edge cases:**
- `semantic enable` racing `index`, `watch` and `serve`: no deadlock, bounded wait on the index lock, readers never see a half-written run (`-race -count=20`).
- Kill -9 during embedding, then recovery.
- An empty repository, a repository with no eligible symbols, non-UTF-8 identifiers, 10k-character doc lines, and a query of only stopwords or only punctuation.
- A query of 100 KB (it is capped).

**Speed:** `BenchmarkEmbedSymbol`, `BenchmarkHybridQuery100k` and `BenchmarkShortlist`, each reported against the §8 budgets.

## 10. Risks

| Risk | Mitigation |
|---|---|
| Static model recall is too weak on code vocabulary | The §8 gate decides. Fallback: the transformer backend behind the same interface in a later version. |
| Vector size on very large repositories | `max_symbols` cap; 256 B + 32 B per symbol; reported in `status`. |
| Upstream license or provenance | Pinned upstream commit, license shipped in the asset, deterministic converter. |
| Asset not yet published | Tests use `httptest`. Publishing `models-v1` is an explicit owner action. |
| Conflict with the in-flight v1.0.1 workflow | Separate branch and worktree; rebase after the workflow finishes. |

## 11. Addendum: weighted RRF fusion (supersedes §6 step 4 where they differ)

This section is adapted from an external hybrid-RRF spec and corrected against GraphLume's invariants.

**Scope.** Fusion merges only the **seed candidate lists**:
- name matches (`findSeeds`);
- bm25 lexical hits (`searchLexical` / `addLexicalSeeds`), mapped to symbols with the existing best-unit-per-file rule;
- semantic hits;
- a graph-proximity list.

The admission test (`admit`, counted distinct-term evidence) and graph expansion stay as they are. `bench fixtures/bench/payment.yml --fail-on-regression` must still pass.

**Package.** `internal/search/rrf.go`. This is below `context` in the layering, so `tests/architecture` must pass.

**Score.** For each candidate `d`:

  `score(d) = (Σ_m  W_m · S / (k + rank_m(d))) · β(d) / B`

- **Integers only:** integer arithmetic (int64), with `S = 10^9`, `k = 60`, and weights and β stored as integer per-mille (`W_m`, `β` in 0..2000, `B = 1000`).
- **Signals:** `m ∈ {name, lexical, semantic, graph}`, with `rank_m` 1-based. An absent signal contributes 0.
- **Bounded:** each list is capped at N = 100 candidates per signal before fusion.

**Weights by query shape:**
- **Detection:** a deterministic shape detector.
  - `ident`: the query has a camelCase, snake_case or `pkg.Func` token, or a file path.
  - `nl`: prose with no code tokens.
  - `mixed`: anything else, or semantic search disabled (semantic weight 0).
- **Tuning:** the external spec's values (ident 1.5/0.5/1.0, nl 0.7/1.4/0.9, mixed 1.0/1.0/0.8 for lex/sem/graph) are **starting points only**. Eval (§8) tunes them on the tuning half of the query sets and reports the held-out half. The shipped values are the held-out winners, committed with their numbers.

**Structural multiplier β(d):** starts at 1000 and is clamped to [250, 1250].

| Adjustment | When |
|---|---|
| +150 | `d` is in the working-tree diff, or one CALLS hop from it (reuses the handoff diff mapping) |
| +100 | `d` is exported **and** has at least one resolved inbound edge |
| −350 | `d` is deprecated by an explicit marker (`@Deprecated`, `// Deprecated:`, `@deprecated` JSDoc, `warnings.deprecated`), or is dead **only** as proven by `capability/deadcode` at compiler-proven confidence |
| −500 | `d` is in a vendored or generated path that is still indexed (`vendor/`, `third_party/`, `node_modules/`, a generated-file header) |

**Do not penalise a symbol for having no callers.** An empty caller list means unresolved, not absent.

**Determinism:**
- Exact integer comparison, then the tie-break `(exact_name_match DESC, is_exported DESC, file_path ASC, start_line ASC, symbol_id ASC)`.
- `sort.SliceStable` over an input pre-sorted by `symbol_id`.
- No float epsilon. Map iteration never reaches the output.

**Output and confidence:**
- Each fused result carries `discovery_mode` (the signals that found it), `signal_ranks` (a map, encoded with sorted keys) and `structural_multiplier`.
- **Fusion never assigns or changes a confidence.** Search rank is relevance, not proof. Every graph-reached result keeps its own edge confidence, and `exact` remains compiler-only.

**Not adopted from the external spec:**
- `assignConfidence`, which gave `exact` for a name match and `high` for two agreeing signals;
- a centrality ranking, which biases results toward hub utilities;
- the reachability-based dead-code penalty;
- a float epsilon comparator, which is non-transitive.

**Tests (added to §9):**
- `TestRRFConsensusBeatsSingleSignalOutlier`: A is #1 in semantic only; B is #2 in lexical and in graph. B ranks first.
- `TestRRFDegradesWithoutSemantic`: no NaN or panic; the ordering equals lexical + graph fusion.
- `TestRRFVendoredPenalty`: of two otherwise identical candidates, the one under `vendor/` ranks second.
- `TestRRFNoCallersIsNotPenalised`: a symbol with no resolved callers gets β = 1000.
- `TestRRFNeverSetsConfidence`: fused output has no confidence field, and graph results keep their edge confidence.
- `TestRRFDeterministicUnderShuffle`: 50 shuffled inputs give byte-identical JSON, including all-equal scores.
- `TestQueryShapeDetector`: golden cases for ident, nl and mixed, including unicode and paths.
- `TestWorkingDiffBoostUsesHandoffMapping`.
- **Benchmark:** fusion of 4 × 100 candidates in ≤ 0.2 ms.

## 12. Addendum: agent query expansion (no model, no network)

**Purpose.** The calling agent's LLM already knows that "charge the card" is likely `capture`, `payment`, `billing` or `settle`. GraphLume accepts those guesses as an extra, lower-weight lexical signal.

**What makes this different from §3–§6:**
- **It works with semantic search off,** with no model, no consent step and no network.
- **It is deterministic** for a given input.
- **It is the default path for every user.** Local embeddings remain the opt-in signal for repository-specific names that the agent cannot guess.

**Surface:**
- **The parameter:** MCP `search`, `context` and `prompt` grounding (and the matching CLI `--expand a,b,c` flags) accept `expand: [string]`. These are terms the agent believes the code may use.
- **Validation:**
  - at most 12 terms;
  - each term 2–64 characters;
  - identifier-like text only (letters, digits, `_ . - /`);
  - duplicates and terms already in the query are dropped;
  - every term goes through the existing `SplitIdentifier`/stopword path and `sanitiseFTS`, so no FTS syntax injection.

  Invalid terms are dropped with a note, never a failure.
- **Tool descriptions:** `search` and `context` gain one sentence: for vague or plain-English tasks, pass 3–8 likely identifier names in `expand`. The text is kept short; the token cost of the descriptions is measured and stays within the profile budget test.
- **Profiles:** `expand` is a parameter, not a new tool, so the `compact` and `minimal` tool counts are unchanged.

**Ranking:**
- Expansion hits form their own signal, `agent_expansion`, in the §11 weighted RRF.
- **Weight:** below the user's own lexical terms. Starting value 0.6× lexical; Eval tunes it on the tuning half and reports on the held-out half.
- **Admission:** an expansion term counts as **half** a distinct-term match in `admit`. A file matched only by expansion terms needs two of them, or a graph connection to another seed, to be admitted. This preserves the payment-fixture protection against single-word decoys.
- **Output:**
  - every result found only through expansion carries `discovery_mode: agent_expansion`;
  - the expansion terms that matched are listed in the result's evidence;
  - **no confidence is assigned or changed**.
- **Precedence:** when the agent passes `expand` and semantic search is enabled, both signals fuse. Neither overrides the other.

**No MCP sampling.** It is deprecated in protocol 2026-07-28 (SEP-2577). GraphLume never calls an LLM API itself, and never holds a model API key.

**Tests (added to §9):**
- `TestExpandTermsValidatedAndCapped`: over-long, non-identifier, duplicate and FTS-operator terms (`OR`, `NEAR`, `*`, quotes) are dropped with a note.
- `TestExpandCannotInjectFTSSyntax`: a fuzz target over arbitrary `expand` strings.
- `TestExpansionOnlyHitIsDiscoveryModeAgentExpansion` and `TestExpansionNeverSetsConfidence`.
- `TestExpansionSingleTermDecoyNotAdmitted`: the payment-fixture marketing decoy is not admitted on one expansion term.
- `TestExpansionWorksWithSemanticDisabledAndOffline`: zero network, and a deterministic result.
- `TestExpansionFusesWithSemanticDeterministically` (50 shuffled runs).
- `TestToolReferenceMatchesTheServer` is updated for the new parameter, and the profile token-budget test still passes.

**Eval (added to §8):**
- An LLM writes `expand` terms for every query **without reading the corpus**, from the query text alone, imitating a real agent. They are stored with the query sets; the private corpus's expansions stay in the scratchpad.
- **Variants reported:**
  - lexical;
  - lexical + expansion;
  - semantic;
  - lexical + semantic;
  - lexical + expansion + semantic.
- **Ship criterion for expansion:**
  - lexical + expansion ≥ lexical + 3 points recall@5 on at least two corpora;
  - no loss > 1 point on `ident` queries.
- **Report:** how much of the semantic gain expansion alone recovers. This informs whether the model download is worth recommending in `init --all`.
