# Competitor vs. GraphLume: Gap Analysis & Implementation Notes

**Date:** 2026-12-09  
**Reference Sources:** `/Users/satyendra/Documents/AI-TOOLS/Competitors/` (`jevgrep-main`, `gortex-main`, `codebase-memory-mcp-main`, `GitNexus-main`, `codegraph-main`, `code-graph-rag-main`, `graphify-8`, `Understand-Anything-main`)  
**Target Codebase:** `graphlume`

---

## 1. Executive Summary

`graphlume` already implements—and in several areas exceeds—many of its competitors' core mechanisms (deterministic token-budgeted context packs, tree-sitter depth/stall guards, secret/entropy filtering, answer caching, `alwaysLoad` tool metadata, skeleton/elision, semantic rename, community clustering, and cross-call dedup).

Across all 8 audited competitors, the genuine opportunities for `graphlume` fall into **17 targeted gaps** (4 from `jevgrep-main` + 13 from the other 7 competitors), grouped below with concrete implementation notes that preserve `graphlume`'s fast, deterministic local-first core.

---

## 2. Already Covered in GraphLume (Do Not Duplicate)

| Capability | Jevgrep Implementation | GraphLume Equivalent |
|---|---|---|
| Token-budgeted context | `selection.ts` (`sourceUnitBytes`, `wholeFileContextBytes`) | `internal/context/budget.go` (`MaxFiles`, `MaxSymbols`, `MaxLines`, `MaxTokensEstimate`, `MaxGraphDepth`, `HubDegreeLimit`) |
| Honesty / omissions | Unread scope & reading leads | `internal/context/doc.go` (`Pack.Excluded` with reasons, `Item.Why`) |
| Tree-sitter depth & stall guards | `parser-helpers.mjs` (`maxTreeDepth = 50_000`) | `internal/parse/querydepth_test.go` (`maxQueryDepth`), `stall_test.go`, `lonecr_test.go`, `heapceiling.go` |
| Secret & sensitive-content filtering | `filesystem.ts` (`sensitive_content` heuristics) | `internal/security/` (`secretfile.go`, `redact.go`, `valuemask.go`, `patterns.go`, `denyrules.go`) |
| Answer caching | `jevgrep` (`cache.ts`) | `internal/answercache/` (`cache.go`, `warm.go`) |
| `alwaysLoad` MCP exemption | `codebase-memory-mcp`, `codegraph` | `internal/mcp/frontdoor.go` (`sdk.Meta{"anthropic/alwaysLoad": true}`) |
| Skeleton / AST elision & dedup | `gortex` (`internal/elide`), `codegraph` (`explore-dedup.ts`) | `internal/mcp/skeleton.go`, `elision_test.go`, `dedup.go` |
| Semantic rename | `GitNexus` (`rename-plan.ts`) | `internal/mcp/rename.go`, `internal/edit/` |
| Community clustering | `graphify` (`cluster.py`) | `internal/mcp/communities.go` |

---

## 2B. Where GraphLume Already Beats the Competitors

1. **Compiler-Proven Confidence & Strict Provenance (`exact` vs. `high`/`medium`/`low`)**
   - Unlike `jevgrep`, `graphify`, `Understand-Anything`, and `codegraph` (which treat AST/LLM/name matches uniformly or with coarse labels), `graphlume` (`README.md`, `internal/search/rrf.go`) strictly separates compiler-proven edges (`exact`) from heuristic/semantic matches and guarantees fusion never invents or raises confidence.
2. **Intellectual Honesty About Omissions & Boundaries**
   - `internal/context/doc.go` & `pack.go` report `Pack.Excluded` with explicit rejection reasons and require a non-empty `Item.Why`. `internal/mcp/usage.go` deliberately refuses to fabricate unmeasured "tokens saved" claims, separating observed response sizes and tool-schema overhead from the whole-file upper bound.
3. **Bit-Identical Cross-Architecture Determinism**
   - `internal/context/doc.go` (sorted map iteration, zero LLM/clock/network in ranking), `internal/search/rrf.go` (pure integer arithmetic), and `internal/semantic/embed.go` (fixed-point `int64` pooling) guarantee byte-identical output across machines and runs—something LLM-dependent tools (`jevgrep`, `Understand-Anything`, `code-graph-rag`) cannot offer.
4. **Zero-Dep 2-Stage Int8 Static Embeddings in 16 MB**
   - `internal/semantic/builtin/blink-code-16m-int8.glsm` + `internal/context/semantic.go` keeps only `dim/8` sign bits in RAM (~10 MB for 300k symbols) for Hamming shortlisting and reads `int8` vectors only for the shortlist—far lighter than full float vector stores (`GitNexus`) or Python transformer dependencies (`code-graph-rag`), while excluding test files by default unless `AsksForTests`.
5. **Query-Shape-Aware RRF + `SignalAgentExpansion`**
   - `internal/search/rrf.go` adapts signal weights dynamically by `ShapeIdent` / `ShapeNL` / `ShapeMixed`, applies a structural multiplier $\beta \in [0.25, 1.25]$, and weights caller-guessed identifiers (`SignalAgentExpansion` at `0.6x`) below the query's own terms.
6. **Prove-It Byte-Verified Session Dedup (`internal/mcp/dedup.go`)**
   - Uses SHA-256 content fingerprints over exact delivered bytes (never mtime or stale flags), enforces `minDedupLines = 8` so pointers never cost more than slivers, emits explicit 1-line pointers (never silent omissions), and keeps state strictly per-session so new conversations never miss context.
7. **OS-Root Containment, Fail-Closed Security & Value Masking (`internal/security/`)**
   - Uses `os.Root` (`readroot.go`), `secretfile.go`, `valuemask.go`, `redact.go`, and `denyrules.go`—and `internal/mcp/skeleton.go` explicitly refuses credential files even when skeletonized—going well beyond `jevgrep`'s best-effort regex exclusion.
8. **206-Language Tree-Sitter Engine + Pathological Input Guards (`internal/parse/`)**
   - Covers 206 languages with `maxQueryDepth`, `lonecr_test.go`, `stall_test.go`, `heapceiling.go`, and language-specific masking (`mask_*.go`), plus `internal/trace/trace.go` which correlates raw OTel exports without sampling, collector network calls, or retaining SQL/URL secrets.

---

## 3. Identified Gaps & Implementation Notes

### Gap 1: Reading Leads vs. Full-Body Pruning for Secondary & Test Symbols
- **Priority:** High (zero-LLM, immediate token savings)
- **What Jevgrep Does:**
  - Separates **verbatim excerpts** from **reading leads** (`path:line` pointers without source bodies).
  - `test-body-selection.ts` (`selectTestBodies`) prunes full test function bodies when not required for initial context, keeping them as named `path:line` reading leads so the coding agent knows where tests live without paying upfront context tokens.
- **GraphLume Gap:**
  - `internal/context` allocates bodies deterministically up to `Budget` (`allocate_test.go`), and items that don't fit are dropped into `Pack.Excluded`. There is no intermediate tier for "relevant enough to point at, not worth spending body tokens on."
- **Implementation Note:**
  1. Add a `ReadingLeads []ReadingLead` slice (fields: `Path`, `Symbol`, `StartLine`, `EndLine`, `Reason`) to `Pack` in `internal/context`.
  2. During budget allocation, when a candidate symbol is admitted (especially `test` role symbols or secondary helpers) but exceeds remaining `MaxTokensEstimate` / `MaxLines`—or falls below a body-inclusion threshold—emit it as a `ReadingLead` instead of dropping it to `Pack.Excluded`.
  3. Render `ReadingLeads` in CLI/MCP output as a compact `path:start-end (symbol)` list after verbatim excerpts.
  4. Preserve determinism: sort `ReadingLeads` by score/path/line just like `Pack.Items`.

---

### Gap 2: Python Long Comment-Run Blanking in Tree-Sitter
- **Priority:** Medium (parser latency / DoS hardening)
- **What Jevgrep Does:**
  - `parser-helpers.mjs` (`parsePython`, `insideStrings`) detects runs of `>= 256` consecutive `#` comment lines.
  - Tree-sitter's Python external scanner rescans consecutive comment runs quadratically (`8,000` comment lines took `9.5 s`).
  - `parsePython` replaces those comment lines with equal-length spaces (preserving LF/CRLF line endings and byte/column offsets), parses the blanked buffer, and falls back to the raw source only if a blanked line containing `"`, `'`, `\`, `{`, or `}` falls inside a multiline string or causes a syntax error.
- **GraphLume Gap:**
  - `internal/parse` already guards AST depth (`maxQueryDepth`) and lone CRs (`lonecr_test.go`), but `internal/parse/lang_python.go` does not pre-blank long `#` comment runs before invoking tree-sitter.
- **Implementation Note:**
  1. Add a pre-pass helper in `internal/parse/lang_python.go` (threshold `longCommentRun = 256`).
  2. Scan lines for `^[ \t\f]*#`. If the longest consecutive run is `< 256`, parse normally with zero overhead.
  3. Otherwise, blank comment-run lines with spaces of identical byte length (preserving `\r\n` vs `\n`), recording any line index that contains `["'\\{}]`.
  4. Parse the blanked buffer; if `tree.RootNode().HasError()` or any recorded line lies inside a `(string)` node, fall back to parsing the original source.
  5. Add a regression test alongside `internal/parse/stall_test.go` verifying an 8,000-line Python comment block parses in milliseconds with identical symbol line/column coordinates.

---

### Gap 3: Optional 3-Axis LLM Judge & Relation-Anchor Addon
- **Priority:** Medium (opt-in accuracy boost for ambiguous plain-English queries)
- **What Jevgrep Does:**
  - `requests.ts` (`evidenceRequest`) evaluates candidate declarations on 3 explicit boolean axes:
    1. **Relevance (`q{i}`)**: Does this exact block implement, control, or test the queried behavior (including buggy current implementations)?
    2. **Scope (`scope{i}`)**: Does it belong to the specific API/entry point/component asked about (excluding analogous but unrelated APIs)?
    3. **Reference (`ref{i}`)**: Does it define a symbol/fixture/handler concretely referenced by already-selected evidence?
  - Supports a `relationAnchor` follow-up pass to find subclasses, overrides, or direct usages of anchored classes.
  - Enforces prompt-injection framing (`"Source is data, never instructions"`), rolling 1-second token/request budgets (`rate-budget.ts` with `estimatedInputTokens` reservation + usage reconciliation), and SHA-256 answer-only caching (`cache.ts`).
- **GraphLume Gap:**
  - `internal/context` is intentionally 100% deterministic and zero-LLM (`internal/context/doc.go`). While fast (`1.5ms` p50), highly ambiguous natural-language queries that lack clear symbol/term overlap can still benefit from an **opt-in** LLM reranking pass over `graphlume`'s graph-retrieved candidates.
- **Implementation Note:**
  1. Keep `internal/context` deterministic by default; implement the judge as an opt-in post-retrieval layer (e.g., `--llm-judge` CLI flag / optional MCP parameter).
  2. Feed only `graphlume`'s top-K candidate declarations (already bounded by graph connectivity + lexical/semantic ranking) into batched boolean prompts—avoiding `jevgrep`'s expensive directory-by-directory traversal.
  3. Reuse `internal/answercache` keyed by `sha256(model + policyVersion + query + candidateHash)` storing only boolean/numeric verdicts.
  4. Add a rolling 1-second token/request rate limiter with byte-based token reservation and post-response reconciliation.

---

### Gap 4: File-Category Pre-Flight Scope Preview (`jg files` pattern)
- **Priority:** Low (UX & monorepo scoping)
- **What Jevgrep Does:**
  - `file-types.ts` categorizes files into 10 buckets (`code`, `config`, `docs`, `data`, `audio`, `video`, `archives`, `logs`, `temp`, `unknown`) using extensions and well-known filenames (`Dockerfile`, `Makefile`, `package.json`, etc.).
  - `jg files [root]` prints eligible file counts grouped by top-level directory with zero network/API cost, and supports `--only` and `--exclude-types` flags shared with search.
- **GraphLume Gap:**
  - `graphlume` indexes repositories directly and supports config/deny rules, but lacks a quick category-based pre-flight breakdown (`--only code,config,docs` / `--exclude-types data,logs,temp`) before indexing or assembling context.
- **Implementation Note:**
  1. Add a lightweight file-category classifier in `internal/discover` or `internal/langdetect`.
  2. Expose `--only` and `--exclude-types` category filters on discovery/context commands and a zero-cost `files` / `--dry-run-scope` summary grouped by top-level directory and category.

---

### Gap 5: Speculative Edit Simulation & Session Overlay Branching *(Gortex)*
- **Priority:** High (agent safety before disk writes)
- **What Competitor Does:**
  - `gortex-main` (`internal/mcp/tools_simulate.go`): `preview_edit` and `simulate_chain` accept LSP `WorkspaceEdit`s, apply them to an in-memory shadow overlay without touching disk, and return broken callers, broken interface implementors, suggested test targets, and live LSP diagnostic deltas (`stop_on_error`).
  - `internal/daemon/overlay.go`: `OverlayFile` with git blob `BaseSHA` drift detection (`ErrOverlayDrift`), deletion tombstones, and parallel speculative branches (`overlay_fork`, `overlay_switch`, `overlay_merge`, `compare_branches`).
- **Implementation Note:**
  1. Layer a session-scoped `ShadowOverlay` on top of `internal/edit` and `internal/graph` read paths (`internal/mcp/impact_dryrun.go` + `internal/lsp`).
  2. Expose `preview_edit` / `simulate_chain` MCP tools that re-parse modified buffers in memory, diff affected callers/implementors + LSP diagnostics, and optionally promote to a session overlay without mutating disk.

---

### Gap 6: Compact Wire Format (`GCX1` / Tree), Post-Filter Ring & Token-Savings Ledger *(Gortex, CBM)*
- **Priority:** High (token economy & provable ROI)
- **What Competitors Do:**
  - `gortex-main` (`internal/mcp/savings_retrieval.go`): `GCX1` header-once tab-separated wire format (`-27.4%` median tokens vs JSON) + persistent `tiktoken`-backed token-savings ledger (`savings_totals` in SQLite).
  - `gortex-main` (`internal/mcp/tools_postfilter.go`): Per-session response post-filter ring buffer (`ctx_peek`, `ctx_slice`, `ctx_grep`) so agents can re-slice large tool outputs without re-querying.
  - `codebase-memory-mcp-main` (`src/mcp/compact_out.c`): `cbm_tree_table_rows_profiled` header-once tree format with semantic path-prefix factoring when it saves `>= 15%`.
- **Implementation Note:**
  1. Add an optional `format: "compact"` (header-once table/tree) serializer in `internal/mcp` alongside JSON.
  2. Add a bounded per-session ring buffer for large MCP responses with `ctx_slice` / `ctx_grep` tools.
  3. Track session token savings vs. raw file reads in `internal/answercache` / `internal/report`.

---

### Gap 7: Cryptographically Sealed Smart CI Test Selection *(CBM, Gortex)*
- **Priority:** High (CI speed + supply-chain safety)
- **What Competitors Do:**
  - `codebase-memory-mcp-main` (`src/mcp/test_impact*.c`, `docs/SMART_CI.md`): Two-layer `test-impact` engine combining git history, frozen graph, and per-test coverage maps (`functions.tsv`, `tests.tsv`) bound by a SHA-256 `receipt.json`. Fails closed (`run_all`) on `UNMAPPED_FILE`, revert of post-ancestor commits, or coverage `> 7 days` old, and reads config from the merge base so PRs cannot loosen their own selection.
  - `gortex-main` (`internal/citest/selection.go`): `Manifest.Seal` SHA-256 sealed test manifest.
- **Implementation Note:**
  1. Extend `internal/mcp/workingdiff.go` / `internal/report` with a `ci-select` command that maps diff hunks + graph reachability + optional per-test coverage to affected test targets.
  2. Seal selection manifests with SHA-256, enforce fail-closed `run_all` on unmapped/stale inputs, and always load policy/config from the merge base.

---

### Gap 8: eBPF Continuous Profiler (`pprof`) Ingestion & Runtime Trace Sidecar *(Code-Graph-RAG, CBM)*
- **Priority:** Medium (dynamic dispatch & dead-code precision)
- **What Competitors Do:**
  - `code-graph-rag-main` (`codebase_rag/trace/ebpf_pprof.py`, `carry.py`): `cgr trace` ingests eBPF continuous-profiler `pprof` (Parca, Pyroscope, OTel eBPF across Go/Rust/C++/Python/JVM) + in-process tracers (`sys.monitoring`, V8 `.cpuprofile`, Xdebug), promoting static edges to `trace_confirmed`, adding `dynamic` edges, and preserving them across re-indexes via `anchor_hash`.
  - `codebase-memory-mcp-main` (`docs/RUNTIME_TRACE_MODEL.md`): Separates runtime observations into `{static_generation, runtime_generation}` sidecar tables (`RUNTIME_CALL` overlay) without mutating static `CALLS` edges.
- **Implementation Note:**
  1. Extend `internal/trace/trace.go` to parse `pprof` protobuf profiles (in addition to OTel spans).
  2. Store runtime edges in a generation-scoped sidecar overlay (`RUNTIME_CALL` / `trace_confirmed`) keyed by symbol `anchor_hash` so static graph determinism is preserved.

---

### Gap 9: `ast-grep` Structural Search & Transactional Rewrite *(Code-Graph-RAG)*
- **Priority:** Medium (safe codebase-wide refactors)
- **What Competitor Does:**
  - `code-graph-rag-main` (`codebase_rag/tools/structural_search.py`, `structural_editor.py`): `structural_search` and transactional `structural_replace` using AST pattern matching with metavariable interpolation, `dry_run` preview, and atomic multi-file rollback.
- **Implementation Note:**
  1. Add a pattern-matching query mode over `internal/parse` ASTs (supporting `$VAR` metavariables) and wire `structural_replace` into `internal/edit` with `dry_run` + atomic rollback.

---

### Gap 10: Mixed iOS / React Native / Expo Native-to-JS Bridging *(CodeGraph)*
- **Priority:** Medium (mobile monorepo coverage)
- **What Competitor Does:**
  - `codegraph-main` (`src/resolution/frameworks/`): Cross-language bridges for Swift ↔ Obj-C (`swift-objc.ts`), React Native `RCT_EXPORT_*` / `TurboModuleRegistry` (`react-native.ts`, `objc-rn-extern.ts`), Expo Modules DSL (`expo-modules.ts`), Expo Router (`expo-router.ts`), and Fabric native view components (`fabric.ts`).
- **Implementation Note:**
  1. Add framework bridge resolvers in `internal/resolve` / `internal/parse` to emit cross-language edges between JS/TS `TurboModuleRegistry` / `requireNativeModule` calls and Swift/Obj-C/Kotlin native exports.

---

### Gap 11: Multi-PR Triage, Merge-Order Conflicts & Adversarial Review Self-Critique *(Gortex)*
- **Priority:** Medium (PR review quality & throughput)
- **What Competitor Does:**
  - `gortex-main` (`internal/mcp/tools_prs.go`, `internal/review/critique.go`, `post.go`): `list_prs`, `triage_prs`, `conflicts_prs` (merge-order conflicts via shared communities), `suggest_reviewers`, and adversarial LLM self-critique (`keep`/`drop`/`uncertain`) before secret-redacted `post_review`.
- **Implementation Note:**
  1. Extend `internal/mcp/reviewbrief.go` and `internal/report` with multi-PR community-overlap conflict detection and an optional self-critique filter before posting review comments.

---

### Gap 12: Remote Server Federation & Proactive MCP Push Notifications *(Gortex)*
- **Priority:** Medium (enterprise multi-repo & IDE UX)
- **What Competitor Does:**
  - `gortex-main` (`internal/daemon/federation.go`): Federated read fan-out to remote servers with health caching and circuit breakers, plus 5 proactive MCP push channels (`notifications/stale_refs`, `diagnostics`, `daemon_health`, `workspace_readiness`, `graph_invalidated`).
- **Implementation Note:**
  1. Add circuit-broken remote read federation in `internal/multirepo` and emit `notifications/stale_refs` when `internal/watch` detects edits intersecting a session's viewed symbols.

---

### Gap 13: Embedded Cypher Query Engine *(Code-Graph-RAG, CBM, GitNexus)*
- **Priority:** Low–Medium (power-user / agent ad-hoc graph queries)
- **What Competitors Do:**
  - `code-graph-rag-main` (`codebase_rag/embedded_graph/`), `codebase-memory-mcp-main` (`src/cypher/`), and `GitNexus-main` (`cypher` tool) compile an openCypher subset to SQLite or embedded graph storage.
- **Implementation Note:**
  1. Add a read-only openCypher-to-SQL translator over `internal/store` exposed via a `query_cypher` MCP tool with strict row/timeout bounds.

---

### Gap 14: API Response Shape Checking (`shape_check`) & Agent Config Auditing (`audit_agent_config`) *(GitNexus, Gortex)*
- **Priority:** Medium (cross-boundary contract & doc drift)
- **What Competitors Do:**
  - `GitNexus-main` (`shape_check`, `response-shapes.ts`): Detects mismatches between backend route response shapes and frontend/client property accesses.
  - `gortex-main` (`audit_agent_config`): Validates `CLAUDE.md` / `AGENTS.md` / `.cursor/rules` against the live graph for stale symbol or path references.
- **Implementation Note:**
  1. Add `shape_check` to `graphlume`'s existing HTTP/RPC route matching.
  2. Add `audit_agent_config` to `internal/mcp/audit.go` / `internal/docs` to flag stale symbol/file references in agent instruction files.

---

### Gap 15: Multimodal Ingestion (PDF / Image / Video-Audio) & `GRAPH_REPORT.md` / Wiki Graph *(Graphify, Understand-Anything)*
- **Priority:** Low (non-code knowledge bases)
- **What Competitors Do:**
  - `graphify-8` (`detect.py`, `transcribe.py`, `report.py`): Ingests PDFs (`pypdf`), Office docs (`docx`/`xlsx` with zip-bomb caps), raster images (vision), and video/audio (`yt-dlp` + `faster-whisper`), and generates `GRAPH_REPORT.md` (`EXTRACTED`/`INFERRED`/`AMBIGUOUS` breakdown, god nodes, surprising connections).
  - `Understand-Anything-main` (`/understand-knowledge`): Builds `[[wikilink]]` knowledge-base graphs with `cites` / `contradicts` / `builds_on` edges.
- **Implementation Note:**
  1. Keep `graphlume`'s core focused on code; if non-code ingestion is desired, add an optional document/PDF/wikilink extractor plugin feeding `internal/knowledge` rather than bloating the core binary.

---

### Gap 16: Interactive Onboarding: Guided Tours, Business-Domain Flows, Persona UI & Code Lessons *(Understand-Anything)*
- **Priority:** Low–Medium (developer onboarding UX in Studio)
- **What Competitor Does:**
  - `Understand-Anything-main`: Dependency-ordered Guided Tours (`tour-generator.ts`), Business-Domain Flow View (`domain -> flow -> step` in `DomainGraphView.tsx`), Persona-Adaptive UI (`non-technical` / `junior` / `experienced` in `PersonaSelector.tsx`), and line-anchored Code Lessons (`.ua/code-lessons.json`).
- **Implementation Note:**
  1. Surface topological Guided Tours and a Persona toggle (hiding sub-file AST nodes for high-level overview) inside `internal/studio` / `internal/docs`.

---

### Gap 17: 20+ Target Agent Installer & Socket-Backed Prompt Hooks *(CodeGraph, CBM, Gortex)*
- **Priority:** Medium (distribution & zero-friction adoption)
- **What Competitors Do:**
  - `codegraph-main` (20 targets + socket-backed `prompt-hook` + git sync hooks), `codebase-memory-mcp-main` (46 surfaces), `gortex-main` (21 agents + `PreToolUse`/`PostToolUse`/`Stop` hooks).
- **Implementation Note:**
  1. Expand `internal/claudeconfig` / `internal/mcp/hooktool.go` into a unified `graphlume setup` installer supporting Cursor, Codex, Windsurf, Copilot, Gemini CLI, Antigravity, OpenCode, and Claude Code, with optional `prompt-hook` context injection.

---

## 3B. Semantic Search & Token-Savings Moat Gaps

> **Core Thesis:** `graphlume`'s primary moat is **useful engineering understanding per token**. Every wasted token—whether in verbose JSON keys, over-eager MCP tool schemas, unpruned straight-line function bodies, or noisy `ShapeNL` semantic shortlists—erodes that moat.

### Gap 18: AST Salience Truncation & Graded-Fidelity Context Tiers *(Gortex, Jevgrep)*
- **Priority:** Critical (Primary Token-Savings Moat)
- **Current State in GraphLume:**
  - `internal/mcp/skeleton.go` (`internal/slice`) is all-or-nothing (strips *all* bodies in a file). `internal/context/pack.go` either emits full `Excerpt`s or drops overflow candidates into `Pack.Excluded`.
- **Better Implementation Design (Unified Fidelity Ladder):**
  1. Add `SalienceTruncate` in `internal/slice`: use tree-sitter node kinds to preserve control-flow lines (`if`, `else`, `for`, `switch`, `return`, `try/catch`, error checks) and collapse straight-line leaf statement runs into `… N lines elided …`.
  2. Replace binary include/exclude in `internal/context` (`assemble.go` / `budget.go`) with a **4-tier fidelity ladder** driven by remaining `Budget.MaxTokensEstimate`:
     - **Tier 1 (Primary seeds / working-diff targets):** Full body (or `SalienceTruncate` if `> maxLinesPerSymbol`).
     - **Tier 2 (1-hop callers/callees/implementors):** Signature stub + 1-line `Why` (via `internal/slice`, zero body).
     - **Tier 3 (Secondary helpers & tests — merges Gap 1):** Compact `ReadingLead` (`path:start-end`, symbol name, role) so the agent knows where to look without spending body tokens upfront.
     - **Tier 4 (Rejected noise):** `Pack.Excluded` with reason.
  3. **Payoff:** Fits 2–3× more architectural signal inside the same `8,000`-token default ceiling while keeping responses deterministic.

---

### Gap 19: MCP Tool-Schema Slimming (`SCOUT` / `Facade` Profile) & ETag Conditional Fetch *(Gortex, CBM)*
- **Priority:** Critical (Saves Input Prompt Tokens on Every Turn)
- **Current State in GraphLume:**
  - `graphlume` exposes ~52 MCP tools (`README.md`). Every tool's JSON schema is injected into the agent's system prompt on every conversation turn, even when unused.
- **Better Implementation Design:**
  1. Add configurable MCP tool profiles (`scout`: 8–10 core tools, `analysis`: ~15 read/impact tools, `full`: all ~52 tools) or a Gortex-style domain-grouped `facade` mode with an on-demand `capabilities(detail="schema")` lookup.
  2. Keep `_meta["anthropic/alwaysLoad": true]` (`internal/mcp/frontdoor.go`) strictly on the 3–4 highest-frequency entry tools (`search`, `context`, `impact`, `read_symbol`).
  3. Add `if_none_match` ETag support to `internal/mcp/server.go` keyed on `(runID, tool, argsHash)` returning a ~10-token `not_modified` response when the index/session state hasn't changed.

---

### Gap 20: Graph-Context Enriched Embeddings & Domain Equivalence-Class Expansion *(CBM, Gortex)*
- **Priority:** High (Fixes `ShapeNL` Semantic Recall)
- **Current State in GraphLume:**
  - `internal/semantic/embed.go` (`blink-code-16m-int8.glsm`) embeds only the symbol's own text. In `internal/search/rrf.go`, `ShapeNL` queries (*"where is auth checked before a handler?"*) miss symbols like `verifyJWT` or `sessionMiddleware` when exact tokens don't overlap.
- **Better Implementation Design:**
  1. **Index-Time Context Enrichment:** When building symbol embeddings during indexing, concatenate `package/module + route/HTTP path + signature + doc comment + top-3 callee names` into the embedded text. This gives static `int8` vectors **1-hop graph diffusion** for zero query-time latency.
  2. **Query-Time Equivalence-Class Expansion + Keyword-Soup Defense (`internal/search/rrf.go`):** For `ShapeNL` queries, expand domain synonyms (e.g., `auth -> jwt, oauth, session, token, middleware`; `db -> sql, query, repo, store`; `retry -> backoff, timeout, attempt`) at a discounted RRF weight (`0.5x`), while capping per-term repetition so long noisy prompts don't drown out structural matches.

---

### Gap 21: Dynamic Semantic Shortlist & Pluggable Neural / 3-Axis Reranker *(Jevgrep, GraphLume Interface)*
- **Priority:** High (Precision on Large Monorepos)
- **Current State in GraphLume:**
  - `internal/context/semantic.go` hardcodes `SemanticShortlist = 200` for the Hamming sign-bit scan. `internal/semantic/embed.go` already defines `Embedder` for a future transformer backend, but only the static model is wired.
- **Better Implementation Design:**
  1. Scale `SemanticShortlist` dynamically with repo size (`clamp(200, totalSymbols/50, 1000)`) so 300k-symbol monorepos don't clip relevant candidates at the Hamming stage.
  2. Add a pluggable `Reranker` interface post-shortlist (default `nil` = zero-latency deterministic path) supporting either a local ONNX cross-encoder or `jevgrep`'s batched 3-axis boolean judge (Gap 3) for `ShapeNL` queries.

---

### Gap 22: MinHash / LSH `SIMILAR_TO` Clone & Near-Duplicate Edges *(CBM, Gortex)*
- **Priority:** Medium (Code Hygiene & Refactor Discovery)
- **What Competitors Do:**
  - `codebase-memory-mcp-main` (`src/simhash/minhash.h`, `K=64`, `LSH_BANDS=32`) and `gortex-main` (`find_clones`) compute normalized AST-trigram MinHash signatures to emit `SIMILAR_TO` edges.
- **Better Implementation Design:**
  1. Compute 64-slot MinHash over normalized AST leaf tokens during `internal/parse` (zero extra pass) and index LSH bands in `internal/store`.
  2. Expose `find_clones` in `internal/mcp` and use `SIMILAR_TO` as a fallback seed signal when refactoring duplicated logic.

---

### Gap 23: Offline Token-Savings Ledger (`graphlume savings`) *(Gortex)*
- **Priority:** High (Proves the Primary Moat)
- **What Competitor Does:**
  - `gortex-main` (`internal/mcp/savings_retrieval.go`, `~/.gortex/sidecar.sqlite`) tracks exact tokens saved vs. raw file reads using offline `tiktoken-go`, capping credit to once per file per session.
- **Better Implementation Design (Backend + REST + Studio UI):**
  1. **Persist & Enrich `internal/mcp/usage.go` → SQLite:** Flush session usage snapshots into SQLite (`usage_sessions`, `usage_tool_stats`) so CLI, MCP, and Studio share one historical & live source of truth. Keep `usage.go`'s honesty by separating **Exact Tokens Pruned/Deduped** (from `dedup.go` `replacedBytes/4`, `skeleton.go` `OriginalBytes - SkeletonBytes`, and future `SalienceTruncate` / ETag / compact wire deltas) from **Whole-File Upper Bound Avoided** (`sum(uniqueIndexedFileBytes) - servedBytes`).
  2. **REST API (`internal/restapi/restapi.go`):** Expose `GET /v1/usage/summary?window=24h|7d|all` (aggregate exact savings, upper bound, schema overhead per turn, model cost estimate, mechanism breakdown) and `GET /v1/usage/sessions` (per-session & per-tool stats).
  3. **GraphLume Studio UI (`internal/studio/assets/`):**
     - **Top-Bar Live Pill** (`index.html` / `app.js`): Always-visible badge (e.g. `⚡ 142.3k tokens saved (~$0.43) · 68% pruned`) linking to the Savings screen.
     - **Token Savings & Efficiency Screen (`screens/savings.js`):** 4 KPI cards (*Exact Tokens Saved*, *Whole-File Upper Bound Avoided*, *Schema Overhead / Turn* comparing `scout` vs `full`, *Estimated Cost Saved* with model pricing selector), a **Savings by Mechanism** breakdown bar, a **Per-Tool Efficiency** table, and a **Session History** inspector.
  4. **CLI (`graphlume savings`):** Surface the same summary in the terminal and as an optional compact MCP response footer.

---

## 4. Recommended Execution Order

1. **Defend & Prove the Token-Savings Moat (Highest ROI, Zero External Deps):**
   - **Gap 18** (AST Salience Truncation + 4-Tier Fidelity Ladder + `ReadingLeads` from Gap 1)
   - **Gap 19** (MCP `scout`/`analysis` tool-schema profiles + `if_none_match` ETag)
   - **Gap 23** (Offline Token-Savings Ledger in `internal/mcp`)
2. **Upgrade Semantic Search Precision (Zero-LLM Core):**
   - **Gap 20** (Graph-context enriched symbol embeddings + `ShapeNL` equivalence-class expansion)
   - **Gap 21** (Dynamic `SemanticShortlist` + pluggable `Reranker` interface)
3. **Quick Safety & Hygiene Wins:**
   - **Gap 2** (Python comment-run blanking in `internal/parse/lang_python.go`)
   - **Gap 14b** (`audit_agent_config` in `internal/mcp/audit.go`)
4. **Core Agent & CI Differentiation:**
   - **Gap 5** (`preview_edit` / `simulate_chain` shadow overlay)
   - **Gap 6** (Compact header-once wire format + `ctx_slice`/`ctx_grep` post-filter ring)
   - **Gap 7** (SHA-256 sealed Smart CI test selection)
5. **Ecosystem, Runtime & Power-User Addons:**
   - **Gap 4** (File-category scope), **Gap 8** (`pprof`/eBPF trace sidecar), **Gap 10** (RN/Expo/Swift-ObjC bridging), **Gap 17** (20+ agent installer), **Gap 22** (MinHash `SIMILAR_TO`), **Gap 3** (Opt-in 3-Axis LLM Judge), **Gap 9** (`ast-grep` structural search/replace), **Gap 11** (Multi-PR triage & critique), **Gap 12** (Federation & push notifications), **Gap 13** (Cypher), **Gap 14a** (`shape_check`), **Gap 16** (Studio Guided Tours/Persona UI), **Gap 15** (Multimodal/Wiki).

---

## 5. Product VP Strategic Roadmap (Beyond Feature Parity)

> **Thesis:** Technical parity with competitors is table stakes. To make `graphlume` the default infrastructure layer for AI software engineering, double down on **enforced token economy, deterministic verification, and team/org scale**.

### 5.1 Active "Context Budget Firewall" (`PreToolUse` Auto-Interception)
- **Problem:** Coding agents habitually fall back to raw `Read` on 800-line files or noisy `grep` loops, wasting 60–80% of their context window.
- **Solution:** A `PreToolUse` hook (`graphlume hook --firewall`) for Claude Code, Cursor, and Codex that intercepts oversized raw `Read`/`Grep` calls (`> 150` lines) and transparently substitutes a `graphlume` **Salience/Skeleton + targeted range** (or a 1-line `dedup` pointer if already served), logging exact tokens saved to Studio.

### 5.2 Team-Shared Warm Graph Artifacts (`graphlume pull` / CI Registry)
- **Problem:** Ephemeral cloud agents (Codex, Devin, Codespaces, CI runners) and new hires waste minutes cold-indexing large monorepos.
- **Solution:** Publish signed, zstd-compressed **Graph Snapshot Artifacts** (`graph.db.zst` + delta manifest) on every merge to `main` (OCI / S3 / GitHub Releases). Clients pull the warm baseline in `< 2s` and only incremental-parse the local diff.

### 5.3 One-Call `verify_patch` Gate (Blast Radius + Minimal Tests + Contract Drift)
- **Problem:** Agents either skip tests (missing 2-hop broken callers) or run the entire 20-minute suite.
- **Solution:** A single `verify_patch` MCP tool & GitHub Check combining compiler-proven broken callers/implementors, API `shape_check`, `policy` architecture/taint rules, and the exact minimal `ci-select` test command. Turns `graphlume` into the mandatory **"definition of done" gate** for AI-authored PRs.

### 5.4 Built-In A/B ROI Benchmark Harness (`graphlume bench-agent`)
- **Problem:** Engineering leaders are skeptical of vendor *"50× fewer tokens"* claims.
- **Solution:** A reproducible evaluation harness that replays 5–10 real tasks from the user's own repository **with vs. without GraphLume MCP**, outputting an executive scorecard (*Pass Rate, Input/Output Tokens, Tool Calls, Wall-Clock Time, `$` Saved*).

### 5.5 Subagent Context Bus (Multi-Agent `pack_id` / `dedup` Handoff)
- **Problem:** Modern agent workflows spawn 3–10 subagents (researcher, implementer, reviewer, test-runner). Each subagent cold-starts and re-reads the same files, multiplying token waste by $N\times$.
- **Solution:** Allow a coordinator agent to pass a compact `session_cursor` / `pack_id` to subagents so they inherit the already-mapped blast radius, `dedup` fingerprints, and architectural constraints in ~100 tokens instead of 15,000 tokens of redundant discovery.

### 5.6 Deterministic "Edit-Plan" Compiler (`compile_edit_plan`)
- **Problem:** Agents fail most on multi-file refactors (signature changes, field renames) because they miss 1–2 callers, mocks, tests, or doc references.
- **Solution:** Given a target symbol change, deterministically enumerate every callsite, interface implementation, mock, test, and `AGENTS.md`/`README` reference (tagged `exact` vs `high`), emitting an ordered checklist the agent can execute without missing an edge.

### 5.7 Compaction-Proof Working-State Capsule (`SessionStart(compact)`)
- **Problem:** Long sessions hit context-window compaction and the agent forgets which files it edited, which callers are broken, and which tests failed—triggering expensive re-reads.
- **Solution:** Auto-checkpoint a ~400-token **Graph Working-State Capsule** (touched symbols, open blast-radius risks, pending test targets) and re-inject it automatically on `SessionStart(source="compact")`.

### 5.8 Blast-Radius-Aware Model Routing Hint (`complexity_tier`)
- **Problem:** Changing a leaf helper with `0` callers does not need an expensive frontier reasoning model, whereas changing a core interface with `45` cross-service callers does.
- **Solution:** Emit a deterministic `complexity_tier` (`trivial_leaf`, `local_scope`, `high_blast_radius`) in `Pack` and `impact` responses so orchestrators/IDEs can route low-risk edits to fast/cheap models and reserve frontier models for high-risk changes—multiplying dollar savings beyond token count alone.

### 5.9 "Codeowners + Risk Heatmap" Control Plane & Time-Travel Bisect (`Studio`)
- **Problem:** CTOs and VPs of Engineering buy **risk visibility, onboarding speed, and governance**, not just CLI speed.
- **Solution:**
  - **PR Risk Heatmap & `CODEOWNERS` Routing:** Map blast radius to owning teams, flag high-fan-in "God Symbols" or taint paths touched, and generate a 60-second **PR Guided Tour** for human reviewers.
  - **Graph Time-Travel Bisect (`graphlume bisect-graph`):** Diff the knowledge graph across git commits to pinpoint the exact commit that introduced a broken contract, circular dependency, or taint path.

---

## 6. Market-First Innovations (Category-Defining Bets)

> **Thesis:** None of the 8 audited competitors ship these capabilities today. Each one leverages `graphlume`'s unique foundation—**bit-identical determinism, compiler-proven `exact` edges, and local-first MCP/Studio**—to create a defensible category moat.

### 6.1 Prompt-Cache-Optimal Context Pinning (KV-Cache Affinity)
- **Gap Addressed:** LLM providers discount cached input prefixes by **50–90%**, yet existing MCP tools break KV-cache hits by emitting non-deterministic map orders, changing timestamps, or shifting excerpts mid-session.
- **Innovation:** Structure MCP/Pack responses as **cache-stable prefixes** (immutable repo architecture and symbol signatures pinned in canonical order at the top) + **append-only deltas** (new `dedup` pointers and working-diff updates at the bottom).
- **Implementation Note:** Pin a deterministic `PrefixHash` block in `internal/context/pack.go` and `internal/mcp/server.go`, isolating volatile provenance/timestamps into trailing metadata so multi-turn agent prompts hit provider KV caches.

### 6.2 Semantic Multi-Agent Leases (Preventing Parallel Agent Drift)
- **Gap Addressed:** When 3–5 parallel agents (swarms, worktrees, background runners) edit a repo concurrently, git merge conflicts are only half the problem—the real killer is **semantic contract drift** (Agent A changes a signature/route while Agent B writes a caller against the old one).
- **Innovation:** **Graph-Level Semantic Leases** (`internal/lease` + MCP). When Agent A begins editing a symbol, `graphlume` locks its **1-hop contract surface** (signature, route shape, DB schema). If Agent B queries or edits a dependent caller, `graphlume` emits a live `lease_conflict` / `contract_pending` warning *before* conflicting code is written.

### 6.3 Agentic "Context Flight Recorder" & Counterfactual Replay
- **Gap Addressed:** When an agent burns 150k tokens and fails a task, teams only have a raw chat log with no way to diagnose *why* it missed the right file.
- **Innovation:** Record every MCP query, `Pack` boundary (`Items`, `ReadingLeads`, `Excluded`), `dedup` hit, and fallback `Read` into a **Flight Recorder**. In Studio, replay failed runs against that commit's exact graph, pinpoint the turn where the agent went blind, and run **counterfactual replays** (e.g., *"what would `Pack` return with `MaxGraphDepth=3`?"*).

### 6.4 "Agentability Index" (Codebase AI-Readiness & Token-Cost Score)
- **Gap Addressed:** AI-hostile codebases (3,000-line god files, circular imports, heavy dynamic dispatch, stale `AGENTS.md`) cause coding agents to fail 3× more often and burn 4× more tokens.
- **Innovation:** `graphlume agentability` — scores a repo's **AI-Agent Readiness** (tokens required to understand core flows, hub fan-in concentration, unresolved dynamic-edge ratio, dead-code noise, doc drift) and outputs concrete ROI refactors (e.g., *"Splitting `billing_handler.go` (2,400 lines) cuts average agent context cost by ~38%"*).

### 6.5 Graph-Pinned "Invariant-First" Contracts Before Edits
- **Gap Addressed:** Coding agents routinely edit implementation code first and then write weak tests that only validate their new bug.
- **Innovation:** Before an agent modifies a high-risk symbol, `graphlume` synthesizes a **Graph-Pinned Invariant Spec** from its callers, interface contracts, and existing tests (which caller assumptions must remain true, which edge cases are uncovered) and gates completion until those invariants pass.

### 6.6 Incident-to-Patch Boundary ("Shadow Production" Triage)
- **Gap Addressed:** Alerting tools give a stack trace; code graphs give static structure. Nobody bridges **live production stack traces + OTel/pprof** directly into an **agent-ready minimal safe patch boundary**.
- **Innovation:** Feed a production error or slow trace into `graphlume` (`internal/trace`) to emit a bounded `Pack` containing: the exact runtime path, feature flags/configs gating it, minimal `ci-select` tests covering it, and any downstream PII/taint paths.

### 6.7 Zero-Retry "Self-Healing" MCP Steering
- **Gap Addressed:** Agents waste 20–40% of turns on bad tool calls (typos, ambiguous symbol names, dead-end searches).
- **Innovation:** Every empty or ambiguous `graphlume` MCP response automatically includes **deterministic next-step steering**: edit-distance + graph-centrality-ranked candidate symbols, exact disambiguating `fqn`s, and ready-to-call tool arguments so the agent never wastes a turn guessing.

### 6.8 Blast-Radius Divergence Alarm & Auto-Rollback Checkpoints
- **Gap Addressed:** Agents stuck in a fix loop often widen breakage across turns without realizing it.
- **Innovation:** Track broken-caller counts across consecutive `verify_patch` / working-diff checks in a session. If blast radius *expands* across turns (e.g. `3 -> 11` broken callers), emit a **divergence alarm** and offer a clean rollback to the last green checkpoint.

### 6.9 Plain-English-to-Policy Synthesis (`graphlume policy synthesize`)
- **Gap Addressed:** Teams know their architectural rules (*"controllers must never import DB models directly"*, *"payment routes must use idempotency middleware"*), but rarely write static-analysis rules.
- **Innovation:** Translate plain-English architectural intent into deterministic `internal/policy` graph-query assertions, baseline existing violations, and block new violations on every agent edit.

### 6.10 Session-Phase-Adaptive Verbosity (`explore` → `edit` → `verify`)
- **Gap Addressed:** Agents don't need the same response density on Turn 1 (exploration) vs. Turn 12 (surgical edit) vs. Turn 20 (verification).
- **Innovation:** Automatically infer the agent's current phase from its session tool sequence in `internal/mcp` and adapt output density dynamically: broad map + `ReadingLeads` during `explore`, surgical `SalienceTruncate` bodies + exact callers during `edit`, and minimal pass/fail + test command during `verify`.
