# Advocate review, round 1: open-source, SCIP-UX and performance blueprint

**Role.** I am the advocate: I make the strongest honest case for each new proposal and fix it where it is wrong.

**Sources checked.**
- The blueprint under review: `/Users/satyendra/Downloads/graphlume_open_source_strategy_scip_ux_performance_blueprint.md`.
- The code, read-only (paths below are relative to the repo root).
- The converged RFC ruling: `docs/rfc-review/README.md`.

**How claims are marked.**
- "Verified" means I read the code or ran a command this session.
- Competitor figures come from `gh api repos/<owner>/<repo>` today (2026-12-02), plus web search.
- Anything else is marked **unverified**.

## 0. The headline: most of §1 and §4 already ship

The blueprint is written as if GraphLume were closed and had no distribution or CI-proof story. The repository says otherwise.

| Blueprint proposal | Already in the repo | Evidence |
|---|---|---|
| Apache-2.0 | Yes | `LICENSE` (Apache 2.0 text), `NOTICE`, README badge (`README.md:22`), FAQ "open source under the Apache License 2.0" (`README.md:550`) |
| SLSA build attestations | Yes | `.github/workflows/release.yml:230-313`: `actions/attest-build-provenance@v4` for archives, SBOMs and MCPB bundles, cosign `sign-blob` of `SHA256SUMS`, CycloneDX SBOMs. Documented in `.github/SECURITY.md:42` and `docs/operations/verifying-a-release.md:121` |
| Homebrew, Scoop, npm, PyPI, OCI, AUR, Nix, Linux packages, VS Code | Yes | `release.yml` jobs `homebrew`, `scoop`, `npm`, `pypi`, `vscode`, `linux-packages`, `aur-nix`, `image`; plus `packaging/{homebrew,scoop,npm,pypi,aur,nix,nfpm,docker-mcp,mcpb,aqua,winget}` |
| `curl` installer | Yes | `install.sh` / `install.ps1` check against `SHA256SUMS` (`install.sh:104-114`) |
| Official MCP Registry `server.json` | Yes, published by CI | `server.json` (schema 2025-12-11, `io.github.sutrakam/graphlume`); `release.yml:744-805` job `mcp-registry` uses `mcp-publisher login github-oidc` |
| CI-once, pull-everywhere | Yes, three ways | `graphlume scip pull` (`internal/cli/scip_pull.go:45-65`); `graphlume index pull` (`internal/cli/index_artifact.go:309-333`); `graphlume snapshot pack/pull` (`internal/cli/snapshot.go:26-161`); the Action's `upload-scip` (`action.yml`) |
| Composite `explore` and the compact single-tool profile | Yes | `internal/mcp/explore.go:29-34`; profile `compact` at about 980 tokens (`README.md:336-343`, `BENCHMARKS.md` "At a glance") |
| Safe Rust defaults | Yes | `internal/indexer/run.go:362-378`: build scripts and proc-macros off through `--config-path`, `CARGO_NET_OFFLINE=true`, `RUSTUP_AUTO_INSTALL=0` |
| Pinned, digest-verified indexer provisioning | Yes | `internal/indexer/provision.go:20-80`: channels `go-install`, `npm` (tarball SHA-256 pinned), `docker` (by digest), `standalone-release` (SHA-256), `user`; installs into `~/.graphlume/bin` |
| Indexer diagnostics | Partly | `graphlume indexers list` / `pins` / `install` (`internal/cli/indexers.go:25-60,272,370`); commit `11c3228` "status: list each compiler indexer under the enrichment line" |
| Public competitor benchmark | Partly | `BENCHMARKS.md` "Against other code-graph tools": a pinned, network-off Docker run against "Other tool A/B", including results where GraphLume loses (cold index 3-6× slower) |

So the job is not to adopt these. It is to say what is **missing** from each, and to stop launch copy from claiming them as new work.

---

## 1. Repeated from the RFC

Not re-argued. Each row gives the ruling from `docs/rfc-review/README.md`, and whether the blueprint adds anything new.

| Blueprint item | Converged ruling | New argument here? |
|---|---|---|
| Per-user daemon, `atomic.Pointer[RepoSnapshot]`, CoW CSR delta, ≤ 1 ms reads (§3A row 1, Phase 2.1) | DEFER to last phase; RCU snapshot REJECT as stated; mmap CSR only if targets fail | No |
| `dirtyPathSet` stat hooks under 1 ms | REJECT (20 ms process start; stat is a downgrade from the `hookindex.go:161` hash check) | No. The `additionalContext` default is new; see §3.3 |
| Lock-free async audit ring | REJECT; one audit file per process | No |
| 3-DB split, `enrichment.db`, `fts.db` (§2.2, §3A, Phase 1.3) | REJECT (proof, FTS); generation files DEFER | **One new argument**: enrichment.db is said to enable streaming partial proof and CI-pulled proof. Both work without it (§2.4 and §2.2 below), so the ruling stands. |
| `enrichment.db` keyed by `(source_path, content_hash, symbol_key)` for `pull` | REJECT (no stable symbol key; negative proof lost) | No. `scip pull` already matches per source-file content hash in the sidecar (`pipeline/compilerpull.go:6-19,44-60`), which is the sound form of this idea. |
| `heuristic_edges` 8 → 2 B-trees, `refs_blob` zstd, `page_size=8192` (§3C) | REJECT; edge-index merge only after the `INDEXED BY` rewrite and an EXPLAIN audit | No |
| `OFDLocking()` + `Fdatasync()` (§3C, Phase 1.3) | REJECT (do not exist in modernc v1.56.0) | No. The blueprint repeats a factual error the review already settled; it should be struck. |
| `interface_hash`, `file_imports`, DF > 500 breaker (Phase 1.3) | REPLACE with stable ids, a complete `SymbolSignature`, a per-scope definition-count crossing rule and per-family locality | No |
| WAL ≤ 32 MB via RAM reads and TRUNCATE every 16 MiB | Reworded: `journal_size_limit=64 MiB`; serve has no long readers | No |
| ≤ 250 KB WAL per 1k edges | REWORD (arithmetically impossible) | No |
| ≤ 80 MB idle / ≤ 512 MB indexing / ≤ 500 MB disk targets | REPLACE with baseline → target | No |
| Single-transaction `ReplaceFile`; Resolve before `CommitRun` (§3B.3) | ADOPT (A1, A2) | No |
| Writer/reader pools, `busy_timeout` 250 ms | ADOPT-MODIFIED (H1, H4) | No |
| Governor: 2 drains, 1 enricher | ADOPT-MODIFIED: slot lock files, no daemon needed | No |
| Byte-weighted 64 MiB parse semaphore | ADOPT existing `pipeline/budget.go`; never `x/sync/semaphore` with n > size | No |
| Bounded invalidation, ≤ 15 s pulse drain | UNPROVEN target | No |
| LSP exact laundering, CI policy/SARIF, `tests` floor, `IsTestSymbol` (§3B.1) | ADOPT (C1-C3; C2 widened to SCIP reattribution) | No |
| Typed `ResolutionReason`, `prior_detail` (§3B.2 first and third bullets) | ADOPT (C5) | `prior_detail` gains a **new use** (calibration); see §3.1 |
| BFS confidence relaxation; `rename` via `CommitChecked` (§3B.3) | ADOPT-MODIFIED (four floor passes; `CommitChecked`) | No |
| `.scip` cache relocated and SHA-256 checked (§2.2) | ADOPT-MODIFIED: relocation (or an HMAC) is the fix; a SHA in an attacker-committed `.key` proves nothing | No |
| Per-language build consent, `AllowedBuildLangs` (§2.3) | ADOPT (B5) | The "[c] CI-only" option is new; see §2.8 |
| Package-scoped go/types (§2.3 Go bullet) | ADOPT-MODIFIED: dirty packages + reverse importers + interface-intersecting packages | **The export-data cache mechanism is new**; see §2.5 |
| `observe.Init` OTLP (Phase 3.2) | ADOPT (E3): off by default, content-free attributes | No |
| Phase 1-3 sequencing | REPLACE with the README §5 order | It folds the rejected storage work into "Phase 1". REJECT the sequencing (§4.7). |

---

## 2. §1 Open-source strategy

### 1.1 Apache-2.0
- **Verdict:** ADOPT (already done; nothing to build)
- **Evidence:** `LICENSE`, `NOTICE`, `README.md:22,550`.
- **Best version:** Keep it. The blueprint's case is sound: Apache-2.0 carries an explicit patent grant (section 3) that MIT lacks, and enterprise legal teams prefer it. Two small gaps:
  - `NOTICE` says "Copyright 2026 The GraphLume Authors", but there is no `AUTHORS` file defining that group. Add one, or name the copyright holder.
  - `THIRD_PARTY.md` exists. Make sure the release archives ship it with `LICENSE` and `NOTICE` (unverified that the archives include it).
- **Risk:** None.

### 1.2 DCO (`Signed-off-by`), no CLA
- **Verdict:** ADOPT
- **Evidence:** `.github/CONTRIBUTING.md` has no DCO or CLA text (grep for `DCO|Signed-off|CLA` found nothing relevant). Contribution provenance is therefore currently undefined.
- **Best version:**
  - Add a "Developer Certificate of Origin" section to `CONTRIBUTING.md` (DCO 1.1 text from developercertificate.org).
  - Enforce it with a small workflow job that checks every commit in a PR has a `Signed-off-by:` matching the author. It needs no third-party app and no write token.
  - Document `git commit -s`.
  - No CLA: it keeps relicensing options closed, which is the point of the "permissive and stays permissive" story.
- **Risk:** A small amount of friction for drive-by contributors. Mitigate with a bot comment that explains `git commit --amend -s`.

### 1.3 SLSA build attestations
- **Verdict:** ADOPT-WITH-CHANGES (already done; close the verification gap)
- **Evidence:** `release.yml:230-313` generates the provenance. `install.sh:104-114` verifies only `SHA256SUMS`, which is fetched from the same release. That catches corruption, not a compromised release.
- **Best version:**
  - In `install.sh`/`install.ps1`, when `cosign` or `gh` is on PATH, verify `SHA256SUMS.sigstore.json` (cosign `verify-blob` with the GitHub OIDC identity of `release.yml`) or run `gh attestation verify`. Print "provenance verified", or "provenance not checked (install cosign or gh)".
  - Never fail closed when the tools are absent; zero-install must still work.
  - State the level honestly. Provenance from `actions/attest-build-provenance` on GitHub-hosted runners meets SLSA Build L2. Claiming L3 needs an isolated reusable-workflow builder (unverified for this repo). Marketing should say "signed SLSA provenance", not "SLSA L3".
- **Risk:** Low.

### 1.4 Competitor matrix (facts)
- **Verdict:** ADOPT-WITH-CHANGES. Correct the numbers, date them, and soften the weakness column.
- **Evidence:** licenses and stars from `gh api repos/...` today:

| Blueprint says | Verified today (2026-12-02) | Note |
|---|---|---|
| CodeGraph ~75k, MIT | `colbymchenry/codegraph` **79,424**, MIT | "CodeGraph" is an ambiguous name. I assumed this repo; the blueprint does not say which one. |
| codebase-memory-mcp ~47k, MIT | `DeusData/codebase-memory-mcp` **49,505**, MIT | Web aggregators disagree (5.4k / 28k / 44k); the GitHub API is authoritative. |
| Graphify ~138k, Apache-2.0 | `Graphify-Labs/graphify` **156,180**, Apache-2.0 | One article says dual MIT/Apache; the API says Apache-2.0. |
| Serena ~30k, "moved to GPL-3.0" | `oraios/serena` **31,904**. The license file says the Serena application is **GPL-3.0-or-later** and SolidLSP is MIT | "Moved to" is unverified: older Go module listings show MIT, so the change in history is plausible but I did not date it. |
| GitNexus, PolyForm Noncommercial | `abhigyanpatwari/GitNexus` **49,026**, PolyForm Noncommercial 1.0.0 (license file verified) | The blueprint gives no star count. |
| Repowise, AGPL-3.0 | `repowise-dev/repowise` **8,437**, AGPL-3.0 | |

- **Corrections to the reasoning:**
  1. **GPL-3.0 and AGPL do not restrict *use*.** A developer running Serena locally owes nothing. The friction is only for redistributing or embedding it, or (AGPL) offering a modified version as a network service. The honest pitch is "embed and redistribute without obligations", not "GPL blocks enterprise adoption". Overstating this invites a public correction from those projects.
  2. **The weakness column is unverified competitor claims.** Examples: "no compiler proof", "60 s LSP cold starts", "burns user LLM tokens", "stale incremental edges". Either measure them in the existing pinned benchmark harness or drop them from public material.
  3. Stars are a vanity metric that changes weekly. If the matrix appears anywhere public, write "as of <date>, GitHub API".
  4. `BENCHMARKS.md` deliberately anonymises competitors ("Other tool A/B"). Keep that convention for any performance claim, or name tools only with pinned versions, reproducible scripts and the losing rows included, as today.
- **Risk:** Reputational, if wrong or stale numbers are published.

### 1.5 "Their best idea to adopt" column
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence and best version, per idea:**
  - **Composite `explore`:** exists (`mcp/explore.go`).
  - **Signed release attestations:** exist.
  - **Visual explorer (CBM Lens):** exists in part. There is a local web UI: `internal/portal` (with `uihub`) and the hidden in-development `studio` command (`cli/studio.go:32-45`).
  - **Shareable `graph.html`:** see §4.2.
  - **Serena-style symbol edits** (`replace_body`, `insert_after`, `safe_delete`): this is the one genuinely new and valuable idea.
    - GraphLume has `rename`, `patch` and `CommitChecked` (`edit/editor.go:396`, per the skeptic's round 1).
    - Add symbol-addressed edit actions that resolve a symbol to its exact byte range from the index, re-verify the file hash, apply the change, and re-parse to confirm the symbol still parses (the `CommitChecked` path).
    - `safe_delete` must refuse unless `references` returns zero callers at `≥ medium`, and must say that a `low` or unresolved reference may still exist (invariant I8).
  - **Public reproducible benchmarks:** see §4.4.
  - **Multi-repo onboarding:** `multirepo`, workspace and `system` federation already exist.
- **Risk:** Edit tools are a safety surface. Ship them behind the `standard` profile, not `compact`, and dry-run by default.

---

## 3. §2 SCIP setup and execution UX

### 2.1 The four-tier enrichment ladder (built-in → CI pull → managed toolchains → container)
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - **Tier 0:** go/types is built in (`internal/resolve/gotypes`). This repo shows 97.3% Go proof (`BENCHMARKS.md`).
  - **Tier 1:** exists (§2.2).
  - **Tier 2:** exists (`provision.go` channels, consent from user config only, `indexers.go:28-35`).
  - **Tier 3:** exists for Java via Docker by digest (`indexer/run.go:440-470`).
- **Changes:**
  1. Tier 0's "< 1 s package-scoped" is a target that depends on §2.5. Today go/types checks the whole module set; 12.8 s was measured in `incremental.go:503-506`.
  2. Tier 3's "`:ro` source mount, `--network=none`" **contradicts the code's deliberate choice**. The repository is mounted read-write "because Maven and Gradle write target/ and .gradle/ and fail without it" (`run.go:443-446`), and dependency resolution needs the network. The best version:
     - an overlay: a read-only source mount plus a tmpfs or volume for build outputs;
     - `--network=none` only when a pre-fetched dependency cache is mounted;
     - say plainly that a JVM build needs either network or a warmed cache.
  3. "Apple Container" support is unverified and new. Defer it until Docker/Podman parity is tested.
  4. Present the ladder in `indexers list` as "how this language gets proof here, and the next rung up".
- **Risk:** Users read "zero effort" as "no consent". Keep consent in user config, never in the repository (`indexers.go:31-35` already states that rule).

### 2.2 CI-once, pull-everywhere
- **Verdict:** ADOPT-WITH-CHANGES. It exists; extend transports and verification.
- **Evidence:**
  - `scip pull`: downloads `graphlume-scip-<sha>` through the user's `gh` login. It imports a document only when the working-tree file has the content hash the CI sidecar recorded, and lets `resolve` reuse CI's index when every file matches (`scip_pull.go:45-65`, `compilerpull.go:6-19`).
  - `index pull`: six verification steps, including schema, `integrity_check` and graph invariants (`index_artifact.go:309-333`).
  - `snapshot pack` / `pull --from FILE` (`snapshot.go:59-161`).
  - `--from` already gives an offline path.
- **What is genuinely missing:**
  1. **Non-GitHub transports.** The blueprint's `snapshot push --to s3://…` / OCI. Best version:
     - keep GraphLume network-free in the core and let users move the file with their own tools: `snapshot pack` → `aws s3 cp` / `oras push`;
     - add `pull --from <dir|file>` everywhere (it exists for `scip` and `snapshot`);
     - document GitLab CI with `artifacts:` plus `--from`;
     - an `oras`-compatible layout is optional later.

     This keeps the "nothing leaves the machine unless you move it" property.
  2. **Provenance of pulled artifacts.** Today trust rests on "GitHub artifact of this repo, for this commit, via the user's gh login". The CI job already attests releases. Do the same for the index and SCIP artifacts (`attest-build-provenance` in the Action), and on pull run `gh attestation verify --repo` when available.

     That closes the gap the RFC review raised ("CI-pulled indexes need their own provenance check", README §2.4 B4): a workflow from a fork or a modified branch at the same SHA cannot be distinguished today (unverified how `findArtifact` filters by workflow or branch; `index_artifact.go:562`).
  3. **The pull lands inside the repo tree.** `PulledIndexDir = .graphlume/scip/pulled` (`compilerpull.go:24`). Move it with the B4 cache relocation.
  4. "80-95%+ exact in seconds" is unverified. It depends on the share of unchanged files and the language mix. Report the real figure from `PulledImport.Matched/Documents`.
- **Risk:** Artifact retention. GitHub artifacts expire; `--lookback` already handles that (`index_artifact.go` long help).

### 2.3 Hermetic managed toolchains in the user cache
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - Installs go to `~/.graphlume/bin` (`provision.go`, `ChannelStandaloneRelease` comment).
  - The npm channel pins only the package's own tarball and its pinned peers: "Their dependencies are not [checked] … with no lockfile and no digest of ours" (`provision.go:36-44`, verified).
- **Best version:**
  1. Move to `os.UserCacheDir()/graphlume/toolchains/<indexer>@<version>/` (`XDG_CACHE_HOME` on Linux, `~/Library/Caches` on macOS, `%LocalAppData%` on Windows). Migrate the old directory once.
  2. **Close the npm transitive gap.** Ship a pinned `package-lock.json` per npm-channel indexer, embedded in the binary. Install with `npm ci --ignore-scripts` into the toolchain directory; `npm ci` verifies every `integrity` hash in the lockfile. That makes "SHA-256 verified" true for the whole tree, not just the top tarball.
  3. "Hermetic" also means a pinned Node. Either require the user's Node (state the version range) or provision a pinned Node release by SHA-256 through the standalone channel. Today the blueprint's own `doctor` example says "missing node".
- **Risk:** Disk use (Node, JDK). Show sizes in the consent prompt, and add `indexers prune`.

### 2.4 Streaming partial proof
- **Verdict:** ADOPT-WITH-CHANGES (without `enrichment.db`)
- **Evidence:** background enrichment imports **nothing until every indexer has exited**, on purpose, so the write lock is not held while indexers run (`pipeline/compilerindex.go:433-438`, verified). Proof therefore jumps once, at the end.
- **Best version:**
  - Keep running indexers with no lock. As each project's indexer finishes, take the lock briefly (ticketed hand-off, P1) and import that project's documents in chunks of ≤ 2,000 edges.
  - The per-document content-hash check (`BeforeImport` contract, `compilerindex.go:73-80`) already makes a late import safe.
  - `enrich status` then shows coverage climbing per project.
  - This is a scheduling change inside `RunCompilerIndexers`. It needs no new database and no daemon ProofOverlay.
- **Risk:** More lock acquisitions. Bounded by project count, and each is short.

### 2.5 Package-scoped go/types via cached export data
- **Verdict:** ADOPT-WITH-CHANGES; implement after measurement (README step 7)
- **Evidence:** go/types checks from source, stripping dependency bodies (`resolve/gotypes/strip.go`). There is no export-data cache, and `golang.org/x/tools` is not in `go.mod` (grep).
- **Best version:**
  - After each check, write each package's export data with `golang.org/x/tools/go/gcexportdata` (pure Go; an `x/` dependency, which the review's "stdlib and x/ only" rule allows) into `os.UserCacheDir()/graphlume/gotypes/<key>`.
  - Key: Go version + package path + hash of its files + keys of its imports.
  - An incremental check type-checks only the dirty packages, their reverse importers, and the packages declaring interfaces that intersect the changed method set (the converged interface rule). Every other package is imported from cached export data.
  - Do **not** use `go list -export`: it runs the Go toolchain and cgo, needs network for modules, and breaks "pure Go, no toolchain needed".
  - "~15 s to < 1 s" is unverified. Measure on this repo, where the 12.8 s figure came from.
- **Risk:** The export-data format is tied to `x/tools` and Go versions, so put the Go version in the key. A stale cache degrades to a full check, never to wrong proof.

### 2.6 Staging `tsconfig.json` / `pyrightconfig.json` outside the working tree
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - Today GraphLume **does write into the user's tree**: `stagePythonConfigs` creates `<project>/pyrightconfig.json` with `O_EXCL` (never replacing the user's own) (`pipeline/compilerindex.go:646-686`, verified).
  - The same happens for `.vue.ts` mirrors and the tsconfig.json that scip-typescript infers.
  - A ledger removes leftovers after a crash, but only files whose content is unchanged (`pipeline/staging.go:12-27`).
  - The comment records the failure mode: "1,462 stray files in `git status`".
- **Best version:** do it per indexer, not with a blanket promise.
  - **scip-python:** pass the config by path if its CLI accepts a project/config path (pyright's own CLI has `--project`; whether `scip-python index` forwards it is **unverified**). If it does, write the config into the GraphLume temp dir.
  - **TypeScript:** pass an explicit `--tsconfig`/project path generated in temp, with `extends` pointing at the repo's own config when one exists (paths resolve relative to the extending file, so use absolute `include` globs; unverified per scip-typescript version).
  - **Vue mirrors:** these must sit beside the sources for module resolution to work. Keep the ledger. Additionally, add the staged paths to `.git/info/exclude` for the run's duration and remove them afterwards. Do not do this if `.git/info/exclude` is user-managed with conflicting lines; ask instead. That gives "no stray files in `git status`" even when the run is killed.
  - Where neither works, keep today's ledger and say so in `indexers list`.
- **Risk:** Writing to `.git/info/exclude` is itself a write to the user's repository metadata, so make it opt-in. The honest claim is "never leaves untracked files behind", not "never writes".

### 2.7 rust-analyzer discovery
- **Verdict:** ADOPT (small)
- **Evidence:**
  - Safe defaults already exist (`run.go:362-378`).
  - The install guide uses `rustup component add rust-analyzer` and handles Homebrew's keg-only rustup PATH (`indexer/guide.go:100,652-671`).
  - Discovery through `rustup which rust-analyzer` does not appear in the indexer (grep for `rustup which`: no hits).
- **Best version:**
  - When `rust-analyzer` is not on PATH but `rustup` is, run `rustup which --toolchain <repo toolchain or default> rust-analyzer` and use that path.
  - Keep `RUSTUP_AUTO_INSTALL=0`, so a `rust-toolchain.toml` cannot trigger a download.
  - Note: "zero-consent" already holds for the safe mode, because no repository code runs.
- **Risk:** None material.

### 2.8 Per-language consent with a "[c] CI-only" option
- **Verdict:** ADOPT
- **Evidence:** the consent bug is already ruled (B5: `enrich.go:247` lets Java consent unblock other languages). The "CI-only" choice is new.
- **Best version:** when a language needs a repository build, the prompt offers:
  - `[y] once`
  - `[a] always for <lang> in this repo` (written to user config)
  - `[c] CI only`, which prints the Action snippet with `upload-scip: true` and marks the language "proved in CI" so the prompt does not recur
  - `[N]`
- **Risk:** None.

### 2.9 `graphlume doctor --indexers` table
- **Verdict:** ADOPT-WITH-CHANGES. Extend `indexers list` rather than add a flag to `doctor`.
- **Evidence:**
  - `indexers list` already reports detected languages, which toolchains are present and what is missing, as pure inspection (`indexers.go:43-60`).
  - `status` already lists each indexer (commit `11c3228`).
  - Per-language proof figures exist: `CompilerCoverage` (`registry/compilerproof.go:228-286`, per the architecture doc).
- **Best version:**
  - Add `Files`, `Proof %` (from `CompilerCoverage` for the committed run) and a one-line `Fix` column with an exact command to `indexers list`. `--json` gives the same data.
  - `doctor` links to it.
  - Exit code: `--strict` returns 1 when any language with more than N files has 0% proof and a fix exists.
  - Proof % must say which language's figure comes from edge detail (Go) and which from coverage rows (per the architecture doc, "Go is measured by edge detail").
- **Risk:** None.

### 2.10 Air-gap and proxy support (`--npm-registry`, `--oci-mirror`, `--ca-bundle`, `bundle-indexers`)
- **Verdict:** ADOPT-WITH-CHANGES. Inherit before inventing flags; build the offline pack.
- **Evidence:**
  - A policy switch exists: `allow_network_downloads: false` blocks every install channel (`provision.go:615`, `config/restrictions.go:24-31`, `indexer/offline_test.go`).
  - No mirror or CA flags exist (grep).
  - The channels shell out to npm, `go install` and docker, which already honour `.npmrc` (`registry=`, `cafile=`), `GOPROXY`/`GOFLAGS`, `SSL_CERT_FILE` and docker daemon registry mirrors.
- **Best version:**
  1. Verify and document that the provisioning subprocesses inherit those variables. `goEnv` deliberately rejects variables that disable checksum verification (`provision.go:24-29`); `GOPROXY` must stay allowed and `GONOSUMDB` must stay refused.
  2. The standalone-release channel is GraphLume's own HTTP fetch. It must honour `HTTPS_PROXY` (Go's `http.ProxyFromEnvironment`) and `SSL_CERT_FILE` (Go reads it on Linux; on macOS and Windows the system store is used; unverified for the custom client).
  3. Add `graphlume indexers bundle --out pack.tar.gz` (not `.zst`, which would need a new dependency) and `indexers install --from pack.tar.gz`. The pack contains the pinned artifacts plus the same digests as `indexers pins`, so install verifies offline exactly as online.
  4. Only add flags for what the environment cannot express.
- **Risk:** Redistributing third-party indexers inside a pack has license obligations. Include each tool's license file in the pack.

---

## 4. §3 Speed, accuracy, resources and tokens (new items only)

### 3.1 Self-calibrating resolver (`prior_detail` precision per rule; demote noisy rules)
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - `prior_detail` is already ruled ADOPT (C5).
  - `edges.detail` already names the producing rule.
  - `UpgradeEdges` overwrites it (`upgrade.go:96-113`).
  - `graphlume accuracy` already scores the resolver against a compiler index (`0001_schema.sql:189-201` comment; README `doctor, accuracy`).
  - `BENCHMARKS.md` has hand-graded per-tier precision (high: 405/420).
- **Best version:**
  - Calibrate **offline, deterministically, shipped as data**. A bench job runs `accuracy` over a fixed corpus of repositories with compiler indexers and computes precision per `(language, rule)`. It emits a versioned table compiled into the binary, mapping each rule to the confidence tier it may claim.
  - A rule whose measured precision falls below its tier's promise is demoted in the next release, with the change in `CHANGELOG`.
  - **Do not** demote at runtime per repository:
    - the same code would get different confidence on different machines, which breaks determinism (invariant I9);
    - rules measured where a compiler exists (Go, TypeScript) are biased for languages without one;
    - a user could not reproduce an answer.
  - Per-repository figures belong in `accuracy` output as advice, not as silent re-grading.
- **Risk:** Corpus overfitting. Hold out repositories the rules were not tuned on, as `BENCHMARKS.md` already does with 14 untuned projects.

### 3.2 Compact single tool as the universal default
- **Verdict:** ADOPT-WITH-CHANGES. Unify first, then pick the default by measurement.
- **Evidence:**
  - The defaults disagree today: the config default is `minimal` (`config/config.go:105`, "the default"), `setup` uses `standard` (`cli/setup.go:27`), and `init` uses `compact` (per the architecture doc). This is E2, already ADOPT.
  - Measured schema cost: compact about 980 tokens, full 14,777 (`BENCHMARKS.md`).
  - "Saving 10K+ tokens per turn" holds only against `full`. Against `minimal` (8 tools) the saving is a few thousand at most (unmeasured here).
  - Most clients cache tool schemas in the prompt cache, so the cost is context space more than dollars.
- **Best version:**
  1. One `DefaultProfile` constant (E2).
  2. Choose it with the existing agent eval (`benchmarks/run_agent_eval.sh`, `scripts/bench/agenttruth`), measuring task success and total tokens for compact against minimal.
  3. A single generic tool with an `action` argument can lower tool-selection accuracy for some models. If compact wins or ties on success, make it the default; otherwise default to `minimal` and keep compact one flag away.
- **Risk:** A default that saves schema tokens but costs extra turns is a net loss. Only the end-to-end eval decides.

### 3.3 One-turn composite `explore` under 1 ms
- **Verdict:** ADOPT-WITH-CHANGES. It exists; drop the 1 ms claim.
- **Evidence:**
  - `explore` already exists (`mcp/explore.go:29-34`). The audit summary flags explore results above 12 KiB per call (`mcp/auditsummary.go:523`), so answer size is the real cost.
  - Median answer time is 86-88 ms (`BENCHMARKS.md`).
  - Under 1 ms needs the RAM snapshot, which is deferred.
- **Best version:**
  - Keep explore. Gate its answer size (bytes and token budget) and correctness in the eval.
  - Target "≤ 100 ms p95 server-side, ≤ 4 KiB median answer", both measured.
- **Risk:** None.

### 3.4 `PreToolUse` hooks: `additionalContext` by default, `deny` as opt-in
- **Verdict:** REJECT as written; ADOPT the alternative
- **Evidence:**
  - Today a whole-file `Read` of an indexed file longer than `ReadMinLines` (default 250) is **denied** with the outline as the reason, and the agent then reads a range (`hookrouter/router.go:284-337`, `config.go:37`).
  - Grep hooks also deny, returning definitions and callers (`router.go:430-467`).
  - Claude Code's hooks documentation lists `additionalContext` as supported for PreToolUse, placed "next to the tool result" (fetched from code.claude.com/docs/en/hooks; the PreToolUse-specific section not fully read).
- **Why the blueprint's version fails:** "allow + additionalContext" lets the full file through **and adds** the outline. Tokens go up, not down. "Eliminating retry turns while preserving token savings" is self-contradictory.
- **Best version:**
  - Use `updatedInput`, which this hook already uses to rewrite shell commands (`types.go:44`, `rewrite` at `types.go:90-94`). Rewrite the whole-file Read into a ranged Read: `limit` = the first N lines, or the range of the symbol the agent most likely wants.
  - Attach the outline as `additionalContext`.
  - Result: no denied turn, a bounded read, and the outline. This keeps the token saving and removes the retry.
  - Keep `deny` as the fallback for clients without `updatedInput` support. Whether `updatedInput` is honoured for the built-in `Read` tool is **unverified**; test it with Claude Code before flipping the default.
  - Fail open as today (invariant I10).
- **Risk:** A silently narrowed read can hide the part the agent needed. The `additionalContext` must say "read narrowed to lines 1-N of M; request offset/limit for more".

### 3.5 500-row multi-value `INSERT`s
- **Verdict:** DEFER until a profile shows insert overhead matters
- **Evidence:**
  - The writer uses prepared single-row statements inside batch transactions of ≤ 1,000 rows (`registry/writer.go:427-466`, verified; `registry.go:92-99`: "commit overhead under 1%").
  - Two constraints apply. `files` and `symbols` inserts need each row's id back (placeholder remap). Edge inserts rely on `ON CONFLICT DO NOTHING` returning id 0 per duplicate (`writer.go:182-189`, per the architecture doc). Multi-row `VALUES` loses per-row ids, and SQLite documents `RETURNING` row order as unspecified.
- **Best version:**
  - If the profile shows driver call overhead (modernc's per-`Exec` cost is higher than C SQLite's), batch **`symbol_references` first**: no ids are needed, and it is the largest table at 2.1M rows on pulse.
  - Use rows × columns ≤ 32,766 variables.
  - Measure with `scripts/bench/profile-phases.sh`.
- **Risk:** Complexity for an unmeasured gain.

### 3.6 Double file reads on a full build
- **Verdict:** ADOPT (fold into B2)
- **Evidence:** the walker reads every file to hash it (`acquire/fs/walk.go:689-699`, `hashFileHead`), then `processFile` reads it again (`pipeline/pipeline.go:896`) and pairs the new bytes with the walker's older hash (`:822`). Verified.
- **Best version:**
  - On a full build, have the walker skip the full hash: it still needs the head bytes for binary and language detection.
  - `processFile` then reads once through `ReadFileContained` and computes `ContentHash = sha256(bytes parsed)`.
  - This fixes the B2 correctness gap (hash and content from two different reads) and halves read I/O. The I/O gain is small on a warm page cache; the hash CPU is saved once.
  - Incremental keeps the walker hash, which `Diff` needs.
- **Risk:** None.

---

## 5. §4 Roadmap and launch

### 4.1 Publish `server.json` to the official MCP Registry
- **Verdict:** ADOPT-WITH-CHANGES. It exists; add one consistency check.
- **Evidence:**
  - `server.json` (schema 2025-12-11) is published by `release.yml:744-805`, which fills checksums, refuses placeholder digests and checks whether the version already exists.
  - The committed file still says `"version": "1.0.0"` and `ghcr.io/sutrakam/graphlume:1.0.0`, while `action.yml` defaults to `v1.1.0`. Whether the job rewrites the version at release time is unverified; the job reads `.version` from the file (`release.yml:776`).
  - User memory: everything after v1.0.0 ships as v1.1.0.
- **Best version:**
  - A CI test that fails when `server.json`'s version and image tag differ from the release tag, or have the job stamp them from the tag.
  - The OCI package requires a pre-built index mounted. Add the MCPB/npm package entries so a registry user can run it without Docker (the `mcpb` and `npm` packaging exists).
- **Risk:** A stale registry entry pointing at an old image.

### 4.2 `graphlume export --html` shareable architecture map
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - `export` writes DOT, GraphML, SVG, CSV and JSON (`README.md:328`).
  - `docs` generates Mermaid.
  - `internal/portal` ships static web assets (`portal/assets`, `portal/static`).
  - No single-file HTML export exists (grep found no `"html"` format in export).
- **Best version:**
  - Reuse the portal's assets to write **one self-contained HTML file**: inline JS and CSS, no CDN fetches (local-first, works offline, safe to attach).
  - Aggregate to the file, package or service level by default. 575k edges will not render in a browser; offer `--level symbol --focus <sym> --depth N` for detail.
  - Show the confidence tier on every edge, and exclude `low` by default.
- **Risk:** A shared HTML file leaks the private repository's structure, file paths and symbol names. Print a notice; add `--redact-paths` (hash path segments) and never embed source text or signatures by default (B1 redaction applies).

### 4.3 MCP OAuth 2.1 HTTP mode
- **Verdict:** DEFER
- **Evidence:**
  - `serve --http` already serves many sessions with named, scoped, expiring tokens and an audit log (`README.md:325`; `serve_http.go`).
  - The B6 hardening is ADOPT.
  - MCP's authorization spec (OAuth 2.1 with protected-resource metadata) is optional for HTTP transports and does not apply to stdio (unverified in detail against the current spec revision).
- **Best version:**
  - Build it only when a shared, non-loopback team server becomes a supported deployment.
  - Then GraphLume acts as an OAuth **resource server** validating tokens from the organisation's existing IdP (JWKS, audience check). It must not become an authorization server.
  - Until then, finish B6 (token-file mode check, `IdleTimeout`, no global `WriteTimeout`, concurrency cap).
- **Risk if built now:** a large, security-critical surface (token validation, discovery, PKCE flows) for a local-first tool with no remote deployment story.

### 4.4 `graphlume-bench` (SWE-bench + pulse + a synthetic 300k-file repo; F1, < 1 ms, < 15 s, token and dollar savings against named competitors)
- **Verdict:** ADOPT-WITH-CHANGES
- **Evidence:**
  - The methodology already exists and is strong. `BENCHMARKS.md` says "every number … names its source", reports where GraphLume is weak, and runs competitors at pinned versions in one network-off container.
  - The tooling exists: `scripts/bench/{cold-index.sh,incremental.sh,impactaccuracy,agenttruth,profile-phases.sh}`, `benchmarks/run_agent_eval.sh`, `scripts/compare`.
- **Changes:**
  1. Package the existing harness as `graphlume-bench` (a directory plus a Dockerfile), not a new framework.
  2. The blueprint says the bench will publish results "proving" < 1 ms and < 15 s. Those are unbuilt targets. **Publish measured numbers only**, including the rows where competitors win (as today: tool A indexes 3-6× faster).
  3. Pulse is a private repository. It cannot be in a public reproducible bench; use public large repositories (e.g. the Linux kernel run already cited, prometheus, django).
  4. SWE-bench token and dollar claims need a controlled agent and model version and repeated runs with variance. "Verified savings" must say n, model and date.
  5. Name competitors only if each tool's maintainers can reproduce the run. Otherwise keep the anonymised convention.
- **Risk:** Benchmark marketing that later fails reproduction damages trust more than having no benchmark.

### 4.5 Distribution channels (GoReleaser, Homebrew, Winget/Scoop, Docker/OCI, curl)
- **Verdict:** ADOPT-WITH-CHANGES. Mostly done; do not switch to GoReleaser for its own sake.
- **Evidence:**
  - `release.yml` builds and publishes through custom scripts (`scripts/release/*`): Homebrew, Scoop, npm, PyPI, OCI, AUR/Nix, Linux packages and VS Code.
  - `packaging/winget/` has manifests, but there is **no winget job** in `release.yml` (job list: `verify, release, provenance, bundle, homebrew, scoop, npm, pypi, vscode, linux-packages, aur-nix, mcp-registry, image`).
- **Best version:**
  - Add a winget job: `wingetcreate update` with the release URLs and SHA-256, PR to `microsoft/winget-pkgs`.
  - Do not migrate to GoReleaser. The current pipeline already signs, attests and SBOMs, and a migration risks regressions for no user-visible gain.
- **Risk:** None.

### 4.6 Launch claims and positioning ("default permissive, zero-egress standard")
- **Verdict:** ADOPT-WITH-CHANGES
- **Best version:**
  - The zero-egress claim is backed by `scripts/verify-zero-egress.sh`; cite it.
  - Do not claim properties that §1 above rules out (sub-ms reads, an `enrichment.db` pull).
  - Positioning that is true today:
    - compiler-proven edges marked separately from guesses;
    - confidence-gated CI;
    - signed releases with provenance and SBOMs;
    - local-only;
    - Apache-2.0.
- **Risk:** Overclaiming.

### 4.7 Phase 1-3 roadmap sequencing
- **Verdict:** REJECT as sequenced
- **Evidence:** Phase 1.3 bundles the rejected items (3-DB split, `heuristic_edges`, `refs_blob`, DF > 500, `OFDLocking`). Phase 3.1 "adopt Apache-2.0" is already done.
- **Best version:** the engineering order in `docs/rfc-review/README.md` §5. In parallel, and cheap, add a product and launch track:
  1. DCO, installer provenance verification, a winget job, and a `server.json` version check;
  2. `indexers list` with proof % and fixes, and the CI-only consent option;
  3. streaming per-project proof import;
  4. a pinned npm lockfile, toolchain relocation, and the indexer offline bundle;
  5. the hook `updatedInput` change after a Claude Code test;
  6. `export --html`;
  7. `graphlume-bench` packaging.

  None of these depend on the storage work.

---

## 6. Missing points

1. **No trust story for pulled CI artifacts across forks.** `index pull` and `scip pull` select artifacts by commit SHA through the user's gh login (`index_artifact.go:562`). Solution: restrict to workflow runs on the default branch or protected refs of the origin repository, and verify an attestation from the repository's own workflow identity (§2.2). Document that a PR artifact is never pulled automatically.
2. **Every channel's license obligations.** Bundling indexers (offline pack, container images) redistributes third-party code, including GPL or EPL tools in some JVM toolchains (unverified per indexer). Solution: a generated `THIRD_PARTY` section per pack and image, checked in CI with the existing `licenses` capability.
3. **No security-disclosure SLA or private reporting channel for the launch.** `.github/SECURITY.md` exists (it covers provenance). Check that it names a private reporting route (GitHub private vulnerability reporting) and a response window before a large public launch (unverified).
4. **No governance or trademark note.** Apache-2.0 does not grant trademark rights (section 6). If "GraphLume" is a brand (`scripts/brand` exists), add a short trademark policy so forks rename, and an `AUTHORS`/`GOVERNANCE` file defining "The GraphLume Authors" from `NOTICE`.
5. **Windows parity of the SCIP ladder.** The container tier assumes Docker on Windows (WSL2), Node and JDK paths, and `rustup` on Windows. Solution: a Windows job in `weekly.yml` that runs `indexers list` / `install` / `enrich` for TypeScript, Python and Rust on `windows-latest`.
6. **Pinned versions go stale.** Pins in `provision.go` must be refreshed, or users run old indexers with known bugs. Solution: a scheduled workflow that checks upstream releases and opens a PR with new digests, using `dependabot.yml`-style automation (the file exists for Go modules).
7. **Telemetry-free usage signals for an open-source launch.** Without telemetry (correctly off by default, E3), adoption is invisible. Solution: rely on download counts from GitHub, Homebrew, npm and PyPI, plus an opt-in `graphlume feedback` that opens a pre-filled issue. Never phone home.
8. **Accuracy claims per language in launch material.** Hand-graded precision covers 14 projects (`BENCHMARKS.md`). Any "compiler-graded" marketing must say which languages have compiler proof locally (Go built in) versus through installed indexers or CI.
9. **Consent persistence across machines.** Per-language consent lives in user config. Teams want "this repository's languages may be built in CI only". Solution: an org policy file (`/etc/graphlume/policy.json`, which already exists: `security/policyfile_unix.go:17`) can set the per-language default, and it **can only restrict**, never grant (the restrictions model in `config/restrictions.go`).
10. **The `compact` front door must route the new edit tools safely.** If symbol-edit actions (§1.5) are added, the front door must not expose them by default. Solution: write actions require profile `standard` or above, plus an explicit `allow_writes` setting, mirroring `studio --allow-writes` (`cli/studio.go:43`).

---

## Verdict tally (new items only; the repeated table carries the converged rulings)

| Verdict | Count | Items |
|---|---|---|
| ADOPT | 5 | 1.1, 1.2, 2.7, 2.8, 3.6 |
| ADOPT-WITH-CHANGES | 19 | 1.3, 1.4, 1.5, 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.9, 2.10, 3.1, 3.2, 3.3, 4.1, 4.2, 4.4, 4.5, 4.6 |
| DEFER | 2 | 3.5, 4.3 |
| REJECT | 2 | 3.4 as written (alternative: `updatedInput` plus `additionalContext`), 4.7 sequencing |

**Total: 28 new items.**

Sources for competitor facts: GitHub REST API (`gh api repos/...`, 2026-12-02); web search results for [oraios/serena](https://github.com/oraios/serena), [GitNexus README](https://cdn.jsdelivr.net/gh/abhigyanpatwari/GitNexus@main/README.md), [codebase-memory-mcp on OSS Insight](https://ossinsight.io/analyze/DeusData/codebase-memory-mcp), [Graphify-Labs/graphify](https://github.com/Graphify-Labs/graphify), [Repowise on AlternativeTo](https://alternativeto.net/software/repowise/about/); Claude Code hook fields from [code.claude.com/docs/en/hooks](https://code.claude.com/docs/en/hooks).
