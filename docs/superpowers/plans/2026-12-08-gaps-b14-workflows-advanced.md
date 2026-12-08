# Batch 14: Workflows, Advanced Analysis and Operations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start.
>
> **Before this batch:** batch 13 (E1, E3) must be done before 14.2. Batch 11 (routes, OpenAPI) must be done before 14.10. Batch 8 (TF2 CODEOWNERS) must be done before 14.7.
>
> **Clean-room rule (GX items):** GitNexus is PolyForm Noncommercial. Implement from the register's one-line descriptions only; never open its source while working on these cards.
>
> Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:**
- PR review gives one verdict and reaches other code hosts and downstream repos.
- Agents get one-command workflows.
- Deeper optional analysis: flows, PDG, shape checks, cross-repo trace.
- Operational features: gc, battery pause, self-heal, downgrade path, per-user index.

**Spec:** register §5 XF (XF1–XF4, XF6–XF9), §13 (E16–E22) and §15 (GX14–GX16, GX18–GX20). XF5 is done in batch 2.

## Review Focus

1. **The verdict on a PR that only touches docs or tests:** the answer is `APPROVE` with the reason "no code impact", never `REVIEW` by default. `TestVerdictDocsOnlyApprove`.
2. **`gc` while another process holds an index open:** that index's files are never removed. A file is removed only when its lease is free, and a dry run is the default. `TestGCSkipsLeasedIndex`; `TestGCDryRunDefault`.
3. **A downgrade to an older binary on a newer schema:** the older binary refuses with "index written by vX; run `graphlume migrate --down` with vX or rebuild". It never writes. Batch 1's `schemaGuard` is the mechanism. `TestOldBinaryRefusesNewSchema`.
4. **`--pdg` on a huge function** (10k-line generated switch): the analysis is skipped past a per-function budget and marked `pdg_skipped`, never half-built. `TestPDGBudgetSkipsWhole`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 14.1 | E16 | `action.yml:34`, `internal/cli/pr_impact.go` | An overall `verdict: BLOCK|REVIEW|APPROVE` with its reasons, from `policy`, `guard` and the verify thresholds (configurable in `.graphlume/review.yml`). Exit codes: BLOCK → 1, others → 0. The Action sets the check-run conclusion to match | `TestVerdictBlockOnPolicyFail`; `TestVerdictDocsOnlyApprove`; `TestVerdictExitCodes` | Pass |
| 14.2 | E17 | new `internal/githubapp/` (webhook receiver, JWT and installation token, check runs), behind `serve --all --github-app` | Pull-request events → `pr-impact` on the synced repo (13.3) → a check run with the verdict and annotations. App credentials only come from files or env the owner provides | `TestGitHubAppWebhookSignature`; `TestCheckRunFromVerdict` (a fake GitHub API) | Pass |
| 14.3 | E18 | new `internal/codehost/` interface (`Comment`, `SetStatus`, `FetchArtifact`), with `github.go`, `gitlab.go`, `bitbucket.go` and `azure.go`; `cli/index_artifact.go:459` | `index pull` and PR comments go through the interface; GitLab first. Provider tokens come only from env vars named in the docs | `TestCodehostGitLabComment` (a fake API); `TestIndexPullWithoutGh` | GitLab passes; the others' card rows are expanded at batch start |
| 14.4 | E19 | `internal/mcp/rename.go`, new `internal/estate/changeset.go` | `rename --estate`: one plan per repo for consumers found through `estate` contracts; for each, a branch plus patch is written locally (never pushed); `changeset status` tracks them | `TestEstateRenamePlansPerRepo`; `TestChangesetNeverPushes` | Pass |
| 14.5 | E20 | new `internal/policy/library/` (YAML rules), `docs/policy-library.md` | A rule library ("SQL must be parameterised", "PII handlers must audit-log", "no new public endpoint without auth", …), each compiled to existing `policy` and `invariant` checks. No model at check time | One `TestRule<Name>` per rule, run over fixtures (pass and fail) | Pass |
| 14.6 | E21 | `internal/mcp/handoff.go` | `handoff --from-pr <n|diff>`: a task brief with the findings, graph context (callers, tests) and target client format (Claude Code, Cursor, Codex) | `TestHandoffFromPRBrief` | Pass |
| 14.7 | E22 | `pr-impact`, `estate` | List downstream repos whose contracts (route, proto, table) the PR breaks, with owners from CODEOWNERS (TF2) | `TestPRImpactListsDownstreamRepos` | Pass |
| 14.8 | GX14 | new `internal/analyze/flows/`, MCP action `flows` | From each entry point (route handler, main, CLI command, job), find the ordered call steps up to depth 8, grouped by community (the existing `communities`). Only resolved-tier edges are used; deeper paths are marked truncated | `TestFlowsFromRoute`; `TestFlowsTruncatedMarked` | Pass |
| 14.9 | GX15 | new `internal/analyze/pdg/` (behind `index --pdg`), MCP actions `gates` and `flows-to` | An intra-procedural CFG from tree-sitter for Go, TS, Python and Java first, plus control dependence and reaching definitions. `taint` uses it to explain its paths. Per-function budget (Review Focus 4). Off by default | `TestGatesFindsGuardingIf`; `TestReachingDefs`; `TestPDGBudgetSkipsWhole`; size and time measured on the batch-3 bench | Pass; the cost of `--pdg` is recorded in the bench doc |
| 14.10 | GX16 | new MCP actions `shape_check` and `api_impact` | `shape_check`: compare a route's response type (from the handler's return or OpenAPI) with the property accesses in its consumers; report missing or renamed fields. `api_impact`: a change report for a route, listing its consumers | `TestShapeCheckMissingField`; `TestAPIImpactListsConsumers` | Pass |
| 14.11 | GX18 | `internal/mcp/trace.go`, `estate` | `trace` crosses repos over a contract link (client call → route → handler in the other repo). Group queries across repos are merged by reciprocal rank fusion (k=60) | `TestCrossRepoTrace`; `TestGroupQueryRRF` | Pass |
| 14.12 | GX19 | new `packaging/claude-plugin/` (skills: explore, impact, refactor, debug, pr-review), `packaging/cursor/`, `packaging/factory/` | Skills call the GraphLume MCP actions in a fixed order and stop on UNKNOWN or UNRELIABLE answers. `setup` installs them only with `--skills` | `TestSkillsReferenceRealActions` (each action the skills name exists); `TestSetupSkillsOptIn` | Pass |
| 14.13 | GX20 | new `internal/cli/wiki.go` | `graphlume wiki --out docs/wiki`: one page per community or module (entry points, key symbols, routes, tables), from the graph only. Without `--llm` it calls no model | `TestWikiPagesFromGraph`; `TestWikiNoNetwork` | Pass |
| 14.14 | XF1 | `internal/cli/serve.go` (local HTTP), `internal/uihub` | Local servers require a per-user cookie (from a 0600 file) or are reached over a 0600 Unix socket; other local users get 401 | `TestLocalServeRejectsOtherUser` (no cookie → 401) | Pass |
| 14.15 | XF2 | new `internal/cli/gc.go`, `du.go` | `du`: sizes of temp dirs, set-asides, the parse cache, compiler caches, toolchains, the shared store and dead registry entries. `gc`: a dry run by default; `--apply` removes only what holds no lease; `--older-than` | `TestDuCategories`; `TestGCDryRunDefault`; `TestGCSkipsLeasedIndex` | Pass |
| 14.16 | XF3 | `internal/watch/`, new `internal/power/` (macOS `pmset -g batt` / IOKit, Linux `/sys/class/power_supply`, Windows `GetSystemPowerStatus`) | On battery below 20% or under thermal pressure, background refreshes defer, at most until `watch.max_defer` (default 10m), and status says why | `TestWatchDefersOnBattery` (a fake power source) | Pass |
| 14.17 | XF4 | `internal/store/open.go`, `status` | On open, `PRAGMA quick_check`. A corrupt or foreign index is moved to a set-aside, rebuilt in the background, and reported in `status` and on the answer's first line (`UNRELIABLE: index rebuilding`) | `TestCorruptIndexSetAsideAndRebuilt`; `TestForeignIndexNotTouched` (a non-GraphLume sqlite file is left as it is) | Pass |
| 14.18 | XF6 | `internal/store/migrate*.go`, `docs/compatibility.md` | Every migration ships a `down` step where one is possible; `migrate --down --to N`; a compatibility matrix in the docs (binary version × schema version) | `TestMigrateDownRoundTrip`; `TestOldBinaryRefusesNewSchema` | Pass |
| 14.19 | XF7 | same as 13.7 | Local (non-team) mode exposes the same metrics through `status --metrics` | `TestStatusMetrics` | Pass |
| 14.20 | XF8 | `internal/cli/doctor.go`, batch 1 `reRedactIfStale` | `doctor --secrets` rescans the stored text with the current rules and reports or redacts (`--fix`) | `TestDoctorSecretsFindsOldLeak` | Pass |
| 14.21 | XF9 | `internal/config`, `internal/registry` | `index.location: user`: for checkouts shared between users (read-only or owned by another uid), the index lives in `~/.graphlume/stores/<key>` (the batch-4 layout) and the checkout is never written | `TestSharedCheckoutUsesUserLocation`; `TestNoWriteToForeignCheckout` | Pass |
