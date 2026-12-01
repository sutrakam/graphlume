# GraphLume v1.1.0 handoff (2026-11-27)

Goal: ship ONE release, v1.1.0, holding everything not on origin (origin/public-main = v1.0.0). v1.0.1 is never published.

**All agents and workflows are stopped. Nothing is pushed. `dev` is unchanged at a33fc3e.** The merge into `dev` is Step 5 below; it must follow merge, security and gates.

## Rules (owner)
- Never push, tag, run origin CI or release unless the owner asks. Origin is not a test bed.
- Commits only as `Satyendra Singh <hi@satyendra.dev>`; no Co-Authored-By or AI attribution:
  `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`
- Never commit `.readme-preview.html`, `.guide-preview.html`, or the private corpus name. `docs/plans/` is never exported.
- Clean fixes only: no t.Skip, retries, longer timeouts, build tags (except platform file pairs), //nolint, lint exclusions, or weakened assertions/gates/budgets. Never relax a budget; record a measured limitation.
- No network by default; confidence `exact` only compiler-proven; empty = unresolved; `.graphlume.yml` untrusted.

## 0. Do first: /private/tmp is not durable
`P=/private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10`
holds every worktree and the gate inputs. A reboot or cleanup deletes them. Branch commits are safe in the repo. Saved to `docs/plans/handoff/`:
- `wip/*.patch`: uncommitted agent work.
- `gates/`: ROADMAP.md, SEMANTIC_PLAN.md, PLAN.md, run-gates.sh, release-dryrun.sh, origin-sim/ci-linux.sh, v110-pipeline.js, security-blockers.js.
- `agent-results.md`: every agent's test status, deferred items, facts and changelog lines (input for CHANGELOG).

NOT saved (private or large; copy outside the repo): `$P/pulse-snap2` (1.5 GB), `$P/pulse-audit` (6.5 MB), `$P/sem-assets` (47 MB).
Scripts hardcode `$P`; if it moves, edit `P=` in run-gates.sh and both .js files.
If worktrees are lost: `git worktree prune`, then `git worktree add <dir> <branch>`.

## 1. State

| Branch | Head | State |
|---|---|---|
| dev | a33fc3e | untouched; ancestor of release/v1.1.0 |
| release/v1.1.0 | 90d7c8f | remediation + semantic search merged |
| integrate/v1.1.0 | d769786 | release + lane a + lane b merged (`$P/integ`) |
| lane/a-protocol | 299269b | 5/5 items done |
| lane/b-governance | 583a949 | 3/3 done |
| lane/c-analysis | 1e79378 | 4/4 done |
| lane/d-deps | 426aaa1 | 2/2 done |
| lane/e-agentic | c521491 | 6/6 done; quoting bug (§3) |
| lane/f-perf | 6e8a81c | items 1-3 of 5 done; item 4 uncommitted; item 5 not started |
| lane/g-semantic | cae9f0c | 4/4 done |
| sec/s2-marked-framing | 916f7f8 | S2 done, 3 commits, agent-verified |
| sec/s1, s3, s4 | 90d7c8f | uncommitted WIP only |

Uncommitted in the main checkout: `scripts/publish-exclude.txt` (modified before this work; review and commit or revert) and untracked `docs/plans/`.

## 2. Pending lane work: lane F
Apply: already in `$P/lane-f` (or `git apply wip/lane-f.patch` on 6e8a81c). It is unverified.
- **Item 4, taint:** diff-scoped by default when changed files are named or the tree has changes (explicit full mode stays); load only the reachable CALLS subgraph once per call; keep per-source budget; `TestTaintDiffScopedMatchesFullOnChangedEntries`, `BenchmarkTaintDiffScoped`; p95 <= 400 ms on the real corpus diff-scoped; report peak RSS, before/after.
- **Item 5, policy and stats:** policy rules < 100 ms on this repo and the real corpus (only edge kinds active rules need; package-graph pre-aggregation; Tarjan on package graph); `TestPolicyRulesEdgePushdownParity`, `BenchmarkPolicyRules100kSymbols`, `TestAcyclicIgnoresGoTestOnlyImports`; stats summary <= 1 s per 100k lines (median of 5 < 0.8 s), O(1) memory, `BenchmarkStatsSummary100kLines`.

## 3. Pending security blockers (owner approved for v1.1.0)
Full table and evidence: `../feature-gaps/README.md` §2. Use each plan's recommended defaults. Failing test first. Plans are in `../feature-gaps/`.

| ID | Defect | Plan tasks | State |
|---|---|---|---|
| S2 | repo comment text under SYSTEM METADATA | ws9 T0 | **done** on sec/s2 |
| S1 | incremental index reads outside the repo via symlink | ws7 T10 | WIP `wip/sec-s1-*.patch`; also check watch, enricher, handoff/check-edits refresh; add CLI e2e |
| S3/S5/S9 | secret values stored/printed (tfstate, HCL, outline, export) | ws2 T1-3, ws8 T15-16 | WIP `wip/sec-s3-*.patch` (HCL mask part); ws8 tasks not started |
| S4 | writes through symlinked/hardlinked CLAUDE.md | ws1 T1-3 | WIP `wip/sec-s4-*.patch` |
| S10 | install/clean replace a symlinked user MCP config (clean.go:357, install.go:257) | no plan | resolve link, atomic write in target dir, keep mode and link; test both |
| S6 | `vulns --fail-on` passes with no advisories | ws5 T1-3, T16 | not started; update docs/CLI.md and action.yml |
| S7 | audit log stores client arg keys/tool names | ws6 T1-4 | not started; base on merged lane A `audit.go`, do not undo it |
| S8 | owners prints emails (text, `email` and `identity` JSON) | ws7 T24 | not started |
| E | test-plan prints `(cd <unquoted dir>) cmd` (lane e, `internal/cli/structure.go` ~822, commit b72ccd2) | — | not started; emit `cd <shellQuote(dir)> && cmd` there and in `internal/mcp/capabilities.go` runNotes; test dir `a b'$(touch x)` |

S2 notes: `markedNote` is replaced by `markedComments`/`markedItem`. Not fixed: graph tool text not held to `MaxTotalBytes`; INFERRED section still sits above SOURCE EVIDENCE.

Acceptance (built binary, temp HOME): each repro in `gates/security-blockers.js` (the `VERIFY` string) must pass with positive behaviour intact.

## 4. Remaining pipeline stages
Stage prompts are verbatim in `gates/v110-pipeline.js`. Suggested models: Sonnet for merge, verification runs, release prep, gates; Opus for security fixes, conflict-heavy merges and review. Run at most 3 agents at once.

### 4a. Finish the merge (in `$P/integ`)
First fix the break the a+b merge introduced: `go test ./internal/config` fails with an import cycle (`restrictions_test.go` -> download -> auditfile -> acquire/fs -> config). Move that test to package `config_test`, or break auditfile -> acquire/fs. `internal/mcp` and `tests/architecture` pass on d769786; nothing else was tested there.

Then merge `--no-ff` in order: lane/c, lane/e, lane/f, lane/g, lane/d, then sec/*. After EACH: `go build ./... && go vet ./...` and touched-package tests.

Conflicts predicted against d769786 (later merges will add more):
- c: README.md, docs/{CLI,USER_GUIDE}.md, docs/guides/protocols.md, docs/reference/{cli,mcp-tools}.md, llms-install.md, config/config.go, mcp/tools.go
- e: docs protocols + mcp-tools, mcp/{handoff,identity,scoping,server,stable,taskcontext,usage}.go
- f: docs/CLI.md, reference/cli.md, mcp/server.go
- g: BENCHMARKS.md, README.md, ROADMAP/CLI/USER_GUIDE/protocols/reference docs, mcp/{frontdoor,taskcontext}.go, llms-install.md
- d: as g's docs, plus cli/commands.go, config/config.go, mcp/{server,taskcontext}.go

Resolution notes:
- Keep both behaviours. In `mcp/tools.go` getSymbol: `s.attachRedirects(...)` THEN `return s.replyDeduped(ctx, req, resp, args.freshArg)`.
- config.go struct conflicts are additive; keep every field.
- Tool counts and token sizes in docs: do not pick a side; regenerate (`scripts/sync-cli-reference.sh`, `scripts/gen-llms-full.sh`) and take numbers from `graphlume tool list --profile <p>` and the profile budget test.
- Seams: one audit session key (lane A) used by lane E escalation; `impact --enumerate` on lane A cursor/byte cap; keep lane F's performance structure and re-apply A/B/E/G behaviour on top; re-run F's benchmarks and G's fusion determinism tests.

Finish: gofmt, golangci-lint (also GOOS=windows), `go test -race -count=1 ./...` with internal/cli in the 3 shards of `scripts/ci-local.sh`, tests/architecture, TestToolReferenceMatchesTheServer, profile budget test, TestEveryCommandIsDocumented. Then `git -C $P/rel110 merge --ff-only integrate/v1.1.0` and remove lane worktrees.

### 4b. Review, Verify, Fix, Coverage
- Review: two read-only adversarial reviews (security/invariants; correctness/concurrency) of everything after 90d7c8f; fix every real finding.
- Verify: languages end to end; real-corpus accuracy (baseline 99.5% routes, 2640/0 handlers, 1785 routes to tables, 980 fully correct, 24/25 spot check) and perf budgets; semantic recall and deps eval; edge/race and 2-min fuzzers.
- Coverage: every Test*/Benchmark*/Fuzz* named in ROADMAP, SEMANTIC_PLAN, PLAN and the lane lists exists and passes; write `TEST_MATRIX_v1.1.0.md`.

### 4c. Release prep
Replace v1.0.1 references with v1.1.0; one `## [1.1.0]` CHANGELOG section (merge Unreleased, 1.0.1 and the changelog lines in `agent-results.md`, plus Behaviour changes and Known limitations from the deferred lists); docs parity; packaging channels; enterprise docs and `scripts/verify-zero-egress.sh`; change request (draft: `gates/CHANGE_REQUEST.md`).

### 4d. Gates: clean green on exactly HEAD
`bash $P/gates/run-gates.sh <worktree> v1.1.0 hygiene ci publish firstrun linux release pulse airgap`
Plus actionlint (`go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7`) and the deep jobs `deep-fuzz`, `deep-scale`, `deep-soak`, `deep-latency` with the exact ci.yml commands. Wait for load < 6 first; any leftover `*.test` process is a failure. Max 5 fix rounds, then NO-GO. Last gate run (on d41690c) failed `publish` (interrupted run + scale-test timeout) and `linux` (`internal/parse` OOM-killed); the integrate stage addressed both, not yet re-gated.

## 5. Merge into dev (only after 4d is green)
```bash
git -C /Users/satyendra/Documents/AI-TOOLS/graphlume status --short
git -C /Users/satyendra/Documents/AI-TOOLS/graphlume merge --ff-only release/v1.1.0
git -C /Users/satyendra/Documents/AI-TOOLS/graphlume log --format='%h %an <%ae> | %cn <%ce>%n%b' origin/public-main..dev | grep -i "co-authored\|claude" || echo clean
```
Check every commit's author and committer; a33fc3e came from another session. If `--ff-only` is refused, stop and investigate. Then smoke test: build, `go test ./...`, `graphlume doctor`.

## 6. Owner-only, on explicit ask
Export and push v1.1.0, tag; publish the `models-v1` asset; `graphlume-bench` repo; registry namespace; dispatch-only Windows and real-corpus CI jobs.

## 7. After v1.1.0
The non-blocker tasks in `../feature-gaps/` (WS1-WS8) and WS9 items the owner approves.

## Housekeeping
Stale worktrees (mw, p0, p2, rem, rev, sem, v11, wt) can be removed after the release. User's own `graphlume serve` processes and portal servers (7777/7801/7811/7813): leave them alone.
