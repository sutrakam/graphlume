# Compiler Proof Made Easy, and Engine Gaps

**Date:** 2026-12-06 (revision 4: adds the reviewed codebase gaps audit, §5)
**Scope:** `internal/indexer`, `internal/config`, `internal/lsp`, `internal/download`, `internal/cli`, `internal/portal`, `scripts/indexers`, `install.sh`, `Dockerfile`, `.github/workflows`, package-manager manifests

## Goal

1. **Compiler-proven:** the same SCIP compiler proof GraphLume has today (`ConfidenceExact` + `SourceCompiler`), never weakened and never claimed where it isn't.
2. **Easy:** install once; at most one question per machine; no npm, no hunting for tools.
3. **Offline:** the full edition proves code with no network from the first run; the lean edition does so after one verified pack download.

The security controls in [`internal/indexer/doc.go`](../../internal/indexer/doc.go), the license gate, cross-compiled release CI and the `FROM scratch` image all stay intact.

---

## 0. Corrections and review notes

| # | Earlier claim | Corrected |
|---|---|---|
| E1 | Give `ty`/`pyrefly` language-server answers `ConfidenceExact` | **Rejected.** `answerTrust` ([`internal/lsp/bridge.go:274`](../../internal/lsp/bridge.go)) caps even Pyright-over-LSP at `ConfidenceHigh`. Language-server answers stay at **high** at most; **exact** needs a whole-program SCIP export imported through `scipimport`. |
| E2 | tsgo over LSP can set `serverRunsRepoCode` false | **Unproven.** It is false only for `gopls` and `intelephense`. tsgo qualifies only after its source shows it loads no tsconfig plugins or repository code. |
| E3 | Check with `graphlume resolve --yes` | **No such flag.** Use `graphlume indexers install --yes`, or `graphlume init --all` and accept the single question. |
| E4 | `EnsureManagedNode` skips offline/restriction checks | **Partly wrong.** `download.Verified` ([`download.go:127`](../../internal/download/download.go)) already enforces both. Only **consent** is missing. |
| G5 | Add svelte2tsx to the bundle with dedupe | `bundleEntries` already dedupes but covers scip-typescript and scip-python only. |
| G6 | (missing) | The svelte2tsx pin checks SHA-256 per tarball (`provision.go:329–339`); the native route checks npm SHA-512. The manifest must keep svelte 5.57.3 and typescript 5.9.3 and retire the SHA-256 peer list. |
| G7 | Delete/flip `TestManagedNodeIsOffUnlessConfigured` | **Rewrite it** as "no Node download without consent". |
| D1 | Managed Node conflicts with default npm mode | **Fixed in 87f427d.** With no npm, closures install natively. Only svelte2tsx still needs npm. |
| D2 | Make managed Node automatic | **Mostly done (1d16607).** `init` asks one question and records `managed_node: true` only after a yes. |
| U1 | Pin `microsoft/typescript-go` | **Upstream moved** to `microsoft/TypeScript` (TypeScript 7). API "not ready", language service "in progress", packages under `internal/`, no SCIP/references export mentioned. |
| U2 | `ty`/`pyrefly` replace scip-python | Language servers only; no SCIP or batch references export. Pyrefly 1.0 says it is stable; ty's status wasn't confirmed. |
| U3 | Platform lists for scip-ruby/scip-clang | **Unconfirmed.** scip-ruby v0.5.1 has 12 assets (we pin 2); scip-clang v0.4.3 builds macOS binaries. Read the real asset lists before pinning. |
| R1 | Generalize `pipeline/gotypes.go` now | **Deferred.** Generalize only in the change that adds a second built-in language. |
| R2 | "100% SCIP accuracy" | **Removed.** The claim is "the same SCIP compiler proof as today". |
| R3 | Pack and full edition in PR 2 | **Kept, with an order:** PR 1 first. Without the svelte2tsx manifest, packs and the full edition leave Svelte out. |
| R4 | Build every platform's pack in the release | **Needs `bundle --platform`.** `indexers bundle` builds only for the host (`nodePinsForHost`, `runtime.GOOS` in pins). Add a target-platform option, or run one release job per OS. |
| R5 | Sibling `share/graphlume/toolchains` lookup | **Read-only, checked once.** See §3 PR 2. |
| R6 | `install.sh --full` | **Not enough alone.** Homebrew, Scoop and winget need full packages too; writing them is code, publishing them is the owner's step. |

---

## 1. Verified current state (2026-12-06)

- `Defaults().IndexerNPMInstall` is `NPMInstallNPM` (`config.go:864`).
- `NPMPackage` has no install path. Native extraction is flat (`npmnative.go:86`); `npmCIFiles` keys `node_modules/<name>` the same way (`npmnative.go:178`).
- The manifest tool refuses dependency trees that aren't flat (`scripts/indexers/npm-manifest/main.go:108`), so svelte2tsx has no manifest.
- `installNPMPin`: native when configured, npm-ci when configured, native when npm is absent (new in 87f427d), otherwise npm.
- `EnsureManagedNode` never calls `p.consent`. `installManagedNode` keeps only `bin/node`. There is no musl check before downloading Node.
- `ToolchainsDir()` (`toolchains.go:21`) is one writable directory: `GRAPHLUME_TOOLCHAIN_DIR`, or `<user cache>/graphlume/toolchains`.
- `indexers bundle` / `WriteBundle` build for the host platform only. `indexers install --from` installs a bundle with every file checked against the pins.
- `standaloneInstall` expects a raw binary (`os.Rename`, `provision.go:1253`). `internal/archive` has `ExtractTarGz` and `ExtractZip`.
- scip-clang and rust-analyzer are `ChannelUser`; scip-ruby is pinned for `darwin/arm64` and `linux/amd64` only.
- Release CI cross-compiles every target on one `ubuntu-latest` runner. `Dockerfile` ends `FROM scratch`. `install.sh` and `IMAGE_NOTICE` exist.
- `RunLSPBridge` caps queries at 1000.

---

## 2. Constraints that can't be broken

1. **No exact edge without a whole-program compiler export** through `scip.Relation.Edge`/`scipimport`. Language-server answers stay at high or below.
2. **No download without consent:** a `p.consent` yes, an explicit `--yes`, init's single question, or the user choosing to install the full edition. A TTY is never treated as consent.
3. **Pins are compile-time constants** pointing at already-published, immutable artifacts.
4. **No glibc-only binary offered where it can't run** (musl, `FROM scratch`).
5. **Repository code runs only with repo-build consent** (Java, C#, C/C++, Rust build scripts, LSP servers that load the project). This stays one question per repository by design.
6. **No Node SEA or `bun --compile`.** TypeScript and Pyright read their library files from disk.
7. **Tests never touch the network**, except a local test server.

---

## 3. Compiler-proof track (in order)

### PR 1: no npm, ever; Node only with consent (small to medium, v1.1.0)

- **Manifests:**
  - add `InstallDir` to `NPMPackage`, defaulting to `node_modules/<Name>`
  - extract there, and key `npmCIFiles` the same way
  - the manifest tool walks transitive dependencies, rejects any package with an install script, and nests conflicting versions
- **svelte2tsx:** generate its closure at the current versions (svelte2tsx 0.7.63, svelte 5.57.3, typescript 5.9.3) and retire the SHA-256 peer list (G6). Add it to `bundleEntries`/`InstallFromBundle`. Every new license must pass the gate; if one doesn't, Svelte stays npm-only and the item is dropped, not forced.
- **Default:** `IndexerNPMInstall = NPMInstallNative`. `npm` and `npm-ci` stay valid for private registries.
- **Consent:** `EnsureManagedNode` calls `p.consent` before downloading (E4).
- **musl:** on a musl-only Linux, `ManagedNodeAvailable()` is false and setup says why.
- **Tests:** rewrite `TestManagedNodeIsOffUnlessConfigured` (G7); add Prompt with no prompter (refused), Prompt with a yes (proceeds), musl host (not offered).
- **Check:** on a machine with no node and no npm, `graphlume indexers install --yes` installs Node, scip-typescript, scip-python and svelte2tsx, and exact edges follow. With `GRAPHLUME_OFFLINE=1` nothing downloads and the reason is printed.

### PR 2: one pack, and the full edition (medium to large, right after v1.1.0)

**2a. Toolchain pack**
- `graphlume indexers bundle --platform <os>/<arch>` builds a pack for any target. Pins resolve per target instead of per host (Node, scip-ruby, and later scip-clang/rust-analyzer).
- The release job builds `graphlume-toolchains_<ver>_<os>_<arch>.tar.gz` for every supported platform from the Ubuntu runner, plus `SHA256SUMS`. Contents come only from already-published upstream artifacts (constraint 3).
- `init`'s single question downloads **one** pack instead of each item, with one progress bar. It falls back to per-item installs when no pack exists for the platform.
- Offline machines copy the pack and run `graphlume indexers install --from <pack>` (exists today).

**2b. Full edition (`graphlume-full`)**
- Layout: `bin/graphlume` plus `share/graphlume/toolchains/...` (the unpacked pack).
- **Lookup order** in `toolchains.go`:
  1. `GRAPHLUME_TOOLCHAIN_DIR`
  2. the read-only folder next to the binary, `<bin>/../share/graphlume/toolchains`
  3. the user's cache

  New installs always go to the user's cache; the shipped folder is never written to.
- **Checked once:** digests are verified when the package is built and recorded in a marker file, like `.graphlume-installed.json`. At runtime GraphLume reads the marker and checks presence and size, not a full re-hash. `graphlume doctor --verify-toolchains` re-hashes on demand.
- **Channels:** `install.sh --full`, full archives on the release, and full packages for Homebrew, Scoop and winget. Code is written here; publishing to the tap, bucket and winget repos is the owner's step.
- **UX:** with the full edition, `init` asks nothing about indexers. TS, Python, Svelte and Ruby are proven offline from the first run; Go always is.
- Size: about 150 MB per platform. The lean `graphlume` stays the default.

### PR 3: C/C++, Rust and Ruby as verified downloads (medium)

- `standaloneInstall` supports `gz`, `tar.gz` and `zip` (`ReleaseArchive`, `ReleaseEntry`). It verifies the archive's SHA-256 first, then extracts with `internal/archive`.
- **First** read the real asset lists for scip-clang v0.4.3, the chosen rust-analyzer release and scip-ruby v0.5.1 (U3). Pin only assets that exist; elsewhere keep `ChannelUser` with the current hint.
- rust-analyzer prefers the `rustup` one when present (matching proc-macro ABI); `cargo` stays required. Running builds still needs repo-build consent.
- The pinned assets join the pack and the full edition.

### PR 4: `Dockerfile.full` (separate, not a release blocker)

- `debian:bookworm-slim` with the full edition's toolchains pre-installed, plus `IMAGE_FULL_NOTICE`. `Dockerfile` (`FROM scratch`) is unchanged.
- Check: `scripts/verify-zero-egress.sh` with `--network=none` on a mixed Go + TS + Python repository.

---

## 4. Clearer output and correctness track (alongside, mostly small)

| # | Item | Effort | Release |
|---|---|---|---|
| U-8 | Remove the duplicate missing-indexer advice at the end of `init` ("Recommended Action" repeats setup) | small | v1.1.0 |
| U-9 | Show Android Gradle projects as information, not ⚠ | small | v1.1.0 |
| U-10 | One "what happens next" line after `init`: indexers run in the background, `graphlume status` shows progress | small | v1.1.0 |
| U-11 | Exclude data dumps by default (large SQL/CSV exports read and refused; many syntax-error files are data) | small–medium | next |
| U-12 | `graphlume doctor --offline`: can this machine index with full proof and no network? yes/no plus what's missing | small | v1.1.0 |
| U-7 | "Raise accuracy" button in the portal, plus live enrichment progress there | medium | next |
| C-13 | Pipeline view "Proven only": apply the confidence floor to every hop after the route, and say routes are never proven | small–medium | v1.1.0 |
| C-14 | Explain the Go files left unproven (96 in the pulse run): which packages, and why | medium (investigate first) | next |
| C-15 | Fail any test that downloads, except to a local test server (one silently downloaded real indexers on 2026-12-06) | small | v1.1.0 |
| C-16 | Playwright tests for the cleanup UI | small–medium | next |
| C-17 | Look into "endpoints matched multiple services" (2,809 in pulse) | medium (investigate first) | next |
| P-20 | Re-prove only the projects whose files changed, building on the compiler-index cache | large | last |

---

## 5. Engine gaps track (from the codebase gaps audit, reviewed)

Source: `docs/plans/2026-12-06-codebase-gaps-audit.md` on `dev` (commit 006c91e). Each claim below was checked against the code on `dev`. `dev` and `release-gate/e2e-audit` have diverged, but the audited files are nearly identical on both.

### 5.1 Corrections to the audit

| Audit claim | Review |
|---|---|
| pulse "staying at 6.9% proof" because enrichment contends for the writer lock | **Wrong cause.** In the pulse run, Python (9,504 files) and TypeScript (7,681) had no compiler indexer because Node was missing, and Android Java can't be indexed. The fix is the compiler-proof track (PR 1, PR 2), not lock work. |
| Side-database migrations via `BeginTx` (`deps_schema.go:136`, `hooks_schema.go:115`, `workspace_schema.go:233`) are P1 | **P3.** They run once, right after `InitDepsDB` and similar open small side databases, with nothing else writing. Route them through `BeginWrite` for consistency only. |
| UTF-16 columns (`scip/ingest.go:765`) are P1 | **P2.** A deliberate trade-off to keep ingestion streaming, per `toModelRange`'s comment. It only affects TS/Java lines with non-ASCII text before the column. Fix without re-reading files: convert from the stored file text, only for documents whose `PositionEncoding` is UTF-16 and whose line has non-ASCII bytes. |
| No snapshot isolation during sliced drains is P1 | **P2, a design item.** Already recorded (scaling C7). Readers see a mix of batches for files mid-drain, not corrupt rows. |
| `tree = nil` without `tree.Release()` leaks (`generic.go:756`, `sfc.go:184`) | **Unverified.** The pure-Go tree is garbage-collected; skipping `Release` at most loses arena reuse. Check what `Release` does before changing anything. |
| `attrib.Confidence` downgrades only under edge correctness | **Not a gap.** `provenOnlyIfDirect` (`scipimport/import.go`, `lsp/bridge.go`) enforces it unconditionally, as the audit itself notes. |
| `models-v1` unpublished | **Owner's release step**, not a code gap. |

**Missing from the audit** (covered elsewhere in this plan): compiler-proof setup friction (§3), the test that downloaded real indexers (C-15), and the "Proven only" Pipeline view (C-13).

### 5.2 Prioritised items

| # | Item | Where | Effort | Release |
|---|---|---|---|---|
| A-1 | `IncrementalStats.add` merges all counters (adds `DefinitionsBackfilled`, `ScopedBinders`, `ScopedClientCalls`, `GoTypesFiles`, `DurableFiles`, `ReResolvedPaths`) | `pipeline/incremental_slices.go` | small | v1.1.0 |
| A-2 | Cost-ordered traversal: search by accumulated edge cost (min-heap) so `MaxNodes` never drops deeper exact/high paths behind shallow guesses; same order in `CSRGraph.Traverse` | `graph/traverse.go`, `cost.go`, `csr.go` | medium | v1.1.0 |
| A-3 | Registry writes through `BeginWrite`: `RevertKeptCompilerEdges`, `RecordSCIPKeys`, `BackfillStableKeys`, then the autocommit writes the audit lists (`BeginRun`, `StampProducer`, `MarkUpdated`, `MarkFileRollupStale`, `EachFilePageWithRefs`) | `registry/keptedges.go`, `scipkeys.go`, `stablekey_store.go`, others | small–medium | v1.1.0 (first three), next (rest) |
| A-4 | Checkpoint and vacuum on the writer connection, not a reader connection with a changed `busy_timeout` | `store/compact.go:161, 193` | small | next |
| A-5 | UTF-16 to UTF-8 columns from stored file text, only where needed (5.1) | `resolve/scip/ingest.go` | medium | next |
| A-6 | Prepared statements in per-row loops (`replaceFileReferencesTx`, `replaceFileAnalysisTx`, `replaceFileCallsTx`, `replaceFileInfraTx`, `SetImportTargets`, `ReplaceDerivedEndpoints`) | `registry/*` | medium | next |
| A-7 | Keep embeddings of unchanged symbols in `inPlaceRows` | `registry/replace_inplace.go` | small | next |
| A-8 | Replace the full-run scans in re-resolve (`NamesInFilesDefining`, `DistinctReceivers`, `DistinctImportRows`) with indexed lookups; keep `splitCrossing` narrow across added/deleted files | `registry/reresolve.go`, `pipeline/reresolve.go` | medium–large | next |
| A-9 | Reuse hub limits in `CSRGraph.Traverse` instead of re-sorting degrees per query; load the CSR in one scan | `graph/csr.go` | small–medium | next |
| A-10 | Snapshot isolation for sliced drains (design decision first) | `pipeline/incremental_slices.go` | large | later |
| A-11 | Side-database migrations through `BeginWrite` | `store/*_schema.go` | small | later |
| A-12 | cgo parser backend as a real fallback (references, imports, filtering) | `parse/backend_cgo.go` | large | later |
| A-13 | Heuristic resolver: type-aware overload tie-break; Go receiver narrowing placed below `pickSameDir` (the earlier attempt lowered high precision 98.6% → 98.3%) | `resolve/infer` | large | research |

Every item needs a test that fails before the change: a sliced run's totals for A-1, a graph where the old order drops a proven path for A-2, a concurrent write for A-3.

---

## 6. Long term (unscheduled)

- **`tstypes`, TypeScript proof inside the binary**, built the way `gotypes` is: a loader that runs no repository code, an exactness guard (no exact for `any`, unresolved imports, unchecked JavaScript or parse-error files), an extractor and a facts adapter.
  - **Gate A:** `microsoft/TypeScript` publishes a supported public Go API with an Apache-2.0 license. No fork, ever. There is no timeline, and the public API may turn out to be IPC rather than an importable package.
  - **Gate B:** parity with `scip-typescript` on `internal/pipeline/oracle_scip_test.go`, with zero false exact edges.
  - **Gate C:** cut over and mark TypeScript "built in"; `scip-typescript` becomes the fallback. Generalize the pipeline runner only then (R1).
- **Python stays on `scip-python`.** Embedding Rust checkers via WebAssembly is too slow and doesn't fit how they work. Pyrefly and ty remain benchmark-only language-server spikes, capped at high.
- **Language-server proof at high** for languages with no SCIP indexer (Ruby, PHP): more graded coverage, never labelled exact.

---

## 7. Rollout

**Decision (2026-12-06): everything except research ships in v1.1.0.** There is no separate "next" release. The batches below set the order of work only; each ends with its own commit and tests, and the full gate runs once at the end.

| Batch | Contents | Check at the end of the batch |
|---|---|---|
| 1. Quick fixes | C-15 (no network in tests, first, so every later batch is protected), A-1, A-3a, U-8, U-9, U-10, C-13 | package tests for the touched packages |
| 2. No npm | PR 1 | `go test ./internal/config/... ./internal/indexer/...`; license gate; no-node/no-npm machine check |
| 3. Graph and storage correctness | A-2, A-3b, A-4, A-11 | `go test ./internal/graph/... ./internal/registry/... ./internal/store/...`; a test per item that fails before the change |
| 4. Verified downloads | PR 3 (asset lists read first) | `go test ./internal/indexer/...`; each pinned asset downloaded once and its digest checked |
| 5. One pack, full edition | PR 2a, PR 2b, U-12 | one pack per platform built and installed with `--from`; full edition run offline on a mixed repo |
| 6. Performance | A-6, A-7, A-8, A-9, P-20 | before/after timings on pulse and a public repo; incremental results byte-identical |
| 7. SCIP columns and consistency | A-5, A-10 (design first) | proof tests on TS/Java fixtures with non-ASCII lines |
| 8. Portal and indexing | U-7, U-11, C-16 | Playwright at 1280/1440/1920 |
| 9. Investigations | C-14, C-17 | a fix with a test, or a written "expected, because" |
| 10. Containers and fallback | PR 4, A-12 | `verify-zero-egress.sh` against `Dockerfile.full`; cgo backend parity tests |
| Release gate | everything | `go test ./...`; `scripts/publish.sh --verify`; rebuild `bin/`; owner tests on real repositories |
| Research (not in v1.1.0) | §6, A-13 | measurement reports, no product code |

Invariant tests that must keep passing throughout:
- `TestRepoCannotInfluenceThePlan`
- `TestProvisionRefusesWithoutRecordedDigest`
- the `answerTrust` tests
- every test asserting that no download happens offline
