# Final review: the Enterprise RFC and the Open-Source / SCIP / Performance Blueprint

Status: review outcome, 2026-12-02, branch `dev`. Not a design commitment. Nothing here is implemented.

> **Updated by research.** Each non-agree point was researched further. The solutions, and 23 facts that change rulings below, are in [solutions.md](solutions.md). The rulings changed include the stable-id key, the WAL cause, the token-in-URL guard, `internal/observe` and `THIRD_PARTY.md`. Where the two files differ, solutions.md wins.

**Inputs**
1. `graphlume_enterprise_architecture_engineering_rfc.md` (**the RFC**).
2. `graphlume_open_source_strategy_scip_ux_performance_blueprint.md` (**the blueprint**).

Both were checked against `docs/architecture-and-implementation.md` and the code.

**Method**
- Each document went through two independent reviewers over two rounds:
  - an **advocate**, who made the strongest honest case for each item;
  - a **skeptic**, who tried to break each item against the code, library sources, primary web sources and arithmetic.
- In round 2 each reviewer answered the other item by item, conceding or contesting.
- I made the final ruling on every remaining dispute after re-checking the deciding fact myself.

**Evidence files** (this directory)

| Review | Summary | Raw rounds |
|---|---|---|
| RFC | [README.md](README.md) | [advocate-r1](advocate-r1.md), [skeptic-r1](skeptic-r1.md), [advocate-r2](advocate-r2.md), [skeptic-r2](skeptic-r2.md) |
| Blueprint | this file, §3 | [bp-advocate-r1](bp-advocate-r1.md), [bp-skeptic-r1](bp-skeptic-r1.md), [bp-advocate-r2](bp-advocate-r2.md), [bp-skeptic-r2](bp-skeptic-r2.md) |

**How to read the verdicts**

| Verdict | Meaning |
|---|---|
| **AGREE** | Correct as written. Do it, or it is already true. |
| **AGREE WITH CHANGES** | The goal is right, but the mechanism, number or scope must change. The table gives the change. |
| **ALREADY SHIPS** | Correct, but it exists in the repo today. It is not new work, and launch copy must not present it as new. |
| **DEFER** | Possibly right, but not now. The table gives the trigger condition. |
| **DISAGREE** | Wrong or harmful as stated. The table gives the reason and evidence. |

`file:line` citations are relative to the repo root and were verified this session.

---

## 0. Corrections (2026-12-02)

A re-check of every rejection that rested on a factual claim, against primary sources. Opinions are now labelled as trade-offs, not as "impossible".

### 0.1 A rejection that was factually wrong

| Item | What we said | What is true | Corrected ruling |
|---|---|---|---|
| `sqlite.OFDLocking()`, `sqlite.Fdatasync()` | "Do not exist." | They exist. `OFDLocking` was added in modernc.org/sqlite **v1.58.0** (2026-09-01) and `Fdatasync` in **v1.62.0** (2026-11-07). Both are opt-in, process-wide and Linux-focused; macOS and Windows return an "unavailable" error. We checked only the pinned **v1.56.0** (`go.mod:36`), not upstream. Source: modernc-org/sqlite `CHANGELOG.md`, `ofd.go`, `fdatasync.go`. | **ADOPT after upgrading** to ≥ v1.62.0, pinning the matching `modernc.org/libc` (v1.80.1 at v1.62.0; we are on v1.74.4). Call `OFDLocking(true)` before the first open. Gate the upgrade on the full test suite, the equivalence digest and the plan-golden test, because v1.61-v1.64 change SQLite to 3.54.1 and change statement and BLOB behaviour. Keep the `os.Open` lint ban for macOS and Windows, and still fix the index swap under live readers (solutions.md F2). |

**Cause:** checking a pinned dependency and reporting the result as "does not exist". From now on, a claim that an API is missing names the version checked and also checks the latest upstream release.

### 0.2 Rejections that were overstated (now stated as trade-offs)

| Item | What we said | Corrected statement | Ruling |
|---|---|---|---|
| ≤ 250 KB WAL per 1k edges | "Arithmetically impossible." | Unrealistic when the targets are scattered: each edge touches up to ~7 index B-trees in different pages, about 8 MB worst case at 4 KiB pages. It is achievable when keys are clustered. It cannot be promised without a measurement. | Measure on pulse, then set the gate from the baseline. |
| `wal_autocheckpoint=0` during bulk | "Grows the WAL without bound." | It is bounded by the size of the bulk write, if an explicit checkpoint runs at the end and no reader pins the WAL. Cost: a WAL as large as the write, slower reads during the bulk, and disk spikes. | Acceptable for the cold full build only, with an explicit `wal_checkpoint(TRUNCATE)` after `CommitRun` plus `journal_size_limit`. Not for incremental work. |
| `enrichment.db` | "Loses negative proof." | It does so only in the RFC's design. A second DB could also store negative proof. The hard limit is verified in SQLite's docs: in WAL mode a transaction across ATTACHed files "continue[s] to be atomic within each individual database file" but not as a set. | Possible, at the price of a generation stamp and recovery logic for a torn cross-file commit. We prefer one DB plus a staging table (solutions.md §2.1), but this is a cost judgement, not impossibility. |
| Sub-ms hooks | "Process start is 20 ms." | That holds only for `command` hooks. The hooks reference documents `type: "mcp_tool"`, which calls a tool on a connected MCP server and is unavailable only for SessionStart and Setup. So a PreToolUse hook served by the running `graphlume serve` can avoid process start. | Pursue: an opt-in `mcp_tool` PreToolUse hook. Keep the content-hash check, not stat-only freshness. |
| Lock-free audit ring | "Drops lines." | `auditfile` also drops a line after a 500 ms lock wait (counted). Both designs drop under stress; the existing one is simpler and already cross-process safe. | Not needed, because the current design already meets the goal. Not because the idea is broken. |
| Built-in `snapshot push --to s3://` | "Unsigned egress." | It could be signed and explicitly opt-in. | Not a priority. Acceptable later as an opt-in command that signs what it uploads. |
| GoReleaser | "Churn." | A judgement: the current pipeline already signs, attests and ships SBOMs. | Not now. Revisit if the custom release scripts become a maintenance burden. |

### 0.3 Rejection facts re-verified as correct

| Claim | Evidence |
|---|---|
| 25 `INDEXED BY` sites on edge indexes (dst 14, src 7, evidence 3, conf 1) | grep over non-test `internal/`, 2026-12-02 |
| Cross-file transactions are not atomic in WAL | sqlite.org/lang_attach.html |
| `x/sync/semaphore` `Acquire(n)` with n > size waits until the context is done | `golang.org/x/sync@v0.12.0/semaphore/semaphore.go:62-66` |
| `slsa-github-generator` is "no longer actively maintained" | its README; last release v2.1.0, 2025-02-24 |
| Artifact attestations in private repos need GitHub Enterprise Cloud | docs.github.com, "Use artifact attestations" |
| `PreToolUse` `additionalContext` is added alongside the tool result (so it adds tokens) | code.claude.com/docs/en/hooks |
| 33 non-test files query `symbol_references` (we said 31) | grep, 2026-12-02 |

---

## 1. Bottom line

### 1.1 The RFC

- **I agree with the diagnosis.** The causes it names are all real:
  - passes that cannot resume;
  - over-approximated re-resolution;
  - non-atomic per-file writes (`internal/pipeline/incremental.go:444-470`);
  - an unfair single lock;
  - real security and CI leaks.
- **I disagree with where it puts the effort.**
  - Most of its design targets sub-millisecond reads: a RAM snapshot, RCU and a daemon.
  - Reads already answer in about 0.1 s and are not the bottleneck.
  - The stall agents actually see is the edit refresher holding a mutex across a 2 s lock wait, a sync re-index and a sync embed.
- **Two Sprint-1 items would break the product as written.**
  - Dropping the 5 edge indexes breaks 25 `INDEXED BY` queries.
  - `enrichment.db`, as designed, loses negative proof.
  - (`OFDLocking`/`Fdatasync` was listed here in error; see §0.)
- **It misses the root cause: stable symbol identity.** Every edit re-inserts the file's symbols under new AUTOINCREMENT ids (`internal/store/migrations/0001_schema.sql:126`). That drives:
  - fan-out;
  - write amplification;
  - proof loss.

### 1.2 The blueprint

- **It was not written from the code. About half of it is already true.**
- **It repeats 10 claims the RFC debate disproved, with no new evidence** (`OFDLocking`/`Fdatasync` was wrongly counted here; it is a valid item, see §0):
  - `heuristic_edges` 8→2;
  - `refs_blob`;
  - the DF>500 breaker;
  - `enrichment.db`;
  - sub-1 ms hooks and reads;
  - WAL pinned by readers;
  - ≤250 KB WAL per 1k edges;
  - the audit ring;
  - the 3-DB split;
  - the daemon-first order.
- **It proposes about a dozen features as new work that already ship:**
  - Apache-2.0;
  - SLSA provenance, cosign and SBOM;
  - Homebrew, Scoop, npm, PyPI, OCI, AUR, Nix and VS Code packages;
  - `server.json` publishing;
  - CI-once / pull-everywhere;
  - `explore`;
  - the compact profile;
  - `ui export` HTML;
  - `indexers list`;
  - offline mode;
  - safe Rust defaults.
- **Its useful new content is the open-source launch and SCIP-UX track.**
  - The debate found the **most serious issue in either document** there: pulled CI proof is unauthenticated and enters the `exact` tier (§3.2, item 1).

### 1.3 Combined verdict

| | RFC | Blueprint (new items) |
|---|---|---|
| Diagnosis / intent | AGREE | AGREE (open source, lower-friction SCIP, fewer tokens) |
| Storage / read-path prescription | Mostly DISAGREE | DISAGREE (repeated from the RFC) |
| Integrity, security, CI correctness | AGREE, with changes | n/a |
| Distribution / licence / launch | n/a | Mostly ALREADY SHIPS, with real gaps |
| SCIP UX | n/a | AGREE WITH CHANGES; one DISAGREE (Tier 3 container) |
| Token / UX claims | n/a | Numbers wrong; the hook proposal is DISAGREE as written |
| Roadmap order | DISAGREE (replace) | DISAGREE (replace) |

---

## 2. RFC: where I agree and where I don't

Full item tables with the best versions are in [README.md §2](README.md). This is the agree/disagree view with the reason for each.

### 2.1 AGREE

| Item | Reason | Evidence |
|---|---|---|
| Diagnosis: a coupling failure, not a SQLite ceiling | Every root-cause row except #4 and #6 reproduces in code. | README §2.2 |
| Root cause 1: non-resumable passes | The whole pass is lost when the cap or backstop fires. | `internal/cli/autoindex.go:119-134` |
| Root cause 5: non-atomic per-file writes | Separate transactions per write step; a crash leaves half-written files. | `incremental.go:444-470` |
| Root cause 7: security and CI leaks | Each sub-claim reproduced. | README §2.4-2.5 |
| A1: one transaction per file | Correct. A one-line stop-gap exists today: write `content_hash=''` first, because an empty hash is never trusted. | `internal/acquire/fs/trust.go:105-108` |
| B1: redact signatures and docs | Correct, **plus** a migration, because existing indexes already hold the secrets on disk. | README §2.4 |
| B2, B3, B5 (contained reads, `workspace.yaml` traversal, per-language build consent) | Correct as written. | README §2.4 |
| C1: policy and SARIF fail on low-confidence edges | Verified: both pass `ConfidenceLow`. | `internal/cli/policy.go:212`, `internal/cli/ci.go:91` |
| C3, C5 (`tests` floor, typed `ResolutionReason`, `prior_detail`) | Correct. | README §2.5 |
| E1-E3 (lifecycle, CLI drift, blind `status`) | Correct, and none of them needs a daemon. | README §2.6 |
| `resolve_queue`, `dirty_files` as a hint | A durable progress unit is the right primitive. | README §2.7 |

### 2.2 AGREE WITH CHANGES

| Item | What I change | Why |
|---|---|---|
| A2: Resolve before `CommitRun` | The order is `RestoreDeferred` → `Resolve(staging)` → `CommitRun`. | Resolver queries name the deferred indexes in `INDEXED BY`. |
| A3: orphaned client-call bindings | The premise is wrong; the fix is useful. | `BindClientCalls` already re-binds every row in every `Resolve` (`internal/pipeline/resolve.go:338`). The real problems are the crash window and the O(all rows) cost per round. |
| A4: unlocked writers | Use `_txlock=immediate` **only on a 1-connection writer pool**. | The setting is connector-wide; on the shared pool, read transactions would take the write lock. |
| A5: slicing and backlog | `resolve_queue` written in the same transaction as the reset; a per-language extractor version per file. | The current binary producer version re-parses everything on every upgrade. |
| A6: read-only opens | No `unix.Access`; detect a read-only **volume** instead. | Must work on Windows; never write a probe file. |
| B4: SCIP cache poisoning | Relocate the cache to `os.UserCacheDir()`, or use an HMAC. | A SHA-256 in an attacker-committed `.key` proves nothing. |
| B6: HTTP hardening | No server-wide `WriteTimeout`. | It would cut MCP SSE streams; use per-request deadlines. |
| B7: parser supply chain | Scope down to a CGO differential job; remove `init()` Setenv. | The seam already exists. |
| C2: LSP fallbacks stamped exact | **Widen** to SCIP reattribution as well. | `scipimport/import.go:779-839` also stamps exact on a location-to-symbol mapping. |
| C4: BFS provenance | Four floor passes, O(4·(V+E)). | Deterministic; both reviewers accepted it. |
| C6: `CHECK(source<>'')`; scope `CheckGoTypes` | Use a trigger instead of a CHECK. The go/types scope = dirty + reverse importers + **interface-intersecting** packages. | A CHECK needs a table rebuild. Go's structural interfaces make importer-only scoping unsound. |
| D1: over-approximated re-resolution | Replace with the per-scope crossing rule (README §4). | — |
| Enqueue < 200 µs, single writer ≤ 200 ms | Restate as measured p99 with adaptive batches. | A hook cannot beat process start (~20 ms, measured). |
| H3 pragmas | **Add `journal_size_limit=64 MiB`.** | It is not set anywhere (verified by grep). This is the real cause of the 200 MB WAL. |
| H4: `busy_timeout=250` | Short timeouts only for the hook and refresher. | Bulk writers need to wait. |
| §5.4 cost model and tiers | Add the resolve term; choose by argmin cost with hysteresis. | The fixed thresholds leave gaps. |
| E4: governor | Slot lock files, not a daemon. | Works for every process. |
| G1-G5 gates | Reword; **equivalence (incremental == full) is the primary gate.** | A fan-out ratio gate rewards unsound skipping. |

### 2.3 DEFER

| Item | Trigger to revisit | Why not now |
|---|---|---|
| RAM snapshot / sub-ms reads | Measured read targets still fail after steps 1-9 of §4. | Reads are not the bottleneck. If needed, use an mmap CSR file, not a heap snapshot. |
| CoW delta overlay | After stable ids. | The delta grows with fan-out, not edit size. |
| Per-user daemon | Last phase, behind a flag. | It adds a second source of truth and execution mode. First step: elect one writer per repo with a flock lease, with no proxying. |
| Generation files / manifest swap | Only if the flip plus chunked reclaim is still too slow. | Every reader opens `index.db` by path. |
| Shadow repack | After the per-language extractor version. | Any new binary re-parses everything today. |

### 2.4 DISAGREE

| Item | Reason | Evidence |
|---|---|---|
| ~~`sqlite.OFDLocking()`, `sqlite.Fdatasync()`~~ | **Withdrawn, see §0.** They exist since v1.58.0 / v1.62.0. | modernc-org/sqlite CHANGELOG |
| Drop 5 edge indexes | 25 `INDEXED BY` sites (dst 14, src 7, evidence 3, conf 1), plus FK cascades. | grep over non-test `internal/` |
| 3-DB split / `enrichment.db` / `proven_edges` | Cross-file transactions are not atomic. Negative proof (withdrawn calls) is lost, so wrong callers come back. There is no stable symbol key to join on. | README §2.7 |
| `heuristic_edges` (2 B-trees) | Drops evidence, source and detail. Ownership is by evidence file, not source file. | README §2.7 |
| `refs_blob` | 31 files query references with SQL and mutate them row by row. | README §2.7 |
| `unresolved_refs` | The breaker must see resolved refs too (a 1→2 crossing). The existing covering index already serves this. | `idx_refs_name_binding` |
| `files` table rewrite | Drops run scoping and AUTOINCREMENT. | README §2.7 |
| Layer A: "body edits invalidate nothing" | False while ids churn on every `ReplaceFile`. | `0001_schema.sql:126` |
| Layer C: DF > 500 breaker | Leaves known-wrong edges in place. Replaced by the per-scope definition-count crossing of `MaxCandidates=8`. | README §4 |
| `wal_autocheckpoint=0` during bulk | The WAL grows without bound. | README §2.7 H5 |
| Sub-ms hooks via stat and a dirty set | Process start is 20 ms. Stat is a downgrade from today's hash check. | `hookindex.go:161` |
| Lock-free audit ring | Drops lines. Shared `O_APPEND` blocks rotation on Windows. Use one file per process. | README §2.7 |
| Root cause 4: "long readers pin the WAL" | `serve` has no long read transactions. The cause is the missing `journal_size_limit`. | grep |
| Root cause 6: starvation **causes** 6.9% proof | The mechanism is right; the causation is unproven. Indexers run outside the lock, and coverage also depends on which indexers are installed. | README §2.2 |
| Targets table as written | Several fail arithmetic (80 MB idle vs ~87 MB live) or contradict each other. Replace with baseline → target. | README §2.9 |
| Four-sprint plan | Ships the rejected storage work first. | §4 below |

### 2.5 What the RFC misses

The full list is in README §6 (M1-M21). The ones that change the plan:
- **M1 Stable symbol identity.** Key = `(fqn, kind, owner, SymbolSignature.Key())`.
- **M2 Equivalence is not a gate.**
- **M3 There is no measurement phase.**
- **M4 Any binary upgrade re-parses every file.**
- **M8 `SymbolSignature` omits `Private` and `Trait`, which the resolver reads.**
  - Evidence: `internal/registry/reresolve.go:36-43` vs `internal/resolve/infer/resolver.go:2294-2297`.
  - This is likely a live equivalence bug. It is deliberately not fixed in this pass ("Not now").
- **M9 The 1,000-row candidate window is order-dependent.** See `internal/registry/candidates.go:51`.
- **M11 `journal_size_limit` is never set.**

---

## 3. Blueprint: where I agree and where I don't

### 3.1 Repeated from the RFC: DISAGREE, no new argument

These are settled in §2 and README; the blueprint adds no new evidence.

| Blueprint claim | Ruling | Where settled |
|---|---|---|
| `OFDLocking()` + `Fdatasync()` | **AGREE after upgrading modernc** (corrected, §0) | §0 |
| `heuristic_edges` 8→2 B-trees, `refs_blob` zstd, `page_size=8192` | DISAGREE | §2.4 |
| 3-DB split, `enrichment.db`, `fts.db` | DISAGREE. The new argument (that enrichment.db enables streaming and pulled proof) fails: both work without it (§3.3). | §2.4 |
| `enrichment.db` keyed by `(path, content_hash, symbol_key)` for pull | DISAGREE. `scip pull` already matches per-file content hash, which is the sound form of this idea. | `internal/pipeline/compilerpull.go:6-19` |
| `interface_hash`, `file_imports`, DF > 500 | DISAGREE; replaced by stable ids and per-scope crossing | §2.4 |
| WAL ≤ 32 MB via RAM reads, TRUNCATE every 16 MiB | DISAGREE; use `journal_size_limit=64 MiB` | §2.2 H3 |
| ≤ 250 KB WAL per 1k edges | DISAGREE: arithmetically impossible (~8 MB worst case) | README §2.9 G3 |
| Daemon, `atomic.Pointer[RepoSnapshot]`, CoW CSR, ≤ 1 ms reads | DEFER to the last phase | §2.3 |
| `dirtyPathSet` stat hooks < 1 ms | DISAGREE | §2.4 |
| Lock-free audit ring | DISAGREE | §2.4 |
| ≤ 80 MB idle / ≤ 512 MB indexing / ≤ 500 MB disk | DISAGREE; use baseline → target | §2.4 |
| Single-transaction `ReplaceFile`; Resolve before `CommitRun` | AGREE (A1, A2) | §2.1-2.2 |
| Writer/reader pools; `busy_timeout` 250 ms | AGREE WITH CHANGES (H1, H4) | §2.2 |
| Byte-weighted 64 MiB parse semaphore | ALREADY SHIPS: `pipeline/budget.go`. Never use `x/sync/semaphore` with n > size; it blocks forever. | README §2.7 |
| LSP exact laundering, SARIF, `tests` floor, typed reason | AGREE (C1-C5) | §2.1 |
| Per-language consent `AllowedBuildLangs` | AGREE (B5), plus the new "[c] CI-only" option (§3.3) | §2.1 |
| `observe.Init` OTLP | AGREE WITH CHANGES: opt-in, content-free attributes, **or delete `internal/observe`**. It has no callers, and it accounts for most of the unknown licences (§3.2, item 7). | — |

### 3.2 New items: AGREE or AGREE WITH CHANGES (ranked by value)

**1. CI-once, pull-everywhere: ALREADY SHIPS, but its trust model is broken. This is the most serious finding of both reviews.**
- **What I agree with.** Compute proof once in CI and pull it everywhere. It exists three ways:
  - `scip pull` (`internal/cli/scip_pull.go:45-65`);
  - `index pull` (`internal/cli/index_artifact.go:309-333`);
  - `snapshot pack/pull` (`internal/cli/snapshot.go`).
- **What I disagree with.** The blueprint makes pulling the default with no trust model.
- **What the code does today:**
  - `findArtifact` filters only on artifact name and `head_sha`.
  - An **empty `head_sha` passes** (`index_artifact.go:664`: `if x.WorkflowRun.HeadSHA != "" && !strings.EqualFold(...)`).
  - Event, branch, workflow path and conclusion are never decoded (`:391-393`).
  - The newest `CreatedAt` wins (`:671`).
  - It falls back to older commits (`:562-577`).
  - Pulled edges become `exact`, so a forged artifact from any workflow that can upload to the repo plants exact-tier false edges into impact, tests, policy and SARIF.
- **Fix, in order:**
  1. Fail closed on an empty `head_sha`. This is a one-line change.
  2. Fetch the run. Accept the artifact only when:
     - the event is `push` (or `schedule`/`workflow_dispatch`) on the default branch;
     - `conclusion=success`;
     - the workflow path equals a pinned file.
  3. Add `actions/attest-build-provenance` in `action.yml`. On pull, run `gh attestation verify --repo … --signer-workflow …`. Use `--require-attestation` now, and make it the default later.
  4. Tag edges with provenance (`compiler-pulled`, run id), so `--min-confidence exact` and SARIF can tell local from pulled proof.
  5. Never auto-pull PR artifacts. Treat `snapshot pull --from FILE` as "pulled, unverified".
  6. Key pulled proof on the indexer name and version plus build config (tags, cfgs, defines, tsconfig hash), not only on the file hash.
- **Keep the core network-free.** For non-GitHub transports, users run `snapshot pack` and then their own `aws s3 cp` / `oras push`, with `pull --from`. **DISAGREE with a built-in `snapshot push --to s3://`.**

**2. Hermetic managed toolchains: AGREE WITH CHANGES.**
- **What I agree with:**
  - the goal;
  - the move to `os.UserCacheDir()/graphlume/toolchains/<indexer>@<ver>/`.
- **The real gap is that the npm channel verifies only the top tarball.** The code says the dependencies "are not" checked, "with no lockfile and no digest of ours" (`internal/indexer/provision.go:36-44,56-60`).
- **Fix:**
  - Ship an embedded `package.json` and `package-lock.json` per npm indexer.
  - Install with `npm ci --ignore-scripts` into a per-indexer directory. `npm ci` cannot do `--global`, so `LookPath`/`locateInstalled` must change.
  - Regenerate the lockfile in the pin-bump PR with a transitive diff.
  - Add a cross-OS smoke test, because `--ignore-scripts` may break packages that fetch binaries in `postinstall`.
  - Pin Node, or state the supported range.

**3. Per-language consent plus a "[c] CI-only" option: AGREE.**
- The prompt offers `[y] once`, `[a] always for <lang> here` (user config), `[c] CI only` (prints the Action snippet) and `[N]`.
- The org policy file can only restrict.
- Fixes the existing Java-consent-unblocks-all bug (`enrich.go:247`, B5).

**4. SLSA / signed releases: ALREADY SHIPS. AGREE WITH CHANGES on the claim and the verification.**
- Already in `release.yml`:
  - `attest-build-provenance` (:238, :302, :311);
  - cosign (:285-295);
  - CycloneDX SBOM (:271-283).
- **Disagree with any "SLSA L3" wording.** Say "signed provenance (SLSA Build L2)".
- **Gap:** `install.sh`/`install.ps1` check only `SHA256SUMS` (`install.sh:104-114`). They should verify the cosign bundle or the `gh attestation` when those tools are present, and otherwise print that provenance was not checked.

**5. `doctor --indexers` table: AGREE WITH CHANGES.**
- **Extend `indexers list`** rather than add a new `doctor` flag. It already does pure inspection (`internal/cli/indexers.go:43-60`).
- Add these columns:
  - `Files`;
  - `Proof %` (from `CompilerCoverage`, stating whether Go is measured by edge detail);
  - `Fix` (an exact command).
- Add `--json` and `--strict`.
- **Disagree with auto-fix.** No auto-running of repo builds.
- Add `rustup which rust-analyzer` discovery with `RUSTUP_AUTO_INSTALL=0` (AGREE, small).

**6. Air-gap and corporate proxy: AGREE WITH CHANGES.**
- **Inherit before inventing flags.** The provisioning subprocesses already honour:
  - `.npmrc`;
  - `GOPROXY`;
  - `SSL_CERT_FILE`;
  - docker mirrors.
- `goEnv` must keep refusing checksum-disabling variables (`provision.go:24-29`).
- The standalone channel's HTTP client must honour `HTTPS_PROXY`.
- **New and worth it:** `indexers bundle --out pack.tar.gz` and `install --from pack.tar.gz`.
  - Verify against the same pins as `indexers pins`.
  - Each tool's licence goes inside.
  - Use `.tar.gz` rather than `.zst`, to avoid a new dependency.

**7. "100% open source": licence hygiene. AGREE WITH CHANGES (the blueprint omits it).**
- `LICENSE` (Apache-2.0) and `NOTICE` already ship.
- **`THIRD_PARTY.md` is not launch-ready:**
  - It claims "every module below is compiled into the released binary", but it lists test-only modules (testify, go-cmp, rapid) and cgo tree-sitter grammars that a `CGO_ENABLED=0` build does not link.
  - About 31 rows say "unknown", mostly from the otel/grpc/envoy tree.
  - The MPL-2.0 modules (filepath-securejoin, hashicorp/golang-lru) need their notice honoured.
- **Fix:**
  - Generate the file from `go version -m` on each release binary.
  - Fail the release on an unknown or non-allowlisted licence.
  - Ship the file in the archives.
  - Give container images their own notice (a JDK image is GPLv2+CE).
  - Add AUTHORS and a trademark note.

**8. DCO, no CLA: AGREE WITH CHANGES.**
- The DCO itself is right. The public repo is a generated mirror (`scripts/publish.sh:45-73` rewrites the module path), so contributions need a documented inbound path:
  - accept the PR on public;
  - `git am` it into private, preserving author and `Signed-off-by`;
  - run the DCO check on public only.
- **This needs your decision before it is announced.** The single-author rule in my notes applies to my own commits, not to contributors'.

**9. `server.json` / MCP Registry: ALREADY SHIPS. AGREE WITH CHANGES.**
- The `mcp-registry` job (`release.yml:744-805`) stamps the version from the tag, logs in with GitHub OIDC, and skips versions already listed.
- **Gaps:**
  - The committed file says `1.0.0` with private-owner URLs. Under the single-v1.1.0 rule, the template should read 1.1.0.
  - There is no CI check that the stamped version equals the tag.
  - The OCI entry needs an index to exist, so add a first-run "no index yet" answer.

**10. Distribution channels: ALREADY SHIPS.**
- Homebrew, Scoop, npm, PyPI, OCI, AUR, Nix, Linux packages and VS Code all exist, plus a curl installer.
- **Gap:** `packaging/winget/` exists but has **no release job**. Add `wingetcreate update`.
- **DISAGREE with migrating to GoReleaser.** The current pipeline already signs, attests and produces SBOMs; migrating is churn with regression risk.

**11. Self-calibrating resolver: AGREE WITH CHANGES (offline only).**
- **DISAGREE with runtime per-repo demotion:**
  - it breaks determinism (the same code gets different tiers on different machines);
  - users cannot reproduce an answer;
  - rules measured on Go and TypeScript would bias languages with no compiler.
- **AGREE with an offline, versioned table compiled into each release, under these conditions:**
  1. Score from a **pre-withdrawal** snapshot.
     - `proof.Apply` and `WithdrawContradictedCalls` delete contradicted edges (`compilerindex.go:573-586`, `scipimport/import.go:992-1007`).
     - Scoring the survivors makes the worst rules look best.
     - Count each withdrawn edge as a false positive.
  2. Key on `(language, rule)` through the typed `ResolutionReason` (C5 first). A free-text `detail` string orphans rows when it is renamed.
  3. Use a Wilson lower bound with n ≥ ~200 per cell; below that, the tier does not change.
  4. Languages with no compiler oracle are capped at a conservative tier and marked "uncalibrated".
  5. List tier changes in CHANGELOG, and give the equivalence gate a carve-out for table-driven tier changes.
- **First reconcile the repo's two low-tier figures.**
  - `BENCHMARKS.md:38-46`: **66%**, hand-judged, 14 languages, 280 edges.
  - `docs/accuracy.md:27-31,102`: **0-2.8%**, compiler-judged, 3 languages, 218 edges.
  - Both are true for their populations. The docs must state judge, population and n, and never quote 66% as precision in marketing.
- **Wrong citation:** the blueprint's `guided.go:407` points at nothing; `internal/registry/guided.go` has 143 lines.

**12. Package-scoped go/types via cached export data: AGREE WITH CHANGES, after measurement.**
- **AGREE with the mechanism:**
  - `golang.org/x/tools/go/gcexportdata` is pure Go and CGO-free;
  - it is already in `go.sum` (v0.52.0), so it adds code to the binary but no new module to the graph;
  - do not use `go list -export`, which needs the toolchain.
- **DISAGREE with the blueprint's cache key.** It must also include:
  - GOOS/GOARCH;
  - build tags (the hash of the files *selected* under the build context);
  - the `go` directive language version;
  - the x/tools version;
  - GraphLume's `strip.go` version;
  - cgo handling.
- An incomplete key produces confidently wrong `exact` edges. Gate it with an **equivalence test** (cached == cold, byte-identical edges), run on at least one multi-GOOS repo.
- **"~15 s → < 1 s" is unproven.** The measured baseline is 12.8 s (`incremental.go:503-506`). Report p50 and p95 over a real edit trace.

**13. Streaming partial proof: AGREE WITH CHANGES; it needs design before code.**
- **AGREE:**
  - proof should climb per project rather than jump at the end;
  - no `enrichment.db` is needed.
- **DISAGREE that it is "just a scheduling change".** Foreground enrichment already streams under one long lock. Background enrichment imports nothing until all indexers exit, on purpose (`compilerindex.go:433-438`). Releasing the lock between projects breaks three invariants:
  1. `SharedTables` must not be shared across a write of symbols (`import.go:526-528`).
  2. `MarkScope` must not be shared across other writes either (`:270-271`).
  3. `proof.Apply`, `WithdrawContradictedCalls` and `PruneFileCallers` run once, at the end. Readers would see exact edges **next to** the heuristic edges the compiler contradicts.
- **Acceptable version:** in each short lock:
  - import the project;
  - apply and withdraw, scoped to the files that project checked;
  - reload the shared tables when a symbols-generation counter moved.

  Then run a final whole-run withdraw pass, gated on an equivalence test: streamed == batch.

**14. Staging `tsconfig.json`/`pyrightconfig.json` outside the tree: AGREE WITH CHANGES.**
- **Fact:** GraphLume **does** write into the tree today. `stagePythonConfigs` creates `pyrightconfig.json` (`compilerindex.go:646-686`); `.vue.ts` mirrors and inferred tsconfigs are staged too. A ledger cleans up only unchanged files (`pipeline/staging.go:12-27`).
- **DISAGREE with promising "never writes untracked files".** Relocating the configs changes `rootDir`, document paths and pyright `executionEnvironments`. Vue mirrors must sit beside the sources.
- **Do:**
  - prototype the relocation and require identical SCIP document paths;
  - add crash cleanup (a marker file plus a startup sweep).
- **Honest claim:** "never leaves untracked files behind".

**15. Public benchmark `graphlume-bench`: AGREE WITH CHANGES.**
- Package the existing harness (`scripts/bench/*`, `benchmarks/run_agent_eval.sh`, `scripts/compare`) as a directory plus a Dockerfile, not a new framework.
- **DISAGREE with these parts of the blueprint's framing:**
  - "proving" < 1 ms and < 15 s (those are unbuilt targets);
  - including pulse (a private repo);
  - naming competitors (the repo anonymises them as "Other tool A/B").
- **Required:**
  - pre-registered metrics;
  - public repos only;
  - losing rows included (GraphLume's cold index is 3-6× slower than tool A);
  - SWE-bench token and dollar claims with model, n, date and variance.

**16. Launch positioning, "the default permissive, zero-egress standard": AGREE WITH CHANGES.**
- Back "zero-egress" with an **egress inventory** (every network path and its opt-in: gh pull, provisioning, npm, docker, serve) and a release-gate test: an offline index of a fixture that fails on any connect. `scripts/verify-zero-egress.sh` exists; promote it to a gate.
- Positioning that is true today:
  - compiler-proven edges marked separately from guesses;
  - confidence-gated CI;
  - signed releases with provenance and SBOMs;
  - local-only;
  - Apache-2.0.
- **Do not claim:** sub-ms reads, pulled-proof convenience before item 1 lands, or L3.

**17. Competitor matrix: AGREE on the facts, DISAGREE with the claims built on them.**

Facts from the GitHub API and LICENSE files, 2026-12-02:

| Tool | Repo | Stars | Licence |
|---|---|---|---|
| CodeGraph | colbymchenry/codegraph (assumed; the blueprint names no repo) | 79,424 | MIT |
| codebase-memory-mcp | DeusData/codebase-memory-mcp | 49,505 | MIT |
| Graphify | Graphify-Labs/graphify | 156,182 | API and README badge say Apache-2.0. The repo **also ships `LICENSE-MIT`**; the terms of the dual are not stated. |
| Serena | oraios/serena | 31,904 | GPL-3.0-or-later application, MIT SolidLSP. LICENSE history: MIT on 2025-05-01, GPL **on 2026-09-06**. |
| GitNexus | abhigyanpatwari/GitNexus | 49,026 | PolyForm Noncommercial 1.0.0. Not OSI open source. The API reports NOASSERTION. |
| Repowise | repowise-dev/repowise | 8,437 | AGPL-3.0 |

- The blueprint's star counts are 5-18% stale-low, not inflated.
- **Disagree:**
  - The "weakness" column is unsourced.
  - "GPL/AGPL block enterprise adoption" is overstated: they restrict redistribution and network service, not internal local use.
  - Every number must carry its date and repo.
  - Keep competitors anonymised in performance tables; do not publish this matrix as marketing.

**18. Composite `explore` under 1 ms: ALREADY SHIPS; DISAGREE with the latency.**
- `internal/mcp/explore.go:29-34` exists.
- Drop "< 1 ms": a tool call goes through stdio JSON-RPC and several SQL reads.

**19. Double file reads on a full build: AGREE.** Fold it into B2: hash the bytes that were parsed.

### 3.3 DISAGREE (new blueprint items)

| Item | Reason | Evidence | What to do instead |
|---|---|---|---|
| **Tier 3 container with `:ro` source and `--network=none`** | Breaks the headline JVM case. The repo is mounted read-write on purpose, "because Maven and Gradle write target/ and .gradle/", and dependency resolution needs the network. | `internal/indexer/run.go:435-500` (comment at :443-446) | Read-only source plus a tmpfs/volume for outputs. `--network=none` only with a pre-seeded `.m2`/Gradle cache volume. State it plainly. Defer Apple Container until Docker/Podman parity is tested. |
| **PreToolUse hooks: switch the default from `deny` to `additionalContext`** | Self-contradictory. The Read then proceeds **and** the outline is added, so tokens go **up**, not "preserved". | Claude Code hooks reference (code.claude.com/docs/en/hooks): `additionalContext` is added "alongside the tool result" | Keep `deny` + outline as the default: the agent then retries with an informed offset (the guard skips reads that already have `offset`/`limit`/`pages`, `hookrouter/router.go:287`). See the next row. |
| **Ranged-read rewrite with `updatedInput`** (the advocate's alternative) | Valid mechanism, **not a default**: (1) the hook sees only `file_path`, so the range is "the first N lines" (imports and licence header); (2) an agent that thinks it read the whole file can **write back a truncated file**; (3) pairing with `"allow"` skips the user's permission prompt, which is privilege escalation. | `hookrouter/types.go:90-94` (`rewrite()` sets no permissionDecision, correctly) | Opt-in experiment only: no `permissionDecision`, only when a target symbol is known from a prior `explore`/`symbol` answer. Promote only if `benchmarks/run_agent_eval.sh` shows fewer turns, equal success and zero truncating writes. |
| **"Compact saves 10K+ tokens per turn"** | Wrong number. Compact ≈ 980 tokens vs standard ≈ 6.6k (`profilebudget_test.go:15`): about **5.6k once per session**, and prompt-cached. `init` already defaults to compact (`init.go:407`). | `BENCHMARKS.md`; `config/config.go:105`; `setup.go:27`; `init.go:407` | The real bug is that **three defaults disagree** (minimal / standard / compact). Unify them on one `DefaultProfile` constant with a test, and pick compact or minimal from the agent eval (task success plus total tokens). |
| **500-row multi-value `INSERT`s** | DEFER. They would break per-file SAVEPOINT rollback, and no profile shows insert overhead matters. | `writer.go:353-415` | Only after a profile, with per-file rollback preserved. |
| **MCP OAuth 2.1 HTTP mode** | DEFER. A large security surface for a local-first tool with no remote deployment story. `serve --http` already has named, scoped, expiring tokens. | `internal/cli/serve_http.go` | When a team server becomes supported: be an OAuth **resource server** against the org IdP, never an authorization server. **Do now instead:** refuse the `/mcp/<token>` URL-path form off loopback. Team mode already refuses it (`:239-241`); single-user mode accepts it (`:252-253`), leaking the token into proxy logs and Referer headers. |
| **`export --html`** as new work | ALREADY SHIPS as `ui export`. | `internal/cli/ui_export.go:98-99` | Add to `ui export`: aggregate by default, tier on every edge, `low` excluded, a `--redact-paths` notice. |
| **"Pulse stuck at 6.9% because of lock starvation"** | Unproven (same as RFC row 6). | — | Measure `enrich.log` busy counts and per-language coverage first. |
| **GoReleaser migration**, **`snapshot push --to s3://`** | Churn with regression risk, and new egress without signing. | `release.yml` | Keep the current pipeline; users move files with their own tools. |
| **Phase 1-3 roadmap** | Phase 1.3 bundles the rejected storage work; Phase 3.1 "adopt Apache-2.0" is already done. | — | §4 below. |

### 3.4 What the blueprint misses

| # | Missing point | Proposed solution |
|---|---|---|
| B-M1 | Authenticity of pulled proof | §3.2, item 1 |
| B-M2 | Provenance metadata on edges (local compiler vs pulled compiler vs heuristic) | `source`/provenance column surfaced in MCP answers, `--min-confidence`, policy and SARIF |
| B-M3 | Licence hygiene of shipped artifacts | §3.2, item 7 |
| B-M4 | Contribution inbound path through the generated mirror | §3.2, item 8 |
| B-M5 | Release-version coherence (`server.json` at 1.0.0 vs the v1.1.0 rule) | §3.2, item 9 |
| B-M6 | Cold-index speed is GraphLume's measured weakness (3-6×) | Say it in launch material before an independent benchmark does |
| B-M7 | Equivalence gate for every incremental optimisation (go/types cache, streaming, staging, multi-row INSERT) | Same oracle as RFC step 1 |
| B-M8 | The two low-tier precision figures contradict each other | §3.2, item 11 |
| B-M9 | Token-in-URL in single-user `serve --http` | §3.3, OAuth row |
| B-M10 | Pins go stale | A scheduled workflow that checks upstream releases and opens a PR with new digests **and** the regenerated npm lockfile diff |
| B-M11 | Windows parity of the SCIP ladder | A `windows-latest` job in `weekly.yml` running `indexers list`/`install`/`enrich` for TS, Python and Rust |
| B-M12 | Security disclosure route and response window for a public launch | Verify that `.github/SECURITY.md` names GitHub private vulnerability reporting and an SLA |
| B-M13 | Usage signals without telemetry | Download counts plus an opt-in `graphlume feedback` that opens a pre-filled issue. Never phone home. |
| B-M14 | Future symbol-edit tools exposed through `compact` | Write actions need profile `standard`+ and an explicit `allow_writes`. Out of launch scope. |

---

## 4. Resolved disputes (both reviews)

The RFC disputes are in [README §3](README.md). The blueprint disputes:

| Dispute | Advocate | Skeptic | Ruling and reason |
|---|---|---|---|
| Graphify licence | r2: dual (the repo ships `LICENSE-MIT`) | r2: Apache-2.0 only | **Both partly right.** Re-checked: the repo contains `LICENSE` (Apache-2.0) **and** `LICENSE-MIT`; the API and README badge say Apache-2.0. Write "Apache-2.0 (also ships an MIT file)". |
| Serena "moved to GPL" | r2: say "is", the date is unverified | r2: confirmed and dated | **Skeptic.** Re-checked the LICENSE commit history: MIT on 2025-05-01, component GPL-3.0-or-later on 2026-09-06. |
| Hooks default | r2: `updatedInput` range rewrite + `additionalContext` as the default | Keep deny + outline; the rewrite is opt-in, without `allow` | **Skeptic.** The hook cannot know the right range, and silent narrowing risks truncating writes. |
| Streaming proof | r1: "a scheduling change" | Breaks SharedTables, MarkScope and the end-of-pass withdraw | **Skeptic** (the advocate conceded the shape in r2): per-project apply/withdraw in each lock, plus an equivalence gate. |
| go/types cache key | Go version + path + files + import keys | Plus GOOS/ARCH, tags, the go directive, x/tools, strip version, cgo | **Skeptic** (conceded). |
| `export --html` exists? | r1: no | Yes, `ui export` | **Skeptic** (conceded; verified at `ui_export.go:98-99`). |
| `server.json` stale? | It is stamped at release | r1: stale | **Advocate on the mechanism** (stamped by the release job, published via OIDC). The template should still read 1.1.0, and CI should check it. |
| Winget | Manifests, no job | r1: exists | **Advocate.** No release job. |
| Pulled-proof severity | r1: "unverified" | Highest severity | **Skeptic** (conceded): fail-open at `index_artifact.go:664`. |
| Token in URL path | Narrower: team mode already refuses it | Exposure | **Both.** Single-user mode only; refuse it off loopback. |
| Runtime vs offline calibration | Offline table | Survivorship, n, oracle-less languages | **Advocate's shape with the skeptic's three conditions.** |

---

## 5. Merged final plan

Two tracks run in parallel. The engineering track is the README §5 order, unchanged by the blueprint. The launch track is the blueprint's genuinely new work, and none of it depends on storage changes.

### 5.1 Engineering track (RFC)

Each step is gated on the step-1 oracle.

1. **Measure and build the oracle.**
   - Pulse baseline: trace phases, dbstat, transaction p99, `enrich.log` busy counts.
   - Extend the digest to reference outcomes.
   - Equivalence tests with `Root` set, replayed over git history.
   - The `GRAPHLUME_CRASHPOINT` crash harness.
   - Golden fixtures.
2. **Write-path atomicity and lock hygiene.**
   - `content_hash=''` stop-gap, then a single-transaction `ApplyFile`.
   - `RestoreDeferred` → `Resolve` → `CommitRun`; watch bulk resolves.
   - Writer pool with `_txlock=immediate`; locks in the unlocked writers.
   - **`journal_size_limit`.**
3. **Security and CI correctness.**
   - B1 plus a redaction migration; B2-B6.
   - C1; C2 widened to SCIP; C3; C5.
4. **Durable, honest progress.**
   - `resolve_queue` in the reset transaction.
   - Per-language extractor version.
   - `status` shows partial and remaining work.
5. **Freshness off the request path.**
   - Async single-flight refresher with backoff.
   - One flock-elected writer per repo.
6. **Stable symbol identity**, with the complete `SymbolSignature` (adds `Private`/`Trait`, with a failing test first).
7. **Sound bounded selection** (per-scope crossing, locality, fact-family hashes), behind a flag, with `doctor --engine`.
   - Package-scoped go/types export-data cache belongs here, with the complete key and an equivalence test.
8. **Write amplification.** Edge-index merge after the `INDEXED BY` rewrite; FTS slimming after dbstat.
9. **Fair scheduling and cheap publish.**
   - Ticketed hand-off; enrichment in P1 chunks.
   - Slot-file governor; per-process audit files.
   - Staging precompute, flip, chunked reclaim.
   - Streaming per-project proof belongs here, once the hand-off exists.
10. **Only if measured targets still fail:** generation files, an mmap CSR, a daemon behind a flag.

### 5.2 Launch track (blueprint), in priority order

1. **Authenticate pulled proof.**
   - Fail closed on an empty `head_sha`.
   - Check event, branch, pinned workflow and success.
   - Attest in `action.yml`, verify on pull.
   - Provenance on edges.
   - Never auto-pull PR artifacts.
   - Key on indexer version and build config.

   **Do this before any launch copy mentions pulling.**
2. **Refuse `/mcp/<token>` off loopback.** One guard plus a test.
3. **Licence hygiene.**
   - `THIRD_PARTY.md` generated from `go version -m`; the release fails on unknown licences.
   - Delete or opt-in `internal/observe`.
   - Per-image notices; AUTHORS; a trademark note.
4. **npm transitive verification.** Embedded lockfile, `npm ci --ignore-scripts`, toolchains in `os.UserCacheDir()`, a cross-OS smoke test.
5. **Per-language consent with "[c] CI-only"** (merges with RFC B5).
6. **Release coherence.**
   - `server.json` template at 1.1.0 plus a version==tag check.
   - Installer provenance verification.
   - A winget job.
   - "SLSA Build L2" wording.
7. **`indexers list` with Files / Proof % / Fix / `--json` / `--strict`**, plus `rustup which` discovery.
8. **Unify the MCP default profile.** One constant; choose by agent eval.
9. **Reconcile the accuracy claims** (66% vs 0-2.8%), then the offline calibration table (after C5).
10. **Egress inventory and a zero-egress release gate.**
11. **Air-gap indexer bundle** (`indexers bundle` / `install --from`), carrying licences.
12. **`graphlume-bench` packaging** under the rules in §3.2, item 15.
13. **DCO with the mirror inbound path.** Needs your decision first.
14. **Crash cleanup for staged configs**; prototype the temp-dir relocation.
15. **Experiments, opt-in only:** the ranged-read hook; the Tier 3 overlay container with a pre-seeded cache.

### 5.3 Not doing

| Item | Why |
|---|---|
| 3-DB split, `enrichment.db`, `heuristic_edges`, `refs_blob` | They break atomicity, negative proof and SQL access. |
| Dropping edge indexes before the `INDEXED BY` rewrite | 25 query sites depend on them. |
| DF>500 breaker | Unsound. |
| Lock-free audit ring | Drops lines. |
| Stat-only hooks | A downgrade from the hash check. |
| `wal_autocheckpoint=0` | Unbounded WAL. |
| Runtime per-repo tier demotion | Breaks determinism. |
| `deny`→`additionalContext` default | Increases tokens. |
| GoReleaser migration | Churn. |
| Built-in S3 push | Unsigned egress. |
| `:ro` + `--network=none` as the JVM default | Fails the build. |
| OAuth 2.1 now | Too large a security surface for no deployment. |
| Daemon first | Wrong layer. |

---

## 6. Decisions only you can make

1. **DCO inbound path through the private → public mirror** (§3.2, item 8): accept PRs on public and `git am` into private with authorship preserved?
2. **`internal/observe`:** delete it, or keep it opt-in? Deleting it also removes most unknown-licence rows.
3. **Default MCP profile:** compact or minimal, to be decided from the agent eval.
4. **Whether a competitor matrix is published at all**, or kept internal with anonymised performance tables.
5. **`SymbolSignature` `Private`/`Trait` gap:** parked ("Not now"); it remains the most likely live equivalence bug.

---

## 7. Facts re-checked for this file

| Fact | Where |
|---|---|
| Empty `head_sha` passes; only `head_sha` is decoded; newest artifact wins | `internal/cli/index_artifact.go:391-393, 664, 671` |
| `/mcp/<token>` refused in team mode, accepted in single-user mode | `internal/cli/serve_http.go:239-241, 252-253` |
| npm channel does not verify dependencies | `internal/indexer/provision.go:36-44, 56-60` |
| JVM container mounts read-write with network, on purpose | `internal/indexer/run.go:435-500` |
| `stagePythonConfigs` writes into the tree | `internal/pipeline/compilerindex.go:646-686` |
| Background enrichment imports only after every indexer exits | `internal/pipeline/compilerindex.go:433-438` |
| Proof apply/withdraw/prune runs once at the end | `internal/pipeline/compilerindex.go:573-591` |
| `ui export` writes self-contained HTML | `internal/cli/ui_export.go:98-99` |
| Three MCP defaults disagree | `config/config.go:105`, `cli/setup.go:27`, `cli/init.go:407` |
| Release attests, signs and produces SBOMs; installers check only SHA256SUMS | `release.yml:238, 271-311`; `install.sh:104-114` |
| No winget release job | `release.yml` job list |
| `server.json` template at 1.0.0 | `server.json` |
| `x/tools v0.52.0` already in the module graph | `go.sum` |
| Graphify ships `LICENSE` and `LICENSE-MIT`; Serena GPL on 2026-09-06 | `gh api`, 2026-12-02 |
| All RFC facts | [README §7](README.md) |
