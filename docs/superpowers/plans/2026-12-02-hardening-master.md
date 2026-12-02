# GraphLume Hardening: Master Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement every fix and enhancement accepted in the RFC and blueprint reviews, in an order that keeps `incremental == full` true at every commit.

**Architecture:**
- Nine workstreams (W0-W8), **227 tasks** in total, each with its own task-level TDD plan.
- W0 builds the correctness oracle. Every behaviour-changing task after it is gated on that oracle.
- W1 ships small fixes for live defects at once.
- W2-W6 do the engineering, in the order of `docs/rfc-review/README.md` §5 as changed by `docs/rfc-review/solutions.md` §3.
- W7 and W8 (launch and agent UX) run in parallel, because they do not touch storage.
- Every user-visible behaviour change is behind a config key that defaults to today's behaviour.

**Tech Stack:**
- Go 1.26 (toolchain go1.26.11), pure Go, `CGO_ENABLED=0` releases.
- modernc.org/sqlite: v1.56.0 today, **v1.63.0** after W2 Task 1.
- SQLite in WAL mode with FTS5.
- The MCP Go SDK; Claude Code hooks.
- GitHub Actions: attestations, cosign, CycloneDX.

**Source of truth for decisions:** each plan's **"Corrections to the review"** section wins. Then, in order:
1. `docs/rfc-review/final-review.md` §0;
2. `docs/rfc-review/solutions.md`;
3. `docs/rfc-review/README.md`.

---

## 1. Workstream plans

| ID | Plan | Tasks | What it delivers | Starts after |
|---|---|---|---|---|
| W0 | [w0-oracle](2026-12-02-hardening-w0-oracle.md) | 19 | A new `OracleDigest` (separate from `RegistryDigest`); equivalence and git-history replay; selection-superset check; mutation fuzz; `GRAPHLUME_CRASHPOINT`; v7 golden fixtures; EXPLAIN-plan goldens for all 47 named hints plus 1 dynamic; `doctor --baseline`; RC6 measurement; reader-age watchdog | D1 |
| W1 | [w1-live-defects](2026-12-02-hardening-w1-live-defects.md) | 13 | Pulled-proof floor check (against the looked-up commit) and `pull.workflow`; `/mcp/<token>` Host guard; `edge_withdrawals` so `accuracy` and `ResolutionPrecision` count withdrawn edges; reader reopen; DB-open lint; Python config not staged over a project's own; typescript 5.9.3 pinned as a verified peer; Java `--targetroot` plus a disposable Maven copy; SECURITY.md and docs claims plus lint; M21 comments | none |
| W2 | [w2-storage](2026-12-02-hardening-w2-storage.md) | 21 | modernc v1.63.0 alone, then `OFDLocking`/`Fdatasync` behind config; separate writer connection; `journal_size_limit`; read-only detection without a probe; locks for unlocked writers; whole file in one transaction (T7→T8→T9); index and ANALYZE cleanup; FTS optimize cut; flip plus chunked reclaim; staged proof apply; WAL-pin fix; compressed FTS text (conditional) | W0 T1-T5, T13, T9-T12 per task |
| W3 | [w3-security-ci](2026-12-02-hardening-w3-security-ci.md) | 27 (0-26) | T0 `engine.*` switches; B1-B7 (redaction data step, `ValidatePath`, `GRAPHLUME_SCIP_CACHE_DIR`, per-language consent beside the bool, token-file ACLs, per-pass panic counts); C1-C6 (typed `ResolutionReason`, `prior_detail`, go/types scope with scoped retraction); E2/E3 | W0 digest; T11 after W2; T22/T25/T26 after D1 |
| W4 | [w4-freshness-process](2026-12-02-hardening-w4-freshness-process.md) | 36 | Fixes to the uncommitted scaling work (queued files first, livelock after upgrade, pulse full-rebuild threshold, backlog crash loss); `resolve_queue`; per-language extractor version; async refresher; lock sidecar for every holder; writer lease; fairness and tickets; slot governor; Windows ctime; audit `Dropped`; lazy init (own packages ≤ 3 ms); `mcp_tool` hook spike, then hook | W0; W2 T4 |
| W5 | [w5-identity-invalidation](2026-12-02-hardening-w5-identity-invalidation.md) | 21 | `SymbolSignature` gains **5** flags (Private, Trait, Singleton, Conditional, RefImpl); stable file id plus `stable_key`; v2 `ReplaceFile`; Go-only compiler-row survival; SCIP symbol→`stable_key` map; `summary_hash`; per-scope crossing; locality above the cap; fact-family hashes with filtered binders; durable tier; M9 `pickCapped` fix (unconditional); `doctor --engine`; read-path gate. All behind `index.incremental_engine: v2` | W0 all; W2 T9; W3 T19-T22; D3 |
| W6 | [w6-scip-indexers](2026-12-02-hardening-w6-scip-indexers.md) | 25 | Hardened archive extractor; native verified npm install (opt-in); Node preflight and managed Node; `GRAPHLUME_CA_FILE`; out-of-tree tsconfig; Vue shadow inside the project; overlay container with host cache directory; streaming coverage and withdrawals; go/types measurement, then cache only if the numbers justify it; `indexers list` columns and `fix --safe`; air-gap bundle; proof keyed by build config; Windows weekly job | T17 after W0 and W4 hand-off |
| W7 | [w7-supply-chain-launch](2026-12-02-hardening-w7-supply-chain-launch.md) | 24 | Release chain (L3-ready build, `sha256:` digests); installer verification; attestation `auto` and `.graphlume/proof-source.json` provenance (not per edge: the CHECK at `0001_schema.sql:205`); pull honours `GRAPHLUME_OFFLINE` (live egress gap); THIRD_PARTY from buildinfo; `graphlume_nootlp` default (−10.3 MB); DCO with line-aligned import; server.json check; Winget; zero-egress gate; docs; OAuth design | W1 T2 before T10/T13 |
| W8 | [w8-agent-ux-accuracy](2026-12-02-hardening-w8-agent-ux-accuracy.md) | 21 | One `DefaultProfile` (4 defaults today; flipping to compact breaks 40 tests, so it needs D9); `alwaysLoad`; 1/2 ms latency buckets; mcp-latency; hooks (recorder, targeted deny, opt-in ranged read plus Write interlock, PostToolUse capture spike); `claude -p` paired eval with pre-registration; calibration via a no-SCIP vs exact clone; accuracy protocol and docs lint; `graphlume-bench` | T18 after W0 and W3 T19; T19 after W1 |

## 2. Phases and order

```
Pre-flight  D1: commit the uncommitted scaling work (W0, W3, W4 line numbers assume it)
Phase A     W0 lanes {T1→T2} {T3} {T7} {T9} {T17} in parallel      ║  W1 T1..T13 (serial)
Phase B     W2 T1 (modernc, alone) → T3 → T4 → …                   ║  W7, W8 independent tasks
            W3 (T0 first)        W4 Phase A (scaling fixes)
Phase C     W2 T7→T8→T9 (one transaction per file)  →  W3 T19-T22  →  W5 (v2 engine, flag off)
Phase D     W4 hand-off/lease → W6 T15→T16→T17 (streaming) · W6 T18→T19 (go/types: measure, then decide)
Phase E     Only if measured targets fail: mmap CSR · generation files · daemon (not planned)
```

**Hard gates:**
1. No task that changes resolution, invalidation or write paths merges without the W0 equivalence suite passing, including history replay on at least three repos. Per W0: SCIP-tier equivalence excludes edited files, and the selection-superset check runs with go/types off.
2. Every behaviour change ships behind its key, defaulting to today's behaviour, for one release. The keys are:
   - `freshness:` (W4);
   - `engine.*` (W3);
   - `index.incremental_engine` (W5);
   - the W6 install, container and stream keys.
3. W2 Task 1 (modernc v1.63.0) lands alone. Its gates: the full suite, the W0 plan goldens, and `doctor --baseline` compared before and after.
4. W5 starts only after D3, and its Task 1 lands before its Task 6 (W5 correction 2).
5. W5 Task 12 (the M9 `pickCapped` fix) is independent and unconditional: it may land as soon as W0 lands, ahead of the rest of W5, because it fixes a live full-index bug.
6. W5 Tasks 20-21 (read-path measurement and any adjacency cache) run only after W0 timings exist; Task 21 is built only if Task 20 says so.

## 3. Cross-workstream file sequencing (mandatory)

26 files are edited by tasks in more than one workstream. Tasks touching the same file **never run in parallel**. The controller runs them in the order below, rebasing each on the previous one.

| File | Order |
|---|---|
| `internal/pipeline/reresolve.go` | W0 T3 → W4 T6 → W4 T7 → W5 T1 → W5 T7 → W5 T11 → W5 T17 → W5 T19 |
| `internal/indexer/run.go` | W1 T11 → W3 T7 → W6 T1 → W6 T8 → W6 T10 → W6 T12 → W6 T13 → W6 T14 |
| `internal/cli/commands.go` | W0 T16 → W2 T5 → W3 T26 → W4 T29 → W5 T19 → W6 T9 → W6 T11 |
| `internal/pipeline/compilerindex.go` | W1 T8 → W3 T6 → W4 T25 → W6 T7 → W6 T12 → W6 T17 → W6 T20 |
| `internal/config/config.go` | W3 T0 → W2 T2 → W3 T8 → W4 T1 → W5 T3 → W6 T1 → W8 T1 |
| `internal/registry/replace.go` | W2 T7 → W2 T8 → W4 T4 → W5 T5 → W5 T6 → W5 T10 |
| `internal/pipeline/incremental.go` | W2 T9 → W4 T11 → W5 T3 → W5 T7 → W5 T8 → W5 T18 (W5 T8 moves into W2 `ApplyFile`, see W5 plan) |
| `internal/cli/editrefresh.go` | W4 T14 → W4 T17 → W4 T18 → W4 T20 → W4 T22 → W5 T3 |
| `internal/indexer/provision.go` | W1 T9 → W6 T1 → W6 T4 → W6 T6 → W6 T22 |
| `internal/registry/writer.go` | W3 T1 → W2 T19 → W2 T20 → W2 T21 → W5 T5 |
| `internal/store/sqlite.go` | W2 T3 → W2 T4 → W0 T9 → W2 T10 (W0 T9 rebases on W2 T4 if both are pending) |
| `.github/workflows/ci.yml` | W0 T19 → W3 T12 → W7 T4 → W7 T14 |
| `internal/cli/index_artifact.go` | W1 T1 → W1 T2 → W7 T13 → W7 T10 |
| `internal/cli/serve_http.go` | W1 T3 → W3 T9 → W3 T10 |
| `.github/SECURITY.md` | W1 T12 → W7 T15 → W7 T21 |
| `internal/pipeline/resolve.go` | W4 T8 → W5 T15 → W8 T18 |
| `.github/workflows/weekly.yml` | W7 T20 → W7 T22 → W6 T25 |
| `README.md` | W7 T15 → W7 T21 → W8 T19 |
| `internal/cli/agentserver.go` | W1 T6 → W4 T30 |
| `internal/indexer/java.go` | W1 T10 → W6 T13 |
| `internal/cli/docs_claims_test.go` | W1 T12 → W7 T21 |
| `internal/registry/analyze.go` | W1 T13 → W2 T13 |
| `internal/registry/compilerproof.go` | W2 T18 → W6 T15 |
| `internal/registry/reresolve.go` | W4 T3 → W5 T1 |
| `internal/cli/index.go` | W4 T12 → W5 T3 |
| `internal/claudeconfig/hooks.go` | W4 T36 → W8 T7 |
| `internal/resolve/infer/{language,resolver}.go` (comment edits) | W1 T13 → W3 T20 → W5 T12 (M9 fix) |

**Migration numbering:** every migration takes the next free number **at execution time** (`NNNN = max + 1`; `store.LoadMigrations` refuses duplicates, `migrate.go:78-80`). W2's names `0008_storage_indexes.sql` and `0009_file_text.sql` are placeholders for "next" and "next + 1". Two tasks that add migrations never run in parallel.

## 4. Execution protocol for Sonnet subagents

Use superpowers:subagent-driven-development. One fresh subagent per task.

**Dispatch (controller):**
1. Pick the next unchecked task whose `Depends on` items are all checked and whose files are not held by a running task (§3).
2. Dispatch an implementer with `model: sonnet`. The prompt is the task's full text (Agent brief, Files, Steps), the plan's "Corrections to the review" section, and §4 of this file.
3. Run tasks in parallel only with disjoint files, each in its own `isolation: worktree`.
4. After the implementer reports, run two reviews:
   - **Spec review** (sonnet): the diff does what the task says, no more.
   - **Code review** (opus, or `/code-review`) for tasks touching `internal/store`, `internal/pipeline`, `internal/registry`, `internal/resolve`, `internal/hookrouter`, `internal/cli/index_artifact.go`, `internal/cli/serve_http.go` or `.github/workflows`.
5. Send fixes back to the same implementer, then re-review. Check the task only when its "Done when" commands pass on the controller's machine.

**Token budget:**
- Planning these 227 tasks cost about 30M effective tokens across nine Opus agents.
- For execution:
  - run at most 3-4 implementers at once;
  - give each only its task text, not whole plan files;
  - keep RTK active (it starts in new sessions).

**Implementer rules (paste into every dispatch):**
- Follow the steps in order. Write the failing test first and show the FAIL output before implementing.
- Touch only the files in **Files**. If another file must change, stop and report.
- Plan code was **not compiled**, except W8 Tasks 12, 13 and 15-21. Expect drift: adapt to the real code and report every deviation.
- Run `go vet ./...`, `go test -race ./<touched packages>/...` and `golangci-lint run ./<touched packages>/...` before committing.
- Commit with the given message. Author is the repo default (Satyendra Singh). **No `Co-Authored-By` and no AI attribution lines.**
- Never push, tag, release, publish, or open PRs or issues. Skip and report steps marked **MAINTAINER ACTION**.
- Never index a real repository or touch `~/.graphlume` in tests. Use `t.TempDir()` fixtures.

**Commit and branch policy:**
- Work on `dev` or a worktree branch cut from it.
- Merges and pushes happen only when the maintainer says so.
- Everything ships as v1.1.0.

## 5. Pre-flight (controller, once)

- [ ] **Step 1: D1.** The maintainer commits (or explicitly re-scopes) the uncommitted scaling work: `internal/cli/{autoindex,index,root,watch}.go`, `internal/pipeline/{incremental,reresolve}.go`, `incremental_slices*.go` and `resolvebacklog.go`. W0, W3 and W4 line numbers assume it is present.
- [ ] **Step 2: Baseline green.**

  Run:
  ```bash
  go build ./... && go test -race ./...
  ```
  Expected: PASS. If anything fails, record it first.
- [ ] **Step 3: Record the toolchain.** Run `go version` and `golangci-lint version`.

## 6. Maintainer decisions

| # | Decision | Blocks |
|---|---|---|
| D1 | Commit the uncommitted scaling work | pre-flight; W0, W3 T22/25/26, W4 |
| D2 | One passive `wal_checkpoint` on pulse's index (reader-pin check) | W2 T19 |
| D3 | Un-park `SymbolSignature` (now **5** missing flags; M8 is a confirmed live bug) | W5 |
| D4 | `internal/observe`: make `graphlume_nootlp` the default build (−10.3 MB) | W7 observe task |
| D5 | DCO inbound path via the line-aligned import script | W7 T16-T17 |
| D6 | Winget first submission (manual, in your name) | W7 Winget job |
| D7 | Attestation policy: `auto` default, `required` opt-in | W7 T10-T11 |
| D8 | No competitor matrix at launch | W7 docs |
| D9 | Make `compact` the MCP default (user-visible; 40 tests change) | W8 T1 |
| D10 | Run the measurements: `baseline.sh`/`rc6-measure.sh` on pulse, W2 timings, W8 corpus, capture and bench runs (network or paid API) | W0 T15-16, W2 T1/T15/T16, W8 T10/T14/T17/T21 |

## 7. Known live bugs the plans confirm (fix early)

| Bug | Where | Task |
|---|---|---|
| Removing C `static`/`private` leaves a call unresolved (M8) | `registry/reresolve.go:36-43` | W5 T1 (needs D3) |
| Own definition beyond the 1,000-row window loses to `conftest.py` (M9) | `infer/resolver.go:1114-1180` | W5 T12 (unconditional) |
| `accuracy` and `ResolutionPrecision` skip withdrawn edges | `registry/accuracy.go:240-244` | W1 T4-T5 |
| Pulled artifact with empty `head_sha` accepted | `cli/index_artifact.go:664` | W1 T1-T2 |
| `index pull` / `scip pull` ignore `GRAPHLUME_OFFLINE` | `cli/index_artifact.go`, `scip_pull.go` | W7 T13 |
| Backlog files not taken first; sliced passes livelock after upgrade; backlog loses callers on crash | uncommitted `reresolve.go`, `incremental.go`, `resolvebacklog.go` | W4 Phase A |
| `/mcp/<token>` accepted through a tunnel Host | `cli/serve_http.go:252-253` | W1 T3 |
| Staged `pyrightconfig.json` overrides the project's `[tool.pyright]` | `pipeline/compilerindex.go:646-686` | W1 T8 |
