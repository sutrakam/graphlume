# Zero-NPM, Single-Pack & Compiler-Proven SCIP Plan

**Date:** 2026-12-06  
**Scope:** `internal/indexer`, `internal/config`, `internal/pipeline`, `internal/lsp`, `scripts/indexers`, `install.sh`, `Dockerfile`, `.github/workflows`  
**Goal:** Keep GraphLume's compiler-proven edge bar (`ConfidenceExact` via `SourceCompiler`) intact while eliminating `npm` everywhere, collapsing many per-language downloads into **one pack** (or **zero runtime downloads** via `graphlume-full`), and avoiding speculative compiler forks.

---

## 1. Current Baseline & Verified Constraints

GraphLume already has the ideal in-process architecture for **Go** via [`internal/resolve/gotypes`](../../internal/resolve/gotypes/doc.go) (`go/parser`, `go/build`, `go/types` → `[]scip.FileFacts` → [`scipimport.Importer.ImportFacts`](../../internal/resolve/scipimport/import.go)).

Commit `87f427d` (`installNPMPin` fallback in [`internal/indexer/npmnative.go`](../../internal/indexer/npmnative.go)) also landed the first fix for Node-without-`npm`: when `npm` is missing on `PATH`, pins present in [`npmManifests`](../../internal/indexer/npmmanifest.go) (`scip-typescript`, `scip-python`) now install from their verified closures without `npm`.

Seven hard constraints govern the rest of the solution:

| # | Constraint / Reality | Design Consequence |
|---|---|---|
| 1 | **`EnsureManagedNode` skips `p.consent()`** | `download.Verified` already enforces `GRAPHLUME_OFFLINE` and `Restrictions.DownloadsForbiddenBy`. Only `p.consent()` is missing in `EnsureManagedNode`. Keep `Defaults().IndexerManagedNode = false` (`init` sets `managed_node: true` after explicit consent) and add `p.consent()` inside `EnsureManagedNode` as hardening. |
| 2 | **`NPMPackage` & `npm-manifest` are flat-only** | `nativeInstallManifest` unpacks every `NPMPackage` to `<stage>/node_modules/<Name>`, and `scripts/indexers/npm-manifest/main.go` errors on non-flat trees. As a result, `svelte2tsx` still lacks a manifest and breaks without `npm`. |
| 3 | **Why Node SEA / Bun `--compile` is avoided** | `scip-typescript` reads `typescript/lib/lib.*.d.ts` + repo `node_modules/typescript` from disk, and `scip-python` (Pyright) reads its `typeshed-fallback` tree from disk. Keeping official `node` + verified closures avoids breaking runtime disk lookups and avoids Bun/JSC license issues against `THIRD_PARTY.md`. |
| 4 | **Compile-time digest pinning** | `pins` in [`internal/indexer/provision.go`](../../internal/indexer/provision.go) are compile-time constants (`TestPinsNameExactVersions`, `ErrNoRecordedDigest`). Every pinned artifact must already exist with a verified SHA-256/SHA-512 before `graphlume` compiles. |
| 5 | **`FROM scratch` (`Dockerfile`) & Alpine (`musl`) vs `glibc`** | Upstream `nodejs.org` Linux binaries, `scip-clang`, and `scip-ruby` dynamically link `glibc` / `libstdc++`. Keep `Dockerfile` (`FROM scratch`) as the core/Go image, add a Linux `musl` guard in `node.go` before downloading Node, and base `Dockerfile.full` on `debian:bookworm-slim` (`glibc`). |
| 6 | **Upstream release assets must be inspected before pinning** | `scip-ruby`'s latest release has 12 assets (more than our 2 pins), and `scip-clang` notes macOS builds alongside Linux. Read live upstream asset lists before writing per-platform pins, keeping `ChannelUser` fallback for unbuilt `GOOS/GOARCH` pairs. |
| 7 | **TypeScript 7 & `Pyrefly`/`ty` are not drop-in SCIP replacements** | `typescript-go` is archived; TypeScript 7 in `microsoft/TypeScript` marks its API *"not ready"* and keeps packages in `internal/` (its eventual public API may be IPC rather than an importable Go package, with no timeline). `Pyrefly` (1.0) and `ty` are LSP-only—neither exports SCIP or batch references—so driving them goes through [`RunLSPBridge`](../../internal/lsp/bridge.go) (1,000-query cap), giving partial proof rather than full SCIP coverage. |

---

## 2. Deliverable Roadmap (Ordered by Impact & Risk)

### PR 1: Finish "No `npm`, Ever" (Small, Low Risk)

**Outcome:** Every JS/TS/Python/Svelte indexer installs deterministically in pure Go with zero `npm` anywhere, and Managed Node enforces consent and fails cleanly on `musl`.

1. **Support nested dependency paths in `NPMPackage` (`internal/indexer/npmmanifest.go`, `internal/indexer/npmnative.go`):**
   - Add optional `InstallDir string` to `NPMPackage` (e.g., `"node_modules/a/node_modules/b"`), defaulting to `"node_modules/" + pk.Name`.
   - Extract to `filepath.Join(stage, filepath.FromSlash(installDir))` in `nativeInstallManifest` and key `npmCIFiles` `packages[...]` by the same path.
2. **Transitive closures + `Svelte2TSX` manifest (`scripts/indexers/npm-manifest/main.go`, `internal/indexer/npmmanifest.go`, `internal/indexer/bundle.go`):**
   - Update `npm-manifest` to walk transitive dependencies recursively, refusing any `preinstall`/`install`/`postinstall`/`prepare` scripts on every package and nesting conflicting secondary versions under `<parentInstallDir>/node_modules/<name>`.
   - Commit the verified closure for `Svelte2TSX` (`svelte2tsx@0.7.63`, `svelte@5.57.3`, `typescript@5.9.3`, plus transitive deps).
   - Include `Svelte2TSX` in `bundleEntries()` / `InstallFromBundle()`, deduplicating shared packages by `name@version`.
3. **Default `NPMInstallNative` (`internal/config/config.go`, `internal/config/config_test.go`):**
   - Change `Defaults().IndexerNPMInstall` from `NPMInstallNPM` to `NPMInstallNative` (keeping `npm` and `npm-ci` valid explicit choices).
4. **Hardening in `EnsureManagedNode` + Linux `musl` guard (`internal/indexer/node.go`, `node_linux.go`, `node_other.go`):**
   - Keep `Defaults().IndexerManagedNode = false`.
   - Add `p.consent(ctx, ProvisionRequest{...})` inside `EnsureManagedNode` before `installManagedNode` when `p.Policy == config.ProvisionPrompt` and `!p.AssumeYes`.
   - Detect `musl`-only Linux hosts (`/lib/ld-musl-*.so*` without `/lib*/ld-linux*`) so `ManagedNodeAvailable()` / `nodePinsForHost()` returns `false` with a clear unsupported reason rather than fetching an unrunnable `glibc` binary.

---

### PR 2: One-Pack Download + `graphlume-full` Edition (Biggest UX Win)

**Outcome:** Eliminates "too many downloads" directly—either **zero runtime downloads** (`graphlume-full`) or **one single pack download** (`graphlume indexers install --pack` / single toolchain archive) instead of N separate per-language fetches, while keeping the exact same SCIP compiler-proven accuracy as today.

1. **Sibling toolchain lookup (`internal/indexer/toolchains.go`, `internal/indexer/provision.go`):**
   - Extend `toolchainBinDirs()` (and `NPMModuleDir` / `libraryAvailable` / `ManagedNodeBin`) to search a read-only sibling directory next to the running `graphlume` binary **after** `GRAPHLUME_TOOLCHAIN_DIR` / `os.UserCacheDir()` (or as fallback):
     - `<exeDir>/../share/graphlume/toolchains/<tool>@<version>/bin`
     - `<exeDir>/toolchains/<tool>@<version>/bin`
   - Keep the exact same `<tool>@<version>` pin requirement so unpinned binaries next to the executable are never picked up by name.
2. **One-pack toolchain archive + `graphlume-full` distribution (`.github/workflows/`, `install.sh`):**
   - Build a single verified per-OS/arch **toolchain pack** (`graphlume-toolchains_<ver>_<os>_<arch>.tar.gz`) containing all pinned, SHA-256-checked indexers + `node@24.22.3` (`bin/node` only) + `THIRD_PARTY_TOOLCHAINS.md`.
   - Ship two zero-friction consumption modes:
     - **`graphlume-full_<ver>_<os>_<arch>.tar.gz` (and `install.sh --full`):** Extracts `bin/graphlume` + `share/graphlume/toolchains/...` in **one install step** → **0 runtime downloads and offline compiler proof from the very first run** (for Go, TS/JS, Python, Svelte, Ruby, and Java launcher; Java/C#/C++ still depend on project SDKs/`compile_commands.json` + `--allow-repo-build` where applicable).
     - **Single-pack fetch for core `graphlume` users:** `InstallFromBundle` (already in `internal/indexer/bundle.go`) or a pinned single-pack download installs everything in **one archive fetch** instead of per-language round-trips.
   - Keep core `graphlume` (~30 MB) and `graphlume-mac.zip` unchanged so users who only want Go or fast mode pay zero size penalty.

---

### PR 3 (Medium Work): Compressed Archives + Audited `scip-clang`, `rust-analyzer`, and `scip-ruby` Pins

**Outcome:** Removes manual `ChannelUser` setup wherever upstream ships verified standalone binaries.

1. **Add archive extraction to `standaloneInstall` (`internal/indexer/provision.go`):**
   - Add optional `ReleaseArchive` (`""`, `"gz"`, `"tar.gz"`, `"zip"`) and `ReleaseEntry` to `Pin`. Verify SHA-256 on the downloaded archive via `fetchVerified` before extracting the single binary.
2. **Inspect live upstream release assets first, then pin:**
   - Read the actual release asset lists and verify checksums for:
     - `sourcegraph/scip-ruby` (latest release has 12 assets—expand `rubyReleaseURL()` / `rubyReleaseSHA256()` beyond the current 2 platforms).
     - `sourcegraph/scip-clang` (verify Linux and macOS assets; move supported platforms from `userPins` to `ChannelStandaloneRelease`, keeping `ChannelUser` fallback where unbuilt).
     - `rust-lang/rust-analyzer` (keep `PATH`/`rustup` preferred for exact `rustc` proc-macro ABI alignment; fall back to pinned `.gz` standalone release binaries when absent).
   - Preserve `--allow-repo-build` consent gates for `compile_commands.json` compilers (`scip-clang`) and proc-macros/build scripts (`rust-analyzer`).

---

### Separate Workstream (Non-Blocking): `Dockerfile.full`

- Keep `Dockerfile` (`FROM scratch`) unchanged as the minimal core/Go image.
- Add `Dockerfile.full` based on `debian:bookworm-slim` (`glibc` + `libstdc++6` + `ca-certificates` + `git`), pre-populating `GRAPHLUME_TOOLCHAIN_DIR=/opt/graphlume/toolchains` from the verified toolchain pack and shipping `IMAGE_FULL_NOTICE`.
- Verify with `./scripts/verify-zero-egress.sh` running `graphlume index` with `--network=none`.

---

### Research Spike & Long-Term Contingency (Not Scheduled)

#### A. LSP Benchmark Spike (`Pyrefly` & TypeScript 7 over `RunLSPBridge`)
- **Purpose:** Measure whether native LSPs can serve as a useful zero-Node *partial-proof* option when SCIP isn't installed—**not** as a replacement for SCIP.
- **Scope:** Benchmark `Pyrefly` (1.0) and TypeScript 7 (`tsgo` LSP) via [`RunLSPBridge`](../../internal/lsp/bridge.go) (currently capped at `MaxQueries = 1000`) against GraphLume's existing proof tests, comparing recall, precision, and latency against `scip-python` and `scip-typescript`.

#### B. Option 3 Contingency: In-Binary `internal/resolve/tstypes` (Maybe 1+ Year Out)
- **Precondition (no timeline):** `microsoft/TypeScript` (TypeScript 7) must first expose a stable public Go API compatible with `THIRD_PARTY.md` (`graphlume licenses --gate`). **Do not fork the compiler**, and note that if upstream exposes IPC instead of an importable Go package, this stays an out-of-process binary rather than in-binary.
- **If a public Go API eventually ships:**
  - Generalize `internal/pipeline/gotypes.go` into a shared `FileFacts` runner **in the same PR that adds `tstypes`** (not before).
  - Mirror `internal/resolve/gotypes`'s 4-file design in `internal/resolve/tstypes/`:
    - `loader.go` (reads `tsconfig.json` / `.ts` / `.d.ts` / `node_modules` from disk without executing repo code)
    - `guard.go` (withholds `ConfidenceExact` on `any`, unresolved imports, unchecked JS, and files with parse errors)
    - `extract.go` (definitions, uses, calls, `EdgeImplements`)
    - `filefacts.go` (converts to `[]scip.FileFacts` for `scipimport.Importer.ImportFacts`, preserving `scip.Relation.Edge` as the single exact-edge constructor)
  - Prove parity against `scip-typescript` on all existing proof tests (with zero false exact edges) before switching `stepStatus` to `"built in"`.
- **Python stays on `scip-python`:** No pure-Go Python typechecker exists, and running Rust LSPs via WASI doesn't match their threading/LSP architecture or SCIP's full-repo coverage.
