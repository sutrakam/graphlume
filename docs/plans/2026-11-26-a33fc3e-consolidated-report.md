# a33fc3e and v1.1: consolidated review and gate report

**Date:** 2026-11-26

**Sources:**
- 3 independent Opus reviewers of a33fc3e: MCP/CLI/grounding/handoff/x-ray, analysis packages, docs/config/specs.
- `rev-checks.log`: build, vet, gofmt, lint and race tests at a33fc3e.
- The v1.1 full gate on 5db65d1 (task b5571w658).

**Fix plan:** `2026-11-26-a33fc3e-review-and-remediation-plan.md`. The `#` numbers below refer to it, with #29–38 added to the plan by this report. Fixes are in progress on the local branch `remediation/a33fc3e` (workflow `wf_6f5fa5cd-082`).

**Reading the tables:** each item was checked against the code. "Found by" counts how many of the 3 reviewers found the same defect on their own.

## Verdict

- **a33fc3e is not mergeable as is.**
  - It fails CI: 8 files fail gofmt and lint reports 26 issues.
  - It ships an arbitrary file read over MCP.
  - It can corrupt a live index through `snapshot pull`.
  - It persists raw tool arguments.
  - Several features are described as working but are stubs or unwired.
- **v1.1 is sound apart from one deterministic test failure.** The protocol, ORM and portal work is fine. The failing test is now fixed (28da6f3) and still has to be re-gated.

## 1. Gate and test results

| Run | Result | Detail |
|---|---|---|
| a33fc3e build, vet | PASS | |
| a33fc3e gofmt | **FAIL** | 8 files: `mcp/{auditsummary,names}.go`, `mcp/{answers,minconfidence}_test.go`, `context/prompt.go`, `config/config.go`, `dx/scope.go`, `cli/structure_test.go` |
| a33fc3e golangci-lint | **FAIL** | 26 issues: 9 gosec, 9 errcheck, 3 staticcheck, 3 gofmt, 1 nilerr, 1 errorlint |
| a33fc3e race tests | PASS except `internal/cli` | `internal/cli` hit Go's 10-minute timeout because it ran as one unsharded package. The dump shows tests parked at `t.Parallel`, which is queueing, not a proven deadlock. CI runs this package as 3 shards of 25 minutes; the workflow's edge stage re-checks it for freezes. |
| a33fc3e `tests/architecture` | PASS | |
| v1.1 `publish --verify` (macOS) | **FAIL → fixed** | `TestSystemContractsFindDriftAcrossTwoIndexes`. The v1.1 client list rewrote the "Outbound calls:" line the test asserts on, and the caveat still said gRPC and GraphQL were invisible. Fixed in 28da6f3 (caveat corrected, assertion updated); the targeted test passes. |
| v1.1 Linux CI mirror (Docker, 4 CPUs) | **FAIL → fixed** | Same test, failing identically. That makes it deterministic, not caused by load. |
| v1.1 `first-run.py` | PASS | 38/38 journeys |
| v1.1 release dry run | PASS | cross-builds, checksums, bundles |
| v1.1 pulse audit (earlier) | PASS | 99.5% of routes found, handlers 2640 correct / 0 wrong, 1,785 routes reaching tables, 978 routes fully correct, 24/25 on the spot-check |

**Re-gate still owed:** gates 1–8 on the head of `remediation/a33fc3e`. The workflow's Gates stage does this.

## 2. Ranked findings for a33fc3e

### P0: blockers (security, data loss, CI)

| Rank | # | Finding | Found by | Where |
|---|---|---|---|---|
| 1 | 1 | The `skeleton` MCP tool reads any file on disk: absolute paths, `../` paths, `~/.ssh`, `.env`. Unknown extensions pass through almost verbatim, over HTTP too, with no size cap. | 3/3 | `mcp/skeleton.go:33-39`, `prune/prune.go:46` |
| 2 | 2 | `snapshot pull` can corrupt the live index. Pack copies a WAL database raw, so committed frames are lost. Pull renames over a live database, leaves stale `-wal`/`-shm` files, and locks a file no writer uses. | 2/3 | `dx/snapshot.go:29,146-154` |
| 3 | 2 | Snapshot integrity is optional (an empty `--sha` skips the check), the manifest is never read, and gzip decompression is unbounded, so a gzip bomb can fill the disk (gosec G110). Pack writes `"head"` and schema `1` as constants. | 2/3 | `dx/snapshot.go:94,120`, `cli/snapshot.go:32` |
| 4 | 3 | The audit log still writes raw arguments, so `arg_hash` adds no privacy. The salt is random per process, so hashes do not match across restarts. No redaction is applied. | 1/3 + lint | `mcp/audit.go:182` |
| 5 | 4 | CI fails: gofmt (8 files) and lint (26 issues: nilerr `prompt.go:296`, empty branch `handoff.go:113`, ineffective `break` `deadcode.go:106`, G301/G110). | 3/3 + run | `ci.yml:39-42` |
| 6 | 5 | The public export would leak data. `.mcp.json` holds `/Users/...` paths. The portal doc holds local paths, the private corpus name, an AI-attribution line and false claims. Neither file is excluded, and the leak check does not catch `/Users/`. | 1/3 | `.mcp.json`, `docs/PORTAL_ARCHITECTURE_AND_FIXES.md`, `scripts/publish.sh:72` |

### P1: wrong or misleading output

| Rank | # | Finding | Found by |
|---|---|---|---|
| 7 | 9, 22 | Taint claims `exact` from name matching. It follows every edge kind; its default sinks never match the real `db.Exec`/`exec.Command`; one global budget lets the first rule starve the others. | 2/3 |
| 8 | 8 | `verify_symbols` never runs a compiler or LSP. Every non-Go file passes, and a new breaker per call means it never trips. Its docs promise "compiler and LSP diagnostics". | 3/3 |
| 9 | 11 | Handoff on a stale index maps HEAD diffs onto `built_at_sha` symbols, which is the drift the feature exists to prevent, and it gives no caveat. | 1/3 |
| 10 | 12 | Handoff drops deleted files entirely, which carry the largest blast radius. Renames show as "unindexed". | 1/3 |
| 11 | 13 | The first dirty file is lost: `TrimSpace` followed by `[3:]` turns `" M foo.go"` into `"oo.go"`. This is in both MCP and CLI. | 1/3 |
| 12 | 14 | Handoff breaks "empty means unresolved": it omits empty sections and swallows errors from `impact`/`Symbols`/`Files`/`CurrentRun`. | 1/3 |
| 13 | 10 | `contracts_extract` marks regex matches `exact`, uses the non-word `"inferred"`, and builds `http:///path` URIs. It duplicates `multirepo`, and the existing guard test would refuse its output. | 1/3 |
| 14 | 6 | Grounding is on by default although it is documented as opt-in. | 1/3 |
| 15 | 7 | `GRAPHLUME_PROMPT_GROUNDING` is ignored unless a user config file exists, and `--no-ground` beats the env variable. | 1/3 |
| 16 | 17 | `--hook` cannot work as a `UserPromptSubmit` hook, because the hook sends JSON on stdin but the command requires a positional argument. | 1/3 |
| 17 | 15 | Several docs are false. The portal doc says "100% dynamic", but map.js still falls back to fixed demo data from the private corpus (fixed in v1.1 81a59af). The mcp-tools claims are overstated. The commit message claims Phases A–E, but about 35–45% of the specified files exist. | 2/3 |
| 18 | 16 | No CLI.md, reference or user-guide section for `prompt`/`handoff`/`scope`/`snapshot`, no CHANGELOG entry, and no test guards CLI-to-doc parity. | 2/3 |

### P2: correctness and performance

| Rank | # | Finding |
|---|---|---|
| 19 | 18 | Singleflight uses the first caller's ctx, so one cancellation fails every waiter; its key omits run, SHA and guardrails. |
| 20 | 20 | The circuit breaker lets every caller through while half-open. |
| 21 | 19 | The handoff budget is not exact (headers and minimums are not counted), `TruncatedCounts` is never emitted, and `--json` loses the capsule. |
| 22 | 21 | X-ray: the loop window stops tracking after 256 keys and never evicts; streaks mix sessions; p95/p99 are clamped at 5000 ms; CSV is unescaped; `--since 24h` is not accepted; an invalid `--export` is ignored. |
| 23 | 29 | `stats --session` counts filtered events as `OutsideRange`. |
| 24 | 23 | `max_out_degree` counts CONTAINS, TESTED_BY and DOCUMENTS edges; its prefix scope lets `internal/api` match `internal/apikeys`; it is missing from `Configured()`; SARIF is unused. |
| 25 | 25, 31, 32 | Scope and grounding matching is noisy: 3-letter words match paths; a path containing "test" (`attestation/`) is classed as a test; `internal/cli` matches `internal/client`; the common English words "context" and "symbol" trigger the bypass. |
| 26 | 24 | The deadcode BFS ignores cancellation, makes every exported symbol a root, and duplicates `capability/deadcode`. |
| 27 | 26 | IDE manifests overwrite malformed files, drop other keys, and write the wrong VS Code schema. Unwired; duplicates `cli/clients.go`. |
| 28 | 27 | Tour starts from a random point; "main" matches "domain"; the miner counts any `fmt.Errorf`; bad criticality CSV numbers become 0. All unwired. |
| 29 | 34 | Handoff ranks tests alphabetically, not by evidence. |
| 30 | 33, 30 | `TimeoutMS` is not validated; `scope` has a local `--json` that shadows the global flag. |
| 31 | 28 | The watch bulk fallback re-indexes in place. This is correct for the store's model; it only needs documenting. |

### P3: tests, dead code, docs

- **Misnamed tests (#35):** `TestPreWriteCatchesUndefinedSymbol` feeds a syntax error; `TestSnapshotPackPullAndDelta` tests no delta.
- **Structure test (#38):** `structure_test.go:929-932` passes by mapping tools to CLI commands that never reach them.
- **Dead exported code (§2.4):** `semantic` (the whole package), `patterns` deadcode and miner, `temporal` hotspots, `ExtractContractsFromContent`, `PackCacheAligned`/`ValidateSyntax`, `telemetry`, `edit.VerifySyntax`, `GenerateIDEManifests`/`GenerateTour`, `Result.SARIF`, `observe.RingBuffer`, `ConfigSnapshot`/`HookFormat`.
- **Undocumented profiles (#36):** the 6 new tools are full-profile only, and the docs don't say so.
- **Audit rotation (#37):** the spec's audit rotation is not implemented.

## 3. Specs versus the repository (all 3 reviewers agree)

**Rejected, because they conflict with invariants:**
- The atomic `rename(2)` index swap, which would break WAL.
- `.graphlume/config.json`.
- `exact|inferred|semantic` as confidence words.
- Taint and refactor claiming `exact`.
- Network features on by default: Ollama, OTLP, `snapshot --url`.
- New tables without migrations.
- Unmeasured SLOs and percentages.

**Duplicates of existing packages:**
- hotspots → `capability/hotspots`
- deadcode → `capability/deadcode`
- IDE manifests → `cli/clients.go`
- rules → `policy`
- contracts → `multirepo`
- refactor → `capability/rename`/`move`

**Not implemented:** watcher, delta and WAL patching; `internal/rules`; the semantic provider and store; temporal gitlog and ADR; the LSP client; federation; refactor; every new schema table.

## 4. What is solid (keep)

- Tool registration consistency.
- Grounded output is sanitised and delimited, with `os.Stat` path checks.
- Hunk-header parsing.
- The int8 quantiser.
- `cache_order` byte stability.
- Denylist ordering.
- Taint termination.
- Hotspot subject redaction.
- Percentile maths within range.
- Bounded tool and day maps.

## 5. Status of the remediation

| Item | State |
|---|---|
| P0 #1 (containment) | In progress: 84999bc "Contain every file a tool reads for a caller to the repository" |
| P0 #2–5, P1 #6–17 | Queued in the workflow's Implement stage (Opus), each with a test written to fail first |
| P2 #18–38 | Queued; #29–38 were added to the workflow's plan copy by this report |
| Tier 2 in this release | Rules engine (`forbid_edge`, Tarjan cycles, SARIF); `snapshot pull --from <file>` |
| Deferred to known limitations | LSP verify-overlay, taint v2, semantic retrieval, temporal/ADR |
| v1.1 contracts test | Fixed in 28da6f3; full re-gate pending in the Gates stage |
| Origin | Nothing pushed or tagged |
