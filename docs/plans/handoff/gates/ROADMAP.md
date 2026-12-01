# GraphLume v1.1.0: release scope and roadmap

**Date:** 2026-11-26

**Release decision (owner, 2026-11-26):** v1.0.1 is never published. Origin has only v1.0.0 (`public-main` = 67e6485), so **every change not on origin ships as v1.1.0**:
- the a33fc3e remediation and the v1.1 work;
- semantic search;
- the §3 follow-ups;
- P0, P1 and P2;
- `deps.db`.

**Out of v1.1.0:** Tier 2 (§6) and the Skills/Tasks extensions until clients negotiate them. The CHANGELOG has one consolidated `## [1.1.0]` section, which replaces the unreleased `[1.0.1]` section, and every version string moves to v1.1.0.

**Inputs:**
- the a33fc3e review and remediation plan;
- the semantic search plan, `2026-11-26-semantic-search-plan.md`;
- the enterprise implementation guide;
- the hybrid RRF spec;
- the v2 enterprise blueprint, and a second agent's review of my assessment of it.

Every item here was checked against the code at `feature/semantic-search` (9eb46e6 + the semantic commits) and against MCP specification 2026-07-28. `file:line` references point at that tree.

**Status key:**
- **Agreed:** the owner has already approved it.
- **Proposed:** awaiting go-ahead.
- **In progress:** a workflow is running it.

## 0. Invariants every item keeps

1. **Confidence tiers are `exact`, `high`, `medium`, `low`.** Only a compiler may claim `exact`. Semantic, expansion and graph-proximity results are discovery modes, never confidences.
2. **An empty result means unresolved, not absent.** Nothing is penalised, deleted or hidden because "no callers" were found.
3. **No network by default.** Every download needs consent. The OS policy lock (§2.2) can forbid downloads outright.
4. **Repository config (`.graphlume.yml`) is untrusted.** It can tighten restrictions, never relax them. Settings live in user YAML; there is no `config.json`.
5. **Every new table ships with a migration, a `schema_version` bump and up/down tests.**
6. **Every number in a doc comes from a measured run on a named corpus.**
7. **The query path never writes** to `index.db` or the working tree.
8. **Output is deterministic:** no map-iteration order, no timestamps in stable tiers, integer comparisons where ranks are fused.

## 1. Already in flight

| Item | State | Where |
|---|---|---|
| Remediation (a33fc3e fixes, v1.1 merge, docs, packaging, gates). Its gate run is now an intermediate checkpoint, and its `[1.0.1]` labels are renamed to `[1.1.0]` in the integration step (§9). | In progress (workflow `wf_6f5fa5cd-082`, Verify stage) | `remediation/a33fc3e` |
| Opt-in local semantic search (blink-code-16M, pure Go), weighted RRF (§11), agent query expansion (§12) | In progress (workflow `wf_9418edf0-1f6`, Fetch stage) | `feature/semantic-search` |

## 2. P0

### 2.1 MCP 2026-07-28: stateless HTTP and session-independent state

**Finding:**
- The 2026-07-28 core removed the initialize handshake (SEP-2575) and `Mcp-Session-Id` (SEP-2567).
- go-sdk v1.8.0 supports the new version only when `StreamableHTTPOptions.Stateless = true`. GraphLume's handler (`internal/cli/serve_http.go:149`) sets `SessionTimeout` but not `Stateless`, so clients negotiate down to 2025-11-25.
- Roots, sampling and logging are deprecated (SEP-2577; earliest removal 2027-07-28).

**What depends on sessions today** (29 call sites in 5 files):

| Use | File | In stateless mode |
|---|---|---|
| Audit `session` field, used by x-ray loops and streaks | `internal/mcp/audit.go:364` | Use the identity scheme below |
| Delivered-range dedup ledger | `internal/mcp/dedup.go` | **Off.** It is server-side delta state, which the blueprint rightly cuts. See below. |
| Per-session usage statistics (`byID map[*sdk.ServerSession]`) | `internal/mcp/usage.go:451` | Key by the identity scheme; `stats` labels stateless rows per-client |
| In-process client/server sessions | `internal/mcp/invoke.go:71` | Unchanged: the in-process transport is stateful by construction |
| Workspace discovery through `ListRoots` | `internal/cli/serve_noindex.go:269` | Roots are deprecated and unavailable in stateless mode. Fall back in order: `--project`, the project path `install` writes into the agent config, then the working directory. If none resolves, print an explicit message rather than guessing. |

**Audit identity scheme.** Never invent a session.

| Order | Source | Key | Meaning |
|---|---|---|---|
| 1 | stdio transport | `stdio-<pid>-<start-unix>` | One process is one local agent session. |
| 2 | Optional `X-GraphLume-Session` header (HTTP) | Salted hash of its value | Client-asserted grouping for CI and multi-agent runners. It groups calls but proves nothing. |
| 3 | Stateful HTTP (protocol ≤ 2025-11-25) | `call.Session.ID()` | As today. |
| 4 | Stateless HTTP with no header | `session: unknown`, grouped by `client_name@version` | Per-client, not per-session. x-ray says so, and streaks and loops are reported per client. |

Two things are deliberately excluded:
- **The W3C `traceparent` trace ID.** It identifies one trace, and many clients start one per request. It is recorded as a per-call correlation field only.
- **A hash of client info, host and a time bucket.** It merges two instances of the same client and splits one session at every bucket boundary.

**Dedup in other modes:**
- In stdio and stateful HTTP, dedup stays on.
- A `fresh: true` parameter on `context`, `explore`, `outline` and `search` serves everything in full.
- The back-reference pointer text tells the agent to call again with `fresh: true` if it no longer holds the excerpt, for example after `/compact`.

**Flags:** `graphlume serve --http --stateless`, also settable in user config.
- **Default:** stateful in this release, so clients on 2025-11-25 keep their sessions.
- **Revisit** the default after measuring client support.

**Tests:**
- `TestServeHTTPStatelessNegotiates20260728`
- `TestServeHTTPStatefulStillNegotiates20251125`
- `TestAuditIdentityStdioHeaderStatefulStateless` (the 4 rows above)
- `TestStatelessNeverFabricatesSession`
- `TestDedupOffInStateless`
- `TestFreshServesFullExcerpts`
- `TestWorkspaceDiscoveryWithoutRoots` (the 3 fallbacks, plus the "none" message)
- `TestUsageStatsLabelledPerClientInStateless`
- `TestNoLoggingOrSamplingCapabilityUsed` (a guard, since none is used today)

The dual-protocol tests also cover `Mcp-Method`/`Mcp-Name` header validation, **if go-sdk v1.8.0 exposes it**. This is verified when written, not assumed.

### 2.2 OS policy lock and `doctor` checks

**Policy files:**
- Linux and macOS: `/etc/graphlume/policy.json`, which must be root-owned and not group- or world-writable.
- Windows: `%ProgramData%\GraphLume\policy.json`, whose ACL must allow writes only by Administrators or SYSTEM.

A policy file that fails its ownership check is refused, with a `doctor` error. It is never half-applied.

**Restrictions** are tighten-only down the stack: policy > env > user YAML > `.graphlume.yml`. A lower layer may tighten a restriction and never relax it.
- `allow_network_downloads` covers indexer provisioning, the semantic model, and any future fetch.
- `allowed_model_sha256: []`.
- `allowed_model_hosts: []` covers the mirror and the release host.
- `enforce_audit_redaction`.
- `allow_repo_build`: a policy `false` beats `--allow-repo-build`.

**Ordinary settings** keep env > CLI flag > user config > default, as implemented for grounding. Restrictions and settings are separate code paths with separate tests.

**`doctor`** extends the existing command. Exit 0 means healthy, 1 degraded with a remedy, 2 blocking.
- the active policy and its source;
- rejected overrides;
- semantic model integrity (offline SHA-256 of the cached asset against the pin and the policy allow-list);
- audit rotation state, once §3.1 lands.

**Tests:**
- `TestPolicyLockBeatsEnvFlagAndRepo`
- `TestLowerLayersOnlyTighten`
- `TestPolicyFileWithLooseOwnershipRefused` (Unix and Windows)
- `TestUntrustedRepoCannotSetModelURLOrHost`
- `TestPolicyForbidsSemanticDownloadEvenWithYes`
- `TestPolicyForbidsIndexerProvisioning`
- `TestDoctorExitCodes`
- `TestDoctorModelIntegrityOffline`

## 3. Follow-ups from the remediation (in v1.1.0)

| # | Item | Design |
|---|---|---|
| 3.1 | Audit log rotation across processes | `.graphlume/audit.lock` (flock on Unix, `LockFileEx` on Windows). Each write is open, check size, maybe rotate, write one line, close. The lock times out at 500 ms; on timeout the line is dropped and a counter incremented, never blocking a tool. Settings `audit.max_mb`, `retention_days` and `max_backups` live in user YAML. Test: 6 child processes writing in parallel; every line parses and the counts match. |
| 3.2 | Policy rules under 100 ms | Load only the edge kinds the active rules need, once per evaluation. Pre-aggregate edges to the package graph for layering, `forbid_edge` globs and Tarjan cycles. Test that the violations are byte-identical to the full-graph evaluation. The benchmark gate is 100 ms p95 on the synthetic 100k-symbol index. |
| 3.3 | Hotspots in every `context` call | Resolve HEAD by reading `.git/HEAD` and refs directly, with `git rev-parse` as the fallback. Cache per `(repo, head_sha)` behind a single in-flight computation. Wait at most 25 ms for a result, otherwise answer without hotspots and let the next call use the cache. |
| 3.4 | `skeleton` and `handoff` in the compact profile | The profile token-budget test is updated, and the new total is measured and reported. |

## 4. P1

### 4.1 Stack-trace resolver

A new deterministic parser, separate from `internal/trace`, which reads OpenTelemetry exports.
- **Formats:** Go panics and goroutine dumps, Java and Kotlin frames (`at pkg.Class.method(File.java:42)`, `Caused by`, `... N more`), Python tracebacks, V8 stacks (JS/TS, with source-map paths kept as written).
- **Prefixes:** container and CI prefixes are stripped (`/app/`, `/go/src/<module>/`, `/home/runner/work/<repo>/<repo>/`, `C:\\a\\`) by matching longest suffixes against indexed files. A prefix list alone is not trusted.
- **Output:** for each frame owned by the repository, the symbol, its skeleton signature and its tests, with the deepest owned frame marked as the primary suspect. Frames outside the repository are listed as such, never dropped.
- **Surface:** an MCP tool, `trace_lookup` or a name in the house style, in the full profile only; and `graphlume trace-lookup < file` on the CLI.
- **Input cap:** 256 KB.
- **Tests:** golden traces per language, path-prefix ambiguity (two files sharing a suffix gives an unresolved frame with both candidates), and a fuzz target for each parser.

### 4.2 Warning when a sibling worktree edits the same file

- **How:** `git worktree list --porcelain`, then `git -C <sibling> diff --name-only` for each sibling in parallel, with a 100 ms overall deadline. On timeout or error, skip silently and note that it was skipped.
- **When:** on `context`, `handoff` and `prompt` in a repository with several worktrees.
- **Output:** a one-line advisory per overlapping file, naming the sibling path and branch.
- **Constraints:** no background process and no writes under `.git/`.
- **Rejected:** shared per-commit base indexes in `.git/graphlume/`. They conflict with the in-place working-tree index and duplicate `snapshot pull`.
- **Tests:** an overlap is detected, the deadline is honoured, and a detached HEAD, a bare repository or a missing sibling are each tolerated.

### 4.3 Byte cap from `max_tokens`, and cursors bound to the index

- **Cap:** `max_bytes = max_tokens × 4` on every tool that takes `max_tokens`. Tools without it get a default cap, measured on the tool reference corpus, with a floor no smaller than today's largest default response.
- **Truncation:** only at item boundaries, with a `truncated` flag and an opaque `next_cursor`.
- **Cursor contents:** `(offset, run_id, mutation_seq)`. `mutation_seq` already exists on `index_runs` (`internal/store/migrations/0001_schema.sql:85`). A cursor from a changed index returns `stale_cursor` with a clear remedy, never silently shifted rows.
- **Ordering:** pagination order is the existing deterministic order.
- **Tests:**
  - `TestResponseCapDerivedFromMaxTokens`
  - `TestTruncationAtItemBoundary`
  - `TestCursorDetectsMutationAndNewRun`
  - `TestCursorTamperRejected` (HMAC with the per-server salt)

## 5. P2

| Item | Design notes |
|---|---|
| **MCP Resources** | The deny list (from `internal/security/paths.go` and the generated-file classifier) and the active policy rules (`.graphlume.yml` policy, §3.2). `ttlMs` and `cacheScope` are set only if go-sdk exposes them. Conventions are not offered, because the miner was deleted as unwired in v1.0.1 and would need rebuilding with a production caller first. The same data stays reachable through tools for clients without resource support. |
| **Generated-to-source redirects** | Minimal indexing of generated-file headers (`// Code generated ... DO NOT EDIT`, `// source: x.proto`, OpenAPI and sqlc headers) into a `generated_from` edge. When a lookup lands on a generated file, return a redirect to the source. It needs a migration if a new edge kind is persisted. |
| **Monorepo `--workspace`** | Extends the existing excludes: roots plus internal dependencies taken from `go.work`, `pnpm-workspace.yaml`, Maven modules and Bazel `BUILD` (read, never executed). Workspace definitions live in user YAML or `.graphlume.yml`, which can only narrow the scope. |
| **Schema columns** | Declarations parsed from Prisma, ORM structs, `schema.sql` and `structure.sql` are marked **`high`**. References in migrations are `medium` or `low`, with the caveat `incremental_migrations_not_replayed`. This extends the existing table symbols and READS/WRITES edges, not a parallel `symbol_table_edges` table. New column storage needs a migration. |
| **PR review brief** | A deterministic ordering by explicit factors, each shown raw: proven callers, hotspot churn, untested changed symbols, policy violations. No weighted formula. Delivered as an MCP prompt, which GraphLume already registers (`internal/mcp/guidance.go:205`), until clients negotiate the Skills extension. |

## 5b. Index of directly imported dependencies (`deps.db`, in v1.1.0)

**Purpose:** agents invent third-party SDK methods. GraphLume answers "does `stripe.Charge.Capture` exist, and what is its signature?" from the dependency actually pinned, without indexing whole module caches.

**Scope:** a package is indexed only if it is **both**:
1. imported in parsed repository source; **and**
2. pinned as a **direct** dependency, in `go.mod` (a `require` without `// indirect`), `package.json` with its lockfile version, or `pyproject.toml`/`requirements*.txt` with its lockfile version.

**Source of the dependency's code (read only, never executed, never downloaded):**
- **Go:** the module cache at the pinned version (`go env GOMODCACHE`, read through `go list -m -json` with `GOFLAGS=-mod=mod`, `GOPROXY=off` and `GOTOOLCHAIN=local`, so that no toolchain or module download happens).
- **Node:** `node_modules/<pkg>` for the lockfile version, `.d.ts` first.
- **Python:** the active virtualenv's `site-packages`, `.pyi` stubs first.

A package not present locally is reported as `not available locally`, never fetched.

**Content:**
- exported signatures, kinds and first doc lines, parsed with the existing parsers;
- no function bodies, no source excerpts beyond signatures;
- secret and generated-file rules still apply.

**Storage:** `.graphlume/deps.db`, a separate SQLite file with its own schema version and migrations.
- **Tables:** `dep_packages` (ecosystem, import path, version, bytes, last-access counter) and `dep_symbols` (name, kind, signature, doc summary, relative file).
- **Cap:** 50 MB by default (`deps.max_mb` in user YAML). Least-recently-used packages are evicted atomically before inserting.
- **Last-access counter:** a monotonic counter, not wall-clock time, so ordering stays deterministic.

**Filling:**
- lazily, on the first lookup that resolves an external import;
- or by `graphlume deps warm`, bounded by a deadline, which reports what it skipped.

The query path only reads. A lazy fill runs outside the request under the deps lock, and the response says when results were incomplete.

**Surface:**
- MCP `dep_lookup` (name in the house style; full profile) with `package`, `symbol`, `detail`;
- `context` attaches signatures for the external calls it cites;
- CLI `graphlume deps lookup|warm|status|prune`;
- `doctor` reports size against the cap.

**Confidence:** a signature read from the pinned source is `high`. It is `exact` only where a compiler index proves the call site binds to it (Go with go/types).

**Tests:**
- `TestDepsIndexesDirectImportsOnly` (indirect-only and imported-but-unpinned are both excluded);
- `TestDepsNeverDownloads`, run with the network disabled and empty caches;
- `TestDepsLRUEvictionEnforcesCap`;
- `TestDepsVersionChangeInvalidates`;
- `TestDepsQueryPathReadOnly`;
- `TestDepsMissingPackageReportedNotFetched`;
- `TestDepsSecretsAndGeneratedSkipped`;
- per-ecosystem goldens (Go module, npm `.d.ts`, Python `.pyi`).

**Eval:** a set of real API questions per ecosystem, on GraphLume, the fixtures and the private corpus. Report answer accuracy against the pinned source, plus the latency and size budgets.

## 5c. Agent workflow features (in v1.1.0; from the agentic grading spec, mapped onto existing code)

**Rule:** every item extends an existing subsystem. The spec's file map is not followed wherever it creates a duplicate.

| Spec flow | Existing code to extend | v1.1.0 design (corrections in bold) |
|---|---|---|
| **1. Diff grader `verify`** | `graphlume verify --contract` (`internal/cli/verify.go`) with `graphlume compile`; `internal/diffgraph`; `capability/impact`, `tests`, `testgap`; `analyze/db`, `analyze/config`; policy; `security/paths.go` | Add the checks to the **existing** `verify`. `--contract` is now optional, and `--changed` defaults to the working-tree diff (porcelain `-z`, `-M`). **A:** callers broken by a signature change. Callers proven at `exact` are hard failures; `high` and below are warnings. **B:** changed symbols with no covering tests, and edited tests that reach no changed symbol. **C:** new WRITES edges and new config **key names** (never values). **D:** new policy violations and secret-path hits. **E (scope drift):** compares against the contract from `compile`, or one that `prompt` can now emit. **No new `scope_handle` format.** A contract is the stateless handle, passed back as an argument. **Exit codes stay as they are today** (CI already relies on `code < 2`); new hard failures map onto the existing failure code. The report lists each factor raw, with no composite score. |
| **2. Escalation advisory** | `internal/mcp/auditsummary.go` (loops, streaks), §2.1 audit identity, hotspots, `multirepo` | An `escalation` block on `context` and `handoff`, only when a trigger fires, evaluated within a 5 ms budget from an in-memory ring buffer. **Loop key = (tool, arg_hash, index mutation_seq),** so re-running after an edit is not a loop. **Streaks count tool errors only;** an empty result is "unresolved", a normal outcome, not a failure. Repeated identical empty results do count as a loop. **Severities:** loops and streaks are `hard` only at ≥ 3 within 5 minutes; contract and hotspot triggers are **advisory** unless `verify` has proven a break. In stateless HTTP mode, triggers are **per client** and say so (§2.1). `escalate_to_human` is a recommendation in the payload, never a refusal. |
| **3. Sub-agent partition** | `capability/impact`, `analyze/db`, the §4.2 worktree warning | `graphlume partition <targets…>` (CLI) plus an MCP prompt; no new compact tool. Union-find over coupling edges: same file; a direct `exact` or `high` call; both WRITE the same table; both call the same symbol that is itself a target or in the diff (**this replaces the spec's vague "common helper"**). **Unresolved calls do not prove independence.** A partition containing a symbol with unresolved outgoing calls, or a file below the coverage floor, is marked `independence_unproven`, with the reason. Output is deterministic and lists each coupling reason. |
| **4. Minimal test plan** | `capability/tests`, `capability/testgap` | Add runner commands to `tests` output. Go: `go test -race ./pkg -run '^(A\|B)$'`. pytest: `-k`. Jest or Vitest, detected from `package.json`. Maven `-Dtest=Class#m1+m2`, Gradle `--tests`. **The tests' existing confidence and signal labels are kept:** proven edge, then same package, then filename convention. The gap queue extends `testgap`, ordered by `(proven_callers DESC, otel_span_count DESC (only if trace data is loaded), churn DESC, path, line)`. |
| **5. AGENTS.md brief** | `init --rules`, `agentsetup.go` (the `<!-- graphlume:guidance -->` managed block) | `graphlume brief --agents-md [--dir <subdir>] [--check]` regenerates **the existing managed block**, keeping everything outside it. **No new marker pair.** Sections: commands; top entry points; tables written and config keys (names only); ALWAYS / ASK / NEVER; policy one-liners. Plain Markdown, at most 120 lines at the root and 30–60 per subdirectory (our own limit). `--check` exits non-zero on drift. **The "2026 AGENTS.md spec", the "Claude 200-line guideline" and "Codex 32 KiB" claims are unverified and are not cited.** |
| **6. Byte cap, cursors, `impact --enumerate`** | §4.3; `capability/impact` | Cursors bind to **(run_id, mutation_seq)**, not the git revision, with HMAC. On a stale cursor, return JSON-RPC `-32602` **if the 2026-07-28 spec text and go-sdk confirm it** (otherwise the existing error code), with a clear remedy. `impact --enumerate` buckets: **`compiler_proven` (exact), `review_required` (high and medium) and `low_confidence` (low). Low is never dropped.** The spec's "safe for automated codemod" wording is removed: a proven call site still needs its new arguments chosen. Counts per bucket, plus `next_cursor`. |
| **7. Pre-edit dry run** | `plan-change` (`capability/planchange`), `capability/dryrun`, `impact` | `impact` gains `mode: dry_run` with `planned_symbols` and `planned_files` (and CLI `plan-change --symbols …`). The result combines: proven and high callers, multirepo contracts, tables, config keys, governing policy rules, sibling-worktree conflicts, and the minimal test command. A target missing from the index is reported as **"not in index (new, excluded, or misspelled)"**, not as hallucinated, because empty means unresolved. |
| **8. Stack-trace resolver** | §4.1 | As in §4.1, with a 256 KB input cap. **Java frames carry only `File.java`, so they resolve through `package.Class` to the indexed file, not by path-suffix matching.** Container prefixes are stripped by longest-suffix match for Go, Python and JS paths. Owned frames are mapped to their enclosing symbol by line range, external frames are counted, and the deepest owned frame is the probable fault. Churn and the minimal test command come from flow 4. |
| **0. P0 foundation** | §2.1, §2.2 | As in §2.1 and §2.2. **Rejected from the spec:** the traceparent trace ID and the client/IP/time-bucket hash as session keys (§7), and **removing roots.** Roots stay for clients on protocol ≤ 2025-11-25, with the fallback chain for stateless mode. The OS lock loader goes where the layering test allows (`internal/config` or `internal/security`), **not** `internal/policy`, which is the architecture-rules engine. |

**Spec invariant 6 ("zero bloating of compact"):** no **new** tool joins `compact`. Promoting the existing `skeleton` and `handoff` (§3.4) still stands, with its token cost measured and reported.

**Tests.** The spec's acceptance tests, adapted to the extended surfaces, all required:

| Spec test | Adaptation |
|---|---|
| `TestServeHTTPDualProtocol` | none |
| `TestAuditStatelessSessionSeparation` | Concurrent clients are separated by `X-GraphLume-Session` when it is sent. Without the header, they are grouped per client and labelled as such, never by an invented session. |
| `TestOSPolicyMonotonicPrecedence` | none |
| `TestCursorInvalidatesOnReindex` | Also checks invalidation on a `mutation_seq` bump. |
| `TestByteCapDerivesFromMaxTokens` | none |
| `TestSiblingWorktreeOverlapAndTimeout` | none |
| `TestStackTraceResolverAllFourLanguages` | none |
| `TestVerifyCatchesBrokenExactCaller` | none |
| `TestVerifyCatchesUnreachedTest` | none |
| `TestVerifyDetectsNewDBWriteAndConfigKey` | none |
| `TestEscalationTriggersOn3LoopCalls` | none |
| `TestPartitionDisjointAndTableCoupled` | none |
| `TestTestPlanMinimalCommands` | none |
| `TestBriefAgentsMDCompliance` | Applies to the existing guidance block. |
| `TestImpactEnumerateExactVsReviewBuckets` | Three buckets. |

Plus:
- `TestVerifyExitCodesUnchangedForCI`;
- `TestEscalationLoopIgnoresReRunAfterIndexChange`;
- `TestEscalationEmptyResultIsNotFailure`;
- `TestPartitionMarksIndependenceUnproven`;
- `TestEnumerateKeepsLowBucket`;
- `TestDryRunMissingTargetSaysNotInIndex`;
- `TestBriefPreservesProseOutsideGuidanceBlock`;
- `TestJavaFrameResolvesByPackageClass`.

## 5d. Adoption and trust items (in v1.1.0; engineering parts of the launch plan)

| Item | Lane | Design | Tests |
|---|---|---|---|
| `graphlume stats --card [--days N] [--svg]` | A | Built only from what GraphLume observed: calls, failures, answer bytes and the bytes/4 estimate (labelled as an estimate), loops and streaks caught, and files pointed at (stated as an upper bound). Also the count of outbound requests GraphLume itself made, which is normally 0. **It never says "tokens saved".** The one agent benchmark found no token advantage. It also makes no claim about what the agent sends to its model provider. | `TestStatsCardNeverClaimsTokensSaved`, `TestStatsCardCountsGraphLumeNetworkRequests`, `TestStatsCardDeterministic` |
| Portal static export: `ui export --view … --out x.html` | C | One self-contained file: no external URLs, a CSP meta tag, index data only, a header with the revision and the confidence legend. Secret paths are omitted, and the bytes are deterministic. Explicit command only. | `TestPortalExportSelfContained`, `TestPortalExportDeterministic`, `TestPortalExportExcludesSecretPaths` |
| PR impact comment | E | Extends the existing `action.yml` sticky comment and `pr_impact` with the `verify` results, as raw factors with a minimal test command and no LLM calls. It runs on `pull_request`, **never `pull_request_target` with the PR head checked out**, with least-privilege permissions. actionlint clean. | `TestActionCommentIncludesVerifyFindings`, `TestActionNeverUsesPullRequestTargetWithPRCheckout` |
| `init --ide all` | E | An alias of the existing `--agents` detection for every supported client, with the same consent and local-scope rules. | `TestInitIdeAllAliasesAgents` |
| Enterprise trust pack (`docs/enterprise/`) | Release | How to verify the existing cosign keyless signatures and build-provenance attestations (`cosign verify-blob`, `gh attestation verify`) and the SBOM. Jamf and Intune templates for the policy file, with the ownership and ACLs the loader requires. A 14-day pilot playbook using `stats --export` and `stats --card`. | doc-parity and link checks |
| `scripts/verify-zero-egress.sh` plus a new **airgap gate** | Release + Gates | Cross-builds `linux/amd64`, then under `docker run --network none` runs: `init`, `index` and `resolve` on the payment fixture, `semantic enable --model-dir`, a hybrid search, `deps lookup` against a read-only module cache, `verify`, `skeleton` and `doctor`. Any network attempt or error fails it. The script refuses to run without `--network none`. | gate 8 (`airgap`) on the release commit |
| FAQ and comparison pages | Release | Real questions (offline code intelligence for regulated teams, controlling agent context on large monorepos, deterministic PR checks). Measured numbers only, no superlatives, no unverified market statistics, plus a "what GraphLume does not do" section. | the Final stage's claims check |

**Owner decisions, not in the pipeline:**
- the public `graphlume-bench` repository (paid agent runs; its results decide any token claim);
- a domain-verified MCP Registry namespace (needs a domain; today it is `io.github.sutrakam/graphlume`);
- any public launch activity.

## 6. Later (not in v1.1.0)
- **Skills (SEP-2640, Beta) and Tasks (`io.modelcontextprotocol/tasks`):** adopted only when supported clients negotiate them, and nothing in GraphLume runs long enough to need Tasks today. Workflows stay as MCP prompts until then.
- **Tier 2:** LSP checking, taint data-flow, temporal history tables, static deadlock detection. Each on its own branch with its own gate run.

## 7. Rejected, with reasons

| Proposal | Reason |
|---|---|
| Confidence `exact \| inferred \| semantic` | Breaks invariant 1. |
| `exact` for ORM and Prisma columns | A parsed declaration is not compiler proof; use `high`. |
| Fusion assigning confidence (`assignConfidence`) | Search rank is relevance, not proof. |
| Penalising "dead" code on reachability | Breaks invariant 2. Only compiler-proven dead code or explicit deprecation is penalised. |
| Float epsilon tie-break | It is non-transitive and breaks determinism. Integer scores with `symbol_id` as the last key instead. |
| Shared base indexes in `.git/graphlume/` | Conflicts with the in-place working-tree index; duplicates `snapshot pull`. |
| A hash of client info, host and a time bucket as the session | It makes up an identity. |
| `traceparent` trace ID as the session | It identifies one trace, not one session. |
| A 24 KB fixed response cap | Smaller than `context`'s default pack. The cap is derived from `max_tokens` instead. |
| Absolute `eval --fail-under-ndcg 0.75` | Unrealistic. The gate is relative to the BM25 baseline per corpus. |
| `.graphlume/config.json`, `rules.yaml` | The repo uses user YAML plus `.graphlume.yml`, and the latter is untrusted. |
| The upstream `*-int8` model files | Their quantisation scales are undocumented. We convert from float32 with our own scheme, with parity checked against the reference. |
| MCP sampling for query expansion | Deprecated in 2026-07-28 (SEP-2577). |

## 8. Unverified claims (do not build on them until checked)

- "Anthropic Skills public beta on 2026-11-24": not checked.
- SEP-2243 (`Mcp-Method`/`Mcp-Name` header validation) and SEP-2549 (`ttlMs`/`cacheScope`) as **go-sdk v1.8.0** features: to be checked in the SDK source when §2.1 and §5 are written.
- Any throughput figure for third-party Go embedders (for example "74.6k vectors/sec"). Ours come from our own benchmarks only.

## 9. Order and gates (single release v1.1.0)

1. **Let the two running workflows finish.** The remediation gate run is an intermediate checkpoint. Its fixes stand; its v1.0.1 readiness report does not decide the release.
2. **Integration branch `release/v1.1.0`:** cut from the final `remediation/a33fc3e`, then merge `feature/semantic-search`.
3. **P0:** §2.1 stateless HTTP and session-independent state, then §2.2 the policy lock. §2.2 lands before the semantic download is reachable by default.
4. **§3 follow-ups:** audit rotation, policy rules under 100 ms, the hotspot cache in `context`, and `compact` gaining `skeleton` and `handoff`.
5. **P1:** §4.1, §4.2 and §4.3; they are independent.
6. **P2 (§5), `deps.db` (§5b) and the agent workflow features (§5c).**
7. **Version bump to v1.1.0 everywhere:**
   - CHANGELOG: one consolidated `## [1.1.0] - <release date>` section, replacing `[1.0.1]`, plus Known limitations;
   - the Action's default release, CITATION and the README;
   - installation and package manifests. Those keep the v1.0.0 checksums until the v1.1.0 release exists, per the release checklist.
8. **Gates 1–8 plus the semantic and deps gates,** run on the exact `release/v1.1.0` commit, with a readiness report.
9. **Owner decisions after the report:**
   - fast-forward `dev`;
   - export to the public repository;
   - publish the `models-v1` asset;
   - tag and release v1.1.0.

   Nothing reaches origin before the owner says so.

Every branch keeps its gate logs under `scratchpad/p10/gates/<sha>/`, and every merge into `dev` is a fast-forward the owner asks for.
