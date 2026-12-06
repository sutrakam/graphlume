# GraphLume v1.1.0 — Release readiness report

Branch `release-gate/e2e-audit`, audited 2026-12-05 on macOS (Darwin 25.5,
Apple Silicon; the Go toolchain runs as darwin/amd64 under Rosetta, so local
timings are pessimistic). This file is excluded from the public export
(`scripts/publish-exclude.txt`).

## Verdict

**GO for v1.1.0, pending the final gate run below** (`scripts/ci-local.sh` and
`scripts/publish.sh --verify` on the final commit; results in *Final gates*).
Every P0/P1 found is fixed with a regression test. The P2/P3 items found are fixed too (#16–#23); what remains is listed under
*Known limitations*: design decisions and items not runnable locally.

## Findings and fixes

| # | Sev | Finding | Fix | Regression test |
|---|-----|---------|-----|-----------------|
| 1 | P1 | gotypes: the `Files` filter was lost in a refactor; type-checking scoped to changed files re-checked everything | `internal/resolve/gotypes/loader.go` `newLoader` | gotypes package tests (commit before this audit's series) |
| 2 | P1 | Multirepo registry / hub-state lock: a long queue of quick holders timed waiters out (8 of 36 landed) | progress-aware wait, `internal/multirepo/registry.go` `acquireLock` (ed27c58) | `TestHubStateLongQueueOfQuickHoldersAllLand`, `TestHubStateStuckHolderFailsTheWaiter` |
| 3 | P1 | Public export leaked internal review docs, depended on private Studio, named the private corpus, had an abs-path placeholder and a stale extractver golden | `scripts/publish.sh`, `publish-exclude.txt`, fixture moved to `tests/testdata/payments-platform` (47643fe, f6579bd, 0c0e9b7, 02c61ee) | `publish.sh` checks (dangling, private corpus, abs path, AI attribution) + `--verify` |
| 4 | P1 | `scip-go` fetched modules under `GRAPHLUME_OFFLINE` | `GOPROXY=off` when downloads are forbidden, `internal/indexer/run.go` `scipGoEnv` (9620d4d) | `TestSCIPGoCommandIsOfflineWhenDownloadsAreForbidden` |
| 5 | P1 | Concurrent migrators of one older index failed ("table already exists" / "database is locked") | migration claims its `schema_migrations` row first under the write lock, `internal/store/migrate.go` `applyOne` (5f80170) | `TestConcurrentMigratorsAllSucceed` |
| 6 | P1 | Portal C-5 spec simulated an old index wrongly (left the v18 table); portal `tsc` failed in CI (`DOM.Iterable`) | `tests/portal/specs/upgrade-real-hub.spec.ts`, `tests/portal/tsconfig.json` (5f80170) | the spec itself, 1440px |
| 7 | P1 | Policy/SARIF failed on a `low` edge in the default config; data violations and contract findings ignored confidence | floor ≥ medium in `internal/policy/check/check.go`, `contracts.go`, `internal/cli/ci.go`, `internal/report/{findings,sarif}.go` (ae5559d) | `TestArchitectureLowEdgeNeverErrorsWithTheSwitchOff`, `…AtMinConfidenceLow`, `TestArchitectureDataViolationRespectsTheConfidenceFloor`, `TestContractFindingBelowMediumNeverFails`, `TestSARIFLowEdgeIsANoteWithTheSwitchOff`, `TestFromDataViolationsCarriesThePathConfidence`, `TestLegacyArchitectureGateIgnoresLowEdgesWithTheSwitchOff` |
| 8 | P1 | `tests` counted production `Test*` classes (`src/main/java/.../TestHelperFactory.java`, Go `TestX` outside `_test.go`) as tests | `internal/capability/testfiles.go`, `internal/capability/tests/tests.go`, `internal/mcp/capabilities.go` (b059c2f) | `TestProductionTestPrefixedNamesAreNotTests`, `TestTestPrefixedFilesInTestTreesAreTests`, `TestNamingSignalRejectsTestNamesInProductionFiles`, `TestNamingAndColocationRespectTheFloor` |
| 9 | P1 | LSP bridge stored heuristic mappings and Ruby/PHP/JS answers as `exact`/compiler; started ruby-lsp/solargraph/phpactor (which run repo code) without `--allow-repo-build` or despite policy | `internal/lsp/bridge.go`, `internal/cli/resolve.go` (53f51aa) | `bridge_trust_test.go` (8 tests incl. `TestLSPBridgeNeverStoresAMappedTargetAsExact`, `TestLSPBridgeNeedsRepoBuildConsentForRubyAndPHPServers`, `TestLSPBridgeObeysARestrictionAgainstRepoBuilds`) |
| 10 | P1 (security) | A cloned repo's estate (`estate:`, `policy.contracts.estate`) could open any other repository's index on the machine | `internal/multirepo/member.go` `LoadRepoEstate`, `internal/cli/serve_estate.go`, `internal/cli/policy.go` (1fe8214) | `TestLoadRepoEstateRefuses…` (3), `TestRepoEstateRefusesMembersOutsideTheRepository`, `TestRepoEstateRefusesAMemberBehindASymlink`, `TestRepoEstateOutsideMembersNeedTheUsersOwnConfig` |
| 11 | P2 | `--json` printed text for 13 commands; `setup --json` printed several documents | text-only commands refuse `--json` (exit 2); JSON early answers for `init`/`deps prune`; `ci check --json` → json report (a6e24a5, 6277b10, f91687f) | `TestSetupJSONIsOneDocumentWithIndexAndRules`, `TestTextOnlyCommandsRefuseJSON`, `TestTextOnlyMarkIsOnlyOnRunnableLeaves`, `TestEarlyAnswersAreJSON` |
| 12 | P2 | `rundiff` schema did not declare `from` as required | `internal/mcp/reports_rundiff.go` (deef605) | rundiff refusal test |
| 13 | P3 | Lock timeout said "running for 3s; waited 30s" without explaining the hand-offs | `internal/cli/indexlock.go` `lockTimeoutError` (f91687f) | `TestLockTimeoutNamesAHandOff` |
| 14 | P3 | Next steps said the compiler indexers run "in the background" when they ran in the foreground (first-run J2) | `internal/cli/ux.go` (f91687f) | `scripts/first-run.py` J2 |
| 15 | doc | CHANGELOG 1.1.0 / README did not describe the release as shipped | 5021587, 23d96d7 | `server_json_test`, docs claim tests |
| 16 | P2 | A pulled stat on a path swapped for a symlink after the diff used `os.Lstat` outside the root (gosec G703) | `security.LstatContained`, `internal/pipeline/{readregular,incremental}.go` (c4d5099) | `TestIncrementalNeverReadsAnEntrySwappedForALinkAfterTheDiff` |
| 17 | P2 | A 5 % delta on 30k files chose a full rebuild that was slower than updating | rebuild cut-off 1 file in 20 (update 127 s vs rebuild 145 s for 1,600 of 36,700 files), `internal/cli/index.go` (ae529c7) | `bulk_threshold_test.go` |
| 18 | P2 (security) | LSP bridge read indexed paths without containment; `outline` and `trace` accepted any operator path; `sbom` read in two steps; pulled indexes were not path-checked or re-redacted | `ReadFileContained`, `security.OpenRegular`, `checkStoredPaths`/`admitIndexCandidate`/`redactCandidateSymbolText` (43a2494) | containment and pulled-index tests in `internal/cli`, `internal/security`, `internal/lsp` |
| 19 | P2 (security) | Cached `.scip` files were trusted by key and size; importer used the switch-gated attribution for enclosing-mapped sources | sidecar SHA-256 on every import, `digest_mismatch` on pull, `provenOnlyIfDirect`; a tsconfig `extends` chain is read only inside the repository (19c191b) | `scipcache_digest` tests, `TestPullRefusesAnIndexWhoseDigestDiffers`-family |
| 20 | P2 (security) | Java in Docker ran the repository's build even under `allow_repo_build: false` | restrictions enforced by the planner and the runner, `internal/indexer/{consent,orchestrate,run}.go` (1269259) | indexer consent tests |
| 21 | P2 | Writer starvation: a busy watcher / edit check timed explicit `index`/`resolve`/`migrate` out (9 failures in the storm) | commands announce their wait, background writers and the edit refresher's drain step aside, the wait restarts on each hand-off up to 10× (a43b4d4) | `lock_starvation_test.go`, `TestABackgroundReindexStepsAsideForAWaitingCommand`, storm rerun |
| 22 | P3 | `enrich wait` followed restarted enrichments indefinitely; `--json enrich` printed nothing | `enrich wait` follows its original run, exit 3 when replaced unrecorded; one JSON document (a43b4d4) | `enrich_wait_json_test.go` |
| 23 | P2 (security) | A pulled index's stored file text (`file_text`, `files_fts`) was not re-redacted | re-redaction of `files_fts`/`file_text` in `admitIndexCandidate`, `internal/registry/storedtext.go`; compressed-layout indexes accepted (2d069f1) | `pull_filetext_redact_test.go`, `internal/registry/storedtext_test.go` |

## What was exercised

- **Baseline:** `gofmt`, `go vet ./...`, `CGO_ENABLED=0` builds for darwin/arm64, linux/amd64, windows/amd64 (also darwin/amd64, linux/arm64) after every fix.
- **CLI audit:** 154 commands × piped / `--json` / `--quiet` / TTY, isolated `HOME`, `GRAPHLUME_OFFLINE=1`. No panics, no hangs, no ANSI in piped output, TTY and pipe exit codes agree. Remaining non-JSON under `--json`: the 16 command groups print help (by design), `enrich` prints nothing.
- **MCP audit:** every tool of every profile (minimal 8, standard 19, full 52, compact 1, frontdoor 1) over stdio and Streamable HTTP, plus unknown tool and bogus arguments: 0 protocol errors, 0 panics, slowest call 0.20 s.
- **Torture (4,000-file generated polyglot repo):**
  - *Storm* (watch + `serve` × 6 MCP clients + looping `index`/`resolve`/`migrate`/`enrich`/`doctor` for 500+ s): ≈96,000 MCP calls, p50 17 ms, p99 ≈200 ms; WAL peaked at 81 MB and returned to 0; `doctor --verify-index` clean; no `SQLITE_BUSY` surfaced to MCP clients. **Rerun after #21** (default config, `fair_lock` off, 426 s): 0 findings, all 30 explicit writer/reader commands landed (9 failed before), ≈27,800 MCP calls, p50 29 ms, p99 ≈360 ms, worst call 2.8 s (17.8 s before), `doctor --verify-index` clean.
  - *Crash*: 6 SIGKILLs mid-index; counts after recovery equal a clean rebuild (3,012 files / 8,329 symbols / 7,538 relationships); verify clean.
  - *Hostile*: empty and corrupt `index.db` → actionable "repair with `graphlume init`" errors, never a panic; a 303-file `gofmt` storm settles in 4.5 s.
- **Portal (Playwright):** 151 tests at 1280×800 and 1440×900 pass (1 failure fixed, see #6).
- **First-run journeys** (`scripts/first-run.py` with the release binary): 38/38 after #14; 46/46 with semantic S1–S7 and container P4 on the final binary (see *Final gates*).
- **Release dry run:** cross-compiled archives, universal macOS binary (`lipo`: x86_64 + arm64), `licenses --gate` (67 modules, 5 binaries), `verify-stamp.sh v1.1.0`, `build-npm.sh` + `smoke-npm.sh` (`npm smoke OK: @sutrakam/graphlume 1.1.0 on darwin-arm64`).
- **Security invariants** (8 audited): signature redaction holds on every write path; Java build consent stays per language and yields to policy; path containment holds for MCP, REST, hooks and patches. Gaps fixed: #7, #8, #9, #10.

## Scale

Measured while other test suites were running on the same machine; treat
times as upper bounds.

| Repo | Files | Symbols | Full init | Delta | Peak RSS | Queries after |
|------|-------|---------|-----------|-------|----------|---------------|
| private corpus clone | 28,692 → 30,297 | 374,243 → 378,654 | 882 s | 1,175 s (1,615 changed files → full rebuild, by threshold) | 6.3 GB init, 3.9 GB delta | `symbol`/`callers`/`search` 40–80 ms |
| generated 35k polyglot (Go/Python/TS/Java) | 35,092 → 36,697 | 96,602 → 101,025 | 90 s | 102 s (1,600 added, 8 edited, 1 deleted, nested `package.json`/`pyrightconfig.json`) | 1.4 GB init, 1.7 GB delta | 30–80 ms; `status` 0.5 s; verify clean |

`status` on 30k files answers in ≈3.5 s; under load its change count can exceed
its walk budget and is then reported as not measured (`-1`) rather than guessed.

## Known limitations (not blocking)

- **By design — Java in Docker needs no per-repository consent.** The build runs inside the container; `allow_repo_build: false` now refuses it (#20). Documented in `docs/security.md`.
- **Compatibility — cached `.scip` files written before 1.1.0** have no recorded SHA-256; each is accepted once and stamped, then checked on every later import.
- **`index` on a fresh project asks for `init` first** (by design).
- **Release blocker outside the code — `models-v1` is not published on origin.** The Release workflow's zero-egress step downloads `blink-code-16m-int8.glsm` from `releases/download/models-v1` (404 today), and `semantic enable` downloads from there too. The asset was rebuilt here from the pinned upstream commit, byte-identical to the pin (SHA-256 `80c31de8…f136`, 16,763,550 bytes), with its licence note; it needs uploading as release `models-v1` before tagging v1.1.0.

## Final gates

Run locally on 2026-12-06 (previously CI-only):

- **Zero egress** (`scripts/verify-zero-egress.sh --strace`, Linux container with `--network none`, the rebuilt pinned model): negative control caught (exit 1, the swallowed TCP connect to 192.0.2.1 flagged); the real run **PASS, no network used** across init, index, resolve, semantic enable `--model-dir`, hybrid search, skeleton, verify, doctor, statusline, deps warm/lookup.
- **Linux cgo-parser archives** (`golang:1.26.11`, `-tags cgo_parser`, as `build-release.yml`): linux/amd64 and linux/arm64 (cross `aarch64-linux-gnu-gcc`) build; the amd64 binary indexes the payment fixture to the same 55 files / 301 symbols as the pure-Go build, `doctor --verify-index` 28/28.
- **First-run journeys, nothing skipped** (semantic S1–S7 from a local mirror of the model, container P4 against the release `Dockerfile` built locally, 99.8 MB): **46/46**.


On `4325085` (2026-12-06), Rosetta darwin/amd64 toolchain, with the endpoint
scanner and other processes holding 3–4 cores:

- `scripts/ci-local.sh` (private tree, `90c212f`; later commits change only a
  test comment and `publish.sh`): **all CI checks passed** — gofmt, vet,
  golangci-lint, race-detector unit and integration tests, scale suite,
  cross-builds, `govulncheck` (no vulnerabilities).
- `scripts/publish.sh <out> --verify` (public export): export, leak and
  dangling-path checks clean; the export's `ci-local.sh` passed every package
  except one timing budget in `tests/scale`
  (`TestEveryToolAnswerStaysBoundedAtScale`: `hotspots` p95 25.4 s against
  19.5 s under `-race` while the machine was loaded). Rerun alone in the same
  export with `-race`: **pass** (146 s). The prior full export run passed the
  same suite (341 s).
- Export-only failures found and fixed on the way: the extractor golden
  (`90c212f`), the v7 migration manifests seeded with the module path
  (`60e5f14`, `4325085`: the export reseals them after the rename, as it does
  the extractor golden), and the brand SVG check (the public tree ships PNGs).

- **Semantic search recall** (`internal/semantic/eval` harness, GraphLume's own query set, 22,795 vectors, final build): `search` recall@5 lexical 37.5 → hybrid **53.8** (+16.3), MRR 34.3 → 42.4; `context` lexical 35.6 → hybrid 38.1. One corpus measured in this pass.
- **PreToolUse hook, live** (payment fixture, `init --claude` config, 20–30 calls per case): indexed-identifier Grep answered from the index, 302-line Read answered with the outline (a repeat Read goes through, by design), `go test`/`git status` wrapped, excluded and unknown commands, garbage JSON and out-of-project paths pass through, exit 0 throughout. p50 62–71 ms, p95 ≤ 83 ms, unchanged while three `index --full` ran; `doctor --verify-index` 30/30 after.

## Releasing

Nothing has been pushed, tagged or released. The public flow is: `scripts/publish.sh <out> --verify` → commit the export onto `public-dev` (then `public-main`) → push those to `origin` `dev`/`main` → run CI (Actions → CI → Run workflow) → tag `v1.1.0` on `main` → the Release workflow. The private `dev` and `main` branches are never pushed to origin.

## Additional edge and load verification (final build 4325085 + first-run H journeys)

- **Semantic recall, second corpus** (`fixtures/payment-platform`, 193 vectors): `search` lexical R@5 23.4 → hybrid **90.6** (MRR 25.0 → 86.0); `context` 78.1 → 85.9. With GraphLume's own set (+16.3 search, +2.5 context) the +5 bar holds on both corpora for `search`; `context` clears it on one of two.
- **Semantic at scale** (generated 35k-file polyglot repo, 96,600 symbols): `semantic enable --model-dir` embedded all 96,600 in 2.3 s, peak RSS 243 MB, 30.2 MiB of vectors. An incremental index (201 added, 20 modified, 5 deleted) brought vectors to 97,152 of 97,152, current; searches 0.07 s; `doctor --verify-index` 28/28. Incremental cost on that repo: no-op 0.7 s; 1 edit, 20 edits or 50 new Go files ≈ 6.6 s each; adding a 200-file four-language subtree 83 s (full init 119 s).
- **Parallel PreToolUse hooks** (payment workspace, 5 call kinds, own and shared sessions): 1,620 calls at concurrency 1/10/20/40, 0 non-zero exits, 0 stderr, outcomes identical at every level. p50 65 / 105 / 210 / 375 ms; at 40 in parallel p95 0.93 s, max 1.56 s (5 s Claude Code timeout), while the 35k scale run loaded the machine.
- **Automated hook journeys**: `scripts/first-run.py` H1–H4 (setup twice keeps one entry and the user's own hook; Grep/long Read answered, repeat and ranged Read pass; `git status` wrapped, `rm`/unlisted pass; garbage/empty input, unknown tool, outside path, no index, deleted index all pass through with exit 0) — 4/4 pass. Rows added to `docs/operations/release-checklist.md`.
- **60-minute soak** (4,000-file repo; `watch`, 4 long-lived `serve` MCP clients, a hook call every second, 712 bursts of appends/new files/deletes/renames/commits/branch hops): **0 findings**. 13,493 MCP calls (p50 20 ms, p99 ≈2.05 s, max 10.1 s); 3,294 hook calls (0 bad, p50 74 ms, p95 148 ms, max 585 ms). Final `index` and `doctor --verify-index` 30/30 clean; counts equal a clean rebuild (4,046 files / 17,582 symbols). Open files flat (watch 91, serve 42). WAL bounded at 15.3 MB.
  - *Observations, not failures*: (1) MCP p99 sits at the 2 s `lockWait` by design, but 8–10 s maxima exceed the ≈4.5 s design bound (2 s lock wait + 2.5 s sync refresh) — rare (≪0.1%) under heavy write load; worth profiling. (2) `serve` RSS 270 → 320 MB and `watch` 186 → 218 MB over the hour while the db grew 14.9 → 22.1 MB; not distinguishable from data growth in one hour — a longer, size-stable soak would settle it.

### Profiling of the two observations above (temporary instrumentation, reverted; nothing in the tree changed)

- **MCP slow-call tail — explained, within design.** Three further soaks (20, 15 and 25 min, same load plus an explicit `index`/`resolve`/`enrich`/`doctor --vacuum`/`index --full` writer every 20 s; block profiles and per-phase timing). Block profiles: ≈89% of the time tool calls spend blocked is the pre-answer refresh; the lock wait is capped at `lockWait` (2.0 s observed, never beyond), and `PROF slow call` lines show every call over 2.5 s was **refresh = lock wait (≤2.0 s) + re-index of the ≤15–20 files just edited (1.5–1.7 s)**, with the answer itself 3–170 ms and no "diff" phase over 1.5 s. Slowest call in the three instrumented runs: 4.4 s, 4.4 s and 3.5 s (design bound ≈4.5 s); 0.1–0.5% of calls exceed 3 s. The two earlier 8–10 s maxima (one-off) were not reproduced in 3 runs / ≈13,000 more calls; the likeliest cause is machine contention at that moment (other processes), not a code path. No finding.
- **Memory growth — no leak.** With a size-stable edit load (the same marker function rewritten, new files capped at 20: db 14.9 → 15.5 MB over 25 min) the four `serve` processes plateau at 260–285 MB from minute ≈3 on (mean 264 → 278 across minutes 3–24) and `watch` at ≈195–210 MB; open files flat (91 / 42). Heap in use at exit is ≈12 MB, so the resident figure is Go runtime, SQLite page cache and the tree-sitter grammars, not retained data. The growth seen in the append-only soak (270 → 320 MB) tracked the index growth.
- **Bulk subtree index (83–91 s for +200 files) — characteristic, not a defect.** CPU profile: 70% in `reresolveIncremental`, of which 50% is `resetResolutions` (SQLite; its plan uses `idx_edges_evidence` and `idx_refs_bound_sites`, no scan). Cost follows the number of files that *reference* the names the new files define: the generated benchmark deliberately defines `Get`/`Open`/`id` in every file, so adding more definitions of them re-resolves most of a 35k-file repo. The same repo takes 6.6 s for 50 new Go files with unique names. A real repository adding files with new names behaves like the 6.6 s case; a bulk add that redefines names referenced across the whole repository costs a large re-resolve (what `index --full` would cost anyway). Documented, not changed.

### Upgrade from the published v1.0.0, and the hotspots budget

- **v1.0.0 → v1.1.0 upgrade** (binaries built from the `v1.0.0` tag and the current tree with the release ldflags; throwaway HOME, offline): on the 54-file fixture and on a 2,910-file / 29k-symbol project. A v1.0.0 index opened by v1.1.0: `status` says `OUTDATED`, schema v1 vs v18, and names `graphlume migrate`; `symbol`/`callers` and `serve` refuse with the same one-line instruction (no crash, no partial answer); `doctor` and the PreToolUse hook run (hook passes through, exit 0). `migrate` applied 2–18 in 0.04 s (0.3 s on the 134 MB index). A file edited under v1.0.0 and a deleted/added file were picked up by the next `index` (54 s on the large project; the whole tree re-extracts once because the producer version changed); `index` also upgrades a v1 index with no separate `migrate`. Result equals a clean v1.1.0 rebuild exactly: 2,910 files / 29,274 symbols / 121,568 edges / 203,693 references, and on the fixture an edge-by-edge diff (names, kind, confidence, source, evidence) of 0 either way; `doctor --verify-index` 28/28 and 30/30. v1.0.0 opening a v18 index refuses ("made by a newer graphlume"); `semantic enable`, `init --claude` and the hook work on the upgraded index; MCP tools answer from it. `migrate` is too quick to interrupt meaningfully (a SIGKILL race left a clean, re-runnable index).
  - Note for the upgrade text: after installing v1.1.0 an agent's MCP server will not start until `graphlume migrate` (or `graphlume index`) has run on each project. The error says so; the CHANGELOG/upgrade notes should too.
- **`hotspots` timing budget — left unchanged.** `TestEveryToolAnswerStaysBoundedAtScale` at the CI size (250k symbols, 5k files, 2k commits) on a quiet machine: 155 s, all 42 tools within budget; `hotspots` p95 2.0 s against a 7.75 s budget (3.9× headroom), the next slowest `communities` 2.3 s, `scope` 1.3 s, `context` 1.2 s. The one failure (25.4 s vs 19.5 s) came from the larger `publish --verify` fixture while the machine was loaded, and passed on an immediate rerun; widening the budget would hide a real regression, so it stays.

### `graphlume ui` — human-style QA (built-in browser, 1280×800 and 1440×900, isolated hub on port 7791, payment fixture, build a25ce80+)

Real clicks and typing, not only the 151 Playwright specs.
- **Every section loads**: all 19 pages (Map with its 10 views, Path, Explore, Estate, Impact, Refactor planner, Endpoints, Tables, Events, Config, Dependencies, Blindspots, Index Health, Hotspots, Invariants, Policy, Tool Activity, SQL, Agents) render with content, 0 JS errors, every `/api/v1` call 200; figures match the CLI (4 tables with their read/write counts, the 3 planted layering violations in Policy).
- **Search and symbol pages**: ⌘K palette groups results; Enter opens the results page; `Capture` → "Defined as" + "Mentioned in"; the symbol page's six tabs (Callers, Calls, What could break, Tests, Type hierarchy, Owners) all fill, with confidence filters, "what this answer cannot see" and the equivalent `graphlume tool call …`.
- **Chrome**: theme toggle (persists across reload), keyboard-shortcut sheet (Esc closes), Doctor button runs `doctor` in the console drawer (10 ms), Refresh reads the new revision, a file added and indexed from a shell shows up after Refresh (symbol found in 2.5 s).
- **Console drawer is not a shell**: `rm -rf …; echo`, `graphlume status; id` → "Unknown command"; `graphlume index` → "The portal reads the index; it never builds it". Typed text goes only to `/tools/<name>` (404 for unknown).
- **Hub management**: Remove detaches (index untouched, no confirmation), Add re-attaches, `/p/<unknown>/` shows "nope is not attached to the hub" with the `graphlume ui attach` command, `ui stop` ends the hub and `ui` restarts it.
- **API negatives (curl)**: unknown tool 404 `unknown_tool`; bad JSON 400; 5 MB body 413 (limit 1 MiB); `Host: evil.example` 403 "answers only on this machine"; cross-origin POST and preflight 403; `nosniff` set; path traversal redirected/404, no file read.
- **Findings (P3; all three fixed afterwards, see below)**: (1) a symbol lookup is exact and case-sensitive: `capture` finds only files that mention it, `Capture` finds the definitions — a person typing lower case gets no "Defined as" group; (2) Remove has no confirm step (harmless: reversible, index untouched); (3) the console sends unknown words to the tool endpoint, so a typo produces a 404 line in the browser console (the user sees a clean "Unknown command"). 

### The three `graphlume ui` gaps — fixed (327445c) — and a CI catch (4a87d96)

- **Case:** the exact lookup is unchanged; when it finds nothing, the results page and the ⌘K palette list definitions whose name differs only in capitalisation, labelled "Nothing is named capture exactly; Capture differs only in capitalisation" (only plain identifiers are looked up; nothing typed is put into the query). **Remove:** the first click arms the button ("Click again to remove <name> from the hub; its index is kept", disarms after 5 s); the second removes. **Console:** a word is checked against the server's tool list first, so a mistyped command is answered in the page and never sent as a tool request (no 404 in the browser console).
- New `tests/portal/specs/qa-gaps.spec.ts` (5 tests; four fail without the fix); re-verified by hand in the browser (arm, second-click removal, Add back).
- **Caught on the way:** 7 estate specs (and `fixture-estate`) were failing on a clean tree, before any of this session's changes: the fixture named its estate in the repository's `.graphlume.yml`, which the 1.1.0 containment rule (an estate in a repository's own config may only read indexes inside it) now refuses, so the estate tool was not registered. The fixture now names the estate in the run's user config, as a person who trusts it would. Full portal suite after both: **266 passed, 0 failed** at 1280/1440/1920/2560 (162 width-gated skips).

### Portal data correctness — every graph and page checked against the database and the source (fixture: the payments platform)

Reported: "an API shows something else on each graph option". Cause found and fixed; the rest of the portal then checked against ground truth (SQL on the index, the CLI tools, the fixture's own source).

**Wrong data found, and fixed**
- **A route was bound to the wrong handler (the reported bug).** Four `/v1/payments…` routes all pointed at `Health.Serve`, at `high` confidence, because the parse-time binder took the first method named `Serve` in the file (and its edge stopped the cross-file binder from running). Pipeline, sequence, flow, impact, endpoint list and route page therefore showed another handler's calls and tables. Now the Go extractor reads the receiver type the route shows (`capture := &CaptureHandler{}`, `var x T`, `new(T)`, `Health{}.Serve`, a method's own receiver, `x := pkg.NewT(...)`), the endpoint records `Type.Method`, and both binders (full index and the separate incremental path) bind only to that type's method; an unknown receiver binds only if the whole index has one candidate. Verified: all 7 routes with handlers on the fixture point at their own handler; incremental (from a v1.0-style index) equals a full rebuild. Go extractor version bumped to 2, golden regenerated.
- **Route page: "Declared at undefined"**, and opening the second `GET /healthz` showed the first. `endpointOf` returned `declPath`/`declLine` while the route and file pages read `path`/`line`. The file page also never listed the routes declared in it. Fixed in one place.
- **Route page: "reaches no table"** while the map drew three. `trace` refused a table as its target unless a path was given; it now answers for a table named alone (to the route page: payments, ledger_entries).
- **Explore said "0 callers, leaf" for a handler** that a route serves (it looked for the route only in the handler's own file). It now lists every route that serves it and says no code calls a handler.
- **Endpoints list: every Confidence cell read "not graded"**; it now carries the handler edge's confidence.
- **Sequence view said "12 steps" and drew 13** (the route step was not counted).
- **Same-named methods drew as `Serve()` / `Capture()`** on every map view and in the route, explore and trace answers; they now read `CaptureHandler.Serve`, `PaymentService.Capture` (links resolve through the qualified name, so a click opens the right one).
- `explore`'s deep link pointed at `http://127.0.0.1:7777/#/s/…` (a hard-coded port that is not where the hub runs); it now says to run `graphlume ui` and open the symbol page.

**Checked and correct** (against SQL and the source): table read/write counts (payments 4/3, ledger_entries 2/2, fraud_flags 1/2, idempotency_keys 1/2 — each counted by hand from the statements), events (payment.captured 1 producer / 2 consumers, payment.refunded 1/0), pipeline routes → handlers → data, radial, impact counts, communities, matrix (rows use columns), hotspots/bus factor figures.

**Known items — now closed (see the Pulse section below)**
- `trace` follows a call through an interface to the implementation that runs (the route page's "Tables it reaches" agrees with the map's pipeline and sequence; `capture` now reaches `idempotency_keys` through `Store.LookupKey`).
- Routes with no bound handler say why: an inline `func(w, r) {…}`, or a handler handed to a wrapper / mount (`http.StripPrefix`, `promhttp.HandlerFor`, `sseAware(…)`), instead of a bare "no handler recorded".
- The Matrix opens a folder that holds a single child (`services/` alone), so the first view compares parts.

**Tests**: `internal/analyze/api` (receiver extraction), `internal/pipeline/handlers_recv_test.go` (binding, an incremental-equals-full case for an edited receiver, the report's owner and confidence), Playwright `qa-gaps.spec.ts` (route page, endpoint list, tables).

### Playwright sweep of every page (1280 and 1440, 47 routes × 2 widths on the payment fixture) — layout, tables, MCP page

Scripted sweep (console errors, HTTP ≥ 400, `undefined`/`NaN`/`[object`, horizontal overflow, clipped text, header-vs-cell alignment, row heights, gaps): **0 console errors, 0 failed requests, 0 stray `undefined`, no overflow; every page settled within 2.2 s** (slowest: Home 2.1 s, Policy 2.0 s, Map risk 2.0 s, each including a fixed 900 ms settle wait). Found and fixed:
- **A route past the 50th could not be opened** (route page "No route written … is in the index"), nor listed on a symbol or file page: three pages read only the first page of `endpoints`. They now ask for the route, the handler or the file they are about (`query`/`within`, limit 200), and `within` also matches routes *answered* from the file.
- **"Four ways in" cards (Agents) were staggered**: `.note + .note { margin-top }` pushed every card after the first down 14 px inside a grid. Fixed for any `.cols` grid.
- **MCP tool-cost table (Agents)**: the cost cell was clipped ("about 718 …") because the bar (120 px) plus text exceeded the column, and the description cut mid-sentence on one line. Bar capped at 64 px, "about" dropped, description wraps to two lines.
- **Cut table text had no way to be read**: every one-line cell that ends in an ellipsis now carries its full text as a tooltip.
- **Numeric headers left-aligned over right-aligned figures**: Doctor "Size", SQL result columns.
- **Map status bar** cut "Press ? for shortcuts" in half at 1280; the figures now give way with an ellipsis.
- New spec: cards on one row share a top, no cost cell is cut. Full suite at 1280 and 1440: 159 passed, 61 skipped by design (width-specific), 0 failed.

### Pulse — snapshot index (≈30k files, 2,889 routes, 1,744 tables, 9 event topics), every page and the main click paths, built-in browser + Playwright at 1280 and 1440

The real index is on schema v7 and was not migrated without asking; a snapshot of its tracked files was indexed in the scratch area and served by a second hub. Findings and fixes:
- **Pages took 7–20 s to settle** (header `upkeep` 7–20 s, `overview` up to 20 s, `graph` 18 s). Each tool alone is fast; the hub served every project's tools *uncached*, so each page open re-ran `overview`, `coverage`, `blindspots`, `events`, `endpoints` … at once and they queued behind one another. The hub now wraps each project's API in the same answer cache `graphlume studio` uses (revision-keyed, one computation shared by every asker, warm-up of the pages' opening questions when the project is first opened and at hub start), and keeps `upkeep` (machine state, not index state) for 20 s. Cold first visit ≈ 10 s of CPU on this index, then **0.04–0.2 s per call** and every page settles in 1.4–2 s (60 page loads, 0 console errors, 0 failed requests).
- **Route count was 2,903; the index has 2,889 routes.** A FastAPI route with a dependency (`dependencies=[Depends(guard)]`, 14 routes on Pulse) was listed twice, once with the guard shown as its "handler". Routes are listed once; the guard reads "runs first: `_refuse_undeclared_params`" and on the route page "It runs … first". Table counts (1,744 = 882 declared + used-only names; `tasks` 1,067 reads / 671 writes) match `table_accesses` exactly.
- **Table page "Written by 0 / Read by 0" for a table declared in many files** (`tasks`: 35 declarations): the page took the list of definitions sharing the name for a list of uses and stopped looking. It now ignores an ambiguous answer, tries the declarations until the statements are found, and asks for 200 rows. Routes reaching the table (40) are unchanged.
- **Event topics table**: rows ranged 79–390 px because a busy topic listed every site; the first two sites show and the rest fold under "N more".
- Clean on Pulse: route, symbol, file pages and their tabs, Map views, Matrix, Path, Impact, Explore, Search, endpoint filter and paging.
- Not changed: an interface hop in `trace` reads `Store.LookupKey -> Store.LookupKey` when interface and implementation share a qualified name (the row's "Where" names the two files).
- Not changed: Matrix at Pulse's top level compares the 24 largest of 38 top folders (`backend` is 171k symbols of the total); drilling a row opens its children. Reader/writer lists on a table page show the uses the tool returns in one answer (they say so when it cuts); for `tasks` most are test statements.
