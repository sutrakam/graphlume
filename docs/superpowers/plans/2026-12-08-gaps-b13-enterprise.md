# Batch 13: Shared Team Server and Compliance Audit Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start.
>
> **Before this batch:** batch 4 (shared store), batch 5 (E4: pool by bytes, R3: one writer per repo) and batch 7 (R4: `serve --shared`) must be done.
>
> Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** one `serve` process serves every repository to a team, with per-repo token scopes, server-side sync, atomic index swaps, rate limits, metrics and a tamper-evident audit log fit for compliance review.

**Spec:** register §13 (E1–E3, E5–E15). E4 is in batch 5.

## Global Constraints (batch)

- **Scope is enforced at the routing layer, not per tool.** A repo outside a token's scope gives a 404, the same answer as a repo that doesn't exist, so scope can't be probed.
- **The audit hash chain's format is versioned** (`chain_v: 1`). Old logs without a chain verify as "unchained", never as tampered.
- **Compliance mode fails closed:** if the audit log can't be written, the call is refused (503) and nothing is answered.

## Review Focus

1. **A token scoped to repo A asks `estate` or `search` across all repos:** results from B never appear, not even in counts or "did you mean" hints. `TestScopeHidesOtherReposEverywhere` runs over every tool that answers across repos.
2. **An index swap during a long `trace` call:** the call finishes on the old index; the next call sees the new one; the old file is closed once nothing uses it. `TestSwapKeepsInFlightCallsOnOldIndex`.
3. **The audit log rotates mid-chain, and then a rotated file is deleted:** `audit verify` reports exactly which file is missing and where the chain breaks. `TestAuditVerifyMissingRotatedFile`.
4. **A push webhook flood:** many pushes to one repo collapse into one pending sync. `TestSyncCoalescesPushes`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 13.1 | E1 | `internal/cli/serve.go`, new `internal/cli/serve_all.go`, `internal/mcp/router.go` | `serve --http --all` (or `--repos <file>`) mounts `/r/<id>/mcp` and `/r/<id>/api/v1` for every registry repo, opened lazily through the batch-5 pool. Tools take an optional `project`; `estate` answers across all of them. `/repos` lists the ids the token can see | `TestServeAllRoutesPerRepo`; `TestToolProjectArg`; `TestEstateAcrossServedRepos` | Pass |
| 13.2 | E2 | `internal/cli/serve_team.go:30-49,340`, router | Tokens gain `repos:` (ids or globs) and `paths:` (path globs within a repo). The router answers 404 for repos outside scope; path scope filters results after the query, with counts recomputed | `TestTokenRepoScope404`; `TestTokenPathScopeFilters`; `TestScopeHidesOtherReposEverywhere` | Pass |
| 13.3 | E3 | new `internal/sync/` (scheduler, webhook receiver) | `serve --all --sync`: `git fetch` each repo on `sync.interval` or from a push webhook (GitHub, GitLab or generic HMAC). An incremental update goes to staging, then the swap from 13.5 | `TestSyncOnSchedule`; `TestWebhookHMACRequired`; `TestSyncCoalescesPushes` | Pass |
| 13.4 | E5 | new `deploy/helm/graphlume/`, `deploy/k8s/`, `deploy/systemd/graphlume.service`, `docs/guides/team-server.md` | Helm chart and manifests (non-root uid, PVC for the store, liveness `/healthz`, readiness `/readyz`); a systemd unit with sandboxing options; a TLS guide using a reverse proxy | `helm lint`, `kubeconform` on the rendered templates; `systemd-analyze verify` where available; `TestReadyzReportsFreshness` | Pass |
| 13.5 | E6 | `internal/store/swap.go` (new), the pool | Builds go into `<db>.staging`, which is then renamed into place. The pool holds a refcounted handle per generation, so in-flight calls finish on the old one, which closes when its count reaches zero | `TestSwapKeepsInFlightCallsOnOldIndex`; `TestOldGenerationClosed` | Pass |
| 13.6 | E7 | new `internal/ratelimit/`, router | Token bucket per token (and per client IP when there is no token), configured in the token file: `rate: 10/s`, `burst: 40`. Over the limit → 429 with `Retry-After` | `TestRateLimit429RetryAfter`; `TestOneTokenCannotStarveAnother` | Pass |
| 13.7 | E8 | new `internal/observe/metrics.go` (call `observe.Init`), `/metrics` | Prometheus counters and histograms for calls, latency and errors per repo, tool and token-name; watch lag and update count (the XF7 fields) | `TestMetricsExposed` (scrape and parse) | Pass |
| 13.8 | E9 | `internal/auditfile/auditfile.go`, new `internal/cli/audit_verify.go` | Each line carries `prev` (sha256 of the previous line) and `chain_v`. At rotation, a trailer line holds the file's final hash, signed with the trust key, and the next file's first line points to it. `audit verify [--dir]` walks the chain | `TestAuditChainVerifies`; `TestAuditEditedLineDetected`; `TestAuditDeletedLineDetected`; `TestAuditVerifyMissingRotatedFile`; `TestUnchainedOldLogReported` | Pass |
| 13.9 | E10 | `internal/mcp/audit.go:49-95` | Add `repo`, `remote_addr`, `user_agent`, and `subject` (empty until SSO exists) | `TestAuditLineHasRepoAndAddr` | Pass |
| 13.10 | E11 | `internal/uihub/` | Hub tool calls go through the same auditor as `restapi` | `TestHubCallsAudited` | Pass |
| 13.11 | E12 | new `internal/auditfile/export_otlp.go`, `export_syslog.go`, `docs/audit-fields.md` | Optional OTLP logs and RFC 5424 syslog outputs; a documented mapping of fields to ECS and OCSF | `TestSyslogRFC5424Format`; `TestOTLPExportFields` (fake collector) | Pass |
| 13.12 | E13 | new `internal/cli/audit_report.go` | `audit report --since 30d [--format csv|json]`: per token, the repos and tools used, counts and errors | `TestAuditReportCounts`; `TestAuditReportCSV` | Pass |
| 13.13 | E14 | `internal/auditfile/auditfile.go:57-64`, `internal/config` | `audit.retention` and `audit.compliance` in the user config. With compliance on: a minimum retention of 365 days (a lower value is refused), and fail closed (503) when the log can't be written | `TestComplianceMinRetention`; `TestComplianceFailClosed` | Pass |
| 13.14 | E15 | `internal/cli/reload*.go`, serve flags | A `config_change` audit line (what changed: token file, policy, `--allow-edits`; the sha256 of the old and new content, never the content) | `TestConfigReloadAudited` | Pass |
