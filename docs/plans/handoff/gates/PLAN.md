# a33fc3e: Deep-dive review, remediation and release-gate plan

- **Status:** proposed, 2026-11-26.
- **Inputs:**
  - commit `a33fc3e` on local `dev` (70 files, +6,447 lines);
  - the four specifications in `~/Downloads`: the enterprise implementation plan, next-gen roadmap v1 and v2, and Phase E;
  - three independent reviews covering CLI/MCP, the analysis engines, and docs/specs;
  - build, lint and test runs on a detached checkout of `a33fc3e`.

**Lenses applied:** system architecture, principal engineering, performance, UX, security/privacy.

---

## 0. Executive summary

`a33fc3e` adds useful foundations: prompt grounding, session handoff, audit x-ray, skeleton, `cache_order`, the denylist, and the int8 quantiser. It cannot ship as committed, for four reasons.

1. **Two security/data-integrity defects.**
   - `skeleton` reads any file on the machine, including over HTTP.
   - `snapshot pull` can corrupt a live WAL index.
2. **It breaks CI as committed.**
   - gofmt fails on 8 files.
   - golangci-lint reports 26 issues.
3. **It contradicts its own promises.**
   - Grounding is "opt-in" but on by default.
   - Raw tool arguments are still written to the audit log, despite the "salted arg hash".
   - `verify_symbols` is described as a compiler/LSP check but is a Go parse that passes every non-Go file.
   - Taint and contracts claim `exact` from name and regex matches.
4. **The commit message overstates the scope.**
   - About 35–45% of the files the specs name exist.
   - Of the 7 specified tables, none exist.
   - About 15 new exported functions have no production caller.
   - Several features duplicate existing, tested packages: `capability/deadcode`, `capability/hotspots`, `multirepo/contract*`, `cli/clients.go`, `capability/rename`/`move`, and `policy`.

**Recommendation:**
- Do not release `a33fc3e`'s new surface as is.
- Land a remediation series on top of it in four tiers:
  1. **Tier 0:** blockers.
  2. **Tier 1:** honesty and wiring.
  3. **Tier 2:** finish the features worth finishing.
  4. **Tier 3:** design decisions on the specification items that conflict with GraphLume's invariants.
- Gate each tier with the local release gates in §6.

---

## 1. Branch and integration state (must be resolved first)

```
5a99b67 ─┬─ 74a76d9 ── a33fc3e                        (local dev; another session)
         └─ 0302832 … 4527ad0 … b5b5a70 … 68e7699 … a011fb8 ── 5db65d1   (v1.1; this session)
```

- `dev` and `v1.1` have diverged, so `dev` can no longer be fast-forwarded.
- `v1.1` holds the protocol and data-reach work:
  - portal views drawn from the index;
  - cross-file ORM resolution, the gateway route table, and multi-language HTTP clients;
  - gRPC, GraphQL, WebSocket, MCP and messaging;
  - the audit-driven fixes.
- **Plan:**
  1. Create `remediation/a33fc3e` from `dev`.
  2. Merge `v1.1` into it (`--no-ff`). Expected conflict areas:
     - `CHANGELOG.md`;
     - `internal/config/config.go`;
     - `internal/mcp/{names,tools,server}.go`;
     - `docs/reference/mcp-tools.md`, `docs/CLI.md`;
     - `internal/cli/root.go`;
     - `internal/cli/structure_test.go`.
  3. The portal is not touched by `a33fc3e`, so `v1.1`'s `map.js` wins outright. This also removes the hardcoded `pulse` demo data that `docs/PORTAL_ARCHITECTURE_AND_FIXES.md` claims was already removed.
  4. Apply Tiers 0 and 1 on the merged branch, then run the gates in §6.
  5. Fast-forward `dev` only after every gate passes. Nothing is pushed until you ask.

---

## 2. Findings (verified; each was checked against the code)

**Severity scale:**
- **P0:** security or data loss, or breaks CI.
- **P1:** wrong or misleading output, or a broken promise.
- **P2:** correctness or performance defect.
- **P3:** polish.

### 2.1 P0: blockers

| # | Area | Defect | Evidence | Fix |
|---|---|---|---|---|
| 1 | MCP `skeleton` | Reads any absolute or `../` path. Unknown extensions pass through almost verbatim, so `~/.aws/credentials` and `.env` are readable, over HTTP too. No size cap. | `internal/mcp/skeleton.go:33-39`, `internal/prune/prune.go:46` | Open through `security.OpenContained(repoRoot, path)`. Refuse secret-bearing files using the existing classifier. Cap at `index.max_file_bytes`. Tests: absolute path, `..` path, symlink escape, `.env`. |
| 2 | `snapshot pack/pull` | Pack copies `index.db` raw from a WAL database, so committed frames are lost. Pull renames over a live index, leaves stale `-wal`/`-shm`, and takes `index.db.lock`, which no writer uses. Decompression is unbounded (G110). The `--sha` check is optional. The manifest is never read. | `internal/dx/snapshot.go:29,94,120,146-154`, `internal/cli/snapshot.go:32` | Pack with `VACUUM INTO`. On pull, take the store's own index lock (`lockIndex`) and require a manifest or SHA. Verify `schema_version`, cap decompressed bytes, run `PRAGMA quick_check` on the temp file, remove stale `-wal`/`-shm`, then rename. Write the real git SHA and schema version. |
| 3 | Audit privacy | Raw `ev.Arguments` are still persisted, so `arg_hash` adds no privacy. The salt is random per process, because `LoadOrCreateAuditSalt`/`SetSalt` have no callers, so hashes do not match across restarts. | `internal/mcp/audit.go:182` | Persist only `arg_hash`, plus the non-sensitive shape: argument names and sizes. Load the salt from `.graphlume/audit.salt` (0600) once per server. Pass error text through `observe/redact.go`. Migration note: old logs keep their arguments. |
| 4 | CI | gofmt fails on 8 files. golangci-lint reports 26 issues: 9 gosec, 9 errcheck, a nilerr in `prompt.go:296`, an empty branch at `handoff.go:113`, and an ineffective `break` at `deadcode.go:106`. | `ci-local` / `ci.yml:39-42` | `gofmt -w`, then fix each lint finding at its cause. No `//nolint` without a written reason. |
| 5 | Publishing | `.mcp.json` contains `/Users/satyendra/...` absolute paths. `docs/PORTAL_ARCHITECTURE_AND_FIXES.md` contains local paths, the private repository name `pulse`, an "Audited & Built By: Antigravity AI Engine" line, and false claims. Neither file is in `publish-exclude.txt`, and the leak check does not catch `/Users/`. | `.mcp.json`, `scripts/publish.sh:72`, `scripts/publish-exclude.txt` | Add both to the exclude list, or move them out of the repo. Teach the leak check to refuse `/Users/`, `/home/`, `/private/tmp/` and AI-attribution strings. Rewrite or delete the portal doc. |

### 2.2 P1: honesty and broken promises

| # | Area | Defect | Evidence | Fix |
|---|---|---|---|---|
| 6 | Grounding default | The help says "opt-in", but `Defaults()` sets `Enabled: true, Mode: auto`. | `internal/config/config.go` | Default to `off`; `graphlume prompt` grounds only when it is enabled. This choice is yours (§7, Q1). |
| 7 | Env precedence | `GRAPHLUME_PROMPT_GROUNDING` is read only when a user config file exists, and `--no-ground` overrides env `=1`. | `config.go:575-577, 832` | Read the env var in `Load` unconditionally. Precedence: env > flag > user config > default. Add a table test covering all 4 levels. |
| 8 | `verify_symbols` | No LSP runner is wired, so it always takes the fallback. The fallback is a Go parse, and every other language returns `passed=true`. A new checker per call means the breaker can never trip. | `internal/mcp/verify_symbols.go:30`, `internal/verify/prewrite.go:72,128,151` | Interim: rename the verifier to `go_syntax`, return `passed: null` with reason `unverified_language` for other languages, keep one shared checker, and correct the description. Tier 2 adds a real runner (§4.3). |
| 9 | Taint confidence | Every path starts at `exact`; sources and sinks are name substrings; it follows all edge kinds (CONTAINS, TESTED_BY, DOCUMENTS); the default sinks never match real `db.Exec`/`exec.Command`; one global state budget lets the first rule starve the rest. | `internal/taint/taint.go:149-170` | Cap at `high` (only a compiler may claim `exact`). Follow CALLS/INSTANTIATES only. Match sinks by fully qualified name. Give each source its own budget, per the spec. Emit blindspots for unresolved calls and reflection. |
| 10 | Contract extraction | Regex matches are marked `exact` and also `"inferred"`, which is not a repo confidence word; the existing `TestHeuristicContractsCannotBeExact` would refuse them. OpenAPI URIs become `http:///path`. `svc` is never reset. It duplicates `multirepo/contract*.go`. | `internal/multirepo/contracts_extract.go:52,77` | Delete it and extend the existing contract extractor. Contracts from `.proto` are now also covered by v1.1's gRPC routes. |
| 11 | Handoff on a stale index | When the diff against `built_at_sha` fails, it diffs against HEAD but still maps onto `built_at_sha` symbols. That is the drift this feature exists to prevent, and the caveat still says "diffing against built_at_sha". | `internal/mcp/handoff.go:138,149-155` | On fallback, do not map to symbols. List files with a `line_mapping_unaligned` caveat, or map new-side lines only if HEAD == built SHA. |
| 12 | Handoff deletions/renames | `+++ /dev/null` clears `curFile`, so deleted functions vanish (the largest blast radius). Renames show as "unindexed". | `handoff.go:73-75` | Track old and new paths separately. Map deletions on the old side and report their callers. Handle `-M` renames as old path → new path. |
| 13 | First dirty file lost | `TrimSpace` on all of the `git status` output turns `" M foo.go"` into `"M foo.go"`, and `[3:]` then yields `"oo.go"`. | `internal/mcp/prompt.go:84`, `internal/cli/prompt.go:83` | Use `git status --porcelain=v1 -z` and parse NUL-separated records. Shared helper and test. |
| 14 | Empty means unresolved | Handoff omits empty sections and swallows errors from `impact`/`Symbols`/`Files`/`CurrentRun`; if `Symbols` fails, every hunk becomes "unindexed". | `handoff.go:109,170-171,237,335` | Emit an explicit "none found (unresolved, not absent)" section. Errors become caveats, and a failed lookup aborts with a reason rather than mislabelling. |
| 15 | Doc truth | mcp-tools says `verify_symbols` gives compiler/LSP diagnostics and `skeleton` gives a "70-90% reduction". The portal doc claims the hardcoded SVGs are gone. The commit message claims Phases A–E. | docs | Rewrite to what ships, with measured numbers only (§6.4). |
| 16 | Missing docs/changelog | `prompt`, `handoff`, `scope`, `snapshot` are absent from `docs/CLI.md`, `docs/reference/cli.md` and `USER_GUIDE`. No CHANGELOG entry. No test guards CLI↔doc parity. | `internal/cli/docs_sync_test.go` | Add the sections and an [Unreleased] entry. Add `TestEveryCommandIsDocumented`, walking `root.Commands()` against CLI.md headings. |
| 17 | `--hook` mode | It cannot work as a Claude Code `UserPromptSubmit` hook: the hook passes JSON on stdin, but `prompt` requires a positional argument. | `internal/cli/prompt.go:36` | Read the hook JSON from stdin when `--hook` is set. Output the hook's `additionalContext` contract. Golden test. |

### 2.3 P2: correctness and performance

| # | Area | Defect | Fix |
|---|---|---|---|
| 18 | Singleflight | Uses the first caller's ctx for all callers, so one cancellation fails everyone. The key omits run ID, built SHA and guardrails. | Run the shared work on a detached ctx with its own timeout, and have each waiter select on its own ctx. Key on (op, runID, builtSHA, normalized input, options). |
| 19 | Handoff budget | Header, goal, caveats and section headers are not counted. Minimums are forced (5 symbols, 3 unindexed). `TruncatedCounts` is never emitted, and `--json` loses the capsule. | Count every emitted byte. Make the never-dropped set explicit and over-budget-safe (it emits a "budget too small" caveat). Add the capsule to `Response`. Test `len(out) <= budget*4`. |
| 20 | Circuit breaker | Half-open admits every caller. | Admit one probe (CAS on a probing flag); the others fast-fail until the probe resolves. Concurrency test under `-race`. |
| 21 | X-ray | The loop window stops tracking new keys after 256 and never evicts. Failure streaks mix sessions. p95/p99 are clamped at 5000 ms. Text output hides the new fields. CSV is unescaped. `--since` does not take durations. An invalid `--export` is silently ignored. | LRU-evict the window. Key streaks by session. Add buckets to 60 s plus an overflow bucket reported as `>60s`. Use `encoding/csv`. Accept `24h`/`7d`. Validate flags. |
| 22 | Taint budget and cost | One global budget; follows all edge kinds; full scans on big indexes. | Per-source budget; CALLS-only adjacency loaded once per call; benchmark on the pulse index (§6.4). |
| 23 | `max_out_degree` | Counts every edge kind; raw prefix scope (`internal/api` matches `internal/apikeys`); missing from `Policy.Configured()`; `Result.SARIF()` unused. | Dependency kinds only; segment-aware prefix; register in `Configured()`; wire SARIF into `policy --format sarif` or delete it. |
| 24 | Deadcode BFS | Cancellation `break` is a no-op; every exported symbol is a root; interface implementations are falsely dead. | Duplicate of `capability/deadcode`: delete it, and port the bitset to `capability/deadcode` only if a benchmark shows a win. |
| 25 | Scope brief | Words of 3+ letters ("the", "fix") match paths by substring; size/header checks are disabled; it guesses `*_test` names that may not exist. | Reuse `context`'s task parser and stopwords. Use the `tests` capability for recommended tests. |
| 26 | IDE manifests | Unmarshal errors are ignored, so a malformed file is overwritten. Non-`mcpServers` keys are dropped. Writes `mcpServers` into `.vscode/mcp.json`, where VS Code reads `servers` with `type: stdio`. Unwired. | Delete it; `cli/clients.go`/`install.go` already do this correctly. Add Gemini/Cursor there if wanted. |
| 27 | Tour / miner / criticality | Random start (map iteration); "main" matches "domain"; `fmt.Errorf` counted as `%w`; bad CSV numbers become 0. All unwired. | Fix and wire through MCP `tour` (it exists in `capability/tour`), or delete. |
| 28 | Watch bulk fallback | Re-indexes in place; no temp DB or atomic swap. | Keep in place: it matches the store's model and the index lock (see §5, which rejects the swap). Document it. |

### 2.3b P2 additions (#29–#38), in scope for whoever fixes P2 #18–28

| # | Area | Defect | Fix |
|---|---|---|---|
| 29 | `stats --session` | Events filtered out by session are counted as `OutsideRange` (`auditsummary.go:364-366`). | Count them separately as `filtered_session`; test. |
| 30 | `scope` flags | Local `--json` shadows the global flag (`cli/scope.go:86`). | Use the global flag. |
| 31 | Grounding classification | Any path containing "test" (e.g. `attestation/`) is classed as a test; scope prefix `internal/cli` matches `internal/client`. | Segment-aware test detection and prefix matching; tests. |
| 32 | Grounding anti-noise | The common English words "context" and "symbol" count as tool mentions for the bypass. | Require a backticked or `graphlume <tool>` form; test. |
| 33 | `TimeoutMS` | Not validated (0, negative, huge). | Clamp to [50, 5000] ms with a validation error; test. |
| 34 | Handoff tests ranking | Recommended tests are sorted alphabetically, not by evidence. | Order by signal strength (proven CALLS edge first), as `tests` does. |
| 35 | Misnamed tests | `TestPreWriteCatchesUndefinedSymbol` feeds a syntax error; `TestSnapshotPackPullAndDelta` tests no delta. | Rename them to what they prove or make them prove it. |
| 36 | Profiles | The six new tools are full-profile only, which is undocumented. | Decide `skeleton`/`handoff` for `compact`; document the profile of each. |
| 37 | Audit rotation | The spec's flock rotation (`max_mb`, `retention_days`) is absent. | Bounded rotation under a file lock, with a writers-during-rotation race test (§6.1), or document as not implemented. |
| 38 | `structure_test.go:929-932` | Passes by mapping `taint_check→policy`, `skeleton→outline`, `verify_symbols→verify`, none of which reach those tools. | Map each MCP tool to the CLI command that really reaches it, or list it as MCP-only explicitly. |

### 2.4 Dead code shipped as features (no production caller)

- **`semantic`:** the whole package; no `Embedder` implementation.
- **`patterns`:** `AnalyzeDeadCode`, `NewBitset`, `MineConventions`.
- **`temporal`:** `AnalyzeGitHistory`, `ParseGitLogOutput`, `HotspotScore`.
- **`multirepo`:** `ExtractContractsFromContent`.
- **`slice`:** `PackCacheAligned`, `ValidateSyntax`.
- **`telemetry`:** `IngestCSV`, `ComputeRiskScore`.
- **`edit`:** `VerifySyntax`; the "pre-commit AST gate" is not in the write path.
- **`dx`:** `GenerateIDEManifests`, `GenerateTour`.
- **`policy/check`:** `Result.SARIF()`.
- **`observe`:** `RingBuffer`; the OTLP exporter does not use it or the breaker.
- **`config`:** `ConfigSnapshot`, `HookFormat`.
- **`structure_test.go:929-932`:** passes by mapping `taint_check→policy`, `skeleton→outline`, `verify_symbols→verify`. None of those reach the tools.

**Rule for remediation:** each item is either wired with a test through a user-facing surface, or deleted. Nothing stays exported and unused.

### 2.5 What is solid (keep)

- Tool registration consistency (`names.go`, `fullOnlyTools`, descriptions); the min-confidence and answers test tables updated.
- Grounded output is control-character-stripped, wrapped in `<graphlume_context readonly>`, and every path is checked with `os.Stat`.
- Hunk-header parsing, including the default count of 1.
- The int8 quantiser (symmetric, maxAbs/127, clamped, cosine on dequantised values).
- `cache_order`: tiers sorted, de-duplicated, stable prefix hash.
- Denylist classification order.
- Taint termination (visited set, depth and state caps).
- Hotspot subject redaction with bounded `git log`.
- Percentile maths within range; bounded tool and day maps.

---

## 3. Specification conformance (summary)

| Spec | Implemented | Partial | Stub/missing | Notes |
|---|---|---|---|---|
| Enterprise plan (prompt/handoff/x-ray) | sanitizer, path check, top-5, unindexed entries, exact/inferred split, "never claim tests passed", recommendations | precedence, bypass, budget, hunk mapping, truncation, histogram, anomaly detection, `stats --export` | ranked tests, redaction, flock rotation (`max_mb`/`retention_days`), OTLP ring buffer + breaker, 8 of 10 gate tests | raw arguments still logged |
| Next-gen A–D | `max_out_degree` | watch bulk, temporal formula, taint | rules engine (`forbid_edge`, Tarjan, `check --rules`), semantic providers/store/hybrid, federation, refactor engine, all 7 tables, SLO benches | most of A–D is absent |
| Phase E | skeleton, `cache_order`, denylist, miner, criticality, tour (all but skeleton unwired) | deadcode, snapshot, IDE manifests, scope | LSP pool, `ingest-signals`, `file_classifications`/`repo_conventions`/`symbol_signals` tables | prewrite is a Go parse only |

---

## 4. Gap implementation plan (enterprise grade)

**Principles** (these are GraphLume's existing invariants; every task must keep them):
- Only a compiler may claim `exact`.
- An empty result means unresolved, not absent.
- No network by default (`docs/security.md`).
- Repository builds run only with consent (`accuracy.indexers.repo_builds`, `--allow-repo-build`).
- Every number in a doc is measured on a named corpus.
- New tables come with migrations and a `schema_version` bump.
- Every exported surface has a production caller and a test.

### Tier 0: blockers (P0 #1–5)

| Area | Work |
|---|---|
| Containment | Add `skeleton` path containment, a secret-file refusal and a size cap. Audit every MCP tool that takes a path for the same flaw; `taint_check` and `verify_symbols` take paths and content. |
| Snapshot | Rework as in #2. Until then, hide `snapshot pull` behind `--experimental`, or remove it. |
| Audit | Arguments become a hash plus shape; persistent salt; redaction. Add a one-time note in `stats` that logs written before this version may contain raw arguments, and a `graphlume stats --purge-args` to rewrite them. |
| CI | Make gofmt and lint clean. |
| Publishing | Add excludes and leak-check patterns; rewrite the portal doc. |

### Tier 1: honesty, wiring, deletion (P1 #6–17, §2.4)

1. **Defaults and precedence:** grounding default off (your decision); unconditional env; precedence test.
2. **Verify, taint and contract honesty:**
   - `verify_symbols` relabelled `go_syntax`, with `unverified_language` for other languages.
   - Taint capped at `high`, CALLS-only, per-source budget, fully qualified sinks, blindspots.
   - Contract duplicate deleted.
3. **Handoff correctness:** stale fallback (#11), deletions and renames (#12), porcelain `-z` (#13), explicit unresolved sections and surfaced errors (#14), budget accounting and JSON capsule (#19).
4. **Wire or delete:**
   - **Wire:** `cache_order` into `prompt`/`handoff`/`context` output; it is cheap and directly useful. Denylist into `context`/`scope` as a `do_not_read` block. Hotspot advisories via the existing `capability/hotspots`.
   - **Delete:** the duplicates (patterns deadcode, temporal hotspot, `contracts_extract`, `dx/ide_manifest`) and the unwired `semantic`, `telemetry` and `tour` code, unless Tier 2 picks them up in the same change.
5. **Docs:** CLI.md and reference sections for `prompt`, `handoff`, `scope`, `snapshot`; USER_GUIDE "Grounding and handoff" page; CHANGELOG; mcp-tools corrected; commit-message claims corrected in the PR description; doc-parity test.
6. **`--hook` stdin contract** (#17), with a golden test.

### Tier 2: finish what is worth finishing

| Feature | Design (fits the repo) | Acceptance |
|---|---|---|
| **Pre-write verification with a real checker** | Use the existing LSP bridge (`internal/lsp`, `RunLSPBridge`), not a new pool. One long-lived server per language per MCP process, an idle-shutdown timer, and a semaphore of 4 overlays. Diagnostics with a 1,500 ms deadline. Runs only binaries already on PATH, and never runs the repository's build: gopls `-remote=auto` off, tsserver without plugins. Breaker shared per language. | Broken Go/TS/Python overlays report the exact line and column. A missing server returns `unverified`. A hung server trips the breaker within 1.5 s. No disk writes. |
| **Taint v2** | Lattice (Untainted / Tainted(src) / Sanitized). Language rule packs keyed on fully qualified names: Go `database/sql.(*DB).Exec`, `os/exec.Command`; Python `cursor.execute`, `subprocess.run`; Node `child_process.exec`. Uses v1.1's ORM, HTTP and gateway edges for cross-service flows. SARIF output via `policy`. | SQLi, command-injection and path-traversal fixtures in 4 languages: true positive, sanitized and parameterized negatives. Recursion terminates in under 100 ms. Confidence never exceeds `high`. |
| **Semantic retrieval (opt-in)** | Local-only provider interface. The first provider is an optional Ollama endpoint on loopback, off by default, consent recorded in user config, timeout 250 ms, breaker. Vectors in `.graphlume/vectors.db` with int8 storage. Seeds tagged `discovery_mode: semantic_seed`; expansion uses graph edges only. | With the provider off, behaviour is unchanged. Recall@5 within 2% of float32 on a named query set. Fallback within 250 ms. |
| **Rules engine (`forbid_edge`, acyclic packages)** | Extend `policy` (it already has architecture and `no_new_cycles`), not a new `internal/rules`. Add a `forbid_edge` rule with glob scopes and a minimum confidence on the repo's tier scale. Tarjan SCC for package cycles. `policy --format sarif`. | Exact `file:line` for each violation. Deterministic cycle path. Under 100 ms on a 100k-symbol index (measured). |
| **Snapshot (real)** | As in #2, plus `snapshot pull --from <file>` first. URL download comes later, behind the same consent and allow-list model as indexer downloads (`internal/indexer` fetch). | Pack on revision A, advance to B, pull, then `graphlume index` re-indexes only the changed files. A corrupt or oversized archive leaves the live index untouched. |
| **Temporal/ADR** | Fold into `capability/hotspots`: symbol-level churn, reverts and fix commits; ADR mentions from `docs/adr`. Commit subjects are redacted with `observe/redact`. No new table until a query needs it. | Advisory appears in `context`/`handoff` for H ≥ 6; fixture repo; no emails or URLs in output. |

### Tier 3: specification items to redesign or reject (they conflict with invariants)

| Spec item | Conflict | Decision |
|---|---|---|
| Atomic `rename(2)` index swap; `mode=ro` readers; rebuild into `index.db.tmp` | The store is WAL with an index lock and in-place resolve writes, and readers already open `mode=ro` with `busy_timeout`. A rename over a live WAL database separates it from its `-wal`/`-shm` files. | **Reject.** Keep the in-place model and the mutation-sequence reload (shipped in 1.0.1). |
| `.graphlume/config.json` | The repo has user YAML plus `.graphlume.yml`, which is treated as untrusted. | **Reject.** Grounding settings live in user config only. |
| Confidence words `exact\|inferred\|semantic` | The repo uses exact/high/medium/low. | Map "inferred" to high/medium/low, and keep "semantic" as a discovery mode, not a confidence. |
| OTLP/SIEM export; Ollama; `snapshot pull --url` | `security.md`: nothing makes a network request by default. | Each is opt-in with explicit consent, loopback by default, and documented in security.md. |
| Taint and refactor claiming `exact` | Only a compiler may claim `exact`. | Cap at `high`. Refactors use `capability/rename`/`move`, which already restrict to proven references. |
| Phase D new refactor engine | Duplicates `capability/rename` and `move`. | Extend those (add parameter); there is no second engine. |
| Unmeasured SLOs and percentages | No corpus, no baseline. | Replace with benchmarks on named corpora (§6.4); publish numbers only after measuring. |
| New tables without migrations | `schema_version` discipline. | Every table ships with a migration, an up/down test and a `schema_version` bump, only when a feature needs it. |

---

## 5. Architecture notes

- **One engine per capability.** The commit adds parallel implementations of deadcode, hotspots, contracts, IDE config, rules and refactor. Each duplicate doubles the maintenance cost and splits behaviour. Remediation extends the existing package.
- **The MCP surface is a public API.** The six new tools are full-profile only. Decide whether `skeleton`/`handoff` belong in `compact` (they are high-value for agents) and document it. Snake_case tool names (`taint_check`, `verify_symbols`) differ from every other tool; rename them to `taint` and `verify-overlay` (or similar) before release, because renaming after release breaks clients.
- **Bounded resources.** Every new cache, window or pool has a cap and an eviction policy, with a test that drives it past the cap.
- **Determinism.** No map iteration in output ordering (tour, scope). Sorted, stable output, and golden tests run 50 times with shuffled inputs.

---

## 6. Testing, CI and release-gate plan (all local; nothing on origin)

### 6.1 Test layers per change

| Layer | What | Where |
|---|---|---|
| Unit | Each fix above has a failing-first test that names the defect: `TestSkeletonRefusesPathsOutsideTheRepository`, `TestSnapshotPullNeverTouchesALiveWALIndex`, `TestAuditNeverPersistsRawArguments`, `TestPorcelainFirstLineKept`, `TestHandoffDeletedFunctionReportsCallers`, `TestHandoffStaleFallbackDoesNotMapLines`, `TestTaintNeverClaimsExact`, `TestHalfOpenAdmitsOneProbe`, `TestGroundingEnvBeatsFlagAndConfig`. | the package |
| Property/fuzz | Hunk parser, porcelain parser, CSV export, template URL reducer, snapshot extractor (zip/gzip bomb, path traversal), `cache_order` byte stability (50 shuffled runs). | `go test -fuzz` for 2 min each in gate 4 |
| Concurrency | Singleflight with cancelled leaders; breaker half-open storm; audit writers during rotation; LSP pool overlay semaphore. All under `-race -count=20`. | the package |
| Integration | MCP round trip for every new tool through `executeRoot`/the in-process server: JSON shape, `Verdict`, provenance, the empty-means-unresolved note. CLI golden output for `prompt --hook`, `handoff --json`, `stats --export csv`. | `internal/mcp`, `internal/cli` |
| Security | Path containment for every path-taking tool (absolute path, `..`, symlink, Windows `C:\`). Secret-file refusal. No raw arguments in `audit.jsonl` (grep test). The publish leak check refuses `/Users/`. | `internal/security`, `scripts` |
| Doc parity | `TestEveryCommandIsDocumented`; the existing `TestToolReferenceMatchesTheServer`; CHANGELOG has an entry for every new command or tool. | `internal/cli`, `internal/mcp` |
| Real-repository regression | Re-run the per-route audit (`pulse-audit/audit.py --compare`) on the pulse snapshot. No regression from the 99.5% route coverage, 2,640/0 handlers, 1,785 routes reaching tables, or 25/25 spot-check. Add handoff/prompt checks to it: line-shift accuracy on scripted edits. | scratchpad corpus |

### 6.2 Local CI gates (run in order; any failure stops the line)

1. **Gate 1, hygiene:** `gofmt -l` empty; `go vet ./...` (also `-tags soak`, `-tags perf`); `golangci-lint run ./...`, including `GOOS=windows`; `go mod tidy` diff clean; `licenses --check`.
2. **Gate 2, tests:** `scripts/ci-local.sh`: race on every package, `internal/cli` in 3 shards of 25 minutes each, end-to-end on this repo, fixture benchmark, cross-compile, govulncheck.
3. **Gate 3, public tree:** `scripts/publish.sh <out> --verify`. Runs gate 2 inside the export plus the VS Code tests and the leak check, including the new path and attribution patterns.
4. **Gate 4, deep:** fuzz (2 minutes per target), soak (8 minutes), scale (250k symbols), latency (`TestP95*`), and 4 pinned real repositories (prometheus, nest, commons-lang, scrapy) with determinism digests.
5. **Gate 5, origin parity:** the Linux CI mirror in Docker at runner size (`--cpus 4`, `GOMAXPROCS=4`); Windows `GOOS=windows go test -c` for every package plus Windows lint.
6. **Gate 6, user journeys:** `scripts/first-run.py` (38 checks) plus new journeys: `prompt --hook` round trip, `handoff` after scripted edits, and `stats --export`.
7. **Gate 7, release:** release dry run (cross-builds, cgo builds in Docker, checksums, version stamp, MCP bundles, SBOMs, formula syntax, container image). CHANGELOG section present for the tag.
8. **Gate 8, real-repository audit:** the pulse audit comparison from §6.1, with no regression.

### 6.3 Release criteria

- Gates 1–8 pass on the exact commit to be tagged, with logs kept under `scratchpad/p10/gates/<sha>/`.
- No P0 or P1 open. P2s are either fixed or listed under "Known limitations" in CHANGELOG.
- Every number in README, docs or the CHANGELOG is backed by a benchmark output stored with the gate logs.
- The tool and command names are final; snake_case is resolved before tagging.
- Nothing is pushed, tagged or run on origin until you ask.

### 6.4 Performance budgets (measured, not asserted)

| Path | Budget | Corpus |
|---|---|---|
| `prompt` grounding, warm | p95 ≤ 250 ms | pulse snapshot (17.7k files), 200 scripted prompts |
| `handoff` | p95 ≤ 2 s | pulse, 50 scripted diffs |
| `skeleton` | p95 ≤ 5 ms per file under 64 KB | GraphLume repo |
| `taint` (diff-scoped) | p95 ≤ 400 ms | pulse |
| `stats` summary | ≤ 1 s per 100k audit lines, O(1) memory | synthetic log |
| Policy rules | ≤ 100 ms | GraphLume and pulse |

A budget that is missed becomes a P2 with its measurement attached. It is never quietly relaxed.

---

## 7. Decisions needed from you

1. **Grounding default:** off (honours "opt-in"; recommended) or on?
2. **Release scope:** fold the remediated `a33fc3e` surface into **v1.0.1**, or ship v1.0.1 as it was verified and put this in the next version?
3. **Duplicates:** delete the parallel implementations in favour of the existing packages (recommended), or keep both?
4. **Tool names:** rename `taint_check`/`verify_symbols` before release?
5. **Network features:** Ollama, OTLP export, snapshot pull by URL. Keep them out of this release (recommended), or ship them as opt-in with consent?

---

## 8. Execution order

1. Create the `remediation/a33fc3e` branch and merge `v1.1` into it.
2. **Tier 0:** one commit per finding, each with its failing-first test.
3. **Tier 1:** honesty, wiring and deletion, then docs and the doc-parity test.
4. **Gates 1–8:** fix, re-run, keep the logs.
5. Fast-forward `dev` (local only).
6. **Tier 2:** each feature on its own branch with its own gate run, in this order: verify-overlay, taint v2, rules, snapshot, temporal, semantic.
