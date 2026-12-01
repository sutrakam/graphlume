# Audit remediation: index of plans (2026-11-30)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement each linked plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix every finding in the 2026-11-30 end-to-end audit (`.tmp/graphlume-audit/AUDIT_REPORT.md`): 1 blocker, 7 critical, 16 warnings, 8 polish, plus the tool-to-UI parity backlog.

**Architecture:** Six self-contained plans, each strict TDD (failing test → run, see it fail → minimal fix → run, see it pass → commit). This file fixes the order, the contracts between plans, and the final verification gate. Execute with **one agent**, plan by plan, in the order below.

**Tech stack:** Go (`GOARCH=arm64` on this machine; the toolchain is amd64 under Rosetta), SQLite, vanilla JS SPA in `internal/portal/assets`, Playwright for the new `tests/portal` suite.

**House rules for every task:** commit author `Satyendra Singh <hi@satyendra.dev>`, no AI attribution or `Co-Authored-By` line; never push, tag, run CI or release unless asked; everything ships as v1.1.0 (CHANGELOG under 1.1.0).

---

## The plans

| Plan | File | Findings | Tasks |
|---|---|---|---|
| 1. Agent answers | [2026-11-30-audit-plan-1-agent-answers.md](2026-11-30-audit-plan-1-agent-answers.md) | B-1, C-1, W-1, W-2, W-11 (server) | 10 |
| 2. CLI output contracts | [2026-11-30-audit-plan-2-cli-output-contracts.md](2026-11-30-audit-plan-2-cli-output-contracts.md) | C-4, W-3, W-4, W-5, W-10 (`status`), W-15, P-3, P-4, P-5 | 12 |
| 3. Portal UI | [2026-11-30-audit-plan-3-portal-ui.md](2026-11-30-audit-plan-3-portal-ui.md) | C-2, C-3, C-5 (banner), C-6, W-6, W-7, W-9, W-11 (UI), W-12, W-13, P-1, P-2, P-6, P-7, P-8 | 16 (0–15) |
| 4. Index, upgrade, test hygiene | [2026-11-30-audit-plan-4-index-upgrade-hygiene.md](2026-11-30-audit-plan-4-index-upgrade-hygiene.md) | C-5 (store, `status`, hub), C-7, W-8, W-14, W-10 (indexing memory), W-16, TG-2, TG-3 | 15 |
| 5. Portal parity pages | [2026-11-30-audit-plan-5-portal-parity.md](2026-11-30-audit-plan-5-portal-parity.md) | parity matrix P1/P2 (+ P3 optional) | 18 (0–17) + 5 optional |
| 6. Coverage and guards | [2026-11-30-audit-plan-6-coverage-and-guards.md](2026-11-30-audit-plan-6-coverage-and-guards.md) | TEST_GAPS coverage, perf smoke, portal guards, logo guard, doc images, weekly CI | 18 (0–17) |
| Logo | done in the working tree, uncommitted; committed by plan 6 Task 14 | brand mark and colour | — |

### Every finding, and where it is fixed

| ID | Plan · Task | ID | Plan · Task |
|---|---|---|---|
| B-1 context 60 s + false "no references" | 1 · 1–3 | W-8 signature never filled | 4 · 10–11 |
| C-1 tests 0 of 535 | 1 · 4–6 | W-9 Home/Health slow, duplicate calls | 3 · 8–9 |
| C-2 dock covers map controls | 3 · 2 | W-10 `status` 3.4 s / indexing 7.45 GB | 2 · 6 / 4 · 14 |
| C-3 endpoints/tables cut at 50 | 3 · 7 | W-11 confidence levels, call sites vs callers | 1 · 9 + 3 · 10 |
| C-4 unbounded JSON | 2 · 1–2 | W-12 500 copy, no Retry | 3 · 11 |
| C-5 v5 index → 502s, Files: 0 | 4 · 1–3 + 3 · 12 | W-13 console runner basics | 3 · 13 |
| C-6 search 79 px at 1280 | 3 · 3 | W-14 Markdown headings as definitions | 4 · 12–13 |
| C-7 tests write real registry | 4 · 4–6 | W-15 hub/CLI messages | 2 · 7–9 |
| W-1 callers row range | 1 · 7 | W-16 Rosetta Go, flaky phasetrace | 4 · 8–9 |
| W-2 two "CALL THIS FIRST" | 1 · 8 | P-1, P-7 header sizes, placeholder | 3 · 3 |
| W-3 `policy check --json` text | 2 · 3 | P-2 map rail headings | 3 · 4 |
| W-4 not-found exit codes | 2 · 4 (+ 3 · 13 console "Not found") | P-3 JSON key casing | 2 · 11 |
| W-5 `doctor` exit on warn | 2 · 5 | P-4 handoff determinism, P-5 token estimate | 2 · 10, 2 · 7 |
| W-6 1360 px cap | 3 · 5 | P-6 orphan cards, P-8 sticky toast | 3 · 5, 3 · 14 |

Two audit fixes turned out wrong when the plans read the code. The plans fix the real cause:
- **B-1:** the slow step is the end-line lookup that `UnboundCallsInDefinition` does through `idx_symbols_name` (0.38 s per call; 0.012 s through `idx_symbols_file`). The false message comes from `coverageFor` turning a failed read into zero stats (`signal.go:249-253`).
- **W-10:** `run_stats` holds no counts. The time goes to the working-tree walk and `CompilerCoverage`, so plan 2 runs those concurrently, with a 1.5 s cap on the walk.

---

## Order and parallelism

Plans 1, 2 and 4 edit the same Go files, so run them **one after another**:

| File | Plans |
|---|---|
| `internal/mcp/framing.go`, `internal/mcp/server.go`, `internal/cli/agentserver.go` | 1, 2 |
| `internal/mcp/tools.go` | 1, 4 |
| `internal/cli/commands.go` (`status`), `internal/cli/ui_hub_test.go`, `internal/registry/query.go`, `internal/multirepo/registry.go` | 2, 4 |

Plan 3 touches only `internal/portal/assets`, `tests/portal`, `ci.yml` and `internal/mcp/hotspotcache.go`/`structure.go`, so it can run **in parallel** in its own worktree.

Single-agent order (one plan at a time, each task committed before the next):

0. **Plan 6 Task 14** (logo guard): commits the uncommitted logo files first, so plan 3's `app.css` commits don't carry them.
1. **Plan 4 Tasks 4–6** (test HOME isolation, `testhome`), so no later `go test ./...` touches `~/.graphlume`.
2. **Plan 1** (blocker and agent answers). Its Task 9 `caller_counts` feeds plan 3 Task 10.
3. **Plan 4**, the remaining tasks. Migration 0007 makes the schema **v7**.
4. **Plan 2.** Rebase over plan 4's `status` change (`Counts: unavailable`) before Task 6.
5. **Plan 3** (portal UI and the `tests/portal` suite).
6. **Plan 5** (parity pages; needs plan 3; its Task 4 needs plan 4).
7. **Plan 6**, the remaining tasks. Task 11's large-index budgets pass only after plan 1 Tasks 1–3 and plan 2 Task 6; Task 12 needs plan 5 Task 1. Task 16's weekly `schedule:` trigger needs the owner's yes before it is committed.

## Contracts between plans

- **Hub upgrade error** (plan 4 Task 3 sends it; plan 3 Task 12 shows it). HTTP 409, top-level keys only:
  - `{"error","code":"schema_outdated","fix":"graphlume migrate","project","schema":{"have","want"}}`
  - `code:"no_index"` has `fix:"graphlume index"` and no `schema`.
  - `code:"schema_newer"` has the same shape; its `fix` is a sentence, not a command.
  - `want` will be 7 after migration 0007, so the banner reads it and never hard-codes it.
  - The browser also accepts the code nested under `error`, as `/api/v1/tools/*` reports it.
- **Callers counts** (plan 1 Task 9 sends them; plan 3 Task 10 shows them): `caller_counts: {callers, call_sites}` on callers answers. Plan 3 prefers it and falls back to counting a complete page.
- **`impact --json`** (plan 2 Task 2): `report pr --impact` reads it back, so the top-level keys stay; only `seeds[].report` moves behind `--detail`.
- **Exit codes** (plan 2): a named-symbol miss exits 1 for `symbol`, `callers` and `callees`; `doctor` exits 0 when it only warns, unless `--strict`. Seven existing tests gain `--strict`; `action.yml:127` and `graphlume-gate.yml:93` already accept exit 1.

## Known risks carried by the plans

- **Schema v7:** v6 dev indexes will also need `graphlume migrate`. Plan 4 Task 3 Step 6 checks a real v1.1.0 (v5) index end to end.
- **Golden and fixture totals change** with signatures, headings and paging. Check each diff before updating a golden file.
- **Pipeline skip counts:** moving HOME in tests may skip tests that used indexers under the real `~/.graphlume/bin`. Plan 4 Task 5 compares skip counts.
- **Breaking JSON:** snake_case keys (P-3) and paging defaults (C-4) are breaking for scripted users. Both get CHANGELOG lines.
- **Estimates, not measurements:** plan 2's `status` target (≤ 2.0 s) and plan 3's fixture counts haven't been run yet. Each plan says to stop and record a miss, not loosen the target.

---

## What plans 5 and 6 found in the code

- **No run-diff tool:**
  - MCP `diff` compresses a unified diff; it doesn't compare runs.
  - An index keeps one committed run.
  - Plan 5 adds a `rundiff` report tool.
- **Status-only facts had no tool:** compiler proof, hooks/watch, Claude Code registration. Plan 5 adds a hidden `upkeep` command and report tool, tested in Go first.
- **Estate:**
  - With no estate configured, the tool isn't registered (404 `unknown_tool`).
  - A broken `estate.yml` 502s every page. Plan 5 Task 4 makes the estate optional for the portal.
- **`deps --json` keys are capitalised:** `registry.DependencyUsage` has no JSON tags, and plan 2 Task 11 doesn't cover it.
- **Coverage figures:** the audit's low numbers were a per-package artefact. Cross-package:
  - `policy` 91%, `registry` 81%, 211 functions at 0% (not 661).
  - Really low: `enrich` 64.5%, `lsp` 63.1%, `procreg` 70.3%, `ui.go` 57%, `ui_hub.go` 59%.
  - Plan 6 Task 1 sets per-package floors.
- **New bug, stale data:** recents share one `localStorage` key across every project on the hub. Plan 6 Task 12 fixes it.
- **README images:**
  - The PNGs are teal (badge `0A7468`) and nothing in the repo generates them, so re-exporting them is a manual checklist.
  - The "MCP-49_tools" badge is stale: the docs say 50 tools.
- **Go caches in tests:** moving only `HOME` makes Go re-download its toolchain, so tests also pin `GOMODCACHE`, `GOCACHE` and `GOPATH`.

## Logo (done, uncommitted; plan 6 Task 14 adds the guard test and commits it)

The working tree has these changes: `internal/portal/assets/{app.css,favicon.svg}` and `internal/studio/assets/{base.css,core/icons.js,index.html,tokens.css,favicon.svg}`.

- One mark and one colour (`--brand #1967d2`) for the portal header, the favicon and Studio, the same in light and dark.
- Studio gets the portal's mark and a favicon.
- Portal, Studio and uihub Go tests pass, and it was checked in a browser in both themes.

Not done: the README images in `docs/assets/` and the release badge use other colours (`#2563eb`, `#059669`, teal `0A7468`). Also, the current blues are Google Material's palette; choosing GraphLume's own hue is a one-token change in each of the three places.

## Final verification gate (after all plans)

- [ ] `GOARCH=arm64 go test ./...` passes, and `~/.graphlume/registry.json` is byte-identical before and after.
- [ ] `cd tests/portal && npx playwright test` passes at 1280, 1440, 1920 and 2560.
- [ ] Re-run the audit harness on the arm64 build. The harness is gitignored and needs local paths; run it from `.tmp/graphlume-audit`:
  - `./cli-claude-audit.sh matrix`
  - `node ui-audit.mjs layout|features|perf …` (same arguments as the audit)
- [ ] On pulse:
  - MCP `context` takes under 10 s and has no "no references" line.
  - `tests require_roles` shows rows 1–50, and the CLI and MCP totals agree.
  - Token budgets: `impact-diff` ≤ 30k, `api` ≤ 6k, `config` ≤ 5k, `db` ≤ 3k.
  - `status` median ≤ 2.0 s.
  - The dock no longer covers the map controls at any viewport.
  - The search box is ≥ 280 px at 1280.
- [ ] After `claude /login`, run `./cli-claude-audit.sh claude` to finish the audit's unverified Area 5.
- [ ] Regenerate `AUDIT_REPORT.md` scores and compare them with the 2026-11-30 baseline.
