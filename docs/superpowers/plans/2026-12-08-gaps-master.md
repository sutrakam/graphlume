# Gap Closure Master Implementation Plan (all 379 gaps)

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan batch by batch, task by task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** close every gap in [`docs/plans/2026-12-08-gap-register.md`](../../plans/2026-12-08-gap-register.md): 379 items (330 from the audits and batch reviews, plus 49 from six other tools in §16–18, all in batch 15). There are 14 security and data-loss items, 77 major, 193 minor and 95 missing features.

**Architecture:** 14 batches run one after another.
- **Batch 1** (security and data loss) comes first. **Batch 2** (small fixes for wrong answers) follows.
- **Batches 3–5** rebuild storage and caching: stable symbol ids, row digests, a content-addressed parse cache, a shared store per repo, and memory admission. Most performance items depend on them.
- **Later batches** add features on top: reliability, clients, tools, CLI, portal, languages, install and docs, enterprise.

Each batch file lists one task card per gap ID: files, change, test (name and assertion) and done-when. Batch 1 is written out in full TDD steps.

Batches 2–14 are expanded to full steps just in time, at the start of each batch run, from their task cards (the same rule as `2026-12-06-v1.1.0-master.md` §2): a step-level plan written weeks ahead goes stale once batches 3–5 move the storage code.

**Tech stack:**
- Go 1.26 (CGO off).
- SQLite (modernc).
- tree-sitter.
- SCIP indexers.
- Vanilla JS portal (`internal/portal/assets`), with Playwright (`tests/portal`).
- GitHub Actions, PowerShell and POSIX shell installers.

**Spec:** [`docs/plans/2026-12-08-gap-register.md`](../../plans/2026-12-08-gap-register.md) (gap IDs, evidence, fixes). Supporting docs:
- [`docs/plans/2026-12-08-agents-ides-edge-case-plan.md`](../../plans/2026-12-08-agents-ides-edge-case-plan.md): measurements and the 10-repo run.
- The GitNexus comparison: register §15. Take ideas only (PolyForm Noncommercial), and do not open GitNexus source files while implementing.

## Global Constraints

- **Branch:** `dev`. Never push, tag, open PRs, run CI on origin, or release. Local commits only.
- **Commits:**
  - Author: `git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit`.
  - No AI attribution and no `Co-Authored-By` lines.
  - One commit per task, message `area: what is now true`.
  - Commit only the task's files. Leave the untracked `docs/plans/` and `docs/superpowers/` files alone unless the task names them.
- **TDD:** write the failing test, see it fail, implement, see it pass, commit.
- **Tests:**
  - Tests never touch the network. Set `GRAPHLUME_OFFLINE=1` and `GRAPHLUME_TOOLCHAIN_DIR=$(mktemp -d)` where anything provisions.
  - Fixtures live in `t.TempDir()`.
  - No destructive runs on real repositories. Never run `graphlume migrate` on the owner's real index.
- **Reading and testing:**
  - Read files by line range (`sed -n a,bp`, `grep -n`).
  - Run `go test` with `-run '<Names>'` on the touched package only.
  - Never pipe `go test` through `tail` or `head` before `&&`.
  - Each package's full suite runs once per batch.
  - `scripts/publish.sh --verify` runs once, after batch 14.
- **Fixed rules:**
  - Do not remove files under `bin/`; overwrite them.
  - No broad `find` over `~/Documents`.
  - No network tool fetches (`go run …@latest`).
  - Never name the private corpus in public files.
- **Release and export:**
  - Everything ships as v1.1.0, and CHANGELOG lines go under the v1.1.0 heading.
  - Files under `internal/studio/`, `docs/design/` and `docs/superpowers/` stay out of the public tree.
- **Every user-visible behaviour change** updates `docs/CLI.md` (and `go test ./internal/cli -run TestDocsSync`), the relevant user doc, and `CHANGELOG.md` in the same task.
- **Confidence promise:** an `exact` edge still comes only from a compiler (`CHECK (confidence <> 'exact' OR source = 'compiler')`). No change may weaken it.
- **Schema changes:**
  - A new migration file goes in `internal/store/migrations/NNNN_name.sql`, numbered after the highest existing one.
  - It must migrate a copy of an index built by the previous binary, as tested in `internal/store/migrate_test.go` style.
- **Performance items:** the before and after measurements on the 10-repo scratch run (`scripts/bench/multirepo.sh`, created in batch 3) go in the commit message.

## Review Focus

1. **An index built by v1.0.0 opened by this build** after batches 1, 3 and 4 change the storage. Every migration and cache-format change needs a test that opens such an index and answers `symbol` and `callers` unchanged. Batch 3 task 3.1 and batch 4 task 4.1 carry the test `TestOldIndexStillAnswers`.
2. **Two processes on one index during a format change:** an old `serve` and a new hook. Batch 1 task 1.7 (schema re-check before each write) pins it with `TestWatchStopsWhenSchemaMovesUnderIt`; batches 3 and 4 reuse that test for their migrations.
3. **Windows:** `O_NOFOLLOW` is 0, rename over an open file fails, and there is no flock. Every task touching file writes runs its test with a `//go:build windows` twin, or documents why it can't. Batch 1 task 1.1 owns `TestWriteNoFollowRefusesLinkWindows`.
4. **A repository that commits `.graphlume/` contents:** links, a `.graphlume.yml` that raises limits, a `hooks.db`. Batch 1 tasks 1.1, 1.5 and 1.10 test each one with a hostile fixture.
5. **Byte-for-byte output parity** between an incremental update and a full build after the storage rework (batches 3–4). Task 3.2 owns `TestIncrementalEqualsFullAfterEdits`, run over the 10 repos with 50 random edits each.

## Batches

| # | Batch | Gap IDs | Detailed plan | Verify |
|---|---|---|---|---|
| 1 | Security and data loss | X1–X10, X21, L1–L3, P1, P6, P7 | [gaps-b01-security.md](2026-12-08-gaps-b01-security.md) (**full steps**) | `./internal/cli/... ./internal/security/... ./internal/config/... ./internal/uihub/... ./internal/lockfile/... ./internal/lease/... ./internal/auditfile/... ./internal/store/...` |
| 2 | Wrong answers, quick fixes | W1, W2, G2, T1–T6, T9, L4, L5, I3, XF5, N7, N13, P5, T33, D1, D2, D6 | [gaps-b02-wrong-answers.md](2026-12-08-gaps-b02-wrong-answers.md) | `./internal/config/... ./internal/watch/... ./internal/mcp/... ./internal/cli/... ./internal/resolve/... ./internal/parse/...` |
| 3 | Storage core: stable ids, digests, size | K1, K2, K4, K5, K6, K7, GX3, GX4, R2 | [gaps-b03-storage-core.md](2026-12-08-gaps-b03-storage-core.md) | `./internal/registry/... ./internal/store/... ./internal/pipeline/... ./internal/search/... ./internal/mcp/...` + 10-repo bench |
| 4 | Content-addressed cache and shared store | K3, GX2, GX1, G1, R5, GX8, K8 | [gaps-b04-shared-store.md](2026-12-08-gaps-b04-shared-store.md) | `./internal/pipeline/... ./internal/cli/... ./internal/semantic/...` + worktree bench |
| 5 | Memory and resources | R1, R3, GX6, GX7, N37, X14, L29, E4 | [gaps-b05-memory.md](2026-12-08-gaps-b05-memory.md) | `./internal/parse/... ./internal/pipeline/... ./internal/governor/... ./internal/cli/...` + peak-RSS bench |
| 6 | Freshness and watcher reliability | G3–G9, W3–W8, X11–X13, X15–X18, P12, P18 | [gaps-b06-reliability.md](2026-12-08-gaps-b06-reliability.md) | `./internal/watch/... ./internal/cli/... ./internal/store/... ./internal/indexer/... ./internal/uihub/...` |
| 7 | Agent clients | C1–C11, R4, T28, GX9 | [gaps-b07-clients.md](2026-12-08-gaps-b07-clients.md) | `./internal/cli/... ./internal/mcp/... ./internal/claudeconfig/...` |
| 8 | MCP tools | T7, T8, T10–T27, T29–T32, TF1–TF9, GX5, GX13 | [gaps-b08-mcp-tools.md](2026-12-08-gaps-b08-mcp-tools.md) | `./internal/mcp/... ./internal/registry/... ./internal/capability/...` |
| 9 | CLI UX and lifecycle | L6–L28, L30–L33, LF1–LF10, X20 | [gaps-b09-cli.md](2026-12-08-gaps-b09-cli.md) | `./internal/cli/...` + `TestDocsSync` |
| 10 | Portal and hub | P2–P4, P8–P11, P13–P17, P19–P26, PF1–PF10 | [gaps-b10-portal.md](2026-12-08-gaps-b10-portal.md) | `./internal/portal/... ./internal/uihub/... ./internal/answercache/...`; Playwright `test:ci` |
| 11 | Languages and frameworks | N1–N6, N8–N12, N14–N36, N38, NF1–NF8, GX10–GX12, GX17, GX21 | [gaps-b11-languages.md](2026-12-08-gaps-b11-languages.md) | `./internal/analyze/... ./internal/parse/... ./internal/resolve/... ./internal/indexer/... ./internal/langdetect/... ./internal/acquire/...` |
| 12 | Install, packaging, docs, tests | I1, I2, I4–I22, IF1–IF9, D3–D5, D7–D12, Q1–Q6, X19 | [gaps-b12-install-docs-tests.md](2026-12-08-gaps-b12-install-docs-tests.md) | installer tests, `./internal/cli/... -run 'Installer\|Docs'`, Docker smoke build |
| 13 | Enterprise server and audit | E1–E3, E5–E15 | [gaps-b13-enterprise.md](2026-12-08-gaps-b13-enterprise.md) | `./internal/cli/... ./internal/mcp/... ./internal/auditfile/... ./internal/restapi/... ./internal/uihub/...` |
| 14 | Team workflows and advanced analysis | E16–E22, GX14–GX16, GX18–GX20, XF1–XF4, XF6–XF9 | [gaps-b14-workflows-advanced.md](2026-12-08-gaps-b14-workflows-advanced.md) | packages each task names; then the full release gate |
| 15 | Lessons from six other tools (each card runs with the batch it names; 15.1 runs before batch 3) | GT1–GT9, CG1–CG11, UA1–UA8, CX1–CX6, CM1–CM8, GF1–GF7 | [gaps-b15-lessons.md](2026-12-08-gaps-b15-lessons.md) | the packages each card names, with the batch it runs with |
| G | Release gate | everything | this file | `go test ./...`; `scripts/publish.sh <dir> --verify`; rebuild `bin/`; 10-repo run compared with the 2026-12-08 baseline |

**Ordering rules**
- 1 runs before everything: later batches must not write through links or lose invariants.
- 3 → 4 → 5: the shared store needs stable ids, and memory admission needs the chunked parse store.
- 4 before G1: worktree seeding is part of batch 4.
- 6 after 3: the watcher re-check and the snapshot reads use the new write path.
- 7's `serve --shared` (R4) before 13's `serve --all` (E1): E1 reuses the shared server.
- 8 after 3: T12 (stable cursors) keys on stable ids.
- 9's exit-code convention (L6, L7) before 12's docs (D10).
- 13 before 14: the GitHub App (E17) runs inside the team server.

**Sizes** (S = hours, M = a day or two, L = several days)

| Batch | Gaps | Rough size |
|---|---|---|
| 1 | 17 | 4–5 days |
| 2 | 21 | 3–4 days |
| 3 | 9 | 2 weeks |
| 4 | 7 | 1.5–2 weeks |
| 5 | 8 | 1 week |
| 6 | 22 | 1.5 weeks |
| 7 | 14 | 1.5 weeks |
| 8 | 35 | 2.5 weeks |
| 9 | 38 | 2 weeks |
| 10 | 30 | 2 weeks |
| 11 | 48 | 5–6 weeks |
| 12 | 46 | 2 weeks |
| 13 | 14 | 2.5 weeks |
| 14 | 21 | 4 weeks |
| 15 | 49 | spread across batches 3–14 (about 6–8 weeks in all) |
| **Total** | **379** | **about 8–9 months for one engineer; batches 1–5 (the core) about 6–7 weeks** |

## Running a batch

1. Expand the batch file's task cards into full steps, in the batch-1 style: test code, the exact command, the expected FAIL then PASS, and the commit.
   - Read only the files a card names.
   - Where code moved since the card was written, follow the code and note the change in the card.
2. Implement task by task. Each task:
   - has a failing test first;
   - updates docs and CHANGELOG in the same commit when behaviour changes;
   - is one commit.
3. Review the batch diff once (`git diff <batch-base>..HEAD`) with a fresh reviewer, and fix what is confirmed.
4. Run the batch's Verify column.
5. Tick the batch in the table below. A batch with an item that can't be done as specified records why, as a dated note in the card, and moves the item to a later batch. Never drop an item silently.

## Progress

| Batch | Status | Commits | Notes |
|---|---|---|---|
| 1 | not started | | |
| 2 | done | `gaps-b02` (17 commits) | All 17 cards (23 gap IDs) implemented and Go tests pass; Playwright spec added (npx not on PATH in this env) |
| 3 | not started | | |
| 4 | not started | | |
| 5 | not started | | |
| 6 | not started | | |
| 7 | not started | | |
| 8 | not started | | |
| 9 | not started | | |
| 10 | not started | | |
| 11 | not started | | |
| 12 | not started | | |
| 13 | not started | | |
| 14 | not started | | |
| 15 | not started | | |
| G | not started | | |
