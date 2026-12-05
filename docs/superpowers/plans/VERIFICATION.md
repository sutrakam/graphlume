# Verification matrix (2026-12-03, `dev` @ fee08af)

**How to read "Verified".** Evidence is one of:
- **Suite**: the final `go test -race ./...` on an idle machine passed for the package (run before the last architecture fix; the fix was re-checked with targeted tests only).
- **Task test**: the task's own failing-then-passing test, as reported by the executing agent.
- **Not run**: the step needs a live session, network, Docker, Windows, or was skipped.

W0 and W1 were written by another tool; I checked that they build, vet and pass the suite, and I did not inspect their individual negative cases. Edge cases below are the ones the executing agents reported; "none reported" means the report named none.

## W0 Oracle and measurement (T1-T19)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T3 | OracleDigest, per-file reference outcomes, SelectionTrace | Suite | Digest differs per section; trace names the rule | Individual cases not inspected |
| T4-T6 | Equivalence harness, git-history replay with shrinking, SCIP-tier equivalence | Suite | Divergence shrinks to a minimal change; edited files excluded from SCIP tier | Replay on 3 real repos (gate 1) not run by me |
| T7-T8 | Generated Java model, mutation tests and fuzzer | Suite after fix | Fuzz seeds now pass; found a real `#`/`?` path bug | Fuzzer run is seed-only, no long fuzz time |
| T9-T11 | Measurement connector, `GRAPHLUME_CRASHPOINT`, crash at every write boundary | Suite | Crash at each boundary recovers to the same graph | `reindex-flip` gaps closed once `index` binds before publishing (see below) |
| T12-T14 | Reader watchdog, EXPLAIN goldens, v7 golden fixtures and migrate-forward | Suite | Goldens updated only after reviewing the diff | |
| T15-T19 | Baseline package, `doctor --baseline`, enricher lock-wait log, RC6 measurement, CI gates | Suite | | RC6 and baseline not run on the 3 named corpora |

## W1 Live defects (T1-T13)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T2 | Pulled artifacts must pass the CI-run floor; `pull.workflow` | Suite | Failing run refused | Empty `head_sha` case: not re-inspected |
| T3 | Token-in-URL answers only local requests | Suite | Remote Host refused | |
| T4-T5 | Withdrawn edges recorded; accuracy counts them | Suite | Withdrawn edge now counts as a resolver false positive | |
| T6-T7 | Servers answer from an index installed while running; no raw opens | Suite | | |
| T8-T11 | Pyright config not shadowed, TypeScript pinned, SemanticDB and Maven off the user's tree | Suite | | No real Maven/scip-java run by me |
| T12-T13 | SECURITY.md and unsourced claims lint; stale comments | Suite | Docs lint fails on unsourced figures | |

## W2 Storage (T1-T21)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1 | modernc v1.63.0 (SQLite 3.54.1) | Task test, Suite | BLOB-nil scan and SQLite-version tests failed before, pass after; plan golden gained 6 bloom-filter lines, no index choice changed | Step 7 BLOB audit and step 8 baseline compare not run |
| T2 | OFD locks, fdatasync, `checkpoint_fullfsync` opt-in | Task test | Config and env override | Only macOS branch exercised; no Linux/Windows run; lint not run |
| T3-T4, T6-T11 | journal limit, writer pool, stats/verdicts lock, hash-after-rows, ApplyFile, probe-free read-only check, CommitRun guard | Suite | Per-file transaction atomicity; refusal to publish while objects are dropped | |
| T5 | `reindex.lock` in migrate, vacuum, scip import, init, setup | Task test | Test covers all but `setup` | `setup` covered by review only |
| T12 | Bind refs before publish (key `storage.resolve_before_publish`, now deleted: `index` always binds first) | Task test, crash oracle | Index alone equals index then resolve; crash scenarios `full-index` and `reindex-flip` run with the harness binding before `CommitRun` | See "Resolve-before-publish only" below |
| T13-T14 | No FTS optimize per publish; hints moved off `idx_refs_run_name` | Task test | Plans still index seeks | |
| T15 | Migration 0012: 5 indexes dropped, empty `edges.source` refused | Task test, Suite | Triggers reject empty source; v7 migrate-forward passes | Benchmarks within ±7%; size measurement not run |
| T16 | Deferred checkpoint (`storage.bulk_checkpoint`) | Task test | | No speed gain on a 193-file corpus; large-repo numbers not measured |
| T17 | Publish by flip (`storage.publish`) | Task test | Crash scenario `reindex-flip` passes | None left for `reindex-flip` |
| T18 | Proof computed outside the lock, applied in one transaction | Task test | `edge_withdrawals` still recorded | Test written after the code, against the plan |
| T19 | Time-bounded transactions, soak test | Task test | | WAL guard (`walguard.go`) resets the log past 16 MiB; the soak now passes (peak near 17 MiB); `sqlclosecheck`/`rowserrcheck` not enabled (~140 findings) |
| T20 | `storage.file_text: compressed` (migration 0018) | Task test, Suite | Every read and search equal before and after conversion; replace on a converted index; CLI end to end | Not documented in manual or CHANGELOG |
| T21 | Per-row inserts | Task test, benchmark | Cancel mid-batch, empty batch, constraint rollback, oracle digest equal across batch sizes and replay | Built (9fd3558) after the user overruled the skip; the old measurement ran under `context.Background()` and could not show the cost. In-memory index 12% faster, disk sink 11%. |

## W3 Security and CI (T0-T26)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T0 | `engine.edge_correctness`, `engine.gotypes_scope` switches | Suite | Default off | |
| T1-T2 | Redaction on both write paths and on stored text | Suite | Fails closed (stores NULL) when no redactor is wired | Registry tests need an explicit redactor |
| T3-T4 | Full build reads only inside the repo, hashes what it parsed, one read per file | Task test, Suite | File changed during indexing is noted | Benchmark step skipped, no timing |
| T5 | `workspace.yaml` read inside root, capped, paths validated | Suite | | |
| T6 | SCIP cache and pulled indexes under user cache dir | Task test | `GRAPHLUME_SCIP_CACHE_DIR` override; `clean` removes it | |
| T7-T8 | Per-language build consent, fail-closed Executor, `[c]` CI-only answer | Suite | Unconsented build refused | |
| T9-T10 | Token file must be user-owned, private, not a link; HTTP limits | Suite | | Windows ACL branch not run |
| T11 | Heap ceiling set explicitly; panic counts per pass | Task test | Three uncounted recovers now count | |
| T12 | CGO differential CI job | Task test (local) | Found and fixed a real CGO query gap (interface methods, TS namespaces, literal consts) | Job itself never run in CI |
| T13-T19 | `min_confidence`, exact-location rule, test predicate, rename undo, lead-not-contract, four-floor traversal, typed reasons | Suite | `rename --apply` undone if the build breaks | |
| T20-T21 | `prior_detail`, restoring `ClearCompilerProof`, scope rule | Suite | | |
| T22 | Scoped Go type check wired | Task test | Dependencies added to scope after a failing equivalence test | |
| T23-T26 | `init --all --json`, `setup` registers project, `partial` outcome, index health state | Task test | | `golangci-lint` not run; `TestHooksInstalledFromLinkedWorktreeRun` failed once under load, later suite passed |

## W4 Freshness and process (T1-T36)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T8 | `freshness:` block, `resolve_queue`, queue-first resolve, crash recovery, run-wide binders once | Suite | Pass that died after replacing files still re-resolves callers; legacy backlog file imported once | |
| T9-T11 | Extractor version, per-file stamp (migration 0013), re-parse only changed languages | Task test, Suite | Old v7 index re-parses once; shared version bumped to 2 | |
| T12, T24, T25 | Foreground bulk, fair lock, compiler import yields | Task test | Restarts at most 3 times if the run moved | Whole `internal/cli` suite is slow; passes on idle machine |
| T13-T23, T26 | Lock sidecar, retry with backoff, async embeddings, async refresh, writer lease, ticket queue, governor | Task test | Ticket race fixed (lock under temp name, then rename); governor now wired with no key (slots = clamp(CPU/2, 2, 4)) | **Windows rename of a locked file not tested** (lockfile opens with FILE_SHARE_DELETE, untested on Windows) |
| T27-T29, T31-T32, T34 | Windows change times, audit drop recording, status debt, lazy regex, hash cache | Suite | | |
| T30 | Batched audit lines | Task test | `Batcher` and `WriteBatch`, `.dropped` file | Built after the user overruled the skip |
| T33 | Spike: does Claude Code run an `mcp_tool` PreToolUse hook | **Not run** | | Needs a live session |
| T35-T36 | `hook_pre_tool` tool, `init --claude --hook=mcp` | Task test | Bad `--hook` value rejected; PostToolUse kept | **Unverified against real Claude Code** (depends on T33) |

## W5 Identity and invalidation (T1-T21)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T2 | `SymbolSignature` carries 5 flags; reflection test keeps it complete | Task test, Suite | C `static` change now re-resolves callers | Mutating `RefImpl` to prove the test fails: not run |
| T3-T6 | Engine flag, stable keys, in-place `ReplaceFile` (migrations 0014, 0015) | Task test, Suite | Default is v1; ids kept across edits | |
| T7-T9 | Engine v2, Go compiler edges kept on unchanged lines, SCIP join by stable key | Task test, Suite | Oracle passes under v1 and v2; kept edges reverted if type check did not complete | Whole pipeline package run under each engine: not done |
| T10-T11, T13-T15 | Summary hash cutoff, per-scope crossing, import targets, exact import scope | Task test, Suite | Python kept wide; names under the cap stay wide; marker row separates "no targets" from "never recorded" | A file with imports but no references makes the import lookup wide for the whole run |
| T12 | `pickCapped` window bug (M9) | Task test | Call binds to the right file past 1,000 candidates | |
| T16-T19 | Fact-family scoped binders, durable tier, scoped type check, `doctor --engine` | Task test | Vendored/generated files take the wide path; scoped client calls fall back to run-wide when a declaration moved | |
| T20 | Read-path decision | Measured | Edge reads were 0% of tool time | One corpus only; W0's three corpora not run |
| T21 | Adjacency cache | Task test, race | Stale after write, run swap, older sequence, memory bound, empty graph, concurrent reader and writer | Built (95a1394), cache bound to the run mutation sequence. Taint is the only reader: 40-walk session 240 to 90 ms. Cold read not faster. |
| T22 | Keep the last good compiler proof for a Go package that stops parsing (`CarryGoProof`, `gotypes.Unparsed`, protected retraction, `registry.CarriedDetail`) | Oracle: `go-types-syntax-error` was a known gap, now `TestOracleCarriedProof` replays each history against a full rebuild over the previous index; `GRAPHLUME_ORACLE_STRICT=1` passes | Break then fix; two consecutive breaks; package deleted; target renamed while broken; fixed and the check disagrees; importer edited while broken; test-file-only error; build-tag-excluded file (not carried); vendored file (not carried); generated file; a fresh index of a broken tree carries nothing; evidence line rewritten drops the proof. Engine v2 vs full equal on each, v1 on those whose edit is in a file with no proof | Engine v1 cannot keep an edge evidenced in the file edited in that pass (v2 can). Not run on a real repository's history |

## W6 Indexers (T1-T25)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T3 | Config keys, SHA-512 downloads and CA, hardened archive extractor | Task test | | |
| T4-T7 | User-cache toolchains, pinned npm closure, native npm install, Node preflight | Task test | | Node v24.22.3 checksums checked against nodejs.org; `.asc` signature not GPG-verified |
| T8 | Managed Node | Task test | | Used only if already installed at plan time; first run without Node needs a second pass |
| T9-T14 | Proxy/CA doctor, tsconfig out of project, stray sweep, Vue shadow, Java disposable copy, offline Java | Task test | Svelte shadow path kept intact | Docker/Podman tested through a fake runner only |
| T15-T17 | Scoped registry methods, `ApplyScoped`, streaming proof | Task test | Streamed equals batch | Fixture has no contradicted calls, so that gate is weak |
| T18-T19 | Measure go/types, then the export-data cache | Measured, task test, differential | Dependency loading 30-31% (below the 40% rule); user overruled, cache built (de6450e): checksummed entries, 7 corruption modes repaired, read-only dir falls back, concurrent writers, differential equal to the uncached check | Warm CPU -27% to -50%, heap -30%; wall time not separable on a loaded machine; key does not hash go.mod/go.sum (file bytes cover it) |
| T20 | Pulled index refused on a different build configuration | Task test | `config_mismatch` code; sidecar without the fields unchanged | |
| T21-T24 | `indexers list/fix/bundle/install` | Task test | `--strict` exits 1 when any row isn't ready | `GRAPHLUME_OFFLINE` now allows loopback |
| T25 | Weekly Windows job | Lint only | | **Never run** (dispatch only) |

## W7 Supply chain and launch (T1-T24)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1-T3 | THIRD_PARTY per target, `licenses --gate`, release gate | Task test | Unknown or unallowed licence fails; checks each built binary; MPL source-offer section | Gate passes on a real local build (66 modules); not run in the release workflow |
| T4 | OTLP opt-in (`-tags otel`) | Suite | | |
| T5-T6 | Installer verification (cosign, else `gh attestation`, else warn; `--require-provenance`) | Task test (`install.sh`) | Missing tools warn, strict mode errors | **`install.ps1` never parsed by PowerShell** |
| T7 | Action attests uploads | Task test | `id-token` allowed only on workflows that never run on pull requests | |
| T8-T13 | proofsource, attestation check, pull wiring, proof-source line in answers, offline guard | Task test | Pulls refuse under `GRAPHLUME_OFFLINE`; `verify --local-proof-only` refuses pulled proof | Step 7 (maintainer action) skipped |
| T14-T15 | Zero-egress trace, egress inventory | Task test | | Docker strace and negative-control run not done |
| T16-T17 | DCO check, `import-pr.sh` | Task test | Symlink, non-regular file, gitlink and path-escape refused (found by the security review) | `publish.sh` round trip not run; DCO not yet a required check |
| T18, T20-T23 | `server.json` template, S3/ORAS docs, claims, weekly verify job, OAuth design note | Task test (docs) | | mcpb hashes are zero placeholders; weekly job and stamper never run |
| T19, T24 | Winget, SLSA L3 | Built | Winget job (Komac pinned by SHA-256); reusable `build-release.yml` for SLSA L3 groundwork | First Winget submission, `WINGET_TOKEN` and a real release run are maintainer steps; docs still say L2 |

## W8 Agent UX and accuracy (T1-T21)

| Task | What it gives | Verified | Edge / negative cases covered | Gap |
|---|---|---|---|---|
| T1 | One `DefaultProfile` | Task test | Agreement test | Kept `MCPMinimal`; flip to `compact` (D-W8-1) needs 40 test rewrites |
| T2-T5 | `alwaysLoad`, 1/2 ms buckets, `mcp-latency`, hooks.db v2 | Task test | v1 hooks.db still opens read-only | |
| T6-T9 | PostToolUse recorder, hook registration, Read deny names target, opt-in ranged rewrite | Task test | Second whole-file Read passes; narrowed Read carries no `permissionDecision` | **No clean `-race` run on these at the time**; later suite passed |
| T10 | Read `tool_response` spike | Capture code only | | **Needs a live session**; no recorded fixture |
| T11 | `gain` nets out reads after an outline | Task test | | |
| T12-T15 | `claude -p` harness, analysis, pre-registered tasks, `internal/calibration` | Task test, stub dry run | Refuses to run outside the container; Bash scoped; minimal env (security finding fixed) | Real `claude -p` never run; edit-task checks not run against clones |
| T16-T17 | Adjudication and `calibrate` command | Task test | | **Corpus run not done**; SHAs not re-checked |
| T18 | `accuracy.calibrated_tiers` | Task test (injected table) | Default off; repository config cannot set it | Table generated since (66 cells, Java held); the key is still off by default |
| T19-T21 | Docs precision lint, accuracy method, `bench/` | Task test | Removed 3 claims without a stated denominator | Docker build and both tracks not run |

## Cross-cutting

| Check | Result |
|---|---|
| `go build ./...`, `go vet ./...` at HEAD | Pass (clean-worktree build checked) |
| Full `go test -race ./...` | Passed except 2 architecture rules, fixed in `fee08af` |
| After the fix | Targeted: architecture, registry, extractver, resolve, capability, pipeline (extractor, refresh, oracle, engine), CLI door tests passed. **Full suite not re-run** |
| `golangci-lint` | Not run over the whole repo; one `unused` warning (`openReadOnlySingle`) is gone now that `doctor --engine` uses it |
| Windows | Nothing run on Windows (ticket rename, `install.ps1`, weekly job, ACLs) |

## Resolve-before-publish only (2026-12-04)

`storage.resolve_before_publish`, `g.resolveBeforePublish` and the publish-then-bind path of `index` are deleted;
`index` binds references on the unpublished run (`bindStaging`) and then publishes. `watch` already did.

Crash oracle (`GRAPHLUME_CRASH_TESTS=1 go test ./internal/pipeline -run TestCrashRecovery`), with the harness's
`fullIndexWith` now binding before `CommitRun` as `index` does:

- `reindex-flip`: the four registered gaps (crash in `Analyze` or `EachFilePageWithRefs`, pre and post statement)
  no longer reproduce under `GRAPHLUME_ORACLE_STRICT=1`; the crash lands before the publish, so the previous
  revision stays current and recovery equals the uncrashed run. Entries removed from `knownGaps`. Scenario passes.
- `full-index`: the same four entries (occurrence 1, the staging bind) also closed and were removed. The remaining
  `full-index` entries are crashes inside the later, separate `graphlume resolve` (occurrence 2 or 3 of the same
  boundaries, `AddResolvedEdges`, `MarkResolutions`, the post-`CommitRun` boundary), unchanged. `refresh` unchanged.
- Whole `TestCrashRecovery` without strict mode: ok (80 s).
- Scope: the oracle harness models the CLI's order; the CLI path itself is covered by
  `TestIndexBindsBeforePublishingAndGivesTheSameGraphAsIndexThenResolve`.
