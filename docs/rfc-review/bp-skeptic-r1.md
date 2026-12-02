# Skeptic review: "GraphLume: 100% Open-Source Strategy, SCIP UX & Performance Blueprint"

Reviewed document: `/Users/satyendra/Downloads/graphlume_open_source_strategy_scip_ux_performance_blueprint.md` (141 lines; cited as `BP:<line>`).
Repo: `/Users/satyendra/Documents/AI-TOOLS/graphlume`, branch `dev`. I made no changes to the repo.
Rulings carried over from the RFC debate are those in `docs/rfc-review/README.md`.
Verdicts are CONFIRMED, FLAWED, WRONG, UNPROVEN or OVER-SCOPED. Anything not verified against code or a source is marked **[unverified]**.

## Overall reliability finding

The blueprint has two problems before any single item is judged.

1. **It repeats at least 12 claims the RFC debate already showed wrong.** Examples:
   - `OFDLocking()`/`Fdatasync()` (BP:118), which do not exist in modernc.
   - The 8→2 B-tree `heuristic_edges` (BP:115, 133).
   - `refs_blob` (BP:92, 115, 133).
   - The DF>500 breaker (BP:133).
   - Sub-1 ms hooks and reads (BP:123, 124, 136, 142).
   - "WAL pinned by readers" plus `wal_checkpoint` every 16 MiB (BP:116).
   - ≤250 KB WAL per 1k edges (BP:118).
   - `enrichment.db` (BP:57, 133).

   It repeats them as settled facts and adds no new evidence.
2. **It does not know what the repo already ships.** It proposes as new work:
   - Apache-2.0
   - SLSA attestations
   - Homebrew, Winget, Scoop, Docker and a curl installer
   - `server.json`
   - HTML export
   - the composite `explore` tool
   - `additionalContext` in hooks
   - CI-once/pull-everywhere
   - an indexer diagnostic command
   - offline mode
   - compact as the `init` default

   All of these exist (evidence below). So the document reads as written from the RFC, not from the code. Treat every number in it as unverified until it is re-measured.

---

## Table R: Repeated from the RFC (not re-argued)

"Repeats a claim shown WRONG" = **YES** means the blueprint repeats, unchanged, a claim the RFC debate disproved. That is a finding against the document.

| # | Blueprint claim (line) | Converged ruling (docs/rfc-review/README.md) | Repeats a claim shown WRONG? |
|---|---|---|---|
| R1 | `modernc.org/sqlite` `OFDLocking()` + `Fdatasync()` (BP:118) | REJECT. These APIs do not exist in modernc v1.56.0. | **YES** |
| R2 | Edges 8→2 B-trees via `WITHOUT ROWID heuristic_edges` (BP:115, 133) | REJECT the split, because ownership goes by evidence file. Replace it with an 8→5 index merge after rewriting the 25 `INDEXED BY` sites. | **YES** |
| R3 | zstd `refs_blob`, "indexing only unresolved_refs" (BP:92, 115, 133) | REJECT. 31 files query `references` with SQL. | **YES** |
| R4 | DF > 500 breaker (BP:133) | REPLACE with a per-scope definition-count crossing of MaxCandidates=8. | **YES** |
| R5 | `enrichment.db` and a `ProofOverlay` swap (BP:57, 133) | REJECT. Negative proof is lost, and the edge UNIQUE key upgrades the row in place. | **YES** |
| R6 | 3-DB split `index.<gen>.db` / `enrichment.db` / `fts.db` (BP:133) | REJECT for proof and FTS. DEFER generation files to last. | **YES** (proof/FTS part) |
| R7 | `<1 ms` PreToolUse hooks, `<1 ms` explore, `<1 ms p99` reads (BP:123, 124, 136, 142) | REJECT. Process start alone is about 20 ms (measured). | **YES** |
| R8 | WAL "pinned by readers", `wal_checkpoint(TRUNCATE)` every 16 MiB, ≤32/64 MB (BP:116) | The fix is `journal_size_limit`, and the reader-pinning diagnosis was not shown. `wal_autocheckpoint=0` is REJECT. | **YES** (diagnosis) |
| R9 | ≤250 KB WAL per 1k edges (BP:118) | Impossible as a gate. Each edge row touches 8 indexes. | **YES** |
| R10 | Per-user daemon with `atomic.Pointer[RepoSnapshot]` and a CoW CSR delta (BP:89, 136) | DEFER to last. Prefer an mmap'd CSR file. | No, but it is in the wrong phase (Sprint 3 vs "last") |
| R11 | Lock-free async audit ring buffer (BP:136) | REJECT. Use per-process audit files. | **YES** |
| R12 | Byte-weighted 64 MiB parse semaphore (BP:91, 117) | Already exists (`budget.go`). | Stale, not wrong |
| R13 | `interface_hash` early cutoff, 3-layer invalidation (BP:90, 133) | ADOPT-MODIFIED. It needs stable symbol ids keyed on `(fqn, kind, owner, SymbolSignature.Key())`. Scope it like C6: dirty packages + reverse importers + packages that intersect an interface. | Partially (presented as ready to build) |
| R14 | Move `.graphlume/scip` to the user cache "and verify the full SHA-256 of the `.scip` payload" (BP:58) | ADOPT B4, the relocation to `os.UserCacheDir()`. A sidecar SHA proves nothing when the attacker can write both files. | **YES** (the SHA half) |
| R15 | ≤150 ms p50 edit, ≤2.5 min pulse cold build, ≤15 s bulk drain (BP:90-92, 142) | Express targets as baseline→target, with equivalence as the primary gate. Pulse "10-15 s" is UNPROVEN. | Restated as promises, with no baseline |
| R16 | "Double file reads" → single-read `ReadFileContained` (BP:92) | CONFIRMED (B2): walk.go `hashFileHead`, then `pipeline.go:896` `os.ReadFile`. The second read mostly hits page cache, so expect a small gain. | No |
| R17 | Split 1-connection writer + 4-connection reader pools, `BEGIN IMMEDIATE` (BP:118) | ADOPT-MODIFIED. Atomicity work comes first. | No |
| R18 | Durable SQLite queues, bounded async refresher (BP:133) | ADOPT, in the converged order (durable queue → async refresher). | No |
| R19 | `$XDG_CACHE_HOME/graphlume/toolchains` (BP:41) | ADOPT B4 with `os.UserCacheDir()`. That is `~/Library/Caches` on macOS and `%LocalAppData%` on Windows, not XDG. | Minor: XDG is wrong on 2 of 3 OSes |

The table has 19 rows. **11 YES** rows repeat a claim the RFC debate disproved (counting R6, R8 and R14 as partial YES).

---

## Section 1: Open-source strategy

### N1. Apache-2.0 as the "License Target" (BP:5, 15). **CONFIRMED (already done)**
- **Evidence:** `LICENSE` is already Apache License 2.0, and `NOTICE` and `THIRD_PARTY.md` exist. The blueprint presents this as a decision still to make.
- **To be acceptable:** Drop it as an action item. Keep the reasoning about the patent grant only as positioning. "Required by regulated enterprises" is overstated: many accept MIT/BSD **[unverified generalisation]**.

### N2. DCO (`Signed-off-by`), no CLA (BP:5, 140). **FLAWED**
- **Evidence:** No DCO, Signed-off-by or CLA text exists in `.github/CONTRIBUTING.md`, so this is new work.
- **Problem 1: the public repo is a generated mirror.** `scripts/publish.sh:45-73` rewrites the private module path `github.com/satyendrakumarsingh/graphlume` to `sutrakam/graphlume` and scrubs identifiers. External PRs land on that mirror. The blueprint never says how a contribution flows back into the private tree with its sign-off intact. A rewrite, squash or re-commit drops or falsifies the `Signed-off-by` chain.
- **Problem 2: it interacts with the repo's single-author commit policy.** A merged contribution must keep the contributor's authorship and sign-off. It cannot be re-committed under the maintainer.
- **To be acceptable:**
  - Write down the inbound path: apply the patch in the private tree with the contributor as author and their `Signed-off-by` preserved, then republish.
  - Add a DCO check workflow to the public repo only.
  - Say that the publish script must not rewrite authorship.

### N3. "SLSA build attestations" (BP:15, 140). **CONFIRMED (already shipped)**
- **Evidence:** `.github/workflows/release.yml` already has:
  - `actions/attest-build-provenance@v4` (~L230-356)
  - `cosign sign-blob` of `SHA256SUMS` (~L285-298)
  - a CycloneDX SBOM via `scripts/release/sbom.sh` (~L271-283)
- **What is missing:** a documented `gh attestation verify` / `cosign verify-blob` step in `install.sh`/`install.ps1` and the packaging manifests. Attestations nobody verifies are decoration.
- **To be acceptable:** Replace the action with "verify attestations at install time and in `scip pull` (see N8)".

### N4. Competitor matrix (BP:17-26). **FLAWED**
Web checks, run on 2026-12-02 with generic queries:

| Claim | Finding | Verdict |
|---|---|---|
| CodeGraph ~75k stars, MIT | Not checked: no search run. | **[unverified]** |
| codebase-memory-mcp ~47k, MIT | MIT is consistent across sources. Star counts conflict: 5.4k (older DEV post), 28.2k (dev.co, July 2026) and 44.2k (TypingMind, undated). | License OK. Stars UNPROVEN. |
| Graphify ~138k, Apache-2.0 | The only star source is a secondhand LinkedIn post ("135K"). InfoQ (Sept 2026) reports dual **MIT and Apache-2.0**, not Apache-only. | Stars UNPROVEN. License **inaccurate**. |
| Serena ~30k, "moved to GPL-3.0" | One aggregator gives 31.2k and GPL-3.0-or-later (with SolidLSP MIT). pkg.go.dev (v0.1.4, Aug 2025), ClaudeLog and OSSInsight say MIT. No primary source confirms the move. | UNPROVEN |
| GitNexus, PolyForm Noncommercial | Snyk lists PolyForm-Noncommercial-1.0.0, about 44.4k stars; the README links PolyForm NC. | CONFIRMED (license) |
| Repowise AGPL-3.0, `repowise-bench` | Not checked. | **[unverified]** |
| Competitor weaknesses: "stale incremental edges", "60 s LSP cold starts", "500-2,000 ms HTTP latency", "Python overhead" | No source cited for any of them. | UNPROVEN |

**Why this matters:**
- A launch document that states competitor star counts and licenses as facts carries legal and reputation risk if they are wrong. The Graphify license already is.
- The repo itself deliberately **anonymises** competitors ("tool A/B", `BENCHMARKS.md:129-166`). The blueprint reverses that policy without saying so.
- The "leverage" column lists things GraphLume already has: signed attestations (N3), composite `explore` (N21), `additionalContext` (N22) and HTML export (N28).
- The sharpest competitor fact is GraphLume's own: `BENCHMARKS.md` shows its cold index is **3-6× slower** than "tool A" (42.7 s vs 7.6 s). The matrix omits it.

**To be acceptable:**
- Cite a primary source with a retrieval date for every number and license.
- Drop star counts from anything published.
- Keep competitors anonymised in public benchmark tables, or get permission and pin versions.
- State GraphLume's own weaknesses next to theirs.

### N5. "100% open source" vs dependency and toolchain licenses (not addressed by BP). **FLAWED (omission)**
- **The repo's own file overstates.** `THIRD_PARTY.md` says "Every module below is compiled into the released binary", but it lists the whole module graph:
  - Test-only modules such as `go-git-fixtures`, `elazarl/goproxy` and `gliderlabs/ssh`.
  - The cgo `tree-sitter/go-tree-sitter` and grammar modules. Those are only built under `//go:build cgo_parser` (`internal/parse/backend_cgo.go:1`), and release builds use CGO_ENABLED=0.
- **30 of 176 modules have licence "unknown"**, including `go-openapi/*`, `cyphar.com/go-pathrs` and `envoyproxy/.../envoy`. A permissive-licence launch cannot ship with unknowns in its notice file.
- **MPL-2.0** (`cyphar/filepath-securejoin`, BSD-3-Clause AND MPL-2.0) is compatible but file-level copyleft. The NOTICE must keep its notices.
- **Auto-provisioned indexers.** Downloading on the user's machine is not redistribution, but container images and `packaging/` (npm, pypi, docker-mcp, mcpb) may bundle or redistribute.
  - From my knowledge **[unverified]**: scip-java, scip-typescript, scip-python, scip-clang and scip-dotnet are Apache-2.0; scip-python embeds Pyright (MIT); rust-analyzer is MIT/Apache.
  - A **JDK inside a container image** is GPLv2+Classpath Exception, which brings source-offer obligations when GraphLume publishes that image.
- **To be acceptable:**
  - Build the licence table from `go version -m` on the release binary, not the module graph, and resolve every "unknown".
  - Add a per-indexer and per-image licence table covering what is redistributed vs fetched.
  - Make CI fail on unknown, GPL or AGPL in shipped artifacts.

---

## Section 2: SCIP UX

### N6. The four-tier ladder (BP:34-42). **FLAWED**
- **Evidence:**
  - Tiers 0-2 already exist in substance: tree-sitter heuristics, built-in go/types, and provisioned indexers with consent (`internal/indexer/provision.go` `Ensure`: auto/prompt/`--yes`, digest pins).
  - Tier 2's "SHA-256 verified" is true today. Its "Zero / one-time [y/N] or --auto" glosses over the converged **B5 per-language consent** ruling.
  - Tier 3 is wrong as specified (N9).
- **To be acceptable:** Present the ladder as documentation of existing behaviour. Keep per-language consent. Fix Tier 3.

### N7. "CI-once, pull-everywhere" as a new first-class workflow (BP:46-53). **FLAWED: it exists, and its trust model is the real gap**
**What already exists:**
- `graphlume scip pull` (`internal/cli/scip_pull.go`) downloads the Actions artifact `graphlume-scip-<sha>` through the user's `gh`.
- `action.yml:9-10, 50-55, 130-165` provides `upload-scip` and `upload-index`.
- `internal/pipeline/compilerpull.go` `matchPulled` imports a document only when its sidecar content hash matches the working file. Otherwise it is marked stale_artifact.
- `snapshot pack/pull --from FILE` (`internal/cli/snapshot.go`) is local-only.

**The serious problem the blueprint does not see:** pulled proof is trusted as the `exact` tier with **no authenticity check**.
- `internal/cli/index_artifact.go:559-679` queries `gh api repos/%s/actions/artifacts?name=...`.
- It skips an artifact only when `HeadSHA != "" && !EqualFold(HeadSHA, sha)`, so **an empty head_sha passes**.
- It does not check:
  - the triggering event (`push` vs `pull_request`)
  - the branch
  - the workflow path
  - the workflow-run conclusion
  - any attestation
- It picks the newest artifact by `CreatedAt`.
- A `pull_request` run from a fork, or any workflow in the repo, can upload an artifact with the expected name **[unverified exactly how GitHub scopes fork-PR artifacts; the code imposes no restriction]**. A reviewer who checks out that commit and runs `scip pull` imports attacker-chosen `exact` edges.
- Exact edges are the tier agents are told to "act on". They also feed `impact`, `tests`, policy gates and SARIF.
- `matchPulled` hashes only prove that the documents describe the same file bytes. They do not prove the edges are true.
- `snapshot.go` checks only a SHA-256 against `--sha` or the adjacent `FILE.sha256`: integrity, not authenticity. A forged `exact` edge with `source='compiler'` passes `integrity_check` and the graph invariants.

**The blueprint makes it worse:**
- `snapshot push --to s3://bucket/repo` (BP:51) adds cloud credentials and network egress. This contradicts the zero-egress positioning and `scripts/verify-zero-egress.sh`.
- It proposes no signing at all.

**To be acceptable:**
1. Accept only artifacts from `event == push` on the default branch (or an allowlist) and from a pinned workflow file path, with `conclusion == success`.
2. Require a non-empty `head_sha` that equals HEAD.
3. Attest the artifact in CI with `actions/attest-build-provenance` (already used in release.yml) and verify it with `gh attestation verify --repo --signer-workflow` before import.
4. Record the provenance on the edges (for example `source='compiler-pulled'` plus the run id). Do not auto-upgrade a local heuristic edge to `exact` without that marking. Let `--min-confidence exact` optionally exclude pulled proof.
5. No S3 push in core. Leave transport to the user (GH artifacts, an OCI registry with cosign).

### N8. Keying pulled proof by content hash (BP:46-53, implicit). **CONFIRMED (exists), but insufficient**
- **Evidence:** `compilerpull.go` `matchPulled` already keys documents by content hash.
- **To be acceptable:** Combine it with N7's authenticity checks. Also key on the indexer version and the build configuration. The same bytes under different build tags, cfgs or defines give different proof, which matters for C/C++ and Go.

### N9. Tier 3 container with a `:ro` source mount and `--network=none` (BP:42). **WRONG for the main use case**
- **Evidence:** `internal/indexer/run.go:435-500` (`dockerJavaCommand`) mounts the repo **read-write** because Maven and Gradle write `target/` and `.gradle/`. It writes output to a separate mount and leaves the network enabled, because dependency resolution needs it.
- **Already in place:** `--rm`, a digest-pinned image, no `--privileged`, no docker socket, no host network, the invoking uid, and `HOME=/out`.
- **Consequence:** A `:ro` mount plus `--network=none` breaks every JVM build that has not been pre-fetched. "Zero friction if Docker present" (BP:42) is therefore false for its headline language.
- **To be acceptable:**
  - Make the source mount read-only with a copy-on-write overlay or tmpfs for build outputs.
  - Run a separate dependency-fetch phase with the network on, against an allowlisted registry, then index with `--network=none`.
  - Or keep the network and document why.
  - Mention rootless Podman and Apple `container` only after testing them **[unverified that GraphLume supports either today]**.

### N10. "Never write untracked files into the working tree"; stage virtual `tsconfig.json`/`pyrightconfig.json` in a temp dir (BP:62). **UNPROVEN**
- **Evidence:** `stagePythonConfigs` (compilerindex.go ~658-682) currently writes `pyrightconfig.json` **into** the tree with O_EXCL (it never overwrites the user's file) and removes it afterwards. So the risk is a crash leaving a stray file, not clobbering.
- **Feasibility is unverified:**
  - scip-typescript derives document paths from the tsconfig's directory. A temp-dir tsconfig with `extends`/`include` pointing back changes `rootDir` and so the relative document paths, which then fail `matchPulled` and path mapping.
  - Pyright resolves its `executionEnvironments` roots relative to the config location.
- **To be acceptable:** Prototype it against both indexers and prove the document paths are identical. Until then keep O_EXCL staging, add crash-time cleanup (record staged paths in `.graphlume/` and remove them on the next start), and optionally add the files to `.git/info/exclude` during the run.

### N11. Auto-provisioning (Tier 2 "--auto"; "automatically stage"; rust-analyzer). **FLAWED**
- **Evidence:**
  - `provision.go` already requires consent (auto/prompt/`--yes`) and digests.
  - `guide.go:651-663` already offers to install rust-analyzer via rustup, with consent.
  - Rust already runs without build scripts and with `CARGO_NET_OFFLINE` (`run.go:357-378`).
- **Problem:** The blueprint's "zero-friction" framing pushes towards installing toolchains without asking. The converged ruling is B5 per-language consent. Installing through rustup also runs a third-party installer with the network on.
- **To be acceptable:** "Auto" only when the user opted in for that language. Never under an MCP or agent-initiated call.

### N12. `graphlume doctor --indexers` with auto-fix (BP:66-75). **OVER-SCOPED / FLAWED**
- **What exists:**
  - `internal/cli/indexers.go:25-38`: `indexers list` ("Show what would run, and what is missing"), `indexers install` and `indexers pins`.
  - `init --indexers` (`init.go:400`).
- **The sample output (BP:70-74) looks invented.** For example "cpp 1,200 0.0%". There is no source for those numbers.
- **"Auto-fix" by running `cmake -DCMAKE_EXPORT_COMPILE_COMMANDS=ON` is executing the repo's build.** That is exactly what `AllowRepoBuild` gates.
- **To be acceptable:** Add per-language coverage % and an exact next command to `indexers list`, or alias `doctor --indexers` to it. Auto-fix only prints commands; it never runs repo builds.

### N13. Air-gap and corporate proxy flags (BP:76-79). **CONFIRMED (partially exists), with conditions**
- **Evidence:**
  - Offline mode exists (`download.Offline()`, `provision.go:728`).
  - There are no mirror or CA-bundle flags.
  - Go's `net/http` already honours `HTTPS_PROXY`/`NO_PROXY`.
  - On macOS Go uses the system verifier, so an `SSL_CERT_FILE`-style flag behaves differently per OS **[from knowledge, unverified here]**.
- **To be acceptable:** A mirror URL must **not** bypass the digest pins (the pins stay authoritative). Document per-OS CA behaviour. Add a `--ca-bundle` flag only if the system store cannot be used.

### N14. Streaming partial proof (BP:57). **FLAWED**
- **Evidence:** It depends on the rejected `enrichment.db` and the deferred daemon `ProofOverlay` (R5, R10).
- **The underlying idea is sound:** import each subproject's `.scip` as soon as it completes.
- **To be acceptable:** Commit per subproject in the existing run-scoped schema, as its own committed sub-run, so readers see the proof upgrade progressively. Keep the negative-proof semantics: withdraw contradicted edges only for documents actually covered. No overlay and no new DB.

### N15. The "pulse stuck at 6.9% compiler proof" diagnosis due to lock starvation (BP:32). **UNPROVEN**
- No measurement is cited for the 6.9% figure or for its cause (lock starvation vs missing toolchains vs coverage).
- **To be acceptable:** Run `status` on pulse with a per-language coverage breakdown and lock-wait timings before claiming a cause.

---

## Section 3: Only items not already ruled on

### N16. Self-calibrating heuristic resolver: compute precision per rule from `prior_detail` on bench repos and "automatically demote noisy rules" (BP:102-104). **FLAWED**
1. **Survivorship bias.** `withdrawContradicted` *deletes* heuristic edges contradicted by compiler proof. Precision computed from surviving `prior_detail` rows overstates the precision of the worst rules.
2. **Determinism.** An online, per-repo demotion makes the same commit produce different edge tiers depending on history. That breaks the reproducibility and equivalence gates (I9).
3. **Overfitting.** Precision tuned on a handful of bench repos is then applied to every user repo.
4. **The repo's own numbers disagree**, so calibrating against them is premature:
   - `BENCHMARKS.md:34-55` puts the low tier at 184/280 = **66%** correct by hand.
   - `docs/accuracy.md:30, 102` gives **0-2.8%** against the compiler.
   - The blueprint repeats the 0-2.8% figure as fact (BP:100).

**To be acceptable:**
- Calibrate offline against a labelled oracle that records withdrawn edges as negatives.
- Produce a versioned, checked-in tier table per release.
- No runtime self-modification.
- Reconcile the 66% vs 0-2.8% discrepancy first. They probably measure different things (hand plausibility vs compiler agreement); say which one the tiers mean.

### N17. A typed `ResolutionReason` enum to replace string-prefix matching at `guided.go:407` (BP:105). **UNPROVEN (citation is wrong)**
- **Evidence:** `internal/registry/guided.go` has 143 lines, so line 407 does not exist. `internal/resolve/infer/guided.go` has 469 lines, but its L400-412 shows no prefix test. So the citation does not identify the site **[I did not locate the actual string-prefix match]**.
- A typed reason is a good idea in general.
- **To be acceptable:** Cite the real site. Show the enum keeps the stored `detail` strings byte-compatible, or migrate them, because `prior_detail` and tests compare strings.

### N18. Package-scoped incremental `go/types` with cached export data, "~15 s → <1 s" (BP:61). **FLAWED**
- **Evidence:** `go.mod` has no `golang.org/x/tools`.
  - `gcexportdata` is pure Go (CGO_ENABLED=0 holds), but it is a new x/ dependency.
  - Producing export data needs either `go list -export` or GraphLume writing its own. `go list -export` requires a Go toolchain, compiles, and writes the GOCACHE.
- **The cache key must include:** GOOS, GOARCH, build tags, the Go version, go.mod/go.sum and cgo settings. Otherwise stale export data silently produces wrong `exact` edges.
- **Scope** must follow the C6 ruling: dirty packages + reverse importers + packages that intersect an interface. Go interfaces are structural, so an edit to a method set changes satisfaction in packages that never import the edited one.
- The "15 s → <1 s" figure is unmeasured.
- **To be acceptable:** Measure the baseline on pulse and a large Go repo. Run an equivalence test (incremental vs full check produce identical edge sets) as the gate.

### N19. Compact profile as the universal default, "saving 10K+ tokens per turn" (BP:122). **WRONG (the number) / partially done**
- **Evidence:**
  - `init` already defaults to `--profile compact` (`internal/cli/init.go:407`). `setup` defaults to `standard` (`internal/cli/setup.go:27, 48`).
  - Compact's schema is about 980 tokens (`internal/mcp/profilebudget_test.go:15`). Minimal is about 2.7k, standard about 6.6k and full about 16.7k.
  - So the saving is about 5.6k vs standard, and 10k+ only vs `full`, which is not a default.
  - Schemas are sent once per session and are prompt-cached, not "per turn". Claude Code also defers MCP tool schemas **[deferral behaviour per client: unverified for non-Claude clients]**.
- **Cost:** A single front-door tool trades schema tokens for an extra discovery turn, because the agent must learn action names.
- **To be acceptable:**
  - Align `setup` with `init`.
  - Restate the saving as "about 5.6k tokens once per session vs standard".
  - Measure end-to-end task tokens (schema + calls + answers) on the bench before claiming a net win.

### N20. One-turn composite `explore` in under 1 ms (BP:123). **CONFIRMED (exists) / WRONG (latency)**
- **Evidence:** `internal/mcp/explore.go` already implements `explore` (name/path/line/min_confidence/limit), and it is in the minimal profile.
- The `<1 ms` claim is R7.
- **To be acceptable:** Drop it as new work and drop the latency claim.

### N21. Hooks: switch the PreToolUse default from deny to `additionalContext`, "preserving token savings" (BP:124). **FLAWED (self-contradictory)**
- **Evidence:**
  - `internal/hookrouter/types.go:40-46` already has `Specific.Context` (`additionalContext`) beside `Decision`/`Reason`/`Input`.
  - The default is the ReadGuard with `ReadMinLines` 250 (`hookrouter/config.go:37`).
- **The contradiction:** Deny saves tokens precisely because the large Read does not happen. Switching to additionalContext lets the Read proceed, so the agent receives **the full file plus the injected outline**: a strict token increase per guarded Read. It cannot both remove the retry turn and preserve the savings.
- Whether Claude Code honours `additionalContext` on PreToolUse (as opposed to PostToolUse or UserPromptSubmit) is **[unverified]**. If it does not, the default would do nothing.
- **To be acceptable:**
  - Keep deny as the default for large reads.
  - Measure, on the bench, retry turns vs tokens under both modes.
  - Offer `additionalContext` as opt-in, or use `updatedInput` to narrow the Read to a line range (`Specific.Input` exists). That removes the retry and keeps the saving.

### N22. 500-row multi-value `INSERT`s (BP:92). **FLAWED**
- **Evidence:**
  - `internal/registry/writer.go:435-474` uses prepared single-row INSERTs inside batched transactions.
  - It sets per-file SAVEPOINTs (`writer.go:353-415`), so one bad file rolls back alone.
  - Edge `ON CONFLICT` returns id 0 for duplicates, which the caller relies on for id mapping.
- **Problems:**
  - Multi-row VALUES across files breaks per-file rollback.
  - Within a file it still needs per-row ids. SQLite's `RETURNING` row order is not guaranteed **[from SQLite docs, unverified here]**, so mapping symbol ids back to rows needs a natural-key re-select.
  - The gain over cached prepared statements in one transaction in modernc is unmeasured. Most of the cost is index maintenance (8 B-trees), not statement dispatch.
- **To be acceptable:** Profile first. If statement overhead is significant, batch inside a file's SAVEPOINT only, and use a natural-key lookup for ids.

---

## Section 4: Roadmap and launch

### N23. Publish `server.json` to the official MCP Registry (BP:141). **FLAWED (it exists, and it is stale or inconsistent)**
- **Evidence:** `server.json` already exists, with:
  - `"name": "io.github.sutrakam/graphlume"`
  - `"version": "1.0.0"`
  - an OCI image `ghcr.io/sutrakam/graphlume:1.0.0`
  - `.mcpb` URLs under `github.com/satyendrakumarsingh/graphlume/releases/download/v1.0.0/` (L45-69)
  - a note that the server "must already hold an index"
- **Problems:**
  1. **Pinned to 1.0.0.** Under the repo's release policy (everything after v1.0.0 ships as v1.1.0), publishing it now advertises the old version. It needs bumping as part of the v1.1.0 release, not separately.
  2. **Mixed namespaces.** `publish.sh:65-66` rewrites `satyendrakumarsingh/graphlume` to `sutrakam/graphlume` in the public tree, so the public copy is consistent. But the private file is not, and a publish from the private tree would leak the private path.
  3. The `io.github.sutrakam` namespace requires authenticating as that GitHub owner **[unverified]**.
  4. A registry user starting the OCI image gets a server with no index. The first-run experience should index on start or say clearly how to.
- **To be acceptable:** Publish only from the public tree, as part of the v1.1.0 release job, behind an explicit maintainer action (never automatic CI). Add a "no index yet" first-run path.

### N24. `graphlume export --html` shareable architecture maps (BP:141). **CONFIRMED (exists under another name)**
- **Evidence:** `internal/cli/ui_export.go:98-99`: `ui export` already writes a self-contained HTML/SVG view. `export.go:55` covers the interchange formats.
- **To be acceptable:**
  - At most add an `export --html` alias.
  - Make sure the exported file contains no source text or secrets by default, because a shareable file is the main egress path.

### N25. MCP OAuth 2.1 HTTP mode (BP:26, 141). **OVER-SCOPED**
- **Evidence:** `serve --http` already exists (`internal/cli/serve.go:47, 330`; `serve_http.go`). It has:
  - a bearer token (`GRAPHLUME_MCP_TOKEN`, a minimum of 24 characters, random if unset)
  - a loopback default, with `AllowRemote` opt-in
- No OAuth code exists (grep of internal/ is empty).
- OAuth 2.1 implies an authorization server and dynamic client registration. That is a large security surface that contradicts the local, zero-egress positioning.
- **To be acceptable:** Defer it. If remote team mode is a goal, put the server behind an existing OAuth proxy.
- **Related finding:** `serve_http.go:29` accepts the token **in the URL path** (`mcpPath + "/" + token`) for clients without an Authorization header. Tokens in URLs leak into proxy and access logs and shell history. Disable it when `AllowRemote` is set, or document the risk.

### N26. "Wire `observe.Init` OTLP metrics" (BP:141). **CONFIRMED (it is dead code), with a condition**
- **Evidence:** `internal/observe/telemetry.go:220` defines `Init`, and no non-test call site exists (grep).
- The OTLP exporters are linked in, which explains the large otel/grpc/envoy tail in `THIRD_PARTY.md`.
- **To be acceptable:**
  - Wire it opt-in only, with no default endpoint, so the zero-egress check stays green.
  - Otherwise remove it and drop the dependency weight.

### N27. Launch `graphlume-bench` "proving" F1, `<1 ms` p99, `<15 s` bulk drain and token/dollar savings against named competitors (BP:142). **WRONG as framed**
- **Evidence:**
  - The results are stated before anything is measured: "proving" fixes the conclusion.
  - `<1 ms` p99 is R7. `<15 s` drain has no baseline (R15).
  - The repo's own published comparison (`BENCHMARKS.md:129-166`) is anonymised, pins versions and runs with the network off. It reports GraphLume **slower** at cold indexing (42.7 s vs 7.6 s).
  - Its "Where it is weak" section (Elasticsearch resolve takes 35 min, the Linux kernel is read poorly, impact F1 is 0-0.156) contradicts the "beat every competitor simultaneously" framing (BP:83).
  - Competitor runs need each tool's recommended configuration. Running a heuristic tool against GraphLume with SCIP enabled measures setup, not design.
  - SWE-bench token or dollar savings need a fixed agent, a fixed model and enough runs for variance **[unverified that any harness exists]**.
- **To be acceptable:**
  - Pre-register the metrics and hypotheses.
  - Publish negative results.
  - Keep competitors anonymised or obtain their review.
  - Report GraphLume with and without compiler proof.
  - Include cold-index time, where GraphLume loses.

### N28. GoReleaser (BP:140). **OVER-SCOPED**
- **Evidence:** There is no `.goreleaser*` file. The custom `release.yml` already does builds, SBOM, cosign, attestation and packaging for aqua, aur, docker-mcp, homebrew, mcpb, nfpm, nix, npm, pypi, scoop and winget (`packaging/`), plus `install.sh`/`install.ps1`.
- Migrating means re-validating every channel for no stated gain.
- **To be acceptable:** Drop it, unless a specific defect in `release.yml` is shown.

### N29. Homebrew, Winget/Scoop, Docker/OCI and a curl installer (BP:140). **CONFIRMED (already exists)**
- **Evidence:** `packaging/homebrew/graphlume.rb`, `packaging/winget`, `packaging/scoop`, `packaging/docker-mcp`, `install.sh` and `install.ps1`.
- **To be acceptable:** Make the installers verify the cosign signature or attestation (N3).

### N30. Phase plan: daemon and SCIP UX in Sprint 3; 3-DB split in Sprints 1-2 (BP:130-138). **OVER-SCOPED / WRONG order**
- **Evidence:** The converged order is measure/oracle → atomicity → security → durable queue → async refresher → stable ids → sound selection → index merge → fair scheduling → generation files and daemon **last**.
- The blueprint does the rejected 3-DB split first and the daemon third, with no oracle or equivalence gate before storage changes.
- **To be acceptable:** Adopt the converged order. In particular, the pulled-proof trust fix (N7) belongs in the "security" step, ahead of any UX work that makes pulling the default.

### N31. Launch positioning as "the default permissive, zero-egress standard" (BP:15) while adding S3 push (BP:51), OTLP (BP:141), OAuth (BP:141), the MCP registry and auto-provisioning. **FLAWED**
- **Evidence:** `scripts/verify-zero-egress.sh` exists. Each of these adds an egress path.
- **To be acceptable:** List every network path with its opt-in flag. Keep the zero-egress check as a release gate with the defaults.

---

## Missing points (absent from the blueprint)

1. **Authenticity of pulled proof.** The empty `head_sha` bypass, the missing event/branch/workflow checks, and no attestation (N7). This is the biggest new risk, and the blueprint's plan amplifies it.
2. **Contribution inbound path under a generated public mirror** (`publish.sh`), and how DCO sign-offs survive it (N2).
3. **Licence hygiene of shipped artifacts.**
   - 30 "unknown" licences.
   - `THIRD_PARTY.md` overclaims what is compiled in.
   - Redistribution obligations for container images with a JDK, .NET or Node (N5).
4. **Reconcile the repo's two incompatible precision figures for the low tier** (66% vs 0-2.8%) before any calibration, SARIF policy or marketing uses them (N16).
5. **Release-version coherence.** `server.json` and the image tags at 1.0.0 vs the single v1.1.0 release policy (N23).
6. **Crash cleanup for in-tree staged configs** (N10). This is the realistic version of "never write untracked files".
7. **Token-in-URL** in `serve --http` (N25).
8. **Cold-index performance is GraphLume's measured weakness** (3-6× slower than tool A). An open-source launch blueprint that never mentions it will be contradicted by the first independent benchmark.
9. **Equivalence gate for every incremental optimisation** (package-scoped go/types, multi-row INSERT, staging). The blueprint states speed targets without a correctness oracle.
10. **Provenance metadata on edges** (local compiler vs pulled compiler vs heuristic), so agents and policy gates can choose what to trust.

---

## Verdict counts (new items N1-N31)

| Verdict | Count | Items |
|---|---|---|
| CONFIRMED | 8 | N1, N3, N8, N13, N20, N24, N26, N29 |
| FLAWED | 13 | N2, N4, N5, N6, N7, N11, N14, N16, N18, N21, N22, N23, N31 |
| WRONG | 3 | N9, N19, N27 |
| UNPROVEN | 3 | N10, N15, N17 |
| OVER-SCOPED | 4 | N12, N25, N28, N30 |

Clean tally: **CONFIRMED 8** (N1, N3, N8, N13, N20, N24, N26, N29); **FLAWED 13** (N2, N4, N5, N6, N7, N11, N14, N16, N18, N21, N22, N23, N31); **WRONG 3** (N9, N19, N27); **UNPROVEN 3** (N10, N15, N17); **OVER-SCOPED 4** (N12, N25, N28, N30). Total 31.
Repeated-from-RFC: 19 rows, of which 11 repeat a claim shown WRONG.

Of the 8 CONFIRMED items, 6 are "already exists in the repo" (N1, N3, N20, N24, N29, and N8 in part). They confirm the idea but count against the document's awareness of the code.

## Five most serious problems

1. **Pulled compiler proof is unauthenticated, and the blueprint makes pulling the default.**
   - `index_artifact.go:559-679` accepts any artifact with the right name. An empty `head_sha` passes, and there is no event, branch, workflow or attestation check.
   - `snapshot pull` checks only an adjacent SHA.
   - Forged `exact` edges flow into impact, tests, policy and SARIF.
   - The proposed `snapshot push --to s3://` adds egress without signing.
2. **The document repeats 11 claims the RFC debate disproved** (OFDLocking/Fdatasync, heuristic_edges 8→2, refs_blob, DF>500, enrichment.db, `<1 ms` hooks and p99, WAL pinning, 250 KB/1k edges, audit ring). It also proposes about a dozen features that already ship (Apache-2.0, SLSA/cosign/SBOM, packaging, server.json, `ui export`, `explore`, `additionalContext`, `scip pull`, `indexers list`, offline mode, compact default). It was not written from the code.
3. **The Tier 3 container (`:ro` + `--network=none`) is wrong for its headline use case.** `run.go:435-500` mounts read-write and keeps the network because Maven and Gradle need both. As specified, JVM container indexing would fail.
4. **The agent-token claims are self-contradictory or inflated.**
   - deny→`additionalContext` sends the full file plus the outline, so tokens go up, not "preserved". PreToolUse support for it is unverified.
   - "10K+ tokens per turn" is really about 5.6k once per session vs `standard`, and `init` already defaults to compact (980 tokens).
5. **Benchmark and competitor claims are stated as results before measurement and contradict the repo's own data.**
   - Unverifiable or wrong competitor facts: star counts conflict, Graphify is dual MIT/Apache, the Serena GPL move is unconfirmed.
   - "Proving" `<1 ms` p99 and wins against named tools reverses the repo's anonymised policy.
   - It ignores GraphLume's measured 3-6× slower cold index.
   - The self-calibration plan rests on low-tier precision figures that disagree in the repo itself (66% vs 0-2.8%), and it has survivorship bias and determinism problems.
