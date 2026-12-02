# Solutions for every point we did not simply agree with

Status: research outcome, 2026-12-02, branch `dev`. Not a design commitment, and nothing here is implemented.

**Scope.** Every row of [final-review.md](final-review.md) marked AGREE WITH CHANGES, DEFER or DISAGREE.

**Method.** Each item was researched against three kinds of source:
- primary sources: sqlite.org, the modernc v1.56.0 source, upstream indexer repositories, GitHub, Sigstore and MCP docs, the Claude Code hooks reference, and papers and blog posts by the authors of rust-analyzer, gopls and Glean;
- the repo code;
- read-only measurements on pulse (`dbstat` on a copy-on-write clone; the live index was not touched).

For each item the research gives two or three alternatives, a recommendation, effort, risk and a verification test. The full write-ups are in [research/](research/):

| Track | File | Items |
|---|---|---|
| Storage and SQLite | [research/storage.md](research/storage.md) | 9 |
| Invalidation, read path, process model | [research/invalidation-readpath.md](research/invalidation-readpath.md) | 9 |
| SCIP and indexer setup | [research/scip-indexers.md](research/scip-indexers.md) | 8 |
| Security, supply chain, launch | [research/security-launch.md](research/security-launch.md) | 11 |
| Agent UX, tokens, accuracy | [research/agent-ux-accuracy.md](research/agent-ux-accuracy.md) | 7 |

**Verification.** "Verified" means I re-checked the deciding fact in code myself after the research came back. Anything else carries the researcher's own source, or is marked [unverified].

---

> **Correction (2026-12-02).** `OFDLocking`/`Fdatasync` exist since modernc.org/sqlite v1.58.0 and v1.62.0; we had checked only the pinned v1.56.0. Six other rejections were overstated and are now restated as trade-offs. See [final-review.md §0](final-review.md).

## 1. Facts that change earlier rulings

These override the matching rows in `final-review.md` and `README.md`.

| # | New fact | Earlier ruling it changes | Status |
|---|---|---|---|
| F1 | **`graphlume accuracy` scores only the edges left after withdrawal.** It reads the live `edges` table (`internal/registry/accuracy.go:240-244`), and `WithdrawContradictedCalls` has already deleted the edges the compiler contradicted. Wrong edges count as recall misses, not false positives, so published precision is inflated. | Was "[unverified]" in the calibration item. It is now a **live bug**. | Verified |
| F2 | **`installIndex` swaps the index under live readers.** It renames `index.db` and deletes its `-wal`/`-shm` while `serve` keeps the old files open (`internal/cli/index_artifact.go:983-1009`). | This is the real locking gap behind the RFC's `OFDLocking` idea. The ruling "no gap" changes to "a gap, but a different fix". | Verified |
| F3 | **The 200 MB WAL on pulse may be pinned by a reader.** The WAL was written 3 hours after the last checkpoint copied anything back, and only `serve` has the files open. That fits an open read transaction (for example an unclosed `Rows`), not just the missing `journal_size_limit`. | Reopens RFC root cause 4. "Serve has no long readers" may be wrong. `journal_size_limit` is still right, but it is **not** "the real fix": it only truncates after a reset. | **Unconfirmed.** One passive `wal_checkpoint` on pulse settles it. Not run, because it writes to your data. |
| F4 | **Planner statistics are taken before Resolve.** On pulse, `sqlite_stat1` says `edges` has 3,535 rows; the real count is 574,460. The comment at `analyze.go:50-53` claims other pooled connections are refreshed, which is wrong. | Strengthens "keep the `INDEXED BY` hints". Adds M21 stale comments. | Researcher measured |
| F5 | **Two reference indexes are redundant prefixes.** `idx_refs_run_name(run, name)` is a prefix of `idx_refs_name_binding`, and `idx_refs_file(file_id)` is a prefix of `idx_refs_file_line` (`0001_schema.sql:968-983`). About 65 MB on pulse. | Softens "drop nothing yet" for reference indexes. Three query hints must be changed first. | Verified (definitions) |
| F6 | **The signature should not be part of symbol identity.** rust-analyzer keys items by (kind, name, parent) plus a duplicate index. If the signature is in the key, every signature edit changes the id and breaks every caller. Use the signature only to order members of an overload group. | Changes the converged stable-id key `(fqn, kind, owner, SymbolSignature.Key())`. | Researcher, primary sources |
| F7 | **Hooks can run without starting a process.** Claude Code supports `http` and `mcp_tool` hook types, so a hook can call the `graphlume serve` that is already running. About 14 of the ~23 ms process start is our own package `init` (`GODEBUG=inittrace=1`), 6.6 ms of it in one modernc dependency. | "A hook can't beat process start" holds only for command hooks. Start time can be cut. | Researcher measured; PreToolUse support for `mcp_tool` [unverified] |
| F8 | **The audit log is already safe across processes.** `internal/auditfile` takes a lock, writes and closes for each line, and drops and counts a line only after a 500 ms wait. | Drops "per-process audit files" from plan step 9. | Verified |
| F9 | **mmap is already on.** `mmap_size(268435456)` is set on normal connections (`internal/store/sqlite.go:178`). | The "mmap_size alone" option is already done; the mmap-CSR question is now only about graph walks. | Verified |
| F10 | **Artifact attestations need GitHub Enterprise Cloud for private repos.** On Free, Pro and Team plans they work only in public repos. | `--require-attestation` cannot become the default. The main check for pulled proof is the run metadata; the attestation check is used only where it's available. | Researcher, GitHub docs |
| F11 | **The token-in-URL fix as ruled is too narrow.** The documented ChatGPT setup binds 127.0.0.1 behind an HTTPS tunnel and uses `https://<tunnel>/mcp/<token>` (`docs/guides/coding-agents.md:103`). "Refuse off loopback" would not catch it. | Change the guard to check the request's `Host` header. | Verified |
| F12 | **`internal/observe` is wired.** `internal/cli/root.go:326` calls `observe.New`. | "No callers, delete it" was wrong. The question is now binary size (grpc, ~13 MB) and egress, not licences. | Verified |
| F13 | **`THIRD_PARTY.md` is wrong because of how it is generated, not because of the dependencies.** None of the 31 "unknown" rows, and no MPL-licensed code, is in the `CGO_ENABLED=0` binary (67 linked modules against 176 listed). | Licence hygiene becomes "generate from the binary"; no dependency needs to be removed. | Researcher |
| F14 | **The npm gap is small, but there is a reproducibility bug.** The scip-python package is a self-contained bundle. scip-typescript needs four extra packages, but `typescript ^5.6.2` floats, so "exact" proof can differ between machines. | Changes the fix from `npm ci` to a GraphLume-native install of pinned, checked tarballs. | Researcher, upstream package metadata |
| F15 | **An out-of-tree tsconfig already works; scip-python cannot take a config path.** scip-typescript accepts a tsconfig anywhere, and GraphLume already uses this for its fallback configs (`run.go:276-290`). scip-python reads `scip-pyrightconfig.json` first. **Existing bug:** our staged `pyrightconfig.json` silently overrides a project's `[tool.pyright]` settings. | The "temp-dir configs are unproven" ruling holds only for Python and Vue. | Researcher, upstream source |
| F16 | **Java indexing runs `clean verify` on the user's mounted tree** (`internal/indexer/java.go:86`). It deletes the user's real `target/`. scip-java also runs `./gradlew`, which downloads Gradle, and writes `scip-targetroot` into the tree. | A new reason the container must work on a throwaway copy. | Verified (`clean`) |
| F17 | **`Proof.Apply` clears the whole run's proof first** (`internal/resolve/scipimport/proof.go:306-308`). The symbols-generation counter that streaming needs already exists as `index_runs.mutation_seq`. | Streaming needs scoped `Clear…In` / `Withdraw…In` / `Prune…In` methods. | Verified (`Apply`) |
| F18 | **`benchmarks/run_agent_eval.sh` runs no model.** It compares grep+cat bytes against one `callers` call. | The hooks promotion rule ("fewer turns in the agent eval") needs a real `claude -p` harness. | Verified |
| F19 | **Claude Code defers MCP tool schemas by default.** Only tool names and server instructions load up front; `_meta["anthropic/alwaysLoad"]` forces a full load. | The schema-size case for compact over minimal mostly disappears in Claude Code. Choose by agent eval. | Researcher, Claude Code docs |
| F20 | **OpenAI stopped reporting SWE-bench Verified on 2026-02-23** because of contamination. | Benchmark claims must not rest on it. | Researcher [unverified date] |
| F21 | **The download client already honours `HTTPS_PROXY`** (`internal/download/download.go:135`). Go ignores `SSL_CERT_FILE` on macOS and Windows. | The proxy work is done. Add only a `GRAPHLUME_CA_FILE` setting. | Verified (proxy) |
| F22 | **`.github/SECURITY.md` contains a broken `gh attestation verify` command and a false egress claim.** Private vulnerability reporting is already on. The corrected command exits 0 against v1.0.0. | A new small fix. | Researcher ran it |
| F23 | **Shipped docs already contain unsourced claims.** "sub-millisecond" at `docs/concepts/architecture.md:134` (verified), plus `DESIGN_AND_ARCHITECTURE.md:186`, `quickstart.md:587` and "10k–30k vs 500–1,500 tokens" at `why-not-vector-rag.md:188`. | A new cleanup item for launch. | Partly verified |

---

## 2. Solutions, item by item

Format of each row:
- **Ruling:** what final-review.md said.
- **Solution:** the recommended fix, after research.
- **Alternatives:** the main options that were rejected.
- **E/R:** effort (S/M/L) and risk.
- **Test:** how to prove it works.

### 2.1 Storage and SQLite ([research/storage.md](research/storage.md))

| Item | Ruling | Solution | Alternatives rejected | E/R | Test |
|---|---|---|---|---|---|
| `OFDLocking` / `Fdatasync` | **ADOPT after upgrade** (ruling corrected: they exist since modernc v1.58.0 / v1.62.0) | Upgrade modernc to ≥ v1.62.0 with its pinned `modernc.org/libc`; call `OFDLocking(true)` before the first open (Linux) and `Fdatasync(true)` (Linux/BSD). **Also** fix F2: readers notice the index file was replaced (inode/size check per call) and reopen. A lint test bans `os.Open` on DB files outside `store`. Set `checkpoint_fullfsync` on darwin. | Patching modernc; our own fsync calls | S / low | Replace the index under a running `serve` and assert it serves the new run with no "database disk image is malformed" error |
| Drop the edge indexes | DISAGREE as written | 1. An `EXPLAIN QUERY PLAN` golden test over every hinted query. 2. Drop the two prefix reference indexes (F5), and make `idx_refs_status` partial (pending rows only): about 110 MB. 3. `filelinks.go` uses `NOT INDEXED`. 4. Merge the edge indexes 8→5. 5. Run ANALYZE **after** Resolve, plus `ANALYZE sqlite_schema` on each pooled connection. Keep the hints. | Dropping without the audit; removing the hints (the stats are wrong, F4) | S→M / medium | The golden plans are unchanged; dbstat shows the size drop; the equivalence digest is unchanged |
| 3-DB split / `enrichment.db` / `proven_edges` | DISAGREE | Keep proof in one DB. Import into a **staging table**, then apply it in chunks of ≤ 2,000 edges per short transaction. Shrink FTS in place. A separate `fts.db` only as a stamped, rebuildable cache, if ever. | ATTACH (not atomic across files in WAL); a second writer | M / low-medium | A crash mid-import leaves no partial proof visible; negative proof survives |
| `heuristic_edges`, `refs_blob` zstd | DISAGREE | Cut write amplification where it is: **stop the FTS `optimize` after every commit** (it rewrites ~184 MB through the WAL), move `files_fts` to contentless-delete plus a flate-compressed redacted `file_text` table (rowid = file_id). Estimated −350 MB. | WITHOUT ROWID on edges; a zstd dependency | S + M / medium | dbstat before and after; FTS query results identical on a golden corpus; redaction preserved |
| `unresolved_refs`, `files` rewrite | DISAGREE | Nothing new for refs: the covering index already serves it. Add nullable columns to `files`. | A new table; a table rebuild | S / low | Migration test on golden fixtures |
| `wal_autocheckpoint=0`, 200 MB WAL | DISAGREE | Keep autocheckpoint. Add `journal_size_limit=64 MiB`. Bound every write transaction. **First probe F3:** add a reader-age watchdog (log any read transaction older than 30 s, with its stack) and fix the leak. | Checkpoint TRUNCATE on a timer (does nothing while a reader pins the WAL) | S-M / low | A soak test with 6 readers and 1 writer keeps the WAL under its budget; the watchdog reports zero long readers |
| Generation files / manifest swap / shadow repack | DEFER | Precompute digests and rollups on staging; `CommitRun` becomes a flip; the old run is reclaimed in ≤ 200 ms chunks. Pulls use the F2 reader-reopen. Generation files stay deferred. | `VACUUM INTO` plus rename (the F2 hazard again); Litestream-style | M / low | Longest-transaction p99 after the change; readers never see a mixed run |
| 500-row multi-value INSERT | DEFER | First cut B-trees per row (the index work above). modernc starts a goroutine per `ExecContext` with a cancellable context, so use `context.WithoutCancel` per row. Multi-row INSERTs only for refs, within one file's savepoint, after a profile. | Multi-row everywhere (breaks per-file rollback) | S / low | A CPU profile of a full build before and after |
| Targets table | DISAGREE | `doctor --baseline` writes a stored baseline JSON (RAM, disk, transaction p99, WAL peak, phase times). Each target becomes "baseline → target" with a budget that sums to it. | Fixed absolute numbers | S-M / none | CI compares against the stored baseline |

### 2.2 Invalidation, read path, process model ([research/invalidation-readpath.md](research/invalidation-readpath.md))

| Item | Ruling | Solution | Alternatives rejected | E/R | Test |
|---|---|---|---|---|---|
| Layer A / Layer C invalidation | REPLACE | Per salsa's "early cutoff", in order: 1. stable ids; 2. complete `SymbolSignature` (failing test first); 3. a per-file **`summary_hash`** of everything the resolver reads from that file, written in the `ApplyFile` transaction (if unchanged, only that file re-resolves, so body edits select 1 file); 4. the per-scope crossing rule for name changes; 5. a "durable" tier for vendored and generated files, which takes the coarse path. | Blanket DF breaker; Sorbet-style whole-program hashing | L / medium | **Changed(full) ⊆ Selected(incremental)**, checked over git-history replay of 3-5 repos and mutation fuzzing per edit class, plus `doctor --engine` |
| Stable symbol identity | ADOPT, key disputed | Changed by F6: a stored `stable_key` TEXT in SCIP-descriptor style (path, owner chain, kind, name, ordinal ordered by signature then line), with `UNIQUE(run, file, stable_key)`. Match in two passes; only overload groups whose shape changed fall back to delete+insert. Also use it as the SCIP join key, replacing (path, name, line), so proof survives line shifts. | Signature in the key; `(fqn, kind, ordinal)` | M / medium | Edit-class fuzzing: a body or signature edit keeps the id; an overload added in the middle re-points nothing wrongly |
| RAM snapshot / sub-ms reads | DEFER | 1. Measure handler time per tool class (mmap is already on, F9). 2. If graph walks dominate: a lazy per-process adjacency cache keyed by `(run_id, mutation_seq)`, for walk tools only. 3. The mmap CSR only if 2 fails a memory budget, with generation-named files (Windows cannot delete a mapped file). | An RCU heap snapshot | S → M → L / option 3 high | Handler p99 per tool before and after; cache invalidates when `mutation_seq` moves |
| CoW delta overlay | DEFER | None needed: with stable ids, SQLite's WAL **is** the overlay (a body edit is about one file's rows). | Per-file CSR segments; a HAMT in a daemon | 0 / low | — |
| Sub-ms hooks | DISAGREE | 1. Lazy `init` in our packages (target: total init < 6 ms). 2. An opt-in `mcp_tool` PreToolUse hook, after a spike that confirms support and the `tools/list` cost. 3. Keep the content-hash check, with a stat-keyed hash cache inside `serve` that follows git's racy-clean rule. Target: command hook ≤ process start + 5 ms; `mcp_tool` ≤ 5 ms server p99. | Stat-only freshness; a resident helper binary | S + M / medium | `GODEBUG=inittrace=1`; p50/p99 over 1,000 synthetic hook events; the racy same-second rewrite test |
| Lock-free audit ring | DISAGREE | Keep `auditfile` (F8). Add an in-process batcher only if `Dropped` > 0 or the audit write shows in tool p99. | Per-process files (now unnecessary) | S / low | `Dropped` counter in `status` |
| Per-user daemon | DEFER | A writer-role **lease** only: each `serve` tries a lock on `.graphlume/writer.lease` every 5 s. The holder runs the refresher; followers record dirty hints (existing `resolvebacklog.go`) and read SQLite. Off on network filesystems. If a daemon is ever built, copy gopls (build-id socket name, uid check, idle timeout, peer credentials). | A gopls-style forwarder; proxying reads | S-M / low | 6 `serve` processes, exactly one leader; `kill -9` the leader, a new one within 6 s and no lost hint |
| Root cause 6 (starvation → 6.9%) | UNPROVEN | A measurement: instrument the import waits; compare coverage with the ceiling set by installed indexers; three runs (quiet / under load / under load with unbounded wait); watch for a sawtooth. The decision rule is in the research file: lock, missing indexers, the SCIP join, or id churn. | Assuming it | S-M / none | The numbers themselves, attached to the step-1 baseline |
| Ticketed lock hand-off | ADOPT-MODIFIED | Fairness inside the lease holder first (a priority queue with aging). Then ticket files for cross-process writers: each waiter keeps its own ticket locked, so a dead one is visible without pid checks, and the holder may not re-grab the lock straight away. Off on network filesystems. | A bakery algorithm over files | M / medium | Starvation test (a P1 gets in within max hold + 50 ms, 100/100; it fails today), liveness, aging, a Windows job |

### 2.3 SCIP and indexer setup ([research/scip-indexers.md](research/scip-indexers.md))

| Item | Ruling | Solution | Alternatives rejected | E/R | Test |
|---|---|---|---|---|---|
| Tier 3 container `:ro` + `--network=none` | DISAGREE | Run the build on a **disposable copy-on-write working copy** (Podman `:O` overlay; a copy elsewhere). This also stops `clean verify` deleting the user's `target/` (F16). Add hardening flags (`--cap-drop=ALL`, `no-new-privileges`, user mapping), `--targetroot /out`, and persistent Maven/Gradle cache volumes. Make `--network=none` with `MAVEN_ARGS=-o` / Gradle `--offline` an opt-in that needs a warmed cache. | Plain `:ro` (the build fails); read-write as today (destroys `target/`) | M / copy cost on large repos | spring-petclinic and a Gradle repo index with the user tree byte-unchanged; the offline mode fails with a clear message on a cold cache |
| Configs written into the tree | AGREE WITH CHANGES | **TS:** GraphLume writes its own tsconfig outside the tree and drops `--infer-tsconfig` (F15). **Python:** write `scip-pyrightconfig.json`, which scip-python reads first, and guard against a project's `[tool.pyright]`; propose `--config` upstream. **Vue:** prototype a `rootDirs` shadow tree; fall back to `.graphlume/shadow`. | `.git/info/exclude` edits; the current in-tree staging | S / S / M | `git status` clean after a killed run; identical SCIP document paths before and after |
| Streaming per-project proof | AGREE WITH CHANGES | Per project, in a short lock: import, then `ClearCompilerProofIn`, `Proof.ApplyScoped` and `Withdraw…In` / `Prune…In` for only that project's files (F17). Reload the shared tables when `mutation_seq` moved. Files covered by more than one project wait for the final whole-run pass. | Releasing the lock without scoping (exact edges sit next to contradicted ones) | L / medium | Streamed == batch on edges and reference outcomes, over a multi-project fixture |
| go/types export-data cache | AGREE WITH CHANGES | Measure first. Then cache only **dependencies and the standard library**. Key: GOOS/GOARCH, tags, the selected-file hash, the go directive, the **GraphLume executable's hash** (as gopls does, covering x/tools and strip versions), the absolute repo path (export data stores absolute filenames) and cgo. **Never cache** a package whose check hit a memory-limit stub, an overlay, a timeout or a parse error. A repo-package cache with early cutoff only if measurement justifies it. | `go list -export` (needs the toolchain); the blueprint's short key | M (L) / medium | Cached == cold byte-equal edges, including on a multi-GOOS repo; p50/p95 over a real edit trace |
| npm transitive verification | AGREE WITH CHANGES | Given F14: GraphLume downloads each pinned tarball (top package **and** the four scip-typescript deps, **and** an exact `typescript` version) from an embedded manifest, checks SHA-512, and extracts it with the existing hardened extractor. No npm needed. `npm ci --ignore-scripts` stays as a fallback. | `npm ci` as the main path (needs project dirs, floats via the user's npmrc) | M / low-medium | Two machines produce the same SCIP output; a tampered tarball is refused |
| Pinned Node | AGREE WITH CHANGES | Check the Node version range before running now. A managed, SHA-256-checked Node as an opt-in, also used by the air-gap bundle. Record `node --version` in the proof provenance. | Always bundling Node | S/M / low | Preflight refuses an out-of-range Node with a fix command |
| Air-gap and proxy | AGREE WITH CHANGES | Inherit the environment (proxy already honoured, F21). Add only `GRAPHLUME_CA_FILE`. `doctor` shows the effective proxy and CA settings. `indexers bundle` / `install --from`. | `--npm-registry`, `--oci-mirror`, `--ca-bundle` flags | S / low | Install behind an intercepting-proxy CA on macOS and Linux |
| Doctor auto-fix | DISAGREE | A print-only `Fix` column, plus `indexers fix --safe`, which runs only allowlisted actions that write inside GraphLume's own directories (install a pinned indexer, clear a cache). Never a repo build. | Auto-running repo builds | S-M / low | An allowlist unit test; `--safe` never touches the repo tree |

### 2.4 Security, supply chain, launch ([research/security-launch.md](research/security-launch.md))

| Item | Ruling | Solution | Alternatives rejected | E/R | Test |
|---|---|---|---|---|---|
| Pulled CI proof authentication | Highest severity | **Floor check, always on, using fields the artifact listing already returns:** reject if `head_sha` is empty or ≠ HEAD; reject if `head_repository_id` ≠ `repository_id` (a fork); require event ∈ {push, schedule, workflow_dispatch} on the default branch, `conclusion=success` and the pinned workflow path; check the downloaded zip against `digest`. **Then attestation** in `auto` mode: run `gh attestation verify` (gh ≥ 2.67, `--signer-workflow`, `--source-ref`) when supported; `required` is opt-in only (F10). Tag edges `compiler-pulled` with the run id. Never auto-pull PR artifacts. | sigstore-go embedded (large dependency); attestation-required by default (breaks private repos on non-Enterprise plans) | M / low | Fixtures: empty sha, fork run, PR event, failed run, wrong workflow, wrong digest are each refused; a good run is accepted |
| Token in the URL path | AGREE WITH CHANGES | Refuse `/mcp/<token>` when the request's `Host` is not loopback, which catches tunnels (F11). An explicit opt-in flag with a **separate**, rotating path token for header-less clients such as ChatGPT. Never print the path form when remote. | "Refuse off loopback" (misses tunnels) | S / low | Requests with a tunnel Host header are refused without the flag |
| MCP OAuth 2.1 | DEFER | When triggered, act as a resource server only: the MCP Go SDK already in `go.mod` (v1.8.0) has `auth.RequireBearerToken` and the protected-resource metadata handler, plus JWKS validation against the org IdP. **Trigger:** a supported shared team server, or a header-less remote client becoming common. | Being an authorization server | M / medium | Spec conformance against the current MCP authorization revision |
| SLSA L2 vs L3; installer verification | AGREE WITH CHANGES | Say "SLSA Build L2" today. Reach L3 later by moving the build into a reusable workflow that attests. **Not** `slsa-github-generator`, which is no longer maintained. Installers try cosign verify-blob with a pinned identity, then `gh attestation verify`, then print a clear "provenance not checked" warning. | GoReleaser; refusing to install without cosign | S (installers), M (L3) / low | The installer verifies v1.0.0; a tampered archive fails |
| THIRD_PARTY licences | AGREE WITH CHANGES | Generate from the buildinfo of each release binary (`go version -m`), after `go mod download`; detect licences, check them against an allowlist, and fail the release on unknown. `go-licenses` as a cross-check. Ship the file in the archives. Per-image notices for images that bundle a JDK. | Hand-editing the file; deleting `internal/observe` for licences (F13) | S-M / low | Release dry-run fails on an injected unknown licence |
| `internal/observe` | Open decision | Not a licence issue (F12/F13). Decide on **binary size and egress**: build-tag it out of the default binary (`-tags otel`), or keep it off by default with content-free attributes. | Deleting it blindly (it has a caller) | S / low | Binary size diff; the zero-egress gate passes with it off |
| DCO with the private → public mirror | AGREE WITH CHANGES | DCO app on public. An `import-pr.sh` that **reverses `publish.sh`'s module-path rewrite** and then runs `git am -3 -s`, keeping author and `Signed-off-by`. Copybara only at high PR volume. | Plain `git am` (fails on import paths); a CLA | S / low | Round-trip a sample public PR into private with authorship intact |
| GoReleaser, built-in S3 push | DISAGREE | Confirmed. Document `snapshot pack` → `aws s3 cp` / `oras push` and `pull --from`. | — | S (docs) / none | — |
| Winget | AGREE WITH CHANGES | The package is not in `winget-pkgs` yet, so the first version goes in as a manually reviewed new-package PR. After that, a release job runs Komac on Linux with a classic PAT. | `wingetcreate` on Windows runners | S / low | Komac dry-run on a tag |
| Zero-egress gate | AGREE WITH CHANGES | Run the existing `scripts/verify-zero-egress.sh` in CI and release; add strace `connect` logging on Linux (or `unshare -n`); publish the egress inventory (gh pull, provisioning, npm, docker, serve, OTLP). | Trusting code review | S-M / low | The gate fails on an injected `net.Dial` |
| Competitor matrix, positioning | DISAGREE with the claims | No competitor matrix at launch. Factual, dated licence statements only. Add a "when not to use GraphLume" section (cold index 3-6× slower). Remove the unsourced claims (F23). | Publishing the matrix with dates | S / — | Docs lint for "sub-ms" and unsourced token figures |
| Security disclosure | Missing point | Fix the broken verify command and the false egress claim in `.github/SECURITY.md` (F22); add a fix-time target. Private reporting is already on. | — | S / none | Run the documented command in CI |

### 2.5 Agent UX, tokens, accuracy ([research/agent-ux-accuracy.md](research/agent-ux-accuracy.md))

| Item | Ruling | Solution | Alternatives rejected | E/R | Test |
|---|---|---|---|---|---|
| PreToolUse Read hook | DISAGREE with `additionalContext` default; ranged read opt-in | Keep deny + outline as the default, **plus a targeted line**. A PostToolUse recorder on `mcp__graphlume__*` remembers what the agent just looked up, so the deny can say "you asked about `Foo.save`: lines 120-168". A second whole-file Read of the same path is let through. The ranged rewrite stays opt-in, with a **Write interlock**: a full overwrite after a narrowed read is blocked. A PostToolUse `updatedToolOutput` truncation design is a spike [unverified output shape]. | `additionalContext` by default (more tokens); a ranged read by default (truncation risk); `allow` (skips permission prompts) | S / M / S | A real `claude -p` paired harness (F18): turns, task success, total tokens, zero truncating writes |
| Default MCP profile | AGREE WITH CHANGES | One `config.DefaultProfile` constant (compact for now). `config.go`, `setup.go`, `init.go` and `usage.go:961` (which reports compact as minimal) all read it, with a test that they agree. Then choose compact vs minimal vs compact+`alwaysLoad` by agent eval with tool search on (F19). | Choosing by schema size | S / low | The agreement test; the eval result |
| "explore < 1 ms" | DISAGREE | Publish the **warm MCP round trip p50/p95/p99 per tool** next to the cold CLI times. Add 1-2 ms latency buckets. Delete the "sub-ms" lines. | Server-only handler time as the headline | S / low | `scripts/bench/mcp-latency` |
| Self-calibrating resolver | AGREE WITH CHANGES (offline) | **Fix F1 now** in `accuracy`: a `--no-withdraw` scoring run plus a withdrawal audit table, so withdrawn edges count as false positives. Then, per release: a pre-withdrawal snapshot, edge-level adjudication, a **cluster-bootstrap lower bound** (clustered by repo, which is more honest than Wilson when edges correlate), hysteresis on tier changes, oracle-less languages capped, and a generated table keyed by typed `ResolutionReason` (after C5). | Runtime demotion; plain Wilson on correlated edges | M (after C5) / medium | A fixture where a withdrawn wrong edge lowers precision; reproducible table from fixed seeds |
| Low-tier 66% vs 0-2.8% | Reconcile | There are at least ten figures, not two. One protocol in `docs/accuracy.md` §Method: stratified compiler judgement where an oracle exists, hand judgement elsewhere. **Every number is tagged** with judge, unit, population, n, build and date. | Picking one figure | S-M / low (the `high` headline may drop) | Docs lint: any precision figure without its tags fails |
| `graphlume-bench` | AGREE WITH CHANGES | Pre-registered. A deterministic track (index time, size, query p95, accuracy on public repos), plus a paired agent track: ≥ 20 tasks × ≥ 5 repeats, the GraphLume CLI blocked in the control arm, residual context measured. Not SWE-bench Verified (F20). Losing rows included. | Single runs; named competitors | M / low | Pre-registration committed before the first run |
| Token-savings claims | DISAGREE ("10K+ per turn") | Claim savings only as paired per-task deltas with a confidence interval and the cost. Measure net gain with a PostToolUse Read recorder (shared with the hooks work). Remove the unsourced claims (F23). | Schema-size arithmetic | S / low | — |

---

## 3. What changes in the plan

The engineering order in README §5 and the launch track in final-review §5.2 stand, with these changes.

**Do first: small, and each fixes a live defect found by this research.**
1. **Pulled-proof floor check** (§2.4): reject empty sha, forks, PR events, failures and digest mismatches.
2. **Token-in-URL guard by `Host`** (F11).
3. **`accuracy` scores before withdrawal** (F1), so published precision is honest.
4. **Probe the WAL pin on pulse** (F3), then the reader-age watchdog and the fix.
5. **Reader reopen after `installIndex`** (F2).
6. **Python config:** write `scip-pyrightconfig.json` instead of overriding the project's `[tool.pyright]` settings (F15).
7. **Pin `typescript` exactly** for scip-typescript (F14).
8. **Fix `.github/SECURITY.md`** (F22), remove the unsourced doc claims (F23), and generate `THIRD_PARTY.md` from the binary (F13).

**Changed inside existing steps:**
- **Step 1 (oracle):**
  - add the selection-superset check "Changed(full) ⊆ Selected(incremental)";
  - add a real `claude -p` agent harness;
  - add `doctor --baseline`;
  - add the root-cause-6 measurement.
- **Step 2 (write path):**
  - `journal_size_limit` stays, but it is not the WAL fix;
  - move ANALYZE after Resolve.
- **Step 6 (stable ids):** use the `stable_key` without the signature (F6), and use it as the SCIP join key.
- **Step 7 (selection):** add the per-file `summary_hash` early cutoff and the durable tier.
- **Step 8 (write amplification):**
  - start with the cheap wins: stop the FTS optimize after every commit, drop the two prefix reference indexes, and make the status index partial;
  - the edge merge comes after the plan audit.
- **Step 9 (scheduling):**
  - drop per-process audit files (F8);
  - leader lease before ticket files;
  - streaming proof uses the scoped Apply and `mutation_seq` (F17).
- **Step 10 (read path):** measure, then the lazy adjacency cache. The mmap CSR comes last.
- **Hooks:** lazy `init` now; an `mcp_tool` hook only after a spike.

---

## 4. Decisions only you can make

1. **Run one passive `wal_checkpoint` on pulse's index** to confirm or rule out the reader pin (F3)? It writes to that index.
2. **`internal/observe`:** keep it in the default binary, or build-tag it out (−~13 MB of grpc, one less egress path)?
3. **DCO inbound path:** adopt `import-pr.sh` (reverse the path rewrite, then `git am -3 -s`) for outside contributions?
4. **Winget:** submit the first manifest by hand to `winget-pkgs`? This is an outward-facing PR in your name.
5. **Attestation policy for pulled proof:** `auto` by default, `required` as an opt-in? On private repos without Enterprise Cloud, only the floor check applies.
6. **Competitor matrix:** not published at launch?
7. **`SymbolSignature` `Private`/`Trait`:** still parked ("Not now"). It now also feeds the `summary_hash`, so it blocks step 7.
