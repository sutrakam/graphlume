# Skeptic rebuttal, round 2: the blueprint debate

This responds to `bp-advocate-r1.md`. I stayed read-only on the repo. New evidence was gathered this round from:
- `gh api` (2026-12-02), read-only public calls;
- the Claude Code hooks reference at code.claude.com/docs/en/hooks;
- code reads cited as file:line.

Where the advocate and I agree, I do not repeat the point.

---

## A. Competitor facts, settled from primary sources

Method: `gh api repos/<owner>/<repo>` (fields `stargazers_count`, `license.spdx_id`), plus `gh api repos/<owner>/<repo>/license` (the LICENSE text). For Serena I also read `gh api repos/oraios/serena/commits?path=LICENSE`.

| Blueprint claim | Owner/repo queried | Stars (API) | Licence (API SPDX / LICENSE text) | Ruling |
|---|---|---|---|---|
| CodeGraph ~75k, MIT | `colbymchenry/codegraph` | 79,424 | MIT / MIT | The advocate is right. "CodeGraph" is an ambiguous name; the blueprint never names a repo. |
| codebase-memory-mcp ~47k, MIT | `DeusData/codebase-memory-mcp` | 49,505 | MIT | The advocate is right. The web aggregators I cited in r1 (5.4k/28k/44k) were stale. |
| Graphify ~138k, Apache-2.0 | `Graphify-Labs/graphify` (`safishamsi/graphify` redirects to the same repo) | 156,182 | Apache-2.0 / the LICENSE file is the Apache License 2.0 text | **CONCEDE.** My r1 claim, from InfoQ, that it is dual MIT/Apache is wrong. The API and LICENSE say Apache-2.0 only. |
| Serena ~30k, "moved to GPL-3.0" | `oraios/serena` | 31,904 | NOASSERTION. The LICENSE text: "SolidLSP under the MIT License and the Serena application under GPL-3.0-or-later" | **CONCEDE: CONFIRMED and now dated.** The LICENSE history is: created 2025-04-01, "Switched to MIT license" 2025-05-01, then "Introduce component-based licensing: Serena GPL-3.0-or-later, SolidLSP MIT" on **2026-09-06**. |
| GitNexus, PolyForm Noncommercial | `abhigyanpatwari/GitNexus` | 49,026 | NOASSERTION. The LICENSE text is "PolyForm Noncommercial License 1.0.0" | CONFIRMED. The API's NOASSERTION would mislead an automated licence scan. |
| Repowise, AGPL-3.0 | `repowise-dev/repowise` | 8,437 | AGPL-3.0 | CONFIRMED. |

**Net effect on my r1 verdict (N4):**
- My suspicion that the star counts were "implausibly high" was wrong. The blueprint's figures are, if anything, stale-low by 5-18%. I CONCEDE the star and licence facts.
- The rest of N4 stands, and the advocate agrees with it:
  - the weakness column is unsourced;
  - "GPL/AGPL block enterprise adoption" is overstated (they restrict redistribution and network service, not local use);
  - stars must be dated;
  - competitors stay anonymised in performance tables.
- N4 moves from FLAWED to **CONFIRMED (facts), FLAWED (the claims built on them)**.

---

## B. Item-by-item: CONCEDE or CONTEST

### B1. Hooks: rewrite a whole-file Read into a ranged Read with `updatedInput`, and attach the outline as `additionalContext` (advocate §3.4)
**CONTEST the design as a default. CONCEDE that the mechanism is valid.**

**What the docs settle** (code.claude.com/docs/en/hooks, "PreToolUse decision control"):
- `updatedInput` applies to all tools, Read included. It "Replaces the entire input object, so include unchanged fields alongside modified ones".
- Claude Code "evaluates permission rules … against the input your hook returns".
- `additionalContext` for PreToolUse is "added to Claude's context alongside the tool result". It is delivered as a system reminder.
- The Read input fields are `file_path`, `offset` and `limit`.
- So the advocate is right that the contract allows it. My r1 "unverified" on PreToolUse `additionalContext` is now resolved: it is supported.

**Contested point 1: never pair it with `"allow"`.** The docs say `updatedInput` should be combined with `"allow"` to auto-approve, and that `"allow"` "skips the permission prompt".
- A Read hook that returns `allow` would silently approve reads the user's permission rules would have prompted for. That is privilege escalation through a convenience feature.
- The existing `rewrite()` (`internal/hookrouter/types.go:90-94`) correctly sets **no** `permissionDecision`, and `cloneToolInput` (L68-75) already keeps every key. The Read rewrite must use the same pattern.
- The docs warn that "With no `permissionDecision`, auto mode can deny the changed call". So the design must fall back gracefully when it is denied.

**Contested point 2: a ranged read is probably not a better behaviour.**
- The hook sees only `file_path` (`router.go:286-337`), not the agent's intent. The advocate's "the range of the symbol the agent most likely wants" has no input to compute it from.
- In practice the range would be "the first N lines": imports and a licence header, the least useful part of a long file.
- Today the agent receives a **deny with the full outline** and then chooses an `offset`/`limit` itself. The guard skips any Read with `offset`, `limit` or `pages` (`router.go:287`). That makes the retry an informed one.
- Under the rewrite, the agent gets lines 1..N plus the outline and will usually Read again at the right offset. The turn count is the same, plus N wasted lines. So "removes the retry" is UNPROVEN, and likely false for the common case.

**Contested point 3: silent narrowing is a correctness hazard, not just a token one.**
- An agent that believes it read the whole file may `Write` the file back from a partial view, truncating it. It may also reason about the "absence" of a function that sits past line N.
- The deny path cannot cause this, because the agent knows it has not seen the file. The rewrite can, unless the agent reads the system-reminder note correctly.
- **[unverified]** whether Claude Code's Read tool result itself marks output that was truncated by an explicit `limit`.

**Acceptable version:**
- Keep `deny` + outline as the default.
- Offer the ranged rewrite as an opt-in experiment with no `permissionDecision`, enabled only when a target is knowable. Example: the previous turn's `explore`/`symbol` answer named a symbol in this file, so the hook can narrow to that symbol's range, not "the first N lines".
- Promote it to default only if the existing agent eval (`benchmarks/run_agent_eval.sh`) shows fewer turns **and** equal task success **and** no truncating Writes.

### B2. Offline calibration table compiled into the binary (advocate §3.1)
**CONCEDE the shape** (offline, versioned, deterministic per release, no runtime per-repo demotion). That resolves my determinism (I9) objection. **CONTEST three gaps.**

1. **Survivorship bias is only avoided if the scoring sees the edges before withdrawal.**
   - `proof.Apply` and `reg.WithdrawContradictedCalls` run after import (`internal/pipeline/compilerindex.go:573-586`) and **delete** contradicted heuristic edges (`scipimport/import.go:992-1007`).
   - If the calibration counts the surviving `prior_detail` rows, the worst rules look best.
   - Required: score from a pre-proof snapshot of the heuristic run, the way `accuracy` compares a resolver run with a compiler index. Each withdrawn edge counts as a false positive. **[unverified]** that `graphlume accuracy` already scores from a pre-withdrawal state; that must be checked.
2. **Per-language validity.** A rule can only be calibrated where an oracle exists. That means Go is built in, and TS/Python/Java/C#/C++/Rust/Ruby are calibrated through their SCIP indexers in the corpus.
   - For languages with no compiler oracle in the corpus, the table must not borrow another language's precision. It must cap the rule at a conservative tier (e.g. `medium`) and say "uncalibrated".
   - Rules shared across languages, such as the guided name-match rules, must be keyed per `(language, rule)`. The advocate says so, but the table also needs a **minimum sample size**. Use a Wilson lower bound on precision with n ≥ ~200 per cell; below that, do not change the tier.
3. **Rule identity must be stable across releases.** Today the rule identity is a free-text `detail` string. A rename silently orphans calibration rows. So the table depends on C5, the typed `ResolutionReason`, landing first.
   - My r1 N17 still stands: the blueprint's `guided.go:407` citation points at nothing (`internal/registry/guided.go` has 143 lines).

**The equivalence gate also needs a carve-out.** A release that changes the table changes tiers on unchanged code by design. The gate must compare edge sets and targets, and must list tier changes separately against the table diff in CHANGELOG.

### B3. Package-scoped go/types via x/tools export data (advocate §2.5)
**CONCEDE on purity and the dependency question, with one correction. CONTEST the cache key and the "never wrong proof" claim.**

- **Dependency status:**
  - `golang.org/x/tools` is not in `go.mod`'s `require` (confirmed). It is already in the module graph: `go.sum:218-220` lists `golang.org/x/tools v0.52.0`.
  - Adding it as a direct requirement adds no new module to the graph. It does add new code to the binary and a licence line (BSD-3).
  - `gcexportdata.Write`/`Read` are pure Go, so CGO_ENABLED=0 holds.
  - I CONCEDE my r1 "new dependency" framing: it is new to the build, not to the graph.
- **The advocate's key is incomplete.** "Go version + package path + hash of its files + keys of its imports" misses several inputs that change type-checking results:
  - **GOOS/GOARCH and build tags.** They select files; the "hash of its files" covers this only if it is the hash of the files *selected* under the current build context, which must be stated.
  - **The `go` directive language version** (`types.Config.GoVersion`). It changes accepted features such as range-over-func and generic type aliases.
  - **The x/tools version.** The export format can change between releases.
  - **GraphLume's own `strip.go` version.** Bodies are stripped before checking, and a change to stripping changes what is exported.
  - **cgo files.** Pure go/types cannot see cgo-generated declarations; how `gotypes` treats `import "C"` today is **[unverified]**. Exporting a package with missing cgo symbols bakes the omission into the cache.
- **"A stale cache degrades to a full check, never to wrong proof" holds only if the key is complete.** An incomplete key produces confidently wrong `exact` edges. The required guard is a periodic and CI **equivalence test**: an incremental check against a cold full check must give byte-identical edge sets. That test must run on at least one multi-GOOS repo.
- **"~15 s → <1 s"** stays UNPROVEN. The measured baseline is 12.8 s (`internal/pipeline/incremental.go:503-506`, per the advocate). Reverse-importer plus interface-intersecting scope can still pull in most of a module for edits to core packages, so report p50 and p95 over a realistic edit trace, not a best case.

### B4. npm lockfile + `npm ci --ignore-scripts` for provisioning (advocate §2.3)
**CONCEDE that it is the right fix.** The advocate correctly found the gap: `provision.go:56-60` says the dependencies "are not" checked, "with no lockfile and no digest of ours". **CONTEST four implementation details the advocate skipped.**

1. **`npm ci` does not do `--global`.** The current install uses `npm install --global --prefix ~/.graphlume/npm` (`provision.go:~955-960`). `npm ci` needs a project directory with `package.json` and `package-lock.json`.
   - The layout therefore becomes `<toolchain>/<indexer>@<ver>/{package.json,package-lock.json,node_modules/.bin}`.
   - `ExecRunner.LookPath` and `locateInstalled` must change to match.
   - The embedded `package.json` must depend on the verified tarball (`file:` reference) or on the exact version, with the lockfile's `integrity` covering it.
2. **Lockfile integrity is only as good as how it was generated.**
   - `npm ci` verifies every `integrity` (sha512) in the lockfile, and because the lockfile is embedded in the binary those digests become **ours**. That is the real gain over trusting whatever the registry serves at install time.
   - But the lockfile must be generated in a clean environment and reviewed in the pin-bump PR. The scheduled pin-refresh job the advocate proposes (Missing point 6) must regenerate it **and** show the diff of transitive packages.
3. **Platform-optional native dependencies.**
   - If any indexer pulls an `optionalDependencies` native binary (esbuild-style), the lockfile must contain all platforms' entries, and `--ignore-scripts` may break packages that fetch binaries in `postinstall`.
   - scip-typescript and scip-python appear to be pure JS **[unverified]**. Add a test that runs each indexer after `npm ci --ignore-scripts` on all three OSes.
4. **Registry configuration still leaks in through the environment.**
   - `scratchDir` correctly avoids the repo's `.npmrc` (`provision.go:865-876`), but the install passes `Env: os.Environ()`. So `npm_config_registry` and the user's `~/.npmrc` still apply.
   - With an embedded lockfile, a mirror that serves different bytes is caught by the integrity check, which is good.
   - However, `npm_config_ignore_scripts=false` in the environment does **not** override the CLI flag. It is safe, but state it.
   - Node itself remains unpinned; the advocate notes this.

### B5. Streaming per-project proof import with short locks (advocate §2.4)
**CONTEST.** The advocate says it "needs no new database" and is "a scheduling change inside `RunCompilerIndexers`". The code shows three invariants that make it more than that.

1. **Streaming already exists, but only for the foreground path.**
   - `compilerindex.go:433-438` says background enrichment "imports nothing until every indexer has exited".
   - The foreground path already imports as each indexer finishes (`stream.importing(i)`, `compilerindex.go:545-561`), under one long-held lock.
   - So the real change is **releasing the lock between projects**, and that breaks the next two invariants.
2. **Shared importer state forbids interleaved writes.**
   - `SharedTables`: "do not share it across runs or across a write of symbols" (`scipimport/import.go:526-528`).
   - `MarkScope`: "must not be shared … by imports with other writes to the run between them" (`import.go:270-271`).
   - Once the lock is released between projects, an edit refresh can write symbols, which invalidates both.
   - The fix is either to reload the tables after every re-acquire (costly: `reg.Files` plus every symbol on pulse) or to keep a symbols-generation counter and reload only when it moved. Either way it is new work, and an unmeasured cost.
3. **Proof application and withdrawal run once, at the end.**
   - `proof.Apply`, `WithdrawContradictedCalls` and `PruneFileCallers` (`compilerindex.go:573-591`) run after **all** imports.
   - If readers see per-project imports before that, they see exact edges **next to the heuristic edges the compiler contradicts**. That is precisely the "callers that do not exist" state `withdrawContradicted` was written to remove (`import.go:992-1000`).
   - Per-project streaming must therefore run `Apply`/withdraw/prune for that project's checked files inside each short lock. Today `Collect(proof)` accumulates across the whole pass.
   - The withdrawal rule's second condition ("D must itself be declared in a file the compiler checked") can flip as later projects land. So a withdrawal decision made early may need revisiting at the end. Withdrawal is a delete, so it must be conservative and must not be redone in a way that deletes newly valid edges.

**Acceptable version:** in each short lock, import the project's documents, then apply and withdraw scoped to the files that project checked. Reload the shared tables if the symbols generation changed. Run a final whole-run withdraw/prune pass at the end. Gate it on an equivalence test: streamed result == batch result.

### B6. CI-pulled proof trust (advocate §2.2 and Missing point 1)
**AGREE in substance, and SHARPEN.** The advocate marks "how `findArtifact` filters by workflow or branch" as unverified. I verified it in r1: `internal/cli/index_artifact.go:559-679` filters **only** on artifact name and `head_sha`, and an **empty `head_sha` passes** (`if x.WorkflowRun.HeadSHA != "" && !EqualFold(...) { continue }`). It does not check event, branch, workflow path or conclusion, and it picks the newest by `CreatedAt`.
- So this is not a "provenance would be nice" item. It is the highest-severity item in the blueprint debate, because pulled edges enter the `exact` tier.
- **Additional point:** pulled edges must carry provenance, so `--min-confidence exact` can exclude CI-pulled proof and policy/SARIF can say where an exact edge came from.

### B7. `export --html` (advocate §4.2: "No single-file HTML export exists")
**CONTEST.** `internal/cli/ui_export.go:98-99`, the `ui export` command, already writes a self-contained HTML/SVG view (I verified it in r1). The advocate grepped `export` for an `"html"` format and missed the `ui` subcommand.
- The advocate's additions are still worth having: aggregate by default, tiers on edges, `low` excluded, the `--redact-paths` notice.
- They are additions to `ui export`, not a new exporter.
- Excluded from the top 10 as "exists".

### B8. `server.json` (advocate §4.1; my r1 N23)
**CONCEDE most of my r1 point.**
- The `mcp-registry` job runs `./scripts/release/update-manifests.sh "$TAG_NAME"` before reading `.version` (`release.yml` mcp-registry job, ~L764). It skips if the version is already listed, logs in with `github-oidc` (`id-token: write` "proves ownership of io.github.sutrakam/*") and verifies the publisher binary with cosign.
- So the committed `1.0.0` is a template that release stamps, and the namespace auth question is answered: OIDC.
- **What remains:**
  - The committed file shows private-path URLs. `publish.sh` rewrites them, so this is cosmetic.
  - The OCI entry needs an existing index, so a first-run path is still needed (agreed with the advocate).
  - A CI check that the stamped version equals the tag is cheap insurance.

### B9. Default profile (advocate §3.2)
**CONCEDE: the advocate found more than I did.** There are three disagreeing defaults:
- `config.go:105` `MCPMinimal` ("the default")
- `setup.go:27, 48` `standard`
- `init.go:407` `compact`

My r1 said only that `init` = compact and `setup` = standard. "10K+ per turn" stays WRONG. I agree the choice between compact and minimal should be made by the agent eval, not by schema size.

### B10. Smaller CONCEDEs
- **DCO:** my r1 concern about the mirror inbound path stands. I CONCEDE the rest of the advocate's plan: DCO text, a workflow check, no CLA.
- **SLSA level:** I agree with the advocate that marketing must say "signed provenance (SLSA Build L2)", not L3.
- **Winget:** the advocate is right that `packaging/winget/` exists with **no** release job (job list: verify, release, provenance, bundle, homebrew, scoop, npm, pypi, vscode, linux-packages, aur-nix, mcp-registry, image). I CONCEDE that my r1 N29 ("already exists") overstated Winget.
- **The air-gap bundle** (`indexers bundle` / `install --from`) is a good addition I did not propose. CONCEDE. It must carry each tool's licence (the advocate says so; it matches my N5).
- **Symbol-addressed edits** (Serena-style) are outside the blueprint's stated scope. I see it as a new safety surface; agree with the advocate's gating (`standard`+ and `allow_writes`). Do not include it in launch work.

---

## C. Revised verdict counts (my r1 → r2)

- **N4** competitor matrix: FLAWED → split. Facts CONFIRMED (Graphify licence conceded); claims built on them FLAWED.
- **N23** server.json: FLAWED → CONFIRMED (stamped and published via OIDC), with a minor first-run gap.
- **N29** distribution: CONFIRMED → FLAWED for Winget only (no job).
- **N18** go/types export data: stays FLAWED, now on the key and equivalence grounds rather than the dependency.
- **N16** calibration: FLAWED → CONFIRMED-with-conditions for the advocate's offline-table version.
- **N14** streaming: stays FLAWED. The advocate's version is also FLAWED (lock release vs SharedTables/MarkScope/end-of-pass withdrawal).
- **N21** hooks: the blueprint version stays FLAWED. The advocate's ranged-read alternative is UNPROVEN as a default and acceptable as opt-in without `allow`.

---

## D. Final ranked top 10 blueprint actions worth doing (excluding what already exists)

1. **Authenticate pulled CI proof** (`scip pull`, `index pull`, `snapshot pull`).
   - Require `event=push` on the default branch or protected refs, a pinned workflow path, `conclusion=success`, and a non-empty `head_sha` equal to HEAD.
   - Attest the artifacts in `action.yml`, and run `gh attestation verify --signer-workflow` on pull.
   - Mark pulled edges with provenance.
   - Never auto-pull PR artifacts.
2. **Close the npm transitive-dependency gap:** an embedded `package.json` + `package-lock.json` per npm-channel indexer and `npm ci --ignore-scripts` in a per-indexer directory under `os.UserCacheDir()`. Regenerate the lockfile in the pin-bump PR with a transitive diff. Add a cross-OS smoke test.
3. **Per-language build consent (B5) plus the "[c] CI-only" choice.** Consent lives in user config, and the org policy file can only restrict.
4. **Installer provenance verification.** `install.sh`/`install.ps1` verify the cosign bundle or `gh attestation` when the tools are present, and otherwise print clearly that provenance was not checked. Claim "SLSA Build L2", not L3.
5. **`indexers list` with Files, Proof %, Fix and `--json`/`--strict`.** No new `doctor --indexers`, and no auto-running of repo builds. Add `rustup which rust-analyzer` discovery with `RUSTUP_AUTO_INSTALL=0`.
6. **Unify the MCP default profile** (three disagree today: `config.go:105`, `setup.go:27`, `init.go:407`). Pick compact or minimal from the agent eval on task success plus total tokens.
7. **Offline calibration table per (language, rule):**
   - scored from pre-withdrawal heuristic output against compiler oracles;
   - Wilson lower bound with a minimum n;
   - "uncalibrated" caps for oracle-less languages;
   - keyed on the typed `ResolutionReason` (C5 first);
   - tier changes listed in CHANGELOG.

   Reconcile the repo's 66% vs 0-2.8% low-tier figures first.
8. **Licence hygiene for an open-source launch:**
   - resolve the 30 "unknown" rows in `THIRD_PARTY.md`;
   - generate it from the release binary (`go version -m`), not the module graph;
   - add per-image and per-offline-pack licence sections (JDK GPLv2+CE in images);
   - DCO with a documented mirror inbound path that preserves authorship and sign-off;
   - add AUTHORS and a trademark note.
9. **Air-gap indexer bundle** (`indexers bundle` / `install --from`), verified against the same pins and carrying licences. Document proxy/CA inheritance per OS, and keep refusing checksum-disabling env vars.
10. **Package `graphlume-bench` from the existing harness**, with:
    - pre-registered metrics;
    - public repos only (pulse is private);
    - losing rows included (cold index 3-6× slower);
    - competitors anonymised unless reproducible by their maintainers;
    - no sub-ms or "proving" language.

**Deliberately not in the top 10:**
- **Streaming per-project proof:** worth doing only after the lock hand-off and with the scoped apply/withdraw in each lock (B5). It needs design first.
- **Package-scoped go/types export data:** after measurement, with a complete key and an equivalence test (B3).
- **Ranged-read hooks:** opt-in experiment only (B1).
- **Winget release job:** small; bundle it with item 4.
- **OAuth 2.1, GoReleaser, S3 push, the daemon and the 3-DB split:** DEFER or REJECT.
