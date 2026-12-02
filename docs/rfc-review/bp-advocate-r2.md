# Blueprint rebuttal, advocate round 2

Scope: every item where bp-skeptic-r1.md differs from bp-advocate-r1.md. All checks were read-only (repo `dev`, the GitHub API on 2026-12-02). Citations are file:line in /Users/satyendra/Documents/AI-TOOLS/graphlume.

## A. The five items the coordinator asked about

### A1. Pulled-proof authentication (N7, missing point 1): CONCEDE and strengthen

What the code does:

- `internal/cli/index_artifact.go:391-393`: `ghArtifact.WorkflowRun` decodes only `head_sha`. Event, head_branch, workflow path, conclusion and run id are never read, so they cannot be checked.
- `index_artifact.go:664`: `if x.WorkflowRun.HeadSHA != "" && !strings.EqualFold(...)`. An artifact whose run carries an empty head_sha is accepted. That fails open.
- `index_artifact.go:671`: among the remaining artifacts, the newest `CreatedAt` wins.
- `index_artifact.go:562-577`: `findArtifact` falls back to artifacts for earlier commits.
- The name is `prefix + sha`, and the uploader chooses it.

What this means:

- Anyone whose workflow can upload an artifact to the repo can supply the proof that gets picked. That includes a workflow triggered by a pull request from a branch inside the repo.
- On public repos, pull_request runs from forks get a read-only token but can still upload artifacts to the base repo's run list. That pull_request-from-fork artifacts are listed by this endpoint is unverified, but plausible.
- Pulled edges become `exact` (invariant I1). So a forged artifact plants exact-tier lies. This is the most serious finding in the blueprint debate. My round-1 note ("unverified", bp-advocate-r1) understated it.

Fix, in order of cost:

1. Fail closed on an empty head_sha. This is a one-line change at :664.
2. Decode `workflow_run.{id, head_branch, event}`, then call `GET /repos/{r}/actions/runs/{id}` for `path`, `conclusion` and `event`. Accept the artifact only when all of these hold:
   - event is `push` (or `schedule`/`workflow_dispatch`) on the default branch;
   - conclusion is `success`;
   - `path` equals a pinned workflow file, configurable and defaulting to the one `action.yml` documents.
3. Attestation:
   - `action.yml:136,146` uploads with `actions/upload-artifact@v7`. Add `actions/attest-build-provenance` over the artifact digest.
   - In `index pull`, run `gh attestation verify <file> --repo <r> --signer-workflow <path>` when gh supports it.
   - Make it required with `--require-attestation`, and the default once a release has shipped it.
4. Provenance on edges. Mark imported edges `source='compiler-pulled'` with the run id, so `graphlume accuracy`, `status` and the MCP answer can say "exact (pulled, run N)". A local `scip index` stays plain `exact`.
5. `snapshot pull --from FILE` (snapshot.go) checks only the SHA. A local file is the user's own act, so label it pulled-unverified rather than block it.

Of the skeptic's fix I keep everything except "no S3 push in core". I agree, and it was never in core.

### A2. Competitor facts (N4): settled from primary sources

Source: `gh api repos/<owner>/<repo>` (stargazers_count, license.spdx_id) and the repo's LICENSE files, 2026-12-02.

| Tool | owner/repo used | Stars | Licence (primary) | Verdict on the dispute |
|---|---|---|---|---|
| Graphify | Graphify-Labs/graphify (safishamsi/graphify redirects here) | 156,180 | The repo ships **two** files: `LICENSE` (Apache-2.0, the SPDX the API reports) and `LICENSE-MIT` ("MIT License, Copyright (c) 2026 Safi Shamsi"). The README badge says Apache-2.0 only. | **Skeptic right; I concede.** The repo ships both files, so "dual MIT/Apache" is accurate. Whether it is a user's choice of either licence, or MIT for part of the tree, is not stated in the files I read (unverified). |
| Serena | oraios/serena | 31,904 | API reports NOASSERTION. LICENSE says SolidLSP is MIT and the Serena application is GPL-3.0-or-later. | GPL-3.0-or-later is confirmed by the LICENSE file. When it moved to GPL is unverified, so the blueprint should say "is", not "moved to". |
| codebase-memory-mcp | DeusData/codebase-memory-mcp | 49,505 | MIT | Third-party star counts conflict. Use the API figure with its date, or drop star counts altogether. |
| GitNexus | abhigyanpatwari/GitNexus | 49,026 | PolyForm Noncommercial 1.0.0 (LICENSE). API reports NOASSERTION. | Not open source in the OSI sense. Say so. |
| repowise | repowise-dev/repowise | 8,437 | AGPL-3.0 | none |
| CodeGraph | colbymchenry/codegraph | 79,424 | MIT | That this is the "CodeGraph" the blueprint means is an assumption (unverified). |

Rule for the public docs: every number carries its date and its owner/repo, or it is cut. BENCHMARKS.md already anonymises the tools ("Other tool A/B"). Keep that, and do not publish the comparison table.

### A3. Low tier: 66% (BENCHMARKS.md) vs 0-2.8% (docs/accuracy.md): both are what they say; the docs must stop implying they measure the same thing

**BENCHMARKS.md:38-46 (the 66% figure)**
- Judged by hand.
- Round 2, fresh samples.
- 14 projects in 14 languages the resolver was not tuned on.
- 280 low edges.
- "Correct" means a human read the source and agreed the target was right.

**docs/accuracy.md:27-31 and :102 (the 0-2.8% figure)**
- Judged against a compiler index.
- 5 repositories, 3 languages (Go, TypeScript, Python).
- Only 218 low edges.
- Dominated by prometheus (16,985 of the judged edges overall).

**Which is right**
- Neither is wrong. They have different populations, different judges and different languages.
- The compiler judge is stricter. Where a compiler exists it is the ground truth, and it gives near zero for exactly the languages where users will have SCIP anyway.
- The hand figure covers languages with no compiler and admits a lenient judge.

**docs/accuracy.md:35-40 is already marked "Superseded in part, 13 November 2026"**
- That note concerns the medium-tier reading, not low.
- So the repo already concedes that the compiler-adjudicated set does not generalise. That cuts against reading 0-2.8% as universal, too.

**What the tier semantics should say**
- "low: a name match, not a claim". This matches the tier promise at BENCHMARKS.md:46 and accuracy.md:102.
- The agent guidance stays "ignore low", which is right under either figure.

**Fix**
- In both files, give both numbers with judge, population and n.
- Do not quote 66% as a precision figure in any marketing.

**Concessions**
- I concede the skeptic's survivorship point: `withdrawContradicted` deletes edges before judgment, so measured precision on the surviving set is inflated. Report precision with the count withdrawn.
- I also concede pre-registration (N27).

### A4. Token in the URL path (N25): CONCEDE, narrower than claimed

- `serve_http.go:28-30, 252-253`: in single-user mode `/mcp/<token>` is accepted. The token then appears in proxy and access logs, in shell history and in Referer headers.
- **Partial contest:** shared (team) mode already refuses the path form (`serve_http.go:239-241`: "/mcp/<token> is never authorized here").
- So the exposure is single-user `serve --http`. With `--allow-remote` it reaches a network.

Fix:
- Refuse the path form whenever `AllowRemote` is set, or when the listen address is not loopback (`checkListenAddr` at :284).
- Keep it on loopback only, for clients that cannot send headers. Print a one-line warning when it is used.
- Never echo the path form in the printed endpoint (:297) when remote.

OAuth stays DEFER. The skeptic and I agree on that.

### A5. THIRD_PARTY.md (N5): CONCEDE in full

- THIRD_PARTY.md:6 says "Every module below is compiled into the released binary". That is false. The file lists:
  - test-only modules: `stretchr/testify` :117, `google/go-cmp` :75, `pgregory.net/rapid` :187;
  - cgo tree-sitter grammars (:118-125), which a `CGO_ENABLED=0` release does not link.
- 31 lines contain "unknown", for example `cyphar.com/go-pathrs` :14, envoy :34 and go-openapi :48,50. :7 says this means none was found in the module cache.
- MPL-2.0 is present (filepath-securejoin :28, hashicorp/golang-lru :81). It is file-level copyleft, which is compatible with Apache-2.0 distribution, provided the MPL source notice is honoured.

Fix:
- Generate the table from `go version -m dist/graphlume_*` per release target, so it lists only what is linked.
- Resolve each licence with a licence scanner (go-licenses or equivalent; the tool choice is open).
- Fail the release job on `unknown` or on a non-allowlisted licence.
- Ship the file inside the archives.
- Separate note: a container image that bundles a JDK carries GPLv2+CE. Give the image its own notice.

Most of the unknowns come from the otel/grpc/envoy tree. That ties into N26: wiring observe opt-in only, or removing it, deletes most of the unknown rows. I support removing `internal/observe` if no caller is added this release, since no `observe.Init` callers exist.

## B. The remaining items where we differed

| Item | Ruling | Reason / revised solution |
|---|---|---|
| N2 DCO and the mirror | CONCEDE | `scripts/publish.sh:45-73` rewrites the module path for the public mirror. The inbound path is: accept the PR on public, `git am` it into private with the author and `Signed-off-by` preserved, and add a DCO check on public only. The single-author rule in my memory notes applies to my own commits, not to contributors'. This needs an explicit maintainer decision before the DCO is announced. |
| N8 proof key | CONCEDE | Also key pulled and streamed proof on indexer name and version, plus build config (Go build tags, Rust cfgs/features, C defines, tsconfig hash). Today `compilerpull.go` matches per-file content hashes only. |
| N10 temp-dir configs | CONCEDE (prototype first) | Relocating tsconfig changes `rootDir` and document paths, and pyright resolves `executionEnvironments` relative to the config. My round-1 fix stands only after a prototype shows identical SCIP document paths. Meanwhile, add crash cleanup for files staged by `stagePythonConfigs` (compilerindex.go:646-686): a marker file plus a sweep at startup (missing point 6). |
| N14 streaming proof | CONCEDE the shape | One committed sub-run per subproject. Withdraw contradicted edges only for documents that sub-run covers. My point stands that it needs no enrichment.db (compilerindex.go:433-438). |
| N16 calibration | CONCEDE | See A3. Survivorship, determinism (fixed seeds and sample lists checked in) and a held-out set of repos. |
| N17 guided.go:407 | CONCEDE | registry/guided.go has 143 lines, so the citation is wrong. The resolver-side guided candidate code lives elsewhere. Drop the line reference. |
| N18 cache key | CONCEDE | GOOS, GOARCH, tags, Go version, go.mod/go.sum and cgo, plus an equivalence gate: a cached and a fresh index must be byte-equal on edges (invariant I5). |
| N19 profile | CONCEDE | `init` already defaults to compact (init.go:407). Measured schema tokens: compact ~980, standard ~6.6k (profilebudget_test.go:15). The win is about 5.6k once per session and prompt-cached, so it is a low priority. I dropped it from the top 10. |
| N21 hooks | Agreed fix, CONTEST one fact | The fix is the same as mine: rewrite with `updatedInput` (narrow the Read to a line range), and do not deny. The Claude Code hooks docs list `additionalContext` for PreToolUse, so it is not unverified. The skeptic is right that deny plus additionalContext is self-contradictory. |
| N22 multi-row INSERT | CONCEDE | It would break per-file SAVEPOINT rollback (writer.go:353-415). Stays DEFER. |
| N23 server.json / registry | CONCEDE | server.json says 1.0.0, and its `.mcpb` URLs point at the private-owner v1.0.0 release. Under the single-v1.1.0 rule: bump to 1.1.0 and point at the public repo. Publish only from the public tree, through an explicit maintainer action, never automatically from CI. Add a first-run "no index yet" answer. |
| N24 HTML export | CONCEDE (my error) | `ui export` already writes self-contained HTML (ui_export.go:98-99). Removed. |
| N26 observe | CONCEDE | Opt-in only, or remove it (see A5). |
| N27 benchmark rules | CONCEDE | Pre-register metrics, publish negative results, report with and without compiler proof, and include cold-index time. BENCHMARKS.md already shows indexing 3-6x slower cold. |
| N28 GoReleaser | CONCEDE | release.yml already covers this, so migrating to GoReleaser is churn. |
| N31 egress | CONCEDE and promote | Make a table of every network path with its opt-in: gh pull, indexer provisioning (provision.go, `allow_network_downloads`), npm, docker, serve. Add a zero-egress test as a release gate (offline index of a fixture, with network namespaces or a proxy that fails on any connect). |
| Tier 3 docker `:ro` + `--network=none` | HOLD my round-1 position | run.go:443-446: Maven needs the network and a writable target. Use offline only with a pre-seeded `.m2` volume, not as a default. |

## C. Final ranked top 10 (excluding everything that already exists)

1. **Authenticate pulled proof.**
   - Fail closed on an empty head_sha.
   - Check event, branch, pinned workflow and success conclusion.
   - Add an attestation in action.yml, verified on pull.
   - Mark edges `compiler-pulled` with the run id.
   - Where: index_artifact.go:391,664; action.yml:136.
2. **Refuse `/mcp/<token>` off loopback.** Where: serve_http.go:252; one guard plus a test.
3. **Regenerate THIRD_PARTY.md from `go version -m` on release binaries.** Fail on unknown licences, and ship the file in the archives.
4. **Reconcile the accuracy claims.** Show both low-tier figures with judge and n. Report the withdrawn count, use pre-registered metrics, and give fixed sample lists.
5. **Key proof by indexer version and build config**, and gate any cache with an equivalence test (N8, N18).
6. **Release coherence.** server.json at 1.1.0 pointing at the public repo, a manual-only registry publish, and a check in CI that the versions agree.
7. **Egress inventory and a zero-egress release gate** (N31).
8. **Hooks: replace the whole-file Read deny with an `updatedInput` range rewrite**, and add the outline as `additionalContext`. Where: hookrouter/router.go:284-337.
9. **Streaming proof per subproject**, with scoped withdrawal (N14). Add crash cleanup of staged Python configs. Prototype the temp-dir config relocation before promising it.
10. **Inbound contribution path for the mirror.**
    - A DCO check on public.
    - `git am` into private, preserving author and Signed-off-by.
    - Documented in CONTRIBUTING.
    - Decide before announcing contributions.

Removed from my round-1 list because the thing already exists or the gain is small:
- HTML export (`ui export`).
- The init profile switch (already compact).
- GoReleaser.
- Multi-row INSERT (DEFER).
- OAuth (DEFER).

Removed as already shipped:
- Release signing and SBOM (release.yml).
- `indexers install`/`pins`.
- `scip pull --from`.
- `snapshot pack`.
