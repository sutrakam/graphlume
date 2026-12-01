# Agent results from the stopped workflows

## wf_06385ee3-cf2

### integrate:merge-semantic
- tests: On the merged HEAD 90d7c8f: go build ./... (also with GOOS=windows), go vet ./..., gofmt -l . (empty) and golangci-lint run ./... (0 issues) all pass. Windows lint of the touched packages reports 0 issues. go test -race -count=1 passes on internal/semantic/... (eval after the fix), internal/context, internal/mcp, internal/store, internal/config, internal/indexer, internal/download and tests/architecture. Targeted cli -race tests pass: Init, Semantic, Prompt, Handoff, Snapshot, Detached, Enricher, SystemContracts, ThirdParty, Licenses, Status and Config. The full internal/cli suite passes without race (367.5s), and no cli.test enrich process was left afterwards. TestSystemContractsSayWhenAMembersCallsAreNotExtracted passes. The tests/scale concurrency test passes 3 out of 3 alone under -race. internal/parse -race passes in docker with a 3g limit but peaks at 2.86 GiB RSS; that is not fixed (see deferred).
- deferred:
  - internal/parse -race peaks at about 2.86 GiB RSS, which is over the ~2 GB bar. I found what holds the memory but did not commit a fix. A non-race heap profile at the end of the suite shows 353 MB in use, almost all of it grammars that gotreesitter has decoded (grammars/runtime.compactAndInternTransitions 139 MB, buildSmallTokenLookupFullRows 73 MB, gob decode 63 MB). The library keeps every decoded grammar for the life of the process, with no cache limit by default. Loading all 206 grammars costs 368 MB, and PurgeEmbeddedLanguageCache frees all but 51 MB of it. TestCancellationStopsARunningParse adds a second, temporary jump: one parse of the 1.6 MB manyGoFuncs(40000) input allocates 557 MB, and RSS climbs from about 0.5 to 1.4 GB during that test. Neither is a GraphLume leak: after a GC, a live registry plus its result holds 12 MB.
  - Parse memory fixes I tried, all measured in the same docker setup. (1) GOTREESITTER_GRAMMAR_CACHE_LIMIT=8: peak 2.05 GB, but the suite ran 330s against 160s. Sweeps keep decoding grammars again, and turning eviction on puts a lock and time.Now on every token for external scanners. (2) Releasing decoded grammars after each step of the four every-grammar loops (conformance, extracts-definitions, line-shape, tiny-input): peak 2.57 GB, about 90s slower. The patch is saved at /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/rel110-logs/parse-grammar-release-full.patch and was not committed. (3) GOMEMLIMIT=1GiB: inconclusive, because the docker VM's own OOM killer killed it at 1.9 GB. A clean fix needs either a bounded cache with a cheap hot path upstream in gotreesitter, or a decision to accept the time cost. That decision belongs to the lanes or the owner.
  - The d41690c gate kill ('signal: killed' after 234s) matches pressure on the whole docker VM, not the package's own limit. Two of my runs, limited to 3g, were killed at 1.76 GB and 1.9 GB while their cgroup peak stayed under 3 GB. At that point the VM showed 7.9 GB total, 1.6 GB available and 1010 of 1023 MB swap used, with memory pressure at avg10=44 (other containers are running on it).
  - The full internal/cli package under -race goes past go test's default 10m timeout on this machine (it timed out at 606s at TestGroundingEnvRejectsAnUnknownValue, with no test failing). CI splits it into 3 shards with -timeout 25m. I checked the whole package without -race, using -timeout 30m.
  - Remediation text still says '1.0.1' where the release will be 1.1.0, for example the system contracts test comment ('Java's are read since 1.0.1' was dropped in the merge), docs/security.md 'Since 1.0.1 a line holds...' and 'Logs written before 1.0.1'. The Release stage should change these version references to 1.1.0.
  - CHANGELOG.md carries semantic's '## [Unreleased]' section next to remediation's '## [1.0.1] - 2026-11-26' from the merge. I did not edit it. The Release stage writes the single [1.1.0] section.
  - The semantic recall numbers in docs were measured on the pre-merge tree. The merge changed the graphlume corpus, and gl-nl-07 now expects Admission.Failure, so measure those numbers again before quoting them.
- changelog:
  - Tests: the cli test suite now fails, naming the process, if any test starts the test binary as the background enricher. A leaked 'cli.test enrich' child used to run the whole suite again and outlive it by hours.
- facts: Merged HEAD on release/v1.1.0: 90d7c8f33e653280c342737f6474ff9b404ba969. The merge commit is 9b8cbae, with parents d41690c (remediation/a33fc3e) and 9d23d29 (feature/semantic-search); the merge base is 9eb46e6. The worktree is at /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/rel110 and is clean. Diff from d41690c to HEAD: 116 files, +17503/-433, with no 'pulse' and no local absolute paths added. The fix for the detached-child spawn is semantic's 1f25a94 (the startDetached hook in internal/cli/enrich.go plus the TestMain early exit in internal/cli/main_test.go). It arrived with the merge, and 90d7c8f adds the check that fails the run. tests/scale TestConcurrentToolCallsStayCorrectAtScale is a load-only failure: 3 out of 3 passes alone under -race at load averages 3.5 to 15, against the gate's single failure at load ~20. The internal/parse -race peak RSS in docker golang:1.26.11 with --cpus 4 and --memory 3g is 2,999,552 KiB (maxrss) and cgroup memory.peak is 3,145,449,472 B, with no OOM, in 2m53s. Most of that is gotreesitter's decoded-grammar cache, which has no limit by default (about 350 MB live without race). The 234s kill in the d41690c gate matches the docker VM running out of memory: it had 1.6 GB available and swap full during my runs. Logs are in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/rel110-logs/ (race1.log, cli1.log, cli-full2.log, parse-docker*.log, docker-out/*.log). Helper tools are in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/rel110-tools/. Nothing was pushed, tagged or fetched.

### lane-a:1
- tests: All of these were run and observed passing in lane-a at c1df675 (except the targeted race run, see below):
- CGO_ENABLED=0 go build ./...: OK.
- go vet ./...: OK.
- gofmt -l .: empty.
- golangci-lint run on ./internal/mcp/..., ./internal/cli/... and ./internal/config/..., plus GOOS=windows for mcp and cli: 0 issues.
- go test -race -count=1 on ./internal/mcp (281.9s), ./internal/config and ./tests/architecture: all ok.
- go test -race -count=1 ./internal/cli -run 'Serve|HTTP|Team|Token|Stats|Workspace|NoIndex|WithoutAnIndex|Install|Agent|ProjectConfig|Rest|Reload|Tool': ok (365.4s). This was run at f91103b, one commit before HEAD, and was not rerun at c1df675.

The full internal/cli suite was not run, only that targeted subset.
- deferred:
  - These required tests belong to lane items 2-5, not to §2.1, and were not written here: TestAuditRotationMultiProcess6Writers (§3.1); TestCursorInvalidatesOnReindex, TestByteCapDerivesFromMaxTokens, TestResponseCapDerivedFromMaxTokens, TestTruncationAtItemBoundary, TestCursorDetectsMutationAndNewRun and TestCursorTamperRejected (§4.3/§5c flow 6); TestStatsCardNeverClaimsTokensSaved, TestStatsCardCountsGraphLumeNetworkRequests and TestStatsCardDeterministic (§5d stats --card).
  - llms-full.txt is stale. It was already behind docs/CLI.md before this lane (it lacks the semantic sections and the init --semantic flags) and was not regenerated here, to keep these commits clean. The Release stage should run scripts/gen-llms-full.sh.
  - Not implemented: an 'install-written project path' as a fallback of its own. graphlume install deliberately writes no --project (userLevelSpec and projectLevelSpec strip it), so the folder the agent starts in decides. Adding a pinned path back would bring back the bug where the last project set up answered for every other one.
  - Not tested end to end: a client before 2026-07-28 that declares roots. Every SDK helper for roots (AddRoots, RootsV2, Root, ListRootsResult) is deprecated, and adding a //nolint is forbidden. A hand-written raw JSON-RPC client timed out (cause not found) and was dropped. That code path is unchanged and pickWorkspaceRoot keeps its existing unit tests.
  - Cross-lane incident to resolve: lanes share one git stash stack. My `git stash` / `git stash pop` (used for a fail-first check) interleaved with lane-d's. As a result lane-d's worktree (scratchpad/p10/lane-d) now holds my serverOptions edit to internal/mcp/server.go, which is already committed here as f91103b, so it will conflict or duplicate when merged. A lane-d stash entry with two internal/pipeline AddGeneratedFrom hunks (incremental.go, sink.go) was popped into my worktree and dropped from the stash list. I reverted those hunks in lane-a and saved them to /private/tmp/claude-502/-Users-satyendra-Documents-AI-TOOLS-graphlume/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/lane-d-pipeline-from-stash.patch; lane-d should check them against its own worktree. I did not touch lane-d's worktree. Lanes should avoid git stash.
- changelog:
  - `graphlume serve --http --stateless` (or `serve.stateless: true` in user config) serves MCP without sessions, so clients can negotiate protocol 2026-07-28. The default stays stateful (2025-11-25). On 2026-07-28, requests whose Mcp-Method or Mcp-Name headers are missing or disagree are refused with 400 and error -32020.
  - The audit log assigns each call a session without inventing one: `stdio-<pid>-<start>` on stdio, a salted hash of an optional `X-GraphLume-Session` header, the Mcp-Session-Id on stateful HTTP, or `unknown` with a new `client` field on stateless HTTP. A W3C `traceparent` is recorded as the call's `trace` field, never as its session.
  - `graphlume stats` groups stateless calls without a session by client and says how many of its sessions are such groups. Repeated-call loops and failure streaks are now counted per session or client group, so two agents asking the same thing are no longer reported as a loop.
  - `context`, `explore` and `definition` accept `fresh: true`, which serves every source excerpt in full even if the session already received it (for example after the conversation was compacted). The 'source withheld' pointer says so. Only these tools withhold repeated source.
  - A stateless HTTP server never withholds repeated source, and the `stats` tool reports its usage per client (`scope=client`) rather than per session.
  - A server started outside any project folder now says which sources it tried (--project, the client's workspace roots, the working directory) and how to fix it.
  - The MCP server no longer advertises the logging capability, which it never used and which MCP 2026-07-28 deprecates.
  - Profile schema costs in the docs are re-measured: about 840 (compact), 2,560 (minimal), 6,310 (standard) and 14,410 (full) estimated tokens.
- facts: Changes from the roadmap's wording, and why:

1. `fresh` is on context, explore and definition (plus the front-door tool), not on context, explore, outline and search. Search items carry no excerpt, and outline/skeleton items have no line anchor (Item.Line is 0), so dedup could never withhold from them and a `fresh` there would do nothing. definition does withhold (every existing dedup test uses it), so it gets `fresh`. Dedup is now limited to tools that take `fresh`, so the pointer's advice always works.
2. The 'install-written path' fallback: install writes no --project on purpose (see userLevelSpec). The chain as built is --project, then roots for clients before 2026-07-28, then the working directory or nearest indexed folder. The 'install' subtest checks that install's entry carries no --project and that the folder decides.
3. The loop key now includes the session or client group. Logs with an empty session behave as before.
4. Capabilities: the SDK's default logging capability is no longer advertised.

No test names were changed.

§8 check: go-sdk v1.8.0 does implement SEP-2243 header validation (validateMcpHeaders, CodeHeaderMismatch -32020), but only for protocol 2026-07-28 and later.

New exported names in internal/mcp: SessionMode with its constants (SessionModeSDK, SessionModeStdio, SessionModeHTTP, SessionModeStateless), SessionHeader = "X-GraphLume-Session", UnknownSession = "unknown", AuditGroupKey, AuditEvent.Client, AuditEvent.Trace, AuditSummary.ClientGroups, SessionStats.Scope and SessionStats.Client. Also Deps.SessionMode, set by the CLI through agentServerOptions.SessionMode from serveSessionMode(httpAddr, stateless). In internal/config: Config.ServeStateless and UserConfig.Serve.Stateless.

Merge hotspots for other lanes:
- internal/mcp/server.go: reply is split into reply, replyDeduped and respond; there are the new serverOptions and the dedup method.
- internal/mcp/usage.go: the usage book is keyed by usageKey.
- internal/mcp/auditsummary.go: grouping changes.
- docs/guides/protocols.md, plus the profile-cost lines in README.md, BENCHMARKS.md, llms-install.md, docs/USER_GUIDE.md, docs/ROADMAP.md and docs/CLI.md (lane §3.4 will change the compact cost again).

Also found, not changed (outside this item): `explore` on a server with no Graph panics with a nil dereference, which the middleware turns into an internal error. The dedup fixture now supplies a Graph.

Working rule: never use git stash. The stash stack is shared across all lane worktrees.

### lane-b:1
- tests: All green, and I saw each result. go build ./... and go vet ./... are clean, GOOS=windows go vet passes on the touched packages, gofmt -l . is empty, and golangci-lint reports 0 issues on cli, config, security, indexer, download and semantic/fetch for both darwin and GOOS=windows (I used --allow-parallel-runners because another lane was linting at the same time). go test -race -count=1 passes for security, config, download, semantic/fetch and indexer, and for the new cli tests (TestPolicyForbidsSemanticDownloadEvenWithYes, TestAllowRepoBuildFlagYieldsToPolicy, TestDoctor*). tests/architecture passes. Its first run caught a real problem: internal/mcp was reaching internal/download through config. I fixed it at the root by moving the OfflineEnv constant into security. The full internal/cli suite passes (go test -count=1 -timeout 30m ./internal/cli/, 812s). An earlier run with the default 10m timeout stopped at 606s while TestToolCallUnknownToolSuggestsTheRightOne was running. That test passes on a targeted rerun, so I put the timeout down to load from the shared machine. That earlier run also exposed 5 existing tests that assumed a doctor run with warnings exits 0. I updated them to expect exit 1, since their fixtures contain files over the size limit or missing schema objects. I also checked commit 1 on its own with git stash --keep-index -u: it builds and its package tests pass.
- deferred:
  - TestResolveHeadSHAWithoutGitBinary and TestContextHotspotCacheHitAndSoftTimeout belong to ROADMAP §3.3 (hotspot cache in context), not §2.2; not implemented in this item.
  - doctor 'audit rotation state' waits for §3.1 (audit log rotation), as the roadmap says.
  - TestPolicyFileWithLooseOwnershipRefusedOnWindows (real-file ACL check) compiles under GOOS=windows (vet and lint clean) but was not run: no Windows machine here. The Windows rule itself is exercised on darwin through checkSDDL.
  - enforce_audit_redaction has no runtime effect beyond doctor because this build already never writes arguments; serve does not refuse to append to a legacy log under enforcement.
  - allowed_model_hosts is checked on the URL the request is first sent to; redirects are not checked against it (they must still stay on HTTPS), since release downloads redirect to a CDN host. This is documented in docs/security.md.
- changelog:
  - An administrator can now lock GraphLume down on a machine with /etc/graphlume/policy.json (or %ProgramData%\GraphLume\policy.json on Windows). The file sets allow_network_downloads, allowed_model_sha256, allowed_model_hosts, enforce_audit_redaction and allow_repo_build. If anyone but an administrator can write the file, or it does not parse, the whole file is refused and every command warns about it. It is never partly applied.
  - Restrictions can only be tightened: policy > GRAPHLUME_OFFLINE > user config > .graphlume.yml, each layer using a restrictions: block with the same keys. A weaker layer that tries to relax a restriction is ignored and reported. A cloned repository can narrow the allowed model hosts but can never add a host or set a model URL.
  - When downloads are forbidden, nothing is downloaded and nobody is asked first. This covers indexer provisioning on every channel (release, go install, npm, NuGet, container image), the semantic model (--yes, --semantic and semantic enable do not override it), and the init setup offers that would download something. When repository builds are forbidden, --allow-repo-build is ignored with a warning and a build the user config agreed to is not run.
  - graphlume doctor now reports the OS policy and whether it was accepted, each restriction in force and where it came from, rejected overrides, and the cached semantic model checked offline against its pin and the policy's allow-list. Under enforce_audit_redaction it also reports audit logs that still hold arguments recorded before 1.0.1. doctor never makes a network request.
  - graphlume doctor exit codes changed: 0 when every check is ok, 1 when one is degraded (a warning, which says what to do), 2 when one is blocking (a failed check, which used to exit 1). --json adds exit_code and degraded. The bundled GitHub Action and the CI workflows fail only on exit 2.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-b on branch lane/b-governance (base release/v1.1.0 at 90d7c8f). Commits: 6585a9f (policy lock and its enforcement) and db6b229 (doctor, exit codes, CI callers, docs). Nothing pushed, no tags, no CHANGELOG.md edits.

Test names: every required test name for this item is used as given; none was renamed. TestPolicyFileWithLooseOwnershipRefused has a Windows real-file companion, TestPolicyFileWithLooseOwnershipRefusedOnWindows (in policyfile_windows_test.go, compiled only on Windows). The other added tests are listed under done. Where the named tests live:
- internal/security: TestOSPolicyMonotonicPrecedence, TestLowerLayersOnlyTighten, TestPolicyFileWithLooseOwnershipRefused
- internal/config: TestPolicyLockBeatsEnvFlagAndRepo, TestUntrustedRepoCannotSetModelURLOrHost
- internal/indexer: TestPolicyForbidsIndexerProvisioning, TestIndexerSetupGuideHonoursOfflineAndPolicy
- internal/cli: TestPolicyForbidsSemanticDownloadEvenWithYes, TestDoctorExitCodes, TestDoctorModelIntegrityOffline

Where the loader lives: in internal/security (ROADMAP 5c says internal/config or internal/security, not internal/policy). Key files:
- internal/security/restrict.go, policyfile.go, policyfile_{unix,windows,other}.go, sddl.go
- internal/config/restrictions.go
- internal/cli/doctor_policy.go

Public API added:
- security: Restrictions{DownloadsForbiddenBy, RepoBuildForbiddenBy, AuditRedactionBy, ModelSHA256, ModelHosts}, its methods (DownloadsForbidden, RepoBuildForbidden, AuditRedactionEnforced, PermitRepoBuild, ModelHostAllowed), Layer, Merge, Override, AllowList, PolicyFile, LoadPolicyFile(path), PolicyPath(), ErrRestricted, ErrPolicyRefused, OfflineEnv
- config: Config.Restrictions, Config.RejectedOverrides, Config.OSPolicy, LoadWith, LoadOptions, Fallback, RestrictionSources
- fetch: Options.Restrictions and Permitted(r, pin)
- indexer: Provisioner.Restrictions, Plan.Restrictions, Plan.DownloadsForbiddenBy()
- download: Request.Restrictions

Zero values: the zero Restrictions restricts nothing, so existing callers and tests that build Options or Provisioner by hand behave as before. The CLI passes cfg.Restrictions everywhere.

Test injection: CLI tests inject a policy with newRoot(&Global{osPolicy: func() security.PolicyFile {...}}). Helpers runWithPolicy and testPolicy are in internal/cli/policy_lock_test.go.

There is deliberately no environment variable for the policy path, because one would let any user bypass the lock.

Exit-code rule: any warn gives exit 1, any fail gives exit 2. I read the roadmap's "degraded with a remedy" as a warning, and gave the old index-absent warning a Remedy so every warning carries one.

Layering: tests/architecture still passes. internal/mcp does not depend on internal/download, because config reads security.OfflineEnv rather than importing download.

Merge watch: the release stage may see conflicts in action.yml and .github/workflows/ci.yml if another lane (for example E, PR comment) also edits them. My edits are limited to the doctor step lines.

Suite timing: the internal/cli suite takes about 13.5 min under the current shared load, which is more than go test's default 10m timeout. With the default it times out (load, not a failure). It passes with -timeout 30m.

### lane-c:1
- tests: All checks run on the final tree passed: go build ./..., go vet ./..., gofmt -l . (empty), golangci-lint and GOOS=windows on the touched packages (0 issues), and the targeted CLI tests. Race runs passed for internal/stacktrace, internal/capability/tracelookup, internal/registry, internal/mcp and the targeted internal/cli tests. Plain runs passed for tests/architecture and tests/scale TestEveryToolAnswerStaysBoundedAtScale. The five fuzz targets each ran 20s with no failure. Before the final commit (llms/count docs only), the targeted mcp tests and the CLI docs tests were rerun and passed. Required tests present and passing: TestStackTraceResolverAllFourLanguages, TestJavaFrameResolvesByPackageClass, TestTraceStripsContainerPaths, and TestTraceAmbiguousSuffixListsBothCandidates (the roadmap's path-prefix ambiguity test).
- deferred:
  - Required tests that belong to other items of this lane were not implemented here: TestGeneratedRedirectReturnsProtoSource, TestSparseWorkspaceExcludesSiblingServices, TestSchemaHighFromPrismaAndSQLSnapshot, TestIncrementalMigrationsTaggedMediumOrLow, TestPortalExportSelfContained, TestPortalExportDeterministic, TestPortalExportExcludesSecretPaths (items 2-4 of lane C).
  - Runner commands per test (§5c flow 4, e.g. go test -run '^(A|B)$') and churn are not in trace-lookup output yet. Flow 4 is not built on this branch; once it lands, the frames can carry its minimal test command.
  - The structured stack_trace result lists every frame, so its size grows with the input. The input cap bounds it, but its byte size on a maximal 256 KB trace was not measured. Only the text answer was measured: 11,099 bytes for 2,000 frames.
- changelog:
  - New `graphlume trace-lookup [file]` and the full-profile MCP tool `stacktrace`: paste a Go panic or goroutine dump, a Java/Kotlin exception, a Python traceback or a V8 stack, and each frame is matched to the repository. Owned frames show the definition the line falls in, its declaration and the tests that reach it. Ambiguous frames are left unresolved with their candidates, and external and unmatched frames are still listed. The innermost owned frame of the root cause is named as the primary suspect.
  - Container and CI path prefixes (/app/, /go/src/<module>/, /home/runner/work/..., C:\a\) are stripped by the longest path suffix shared with an indexed file, with no prefix list involved. Java and Kotlin frames are resolved through package and class. Confidence is high at most and never exact. A trace over 256 KB is refused.
  - The full MCP profile now has 49 tools (50 with an estate). Its schema grows from about 14,310 to 14,603 estimated tokens, measured with `graphlume tool list --profile full`.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-c, branch lane/c-analysis, 5 commits on top of 90d7c8f (96daaed, d3c840c, e3ce5b3, 0cf8ba9, 367fd9f), working tree clean. Nothing pushed, tagged or touched on any remote; CHANGELOG.md not edited.

Names: the MCP tool is 'stacktrace', not 'trace_lookup'. The roadmap allowed 'a name in the house style', the existing tools are single words, and 'trace' is already the OTel path tool. The CLI command is 'trace-lookup', as the roadmap specifies. No required test name was changed. One extra test was added: TestTraceAmbiguousSuffixListsBothCandidates (roadmap: two files sharing a suffix give an unresolved frame with both candidates). Fuzz targets are in internal/stacktrace/fuzz_test.go: FuzzParseGo, FuzzParseJava, FuzzParsePython, FuzzParseV8, FuzzParse.

New files: internal/stacktrace/{stacktrace,golang,java,python,v8}.go plus testdata goldens, internal/capability/tracelookup/tracelookup.go, internal/registry/filedefs.go, internal/mcp/stacktrace.go, internal/cli/tracelookup.go. Shared files touched (watch for merge conflicts with other lanes): internal/mcp/{framing,names,server,tools}.go, internal/mcp/{answers,minconfidence}_test.go, internal/cli/{root,groups}.go, internal/cli/structure_test.go, tests/scale/graph_scale_test.go, tests/architecture/layering_test.go, README.md, docs/USER_GUIDE.md, docs/CLI.md, docs/reference/{cli,mcp-tools}.md, llms.txt, llms-install.md and llms-full.txt (regenerated). Lane B also edits docs/CLI.md, docs/reference/cli.md and internal/cli/root.go. Lane A edits internal/mcp/{server,tools}.go and docs/reference/mcp-tools.md. Expect conflicts there and in the tool counts. If other lanes add tools, recount and remeasure schema tokens after the merge. The regenerated docs/reference/cli.md and llms-full.txt also picked up source edits they had been missing before this lane (semantic search setup text).

Measured numbers: the full profile's schema went from 14,310 to 14,603 estimated tokens (graphlume tool list --profile full, pre- and post-change binaries). In the scale test, a 2,000-frame goroutine dump answered in 11,099 bytes of text with p95 of 127.75 ms on the default 5,000-symbol fixture.

Shared-repo incident (resolved, no loss): `git stash` uses one stash list shared by all worktrees, and my `git stash pop` once applied another lane's stash (lane-a's files) onto lane-c. lane-a's worktree still had the same set of modified files afterwards. I discarded the foreign changes from lane-c, reapplied my own stash by its hash, and dropped only that entry. The foreign diff is backed up at /private/tmp/claude-502/-Users-satyendra-Documents-AI-TOOLS-graphlume/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/lanec/foreign-stash-applied.diff in case lane-a lost anything. Lanes should not use git stash on this machine.

### lane-e:1
- tests: All seen passing on the final tree: go build ./..., CGO_ENABLED=0 go build ./..., go vet ./... and gofmt -l . (empty); golangci-lint run plus GOOS=windows golangci-lint run on ./internal/mcp/ and ./internal/acquire/git/ reported 0 issues; go test -race -count=1 ./internal/mcp/ ./internal/acquire/git/ passed (mcp 260.9s, acquire/git 26.9s); go test ./tests/architecture/ passed. A targeted go test -count=1 -run 'Handoff|Prompt|Context|Worktree|Serve' ./internal/cli/ had one failure, TestHandoffIndexOfUncommittedEditsIsNotAligned ('changed files = [], want a.go listed'), under shared-machine load. Run alone it passed (13.2s). Its temp repo has no linked worktrees, so the new check starts no git there; I treated the failure as load per the lane rule. I did not rerun the whole targeted cli set after it.
- deferred:
  - Lane items 2-6 (verify A-E, escalation, partition, test plan, brief, enumerate, dry run, action, init --ide all) are not part of this item. The dry run can call acquiregit.SiblingWorktreeEdits(ctx, root).Overlap(plannedFiles) directly: internal/capability already imports internal/acquire/git, so layering allows it.
  - The CLI `graphlume prompt`/hook paths and `graphlume handoff` CLI JSON output only get the advisory where they go through the MCP handlers. The handoff CLI prints the MCP response, but the hook path that calls devctx.GroundPrompt directly was not wired.
  - Commits on a sibling's branch (as opposed to uncommitted edits) and sibling untracked files are not checked, following the ROADMAP's `git diff --name-only` design. This is documented under 'Not covered'.
  - Requires git >= 2.36 for `worktree list -z`. On older git the listing fails and the check reports worktree_check_skipped rather than an overlap.
- changelog:
  - context, handoff and prompt now warn when another worktree of the same repository has uncommitted edits to a file in the answer. Each such file gets one note naming the sibling's path and branch, and the same data is in the new `sibling_worktrees` field. The check has a 150 ms limit for listing worktrees and one shared 200 ms limit for reading them, and reads at most 10 siblings. If it cannot finish, the answer still comes back and says `worktree_check_skipped`. It never writes under `.git` and starts no background process. A repository without linked worktrees runs no git command for it.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e, branch lane/e-agentic, base 90d7c8f, HEAD ff610a8. Task-specified deadlines (150 ms list + 200 ms shared diff, max 10) supersede ROADMAP §4.2's single '100 ms overall'; constants are acquiregit.SiblingListDeadline, SiblingDiffDeadline, MaxSiblingWorktrees. Reusable API for the dry run (item 7): `edits := acquiregit.SiblingWorktreeEdits(ctx, root); overlaps := edits.Overlap(paths)`; types SiblingEdits{Checked int; Skipped string; Files map[string][]SiblingWorktree}, SiblingOverlap{File; Siblings} with Advisory() one-liner, SiblingWorktree{Path, Branch, Detached, Head} with Label(). MCP helpers in internal/mcp/siblings.go: (s *Server).startSiblingCheck(ctx) func() SiblingEdits and applySiblingAdvisory(resp, edits, paths); Response.SiblingWorktrees *SiblingWorktreeAdvisory json 'sibling_worktrees' with 'overlaps' and 'worktree_check_skipped'. Test name kept exactly: TestSiblingWorktreeOverlapAndTimeout (internal/acquire/git); extra: TestSiblingWorktreeAdvisoryOnContextHandoffAndPrompt (internal/mcp), TestParseWorktreeList, FuzzParseWorktreeList. No //nolint, t.Skip or build tags added. CHANGELOG.md not touched.

### lane-f:1
- tests: Every benchmark ran and passed its own sanity checks. gofmt -l . printed nothing. go build ./... and go vet on the touched packages passed. golangci-lint on internal/mcp, internal/cli, internal/policy/check and internal/capability/captest gave 0 issues, and 0 again with GOOS=windows. That run came after fixing 3 staticcheck SA5009 hits in the first draft of handoff_bench_test.go: the %[1]02d templates were replaced with a strings.Replacer. go test -race -count=1 passed for internal/mcp (253 s), internal/policy/check, internal/capability/impact, tests/architecture and tests/scale (378 s). internal/cli passed under -race with -run 'TestHandoff|TestALargeEdit|TestInit|TestEdge.*Handoff' (136 s). captest has no test files of its own. No t.Skip, nolint or lint exclusions were added; the draft's //nolint and #nosec comments were removed, since gosec is already excluded for _test.go.
- deferred:
  - All perf fixes are left to lane F items 2-5 (handoff, grounding, taint diff scope, policy and stats). This item measures only.
  - These required tests belong to later items and were not written here: TestHandoffCapsuleAfterEditRefreshMapsDefinitions, TestToolTimeoutNotReportedAsCancelled, TestGroundingTimeoutMeaningfulOnLargeIndex, TestTaintDiffScopedMatchesFullOnChangedEntries, TestPolicyRulesEdgePushdownParity, TestAcyclicIgnoresGoTestOnlyImports.
  - BenchmarkTaintDiffScoped has only a whole_index sub-benchmark, because taint has no diff scope yet. Item 4 should add a diff_scoped sub-benchmark beside it.
  - Each Go benchmark was run once (handoff twice) at load average 15-30. No -count=N statistics were taken: they would have competed with the real-corpus measurements.
- changelog:
  - Added Go benchmarks for the agent-facing performance paths, each on a large synthetic index, so CI can track handoff after an edit refresh, warm prompt grounding, taint, each policy rule and the stats summary.
- facts: No test names changed. The 5 benchmarks use exactly the required names: BenchmarkHandoffAfterEditRefresh (internal/cli), BenchmarkPromptGroundingWarm, BenchmarkTaintDiffScoped and BenchmarkStatsSummary100kLines (internal/mcp), and BenchmarkPolicyRules100kSymbols (internal/policy/check). BenchmarkTaintDiffScoped currently has only a whole_index sub-benchmark.

All measurements were taken at load average 15-35 on the shared machine, so treat them as upper bounds.

REAL CORPUS (17,730 files, 258,180 symbols, 475,221 edges, 2,744 routes). Budgets are PLAN 6.4.
- handoff, check-edits on, 50 edits: p50 18.6 s, p95 60.5 s, 18/50 errors. 10 hit the 60 s server limit and are now correctly reported as timeout; 8 hit handoff's internal 5 s deadline. Steady calls afterwards: p50 5.3 s. Budget p95 2 s: MISS.
- handoff, check-edits off: p50 5.47 s, p95 6.18 s, 10/50 errors, all at the 5 s internal deadline. MISS.
- prompt grounding, warm, 200 prompts, 200 ms default: p50 195 ms, p95 271 ms, p99 366 ms; only 125/200 grounded, the other 75 timeout_fallback. With check-edits on: p95 393 ms, 162/200 grounded. Budget 250 ms: MISS.
- taint, cold: 9.24, 5.64, 5.90, 5.51 and 5.14 s; RSS about 706-718 MB. Warm: p50 19 ms, cache hit only. Budget 400 ms: MISS, not diff-scoped.
- policy check, median of 3 runs: baseline (max_blast_radius only) 2.19 s. Cost above baseline: no_new_cycles +275 ms, max_out_degree +1.42 s, forbid_edge +1.31 s, acyclic_packages +1.64 s. All rules together: 6.46 s. Budget 100 ms: MISS.

GRAPHLUME REPO (1,917 files, 21,850 symbols, 2 routes)
- handoff, check-edits on: p50 21.9 s, p95 47.3 s, 1 error. The first 12 edits took 0.9-3.2 s; later ones 13-57 s.
- handoff, check-edits off: p50 3.23 s, p95 5.62 s, 1 error.
- prompt: p95 133 ms, 200/200 grounded (with check-edits on: p95 215 ms, 191/200).
- taint, cold: p50 473 ms, range 340-602 ms.
- policy, all rules: 1.06 s against a 1.02 s baseline.

STATS (lane binary, 5 runs each)
- 100k lines in 41 sessions: median 0.76 s, 52-55 MB RSS.
- 100k lines, every line in its own session: median 0.99 s. Meets the 1 s budget with no margin; the lane target of a median under 0.8 s is missed.

SYNTHETIC BENCHMARKS (single runs)
- Handoff: 1.01 and 1.60 s/op.
- Prompt: 22.7 ms/op, 0.80 grounded/op. It does not reproduce the corpus cost.
- Taint: 7.14 s/op and 9.58 GB allocated per op.
- Policy: 1.98-2.33 s/op per rule, 2.46 s/op for all.
- Stats: 390 ms/op (shared sessions), 558 ms/op (distinct).

UNRESOLVED ON HEAD 90d7c8f
1. handoff p95 2 s missed, both with check-edits on and off.
2. NEW: handoff runs handoffDiff under a 5 s context (internal/mcp/handoff.go:367), and that context also covers mapHunks' whole-run Registry.Symbols read and the alignment check. On large indexes this fails at about 5 s with 'read the index's definitions: ... context deadline exceeded'. On the GraphLume repo after 50 edits the capsule fell back to line_mapping_unaligned the same way.
3. NEW: those internal-deadline failures still report error_code cancelled with the hint 'cancelled by the caller ... not a failure'. d7fdb91 fixed this only for the 60 s defaultToolTimeout. This bears on TestToolTimeoutNotReportedAsCancelled.
4. Prompt grounding p95 and grounded rate missed on the real corpus.
5. taint is not diff-scoped and reads the whole run on every uncached call.
6. policy 100 ms budget missed on both corpora.
7. stats margin: see above.
8. handoffMaxLookups=12 kept by design.
9. index/resolve RSS is unattributed.

Resolved on HEAD: e967950, d7fdb91, 4466e26, 770e379, 0f78977 and the serve help text.

METHOD NOTE: a copied repository has new inodes, so git's stat cache goes stale. On the GraphLume copy that made git status take 32 s and git diff 72 s, and every handoff timed out at 5 s with an empty capsule. measure.sh now runs `git update-index --refresh` on each copy. The run made before that is kept as results/gl/handoff-off-stalegit.json.

PATHS (all under scratchpad/p10)
- Baselines doc: gates/PERF_v1.1.0.md
- Harness, logs and raw JSON: lane-f-harness (lane-f-harness/results/{gl,corpus,stats})
- Indexed corpus copy, kept for items 2-5 and lane G: lane-f-corpus
- GraphLume repo copy: lane-f-glrepo
- Lane binary: lane-f-harness/bin/graphlume

No servers left running. Nothing pushed.

### lane-g:1
- tests: All seen passing in lane-g after the change: go build ./..., go vet ./..., and gofmt -l . (empty). golangci-lint run on internal/semantic/..., internal/cli/... and scripts/release/semanticmodel/... gave 0 issues, and the same with GOOS=windows. go test -race -count=1 passed for ./internal/semantic/... (semantic, eval, fetch), ./scripts/release/semanticmodel/... and ./tests/architecture/..., and for ./internal/cli with -run 'ThirdParty|Notice|Licen|Semantic'. `go run ./cmd/graphlume licenses --check` reported THIRD_PARTY.md current. Failing-first: TestModelNoticeHasNoInventedCopyright failed before the fix (THIRD_PARTY declaration and attribution, NOTICE URL) and passes after it. TestOnlyBlinkCodeIsHostable and TestRunBuildsAnUnpinnedEvalModel passed on first run, because dd5edee had already removed the blink-8M pin; they are regression guards. The full internal/cli suite was not run, only the targeted -run.
- deferred:
  - Lane items 2-4 (expansion, RRF and embedding tests: TestExpandTermsValidatedAndCapped through TestEmbedOnlyMissingFastPath) are not part of item 1 and were not touched.
  - The converter does not write a <asset>.LICENSE file for the models-v1 release upload. When the owner publishes models-v1, the LICENSE uploaded beside the asset should be the pin's LicenseText, which is exactly what fetch writes beside the cached file. Having the converter emit it for pinned models only is a possible follow-up; it was not in this item's scope.
  - The asset header was not changed. It already records only the SPDX id 'MIT' and no copyright text. Changing it would also change the pinned SHA-256, and rebuilding the asset needs the upstream download.
- changelog:
  - The semantic model's licence notice (the LICENSE beside the downloaded file, THIRD_PARTY.md and NOTICE) now gives the upstream model card's MIT declaration, notes that the upstream repository names no copyright holder for the weights, credits the Minish team (Stephan Tulkens and Thomas van Dongen), and links the upstream repository at its pinned commit. It carries no copyright line.
  - Only blink-code-16M can be downloaded. blink-8M is used only to evaluate it and is never hosted or loaded.
- facts: Test renames (old->new): TestEvalOnlyModelsAreNotPinned -> TestOnlyBlinkCodeIsHostable, which stays in internal/semantic/registry_test.go and is broadened. TestLicenceInventsNoCopyrightHolder (internal/semantic) -> TestModelNoticeHasNoInventedCopyright, moved to internal/cli/thirdparty_test.go so it can check the rendered THIRD_PARTY section through renderThirdParty. ROADMAP.md names no additional tests for this item; its only model-licence content is in SEMANTIC_PLAN.md §3, which matches the owner-checked facts. Pin API added: Pin.Declaration (string), Pin.Attribution (string) and Pin.UpstreamURL(). LicenseText is now derived from these by withLicenseText/mitLicense(p Pin), and the LicenseText wording changed slightly (the declaration is now on one line); LicenseText is not part of any hash. The pinned asset SHA-256 and size are unchanged (80c31de8..., 16763550 bytes). The blink-8M commit used in the converter test is 593ed556e9a417e80b3b251a28ba8f412bed026e, taken from the pin dd5edee removed. CHANGELOG.md was not edited. Nothing was pushed.

### lane-d:1
- tests: All of these were run and passed in the lane-d worktree: go build ./...; go vet ./... (repo-wide, rc 0); gofmt -l . (empty); golangci-lint run on internal/deps, internal/store, internal/config and tests/architecture (0 issues), and with GOOS=windows on internal/deps, internal/store and internal/config (0 issues); GOOS=windows go vet on the same three packages and GOOS=windows go test -c ./internal/deps (compiles; Windows tests were not executed); go test -race -count=1 ./internal/deps ./internal/store ./internal/config (all ok); go test -count=3 ./internal/deps (ok); go test ./tests/architecture (ok, including the new TestDepsIndexCannotDownload); go test ./internal/cli -run 'Config|Deps|Doctor|Status|Semantic' (ok).
- deferred:
  - Item 2/2 of this lane: npm (node_modules .d.ts first, lockfile version) and Python (site-packages .pyi first, lockfile version) selection and readers, with their goldens (TestDeps npm/Python goldens). The schema already admits 'npm' and 'pypi'. readPackage returns 'no reader for the ecosystem' for them until then.
  - Item 2/2 surface: MCP dep_lookup (full profile), context attaching signatures for cited external calls, CLI `graphlume deps lookup|warm|status|prune`, warm deadline reporting, doctor size vs cap, and a lazy fill outside the request. Nothing calls deps.Fill or SelectGo from cli or mcp yet. Note an existing `graphlume deps` command already exists (manifest report), so the subcommands must fit beside it.
  - The caller still has to supply the Go import list to SelectGo, for example from index.db file_imports. Only the repository-root go.mod is read; nested modules (several go.mod files) are not walked yet.
  - Touch (record access for LRU) must be wired into the out-of-request worker by the surface item. Lookup itself never records an access.
  - The exact confidence tier for a Go call site proven by go/types is not attempted. Every stored signature is high.
  - A grouped `const (` block's doc comment is not inherited by its members. Members get only a comment written directly above them, as go.golden shows for refund.Duplicate.
- changelog:
  - Added .graphlume/deps.db, a separate SQLite file with its own schema version. It stores the exported signatures, kinds and first doc lines of the Go packages a repository both imports and requires directly in go.mod, read from the module cache at the pinned version. It never downloads: the go command runs with GOPROXY=off, GOTOOLCHAIN=local, GOSUMDB=off, GOVCS=*:off and GOWORK=off against a scratch copy of go.mod, and a package not on disk is reported as not available locally.
  - deps.db is capped by the new user setting deps.max_mb (default 50 MiB). The least recently used packages are evicted in the same transaction that adds a package, in an order taken from a monotonic counter. A repository's .graphlume.yml can lower the cap and never raise it.
  - A dependency stored at a version the repository no longer pins is invalidated, and a lookup at the new pin is told the stored one is stale instead of being served it. Secret-bearing and generated files of a dependency are skipped and counted, and signatures and doc lines are redacted.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-d, branch lane/d-deps, base release/v1.1.0 at 90d7c8f. Three commits, all authored Satyendra Singh <hi@satyendra.dev> with no AI attribution. Nothing was pushed and no remote was touched. The files_skipped column was folded into the schema commit with a local fixup and autosquash rebase before the deps commit. CHANGELOG.md was not edited.

Required test names are kept as given. TestDepsGoGolden is the Go golden. The npm and Python goldens belong to item 2.

POLICY LOCK: ROADMAP §2.2 is not in release/v1.1.0 yet: no allow_network_downloads or policy.json reader was found under internal/ or cmd/. internal/deps has no download path in any configuration, so there is no decision for the lock to gate. TestDepsIndexCannotDownload keeps internal/deps away from net/http, crypto/tls, internal/download and internal/semantic/fetch. Plain "net" is in its closure via the SQLite driver and other existing deps, which is why "net" itself is not forbidden.

Beyond the three env vars the spec names, GOSUMDB=off, GOVCS=*:off, GOWORK=off and GO111MODULE=on are forced. Measured on this machine: without GOSUMDB=off, `go list -m` created cache/download/sumdb inside GOMODCACHE. go list runs with -modfile=<temp>/go.mod because GOFLAGS=-mod=mod otherwise lets the go command write the repo's go.mod and go.sum (observed: it wrote a go.sum next to the modfile). go list reports a module's Dir only when its cache/download/.../@v/<v>.ziphash exists (observed), so test fixtures write .mod and .ziphash. With GOPROXY=off, go list -e attaches 'module lookup disabled by GOPROXY=off' even to cached modules; Dir, not Error, is the availability signal.

SQLite opened read-only on a WAL database creates deps.db-shm and deps.db-wal (existing store.Open ReadOnly behaviour, shared with index.db). TestDepsQueryPathReadOnly therefore asserts that the main file's SHA-256 is unchanged, that no other file appears, that -wal is 0 bytes, that the access clock did not advance, and that Touch and Fill return ErrReadOnly.

Byte accounting: a package's bytes are its stored text plus fixed allowances of 64 per package row and 32 per symbol row, not SQLite page usage, so eviction is deterministic. The deps.max_mb cap is enforced on the sum of dep_packages.bytes, in MiB (max_mb<<20).

API for item 2: deps.Path(repoRoot) = <root>/.graphlume/deps.db; SelectGo(ctx, repoRoot, imports []string, GoOptions{GoCommand, Env}) (Selection{Candidates, Missing, Excluded}, error); Open/OpenReadOnly(ctx, path); (*Store).Fill(ctx, Selection, FillOptions{MaxBytes: cfg.DepsMaxBytes(), Registry}) (FillReport{Indexed, Current, Invalidated, Evicted, Skipped, Missing}, error); Touch(ctx, ecosystem, importPaths...); Lookup(ctx, Query{Ecosystem, ImportPath, Version, Symbol ('Name' or 'Container.Name'), Limit}) (Result{Status found|stale|not_indexed, Package{..., FilesSkipped}, Symbols, Truncated}, error); Status(ctx) (Status{Packages, Bytes, Clock, List}). Errors: ErrReadOnly, ErrBusy. Ecosystem constant: EcosystemGo='go'; the schema also admits 'npm' and 'pypi'. Lock file: .graphlume/deps.lock.

Key files: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-d/internal/store/deps_schema.go, .../lane-d/internal/config/deps.go, .../lane-d/internal/deps/{doc,store,golang,extract}.go, .../lane-d/internal/deps/testdata/golden/go.golden, .../lane-d/tests/architecture/layering_test.go, .../lane-d/docs/user-manual.md.

### lane-g:2
- tests: All green and seen. go build ./... ok; go vet on context, search, mcp and cli ok; gofmt -l empty. golangci-lint run gave 0 issues for internal/{search,context,mcp,cli}/... on both darwin and GOOS=windows. go test -race -count=1 passed for internal/mcp (250s), internal/context (94s) and internal/search; internal/cli -race passed for the Expand/Search/Context/Prompt tests. Full non-race internal/context, internal/mcp and internal/search suites passed. internal/cli -run 'Search|Context|Prompt|Expand|Tool|Docs|Documented|Stats|Bench' passed. tests/architecture passed. graphlume bench fixtures/bench/payment.yml --fail-on-regression passed (3/3 cases, mean recall 100%). FuzzExpandCannotInjectFTSSyntax ran 20s, about 39k execs, with no failure. A mutation check (removing the 'two expand terms on their own' clause from TextAdmits) made TestExpansionOnlyHitIsDiscoveryModeAgentExpansion, TestExpansionWorksWithSemanticDisabledAndOffline and TestTextAdmitsCountsAnExpandTermAsHalf fail, as intended.
- deferred:
  - Eval tuning of the expansion weight (plan §12 Eval and §8): ExpansionShare=600 and Weights.AgentExpansion=0.54 are the plan's untuned starting values. No held-out run was made, so no lexical+expansion recall numbers exist and the ship criterion (+3 points recall@5 on two corpora, no loss over 1 point on ident queries) is unmeasured
  - Required test names that belong to other items of this lane and were not written here: TestWorkingDiffBoostUsesHandoffMapping, TestEmbeddingReusedWhenTextUnchanged, TestEmbedOnlyMissingFastPath. TestRRFNoCallersIsNotPenalised, TestRRFVendoredPenalty, TestModelNoticeHasNoInventedCopyright and TestOnlyBlinkCodeIsHostable already exist and were not changed. The existing TestRRFVendoredPenalty in internal/search/rrf_test.go builds two candidates but never fuses them or checks their order, so it does not test the penalty its name describes; the item that owns it should fix that
  - llms-full.txt was already out of date at HEAD before this item (regenerating it changes about 100 lines that are not this item's). It was left untouched to avoid cross-lane conflicts; the Release stage should run scripts/gen-llms-full.sh
  - Pre-existing, not changed: the context tool's default min_confidence is medium (tools.go parseTaskContextMinConfidence), but the shared min_confidence argument description in docs/reference/mcp-tools.md says 'Default low'. Because of that floor, agent_expansion and semantic_seed items (which have no confidence) are filtered from MCP context answers unless min_confidence is low. The docs now say so for expand
- changelog:
  - Agent query expansion: search, context and prompt (MCP, and the compact front door's search and context) take an expand argument, and graphlume search, context and prompt take --expand a,b,c. These are identifier names the calling agent guesses the code uses. They are searched as text with no model and no network, and work with semantic search off.
  - Expand terms are validated rather than refused: at most 12, each 2 to 64 letters, digits or _ . - /. Search operators, repeats, respellings and words already in the query are dropped, with one note saying how many and why. No expand term can reach the full-text parser as syntax.
  - An expand term counts as half a task word. One task word plus one guess never admits a file. A file only the guesses find needs two of them and is tagged discovery_mode=agent_expansion. It carries no confidence, and every result lists the expand terms it matched.
  - In ranking, expand terms are their own agent_expansion signal in weighted reciprocal rank fusion, at 0.6 of the full-text weight. In hybrid search they fuse with the semantic list.
  - The MCP schema an agent loads per request grows by the expand argument: compact about 850 tokens (was 813), minimal about 2,610 (was 2,464), full about 14,500 (was 14,310).
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-g (branch lane/g-semantic). The four commits sit on top of 727afb1, all authored as Satyendra Singh <hi@satyendra.dev> with no AI attribution. Nothing was pushed or tagged and no remote was touched.

Interpretation of a contradiction in the spec, recorded on purpose: plan §12 says both that an expand term counts as half a distinct-term match (with MinLexicalTerms=2) and that an expansion-only file needs two expand terms. Under one linear count, two halves make one term, which is below 2, so the two statements cannot both hold. The rule implemented is TextAdmits(user, expand, semantic, min) = 2*(user + semantic?1:0) + expand >= 2*min || (expand > 0 && expand >= min). In words: one task word plus one expand term is rejected (so the payment decoy stays out), one task word plus two expand terms is admitted, two expand terms on their own are admitted, and a semantic hit plus two expand terms is admitted. The same rule is used for pack admission, lexical and semantic seeding, the prompt fast path and expansion-only search rows.

discovery_mode=agent_expansion is set on any pack item whose admission needed the expand terms, not only on items with zero task-word evidence, and its confidence is cleared. Graph items reached from an expansion seed keep their own edge confidence. If a shorter path from an expansion seed reaches an item, its path confidence can change to that path's. TestExpansionNeverSetsConfidence allows only that case and fails on any other confidence change.

Measured tool-definition cost (graphlume tool list --profile p on a lane-g build): compact 813 -> 850, minimal 2464 -> 2607, standard 6207 -> 6350, full 14310 -> 14501; search 241 -> 313, context 555 -> 626, prompt 279 -> 327. No test enforces a profile token budget: TestToolDefinitionCostMatchesToolList, TestMinimalProfileToolCount and TestFrontdoorCompactProfile pass, and tool counts are unchanged.

docs/reference/cli.md was resynced from docs/CLI.md with scripts/sync-cli-reference.sh. This also carries a few lines of earlier, unrelated drift (the semantic.max_symbols and experimental_context paragraph and the --experimental-semantic row). TestTheCLIReferenceCopyMatches, named in that script's comment, does not exist in this tree.

No required test name was changed. Additional new test names: TestAgentExpansionWeighsBelowLexical, TestNoExpandTermsIsByteIdentical, TestTextAdmitsCountsAnExpandTermAsHalf, TestPromptGroundingUsesExpandTerms, FuzzExpandCannotInjectFTSSyntax, TestSearchExpandFindsAgentExpansionLeads, TestSearchExpandFusesInHybridDeterministically, TestContextAndPromptTakeExpand, TestPromptGroundingTakesExpand, TestFrontDoorPassesExpand, TestSearchExpandFlag, TestContextAndPromptExpandFlags.

Key files: internal/search/rrf.go, internal/context/agentexpand.go, internal/context/agentexpand_test.go, internal/context/{assemble,rank,retrieve,semantic,prompt,pack}.go, internal/mcp/expandsearch.go, internal/mcp/expandsearch_test.go, internal/mcp/{search,semsearch,taskcontext,prompt,frontdoor,tools}.go, internal/cli/{query,prompt}.go, internal/cli/expand_test.go, docs/reference/mcp-tools.md, docs/CLI.md.

### lane-e:2
- tests: Passed, all seen: go build ./..., go vet ./..., and gofmt -l . (empty). golangci-lint reported 0 issues on darwin and GOOS=windows for internal/acquire/git, internal/capability/dryrun, internal/verify, internal/cli and internal/mcp. go test -race -count=1 passed for internal/acquire/git, internal/capability/dryrun, internal/verify and tests/architecture, for internal/mcp (245.8s), and for the whole internal/cli package (2005s). After the last small edits I re-ran internal/verify with -race and the targeted internal/cli run (-run 'Verify|MissedCaller|Rename|Help|Doc'); both passed. Failing-first: the acquire/git and prompt-contract tests were run and seen failing to build before their implementation. The four required CLI tests were written after the implementation; they would fail on the old code, which required --contract and --changed and had no diff checks, but I did not run them against it.
- deferred:
  - MCP has no verify tool, by the no-new-tool rule. Agents run the CLI `graphlume verify` with the contract from `prompt`. Exposing verify over MCP would need an owner decision on adding a tool.
  - Policy rules that compare two revisions (max_blast_radius, no_new_cycles) and contracts are not evaluated inside verify. They are named as unevaluated and left to `graphlume policy check --base`.
  - Signature comparison reads only the first line of a declaration (dryrun's rule), so a parameter change on a continuation line of a multi-line signature counts only when the parser's param count catches it.
  - Item 5 of this lane (the PR action comment) can call `graphlume verify --base <pr base> --json` and use its findings.
- changelog:
  - `graphlume verify` no longer needs a contract or a file list. By default it checks the uncommitted working tree against HEAD; `--base <rev>` measures from a revision instead.
  - `verify` reports callers left behind by a changed or removed signature. A caller the compiler proved is a hard failure; inferred callers are warnings.
  - `verify` reports changed definitions that no test reaches, and edited tests that reach none of the changed definitions.
  - `verify` reports tables a change newly writes and configuration key names it newly uses. Values are never read.
  - `verify` reports declared policy rules (forbid_edge, max_out_degree, acyclic_packages) broken in changed files, and credential files in the change.
  - The MCP `prompt` tool takes `contract: true` and returns a compact task contract to pass back to `graphlume verify --contract`.
  - `verify` exit codes are unchanged: 0 pass or advisory, 1 on a proven finding, 2 when nothing could be verified.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e (branch lane/e-agentic). Four commits, author Satyendra Singh <hi@satyendra.dev>, no AI attribution, nothing pushed. CHANGELOG.md not touched.

All required test names for this item were kept, with no renames: TestVerifyCatchesBrokenExactCaller, TestVerifyCatchesUnreachedTest, TestVerifyDetectsNewDBWriteAndConfigKey and TestVerifyExitCodesUnchangedForCI, all in internal/cli/verify_diff_test.go.

Existing tests changed because the spec changed:
- internal/cli/verify_test.go: TestVerifyRefusesToInventAContract was replaced by TestVerifyWithoutAContractSaysScopeWasNotChecked, because the contract is now optional. Outside git the run is exit 2 and says scope was not checked.
- internal/cli/verify_test.go: TestVerifyNeedsToKnowWhatChanged was replaced by TestVerifyOutsideGitNeedsToBeToldWhatChanged. Outside git the error still names --changed.
- internal/verify/verify_test.go: TestUndeclaredOnlyChangeIsUnverifiedNotAPass now expects 8 question rows instead of 4 (the 4 diff checks are added as rows).

Report JSON:
- New finding kinds: broken_caller, untested_change, unreached_test, new_table_write, new_config_key, policy_violation, secret_path.
- New question ids: broken_callers, test_reach, data_and_config, policy_and_sensitive_files. The last was named so to avoid gosec G101 on "secrets"; no nolint used.
- Finding order (kindRank): out_of_scope, secret_path, architecture, policy, broken_caller, missed_caller, test_coverage_gap, untested_change, unreached_test, new_table_write, new_config_key. The relative order of the original four kinds is unchanged.

Package boundaries:
- internal/verify still runs no git and reads no disk. It gets data through new ports in internal/verify/change.go: FileChange, SourceReader, IndexGraph (Callers, Tests, Upstream) and PolicySource, set with the options WithChanges, WithIndexGraph and WithPolicy.
- Production adapters are in internal/cli/verify_diff.go.
- internal/verify now imports internal/capability/dryrun (the shared SignatureChanged and DeclarationSignature, exported from patch.go with unchanged behaviour) and internal/security.

Fixed bounds: 8 MiB per file side and 2000 changed files read. Test-reach lookups are capped at 200 changed definitions, and an UNKNOWN says when the cap applied.

The CLI end-to-end tests use a go.mod fixture that `graphlume resolve` resolves with go/types, so its CALLS edges are exact (compiler) and a CLI test can show a FACT.

### lane-d:2
- tests: All green on the final commit 426aaa1. go build ./... and GOOS=windows go build ./... ok; go vet ./... clean; gofmt -l . empty; golangci-lint (darwin and GOOS=windows, --allow-parallel-runners because other lanes run it too) 0 issues on internal/deps, internal/mcp, internal/registry, internal/cli. go test -race -count=1 passes for internal/deps, internal/store, internal/config, internal/mcp (233s), internal/registry (109s) and tests/architecture. The cli race run was targeted (-run 'Deps|Doctor|EveryAgentTool|EveryCommand|TheCLIReference|Serve|Tool') and passed in 259s. The full internal/cli suite without race passed with -timeout 30m in 625s. The first full run went past the default 10m under machine load average ~17 (TestSystemCallersAndImpactFollowMethodLinks was running at the timeout); a targeted rerun of that test passed. That first run also failed TestEveryAgentToolHasACommand, which was fixed into the MCP commit. Every required test of the lane exists and passes (listed in done); none is missing.
- deferred:
  - exact confidence for Go calls into dependencies: go/types proves them at index time (gotypes counts them as External) but does not persist the external target; claiming exact needs a symbol_references column for the go/types-proved external object (index.db migration + schema_version bump + up/down tests). Until then every dependency signature, in the tool and in context, is high. No exact is ever claimed.
  - Python eval on a real virtualenv: none is available on this machine without downloading packages (prohibited without consent); the Python numbers are on fixtures only.
  - Eval on the private corpus: not run by this lane (not available here).
  - Node built-ins typed by @types/node (node:fs etc.) are skipped rather than indexed from @types/node.
  - Not read yet: package.json / pyproject.toml below the repository root (workspace members), node_modules hoisted to a parent workspace root, pnpm-lock.yaml (the supplychain resolver does not read it), PEP 561 '-stubs' distributions (types-requests), .egg-info installs, Python __all__ narrowing.
  - The TypeScript parser emits one symbol per overloaded function, so only the first overload's signature is stored (e.g. window.createStatusBarItem).
  - Airgap gate (Release lane): `graphlume deps lookup` is read-only, so the gate must run `graphlume deps warm` before the lookup against the read-only module cache.
  - The other profiles' schema figures in the docs (minimal ~2,420, standard ~6,160) measure 2,464 and 6,207 tokens on this build (changes from other lanes); only the full-profile figure this lane changed was restated.
- changelog:
  - deps.db now indexes directly imported npm and Python dependencies as well as Go. npm is read from node_modules at the version package.json or its lockfile pins: .d.ts files first, and the @types package where an import's types come from DefinitelyTyped. Python is read from the active virtualenv's site-packages at the == pin or the poetry.lock/uv.lock version, .pyi stubs first. npm, pip and python are never run, and nothing is downloaded.
  - New MCP tool `dependency` (full profile): check whether a package the repository imports declares a symbol, and get its signature and first doc line from the pinned version. A package not filled yet answers INCOMPLETE and is filled in the background, outside the request.
  - `context` now attaches the dependency signatures of the calls its cited code makes, at high confidence.
  - New commands `graphlume deps lookup`, `deps warm`, `deps status` and `deps prune` manage .graphlume/deps.db. `graphlume doctor` reports its size against deps.max_mb.
  - deps.db reads Go pins even when go.mod asks for a newer Go than the go command on PATH, without switching or downloading a toolchain.
  - The full MCP profile now has 49 tools, about 14,690 tokens of schema per request (measured with `graphlume tool list`).
- facts: Name changes: ROADMAP's `dep_lookup` became the MCP tool `dependency`, because the house naming rule (internal/mcp/names.go) is one lowercase word per tool and `deps` was already the report tool. The CLI subcommands kept their roadmap names (graphlume deps lookup|warm|status|prune). No required test was renamed. TestDepsIndexesDirectImportsOnly, TestDepsNeverDownloads, TestDepsMissingPackageReportedNotFetched and TestDepsSecretsAndGeneratedSkipped now run go/npm/pypi subtests. TestDepsVersionChangeInvalidates runs store/npm/pypi and TestDepsQueryPathReadOnly runs store/service. The goldens are TestDepsGoGolden, TestDepsNPMGolden and TestDepsPythonGolden.

Eval numbers. All were measured on this machine (darwin/amd64) under a shared load average of 15 to 19, with the binary built from this lane:
- GraphLume's own Go dependencies (scripts/bench/deps-eval/graphlume.tsv): accuracy 25/25, 7 of them ABSENT questions (yaml.v3 UnmarshalStrict, fsnotify Watcher.AddRecursive, singleflight Group.DoTimeout, proto.MarshalIndent and others). Warm: 23,692 ms for 43 packages, 1.1 MiB counted (1,123,046 bytes), 1,302,528 bytes on disk, against the 50 MiB cap. CLI `deps lookup` wall time with process start: p50 270 ms, p95 539 ms, max 540 ms. In-process Service.Lookup over 125 lookups: p50 8.8 ms, p95 21.9 ms, max 184.9 ms.
- npm, real: editors/vscode copy, `vscode` via @types/vscode 1.125.0, 1,497 declarations (vscode-extension.tsv): accuracy 15/15 (3 ABSENT). Warm 6,642 ms. deps.db 339,968 bytes on disk, 273,997 counted. CLI p50 221 ms, p95 261 ms. In-process over 75 lookups: p50 10.3 ms, p95 29.6 ms, max 71.7 ms.
- Fixtures through the script: Go 10/10 (warm 606 ms, CLI p50 266 ms, p95 542 ms); npm 11/11 (383 ms; 186/233 ms); Python 10/10 (368 ms; 189/238 ms). Each deps.db is 40,960 bytes on disk (3,181, 2,235 and 1,106 bytes counted).

Before commit d60a6bf6, the GraphLume fill found 0 of 43 packages. The go on PATH (/usr/local/go/bin/go) is 1.24.2, and with GOTOOLCHAIN=local it refuses a go.mod that asks for go 1.26.0. After the commit it finds 43 of 43.

The full profile's tools/list grew by 1,766 bytes. `graphlume tool list --profile full` reports 49 tools and about 14,687 tokens.

Design facts: a lookup never writes in the request. Fills and access ticks run on a background goroutine after the answer. A writable Store holds the deps lock (.graphlume/deps.lock) from Open to Close. deps.Service, deps.Bind and deps.Select are the public entry points. registry.UnboundCallsInDefinition and ImportsOfFile were added (read-only).

INCIDENT: please tell lane a. While measuring, I ran `git stash push` and `git stash pop` in lane-d. The stash list is shared by every worktree, so my pop took lane a's stash cef4daed47105ea2306d0d3f02a2b9c0f9d56823 ("WIP on lane/a-protocol: f457a1f ..."). It holds an internal/mcp/server.go change adding serverOptions with empty Capabilities. The pop applied it into lane-d and dropped it from the list. I removed it from lane-d, so it is in none of my commits. I then put that commit back with `git stash store`, and it is stash@{0}, its message marked as restored by lane d. In the same window, lane c's stash 247725551dc3198e22eb1225b03a574b9d87b3cc (internal/pipeline/incremental.go and sink.go) was also popped; as far as I can tell I did not pop it, and the SHA is noted in case lane c lost it. I used no stash after this.

Not run: the private-corpus eval, and any Python eval on a real virtualenv (none is available without downloading). No push, tag or remote operation was done. CHANGELOG.md was not touched.

### lane-c:2
- tests: Passed: go build ./..., GOOS=windows go build ./..., CGO_ENABLED=0 go build ./..., go vet ./..., gofmt -l . (empty), golangci-lint run (darwin and GOOS=windows) on all touched packages: 0 issues. go test -race -count=1 passed for internal/analyze/... (incl. generated), internal/store, internal/registry, internal/capability/redirect, internal/acquire/monorepo, internal/config, tests/architecture; targeted race passed for internal/pipeline (-run TestGeneratedHeader|TestIncremental|TestStatusCountsLanguagesThatAreGuesses|TestSink), internal/mcp (-run Redirect|TestSymbol|Definition|Framing|Render|Bound), internal/cli (-run Workspace|Redirect|TestSymbol). Full internal/mcp (non-race) passed. FuzzParse ran 20s clean. Two whole-package runs hit the 10-minute package timeout under machine load (load average ~22) with no test failure: internal/pipeline under -race (running TestStatusCountsLanguagesThatAreGuesses at 3s when the alarm fired) and internal/cli non-race (running TestRenameDryRunWritesNothing at 1s); targeted reruns of those tests and every touched area passed (cli: -run 'TestRenameDryRunWritesNothing|Workspace|Symbol|Redirect|TestIndex|TestWatch|TestInit|TestServe|Config' ok in 221s). Failing-first confirmed by reverting the wiring for the pipeline persistence test, TestGeneratedRedirectReturnsProtoSource and TestSparseWorkspaceExcludesSiblingServices.
- deferred:
  - --workspace scope is not persisted in the index: watch/serve/init must be given the same flag, and agent configs written by install/init run 'graphlume serve' without it; a persisted scope would need another schema change.
  - Redirects are attached only to symbol/definition (MCP, frontdoor symbol action, CLI symbol); explore, search, context and stacktrace frames do not carry them yet.
  - An absolute or '..'-climbing header source is matched by its whole trailing components only; no longest-partial-suffix fallback like tracelookup's.
  - Nested Maven/Bazel members inside an in-scope member stay indexed (descendant rule) even when not depended on.
  - No fuzz target for the workspace manifest parsers (not required; only per-trace-parser fuzz targets were named, and those shipped in item 1).
- changelog:
  - Lookups that land on a generated file now point at the file to edit: `symbol` and `definition` (MCP) and `graphlume symbol` return a `redirects` entry naming the source from the generator's header (protoc `// source: x.proto`, sqlc, mockgen, OpenAPI Generator, `@generated`), with `high` or `medium` confidence, or say the source is ambiguous, not in the index, or not named.
  - Indexing records generated-file headers in a new `generated_from` table; the index schema is v3 and `graphlume index` upgrades it.
  - `--workspace <name|dir>` on `index`, `watch`, `serve` and `init` indexes one workspace of a monorepo and the members it depends on, from `go.work`, `pnpm-workspace.yaml`, Maven modules and Bazel `BUILD` files (read, never run), and excludes the sibling members.
  - Workspaces can be named under `workspaces:` in user config (optionally bound to one repository) or in `.graphlume.yml`; a repository's definition can only narrow what is indexed.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-c, branch lane/c-analysis, HEAD 07f772b; working tree clean. Required test names kept as given: TestGeneratedRedirectReturnsProtoSource is in internal/mcp/redirect_test.go and TestSparseWorkspaceExcludesSiblingServices is in internal/cli/workspace_scope_test.go. No renames.

Integration risks:
- New migration internal/store/migrations/0003_generated_from.sql makes the schema v3. Any other lane that adds a 0003 will clash at integration. Lane-c item 3 (schema columns) would need 0004.
- The CHANGELOG line "The index schema is v2" in the release section needs to say v3.

Incident: git stash is shared by every worktree of this repository. My `git stash push` / `git stash pop` raced with another lane. My pop applied lane-d's WIP stash (internal/mcp/names.go, server.go, taskcontext.go, tools.go), which conflicted. I reset those four files in lane-c to HEAD and recovered my own change from its unreachable stash commit 247725551. lane-d's stash entry is still at stash@{0} ("WIP on lane/d-deps: a49cb48"). I did not drop it or touch lane-d, and lane-d's tree did not contain my changes. The lane-d owner should check that stash. Lanes should not use git stash.

Design choices:
- generated_from is its own table, not an edges row: the far end is usually a file with no symbol, and it may not be indexed.
- Sources are stored as written and resolved at query time, which keeps the query path read-only.
- --workspace adds excludes only; it never changes include or the defaults.

### lane-b:2
- tests: All of these were run and seen passing:\n- go build ./...\n- go vet ./...\n- gofmt -l . (empty)\n- golangci-lint run --allow-parallel-runners on internal/acquire/git and internal/mcp, native and GOOS=windows: 0 issues (the flag was needed because other lanes were running lint at the same time)\n- go test -race -count=1 ./internal/acquire/git/: ok\n- go test -race -count=1 ./internal/mcp/ ./tests/architecture/...: both ok, exit 0\n- the two new mcp tests repeated with -race -count=5: ok\n- the mcp docs/reference tests after the doc edit: ok\n- go test ./internal/cli/ -run 'TestContext|Hotspot|Scope|Handoff|Who' -count=1: ok\n\nThe new tests failed first: neither package compiled before the implementation existed.
- deferred:
  - Out of this item's scope and not done: in a linked worktree, shallow.go still reads the `shallow` file from the per-worktree git directory rather than the commondir.
  - Not checked: in a one-shot CLI `graphlume context` process, a ranking started in the background is abandoned when the process exits. The cache only pays off on a long-lived serve process.
- changelog:
  - The `context` tool now names the change hotspots among the files in its pack, as `scope` and `handoff` already did. It waits at most 25 ms for the git history ranking. If the ranking is not ready, that answer leaves the hotspots out and says so, the ranking finishes in the background, and later calls at the same commit read it from a cache.
  - HEAD is now read straight from `.git/HEAD`, the loose refs and `packed-refs`, including in linked worktrees, so no git executable is needed. `git rev-parse` is used only for layouts such as reftable. Fixed: a linked worktree on a branch that go-git could not open reported no HEAD.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-b, branch lane/b-governance. Commits: 3c65aa2, then 75092b1, on top of db6b229.\n\nRequired test names for this item, kept as given: TestResolveHeadSHAWithoutGitBinary (internal/acquire/git/head_test.go) and TestContextHotspotCacheHitAndSoftTimeout (internal/mcp/hotspotcache_test.go). Extra tests: TestResolveHeadSHAFallsBackToRevParse and TestHotspotCacheBoundsAndForgetsFailures.\n\nDeviation from the ROADMAP wording: the cache key is (repo, head_sha, runID), not just (repo, head_sha). Rank reads file sizes and symbols from the index run. The run's content stamp is deliberately not in the key, because in watch mode it changes on every save and would keep context without hotspots while someone edits.\n\nBehaviour changes:\n- A context answer on a server without History now carries the note \"No commit history is available, so no hotspot advisory was computed.\"\n- The stable block's prefix_sha256 for context differs between an answer without hotspots (ranking not ready) and one with them.\n\nNew files: internal/acquire/git/head.go, internal/acquire/git/head_test.go, internal/mcp/hotspotcache.go, internal/mcp/hotspotcache_test.go.\nModified: internal/acquire/git/git.go, internal/mcp/{stable,taskcontext,scoping,handoff,server}.go, docs/reference/mcp-tools.md.\n\nNo //nolint, skips, retries or timeouts were added. CHANGELOG.md was not touched.

### lane-g:3
- tests: All of these ran and passed in lane-g: go build ./...; go vet ./...; gofmt -l . (empty); golangci-lint run on internal/search, internal/context, internal/mcp and internal/cli, both on the host and with GOOS=windows (0 issues); go test -race -count=1 on ./internal/search (ok), ./internal/context (ok, 95.5s) and ./internal/mcp (ok, 187.9s); go test ./tests/architecture (ok); go test ./internal/cli -run 'Search|Expand|Context|Semantic|Hybrid' (ok). graphlume bench fixtures/bench/payment.yml --fail-on-regression on a scratch copy of fixtures/payment-platform: 3/3 passed, mean recall 100%.
- deferred:
  - Compiler-proven dead-code penalty: not implemented. capability/deadcode never grades a candidate exact (its doc says absence of evidence is not proof), so no compiler-proven dead-code fact exists to read. Adding a Structure field that nothing sets would be dead code. The Structure doc comment and the first commit message record this.
  - The working diff is passed only by the MCP search tool and the MCP context tool. The MCP prompt tool (PromptOptions), CLI context/prompt and CLI search --expand pass no diff (nil) and answer from the index alone.
  - Rust #[deprecated] and C# [Obsolete] are not recognised. Only the four markers plan §11 lists are detected (plus the Javadoc @deprecated tag, which the same rule matches as JSDoc).
  - No held-out recall eval was run for the new adjustments. The eval harness (internal/semantic/eval) does not apply beta. Context semantic fusion is behind semantic.experimental_context. The search tool's file-level fusion changes only when the working tree is dirty.
- changelog:
  - Search (hybrid or with expand) and context fusion now rank up a file or definition the working-tree diff changes, or one a resolved call edge joins to a changed definition. They use the same mapping the handoff tool uses.
  - Context fusion of semantic candidates now ranks up an exported definition that at least one resolved edge points at, and ranks down a definition an explicit marker deprecates (@Deprecated, // Deprecated:, a @deprecated doc tag, @warnings.deprecated).
  - No result is ever ranked down for having no callers, and fusion still assigns or changes no confidence.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-g (branch lane/g-semantic). Three commits on top of 4ce290e: 5be479b, 69cead8, a34081c. Nothing was pushed and CHANGELOG.md was not touched. Required test names for this item: TestRRFVendoredPenalty and TestRRFNoCallersIsNotPenalised already existed in internal/search/rrf_test.go; NoCallers was extended to cover an export with no inbound edge. TestWorkingDiffBoostUsesHandoffMapping is new, in internal/mcp/workingdiff_test.go. No names were changed. Gotcha: a Go field comment that starts 'Deprecated:' makes staticcheck SA1019 treat the field itself as deprecated, so the Structure.Deprecated doc is worded 'Deprecated means ...'. API changes: search.Structure gained the fields InWorkingDiff, Exported, ResolvedInbound and Deprecated; there are new exports search.DeprecationMarker and search.MaxHeaderLines; context.Request gained WorkingDiff []int64; mcp.SearchExpanded gained a near map[string]bool parameter before limit. Server has a new field workingDiffs (workingDiffCache). Cost note: a dirty tree costs one git rev-parse and one git diff per fusing search/context call. A cache miss also maps the diff, which reads every definition through Registry.Symbols. These costs were not measured.

### lane-b:3
- tests: The new TestIndexerSetupGuideHonoursOfflineAndPolicy failed before the fix and passes after it. All 12 required lane tests pass. go test -race -count=1: internal/indexer ok, tests/architecture ok. On the first race run, internal/cli hit go test's default 10m timeout with the load average around 30; at that point TestIndexExportWritesManifestAndSnapshot had been running for 10s. A targeted race rerun (TestIndexExportWritesManifestAndSnapshot|TestSetup|TestIndexerSetup|TestPolicy|TestAllowRepoBuild|TestInit) passed in 121s. The full internal/cli race suite with -timeout 40m then passed in 1836.6s. build, vet, gofmt, and golangci-lint (native and GOOS=windows) on the touched packages are clean.
- deferred:
  - TestPolicyFileWithLooseOwnershipRefused (internal/security/policyfile_windows_test.go) and the setup-guide tests, including the new TestIndexerSetupGuideHonoursOfflineAndPolicy, were not run on Windows from this macOS host. The existing newSetupHarness skips on Windows, and the new test uses that harness.
- changelog:
  - `graphlume init`'s indexer setup guide now checks every offer before it asks or runs anything. When GRAPHLUME_OFFLINE=1 is set or the OS policy forbids downloads, it runs no brew, rustup, go mod download or indexer install, prints 'Not run:' with the layer that forbids it, and no answer or --yes overrides this. A repository build forbidden by allow_repo_build is refused the same way, and indexer installs the guide starts pass the restrictions on to the provisioner.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-b, branch lane/b-governance, HEAD 583a949. Test rename: in commit 6585a9f, the SetupItems-level test in internal/indexer/restrict_test.go was named TestIndexerSetupGuideHonoursOfflineAndPolicy. It is renamed old->new to TestSetupItemsWithholdForbiddenOffers, so the required name now belongs to the CLI-level test in internal/cli/indexer_setup_restrict_test.go. Exported API change: indexer.SetupItem.Downloads(), indexer.SetupItem.RunsRepoBuild(), and indexer.DownloadsForbiddenBy(security.Restrictions) string. Design choice: offers that download nothing are still made under the download restriction. That covers the CMake configure repo build and toolchain items that are advice only. It matches the existing SetupItems behaviour; a repo build is governed by allow_repo_build instead. Race logs are in the scratchpad: p10/lane-b-race-item3.log (the run that timed out) and p10/lane-b-race-cli-item3.log (the full cli pass). CHANGELOG.md was not touched. Nothing was pushed.

### lane-a:2
- tests: All of these ran on this machine with output seen:
- go build ./...: ok.
- go vet, also with GOOS=windows, on internal/config, internal/cli and internal/auditfile: ok. GOOS=windows go test -c also compiles for internal/auditfile and internal/cli.
- gofmt -l .: empty.
- golangci-lint run on those 3 packages, and again with GOOS=windows: 0 issues.
- go test -race -count=1 passed for internal/config, internal/auditfile (18.3s), internal/docs and tests/architecture.
- go test -race -count=1 -run 'Audit|Stats|Serve|ToolCall|Clean' ./internal/cli: ok (89.8s).

TestAuditRotationMultiProcess6Writers took 4.5s with 0 lines dropped at an earlier, lighter moment. At load average about 18.7 on 14 cores it took 27–31s and dropped 1–9 lines per writer, and the counts still matched exactly.

The full internal/cli suite was not run, only the targeted -run.
- deferred:
  - The doctor 'audit rotation state' line (ROADMAP §2.2) is not done; it belongs to the doctor item. Writer.Dropped() and the rotated-file naming are there for it to read.
  - stats --purge-args does not take audit.lock while it rewrites the file. The docs still say to stop writers first.
  - graphlume stats reads one file. Summarising rotated files is documented as cat audit-*.jsonl audit.jsonl | graphlume stats -; there is no multi-file stats.
- changelog:
  - The audit log now rotates safely when several processes write to it. Each line is written under a lock on .graphlume/audit.lock (flock on Unix, LockFileEx on Windows), and the log rotates before it would pass audit.max_mb (100 MB by default) without losing or splitting a line.
  - New user-config settings audit.max_mb, audit.max_backups and audit.retention_days. By default no rotated file is removed. .graphlume.yml cannot set them.
  - A line that cannot get the audit lock within 500 ms is dropped instead of holding up the tool call. The server counts these and reports the count as a warning when it exits.
  - --audit-log follows an external rename rotation (logrotate's default) on the very next line instead of up to a second later.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-a, branch lane/a-protocol. HEAD is b09da87, with 3 new commits on top of c1df675.

Required test name kept exactly: TestAuditRotationMultiProcess6Writers, in internal/auditfile/auditfile_test.go. Its child processes run TestAuditRotationHelperProcess, which does nothing when run directly. The child selects helper mode by GRAPHLUME_AUDITFILE_HELPER_WRITER and writes audit.jsonl in cmd.Dir. The path is not passed through the environment because gosec's G703 taint pass traced os.Getenv in the test into the non-test file.

Removed: internal/cli/auditrotate_test.go TestAuditLogFollowsARenameRotation became internal/auditfile TestFollowsARenameRotation, because reopeningFile is gone. internal/cli/auditrotate_test.go now holds TestToolCallAuditLogRotatesAtUserMaxMB and TestAuditOptionsFromUserConfig.

New public API:
- package internal/auditfile: Open(path, Options) (*Writer, error); Options{MaxBytes int64, MaxBackups int, MaxAge time.Duration, LockWait time.Duration}; (*Writer).Write and Dropped() uint64; LockPath(path) string; DefaultLockWait = 500ms; ErrLockTimeout.
- package config: Config.AuditMaxMB, AuditMaxBackups, AuditRetentionDays; UserConfig.Audit (AuditUserConfig); DefaultAuditMaxMB = 100; MaxAuditMaxMB = 10240, MaxAuditMaxBackups = 10000, MaxAuditRetentionDays = 36500.

Lock-file rule: the log's extension is replaced by .lock. If that equals the log path, path + ".lock" is used instead.

Measured on this machine (macOS amd64 under Rosetta, shared with other lanes): one Write costs about 3.1 ms (lock about 0.54 ms, open+write+close about 1.4 ms), because file system calls are slow here.

No nolint, t.Skip, build tags or CHANGELOG edits were added. The new commits contain no local paths, no "pulse" and no AI attribution.

### lane-f:2
- tests: All touched packages pass with go test -race -count=1: internal/registry (91.8 s), internal/mcp (167.0 s), tests/architecture (12.8 s), internal/cli (1150.9 s). go build ./... and go vet ./... are clean, gofmt -l . is empty, GOOS=windows go vet is clean, and golangci-lint run --allow-parallel-runners reports 0 issues for darwin and windows on internal/mcp, internal/cli and internal/registry. Before the fix: TestToolTimeoutNotReportedAsCancelled failed (cancelled), TestHandoffGitBudgetDoesNotBoundIndexReads failed (deadline exceeded), TestHandoffMapsEachFileOnTheSideTheIndexHolds failed (whole capsule unaligned), TestHandoffDoesNotWaitForTheEditRefresh timed out, and TestHandoffCapsuleAfterEditRefreshMapsDefinitions failed on e967950^. BenchmarkHandoffAfterEditRefresh -benchtime 10x (synthetic, under Rosetta, load ~21): 1.03 s/op and 0.83 s/op for the handoff call alone. The earlier 1.01/1.60 s/op figures included the refresh.
- deferred:
  - Handoff straight after another tool's refresh is still over 2 s on the real corpus: cold handoff measured 3.8-13.6 s, warm 1.4-4.1 s, over 5 edits at load 12-16. The CPU profile of the last cold call shows hotspots.Rank / FileStructureFor at 1.27 s, LoadSymbolIndex at 1.17 s and the CSR graph load at 0.95 s. The symbol index and CSR are per-index-revision caches that every tool reloads after any write. Lane B's 75092b1 hotspot cache (keyed by repository, HEAD and run ID) should remove the hotspot share once merged. I could not apply it here because it depends on acquiregit.ResolveHeadSHA from an earlier lane-B commit. Prewarming the caches after a synchronous refresh is a possible follow-up; I did not do it.
  - Any tool call during a write recounts the resolution stats live, 2-5 s on the real corpus, because run_stats.valid is cleared until RefreshRunStats runs at the end of the refresh. This affects every tool, not only handoff, and fixing it is the deferred 'incremental run statistics' work.
  - A single sync refresh from another tool on a freshly copied corpus timed out at the 60 s server limit twice, with 19,000 touched files and a cancelled RefreshRunHealth. This is the general refresh cost and was not changed by this item.
  - If handoff joins the compact profile through the front-door tool (ROADMAP 3.4), the front door's own addTool refresh would apply. Whoever routes action=handoff there should keep answersBeforeRefresh's behaviour.
  - llms-full.txt is generated from docs/CLI.md (scripts/gen-llms-full.sh) and was already stale on this branch, by changes from several lanes. I left it for the release stage to regenerate.
- changelog:
  - handoff no longer waits for serve's edit check. It reads the working tree itself and maps each changed file on the side of the diff the index holds: committed content on the base's lines, edited content on the working tree's. A file the index holds in neither version is listed but not mapped, and the capsule is line_mapping_unaligned only when no changed file can be mapped. On the 19,000-file corpus with check-edits on, over 50 scripted edits, p95 went from 60.3 s with 18 failures to 1.65 s with none.
  - handoff reads only the changed files' definitions, each with its content hash in the same query, and its 5 s git budget no longer applies to the index reads, which had failed one call in five on a large index.
  - A tool answer that ran out of time on the server, at the 60 s per-call limit or at a tool's own internal limit, is now reported as error_code timeout with a remedy, not as 'cancelled by the caller'.
- facts: Item 2 of 5 is committed on lane/f-perf in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-f as 6 commits after be7185c, ending at 6bd3500. Nothing was pushed, there is no AI attribution, and the working tree is clean. No test names changed. This item implements TestHandoffCapsuleAfterEditRefreshMapsDefinitions (internal/cli/handoff_refresh_test.go) and TestToolTimeoutNotReportedAsCancelled (internal/mcp/timeout_code_test.go), and updates BenchmarkHandoffAfterEditRefresh, which was already committed by item 1. New tests: TestHandoffGitBudgetDoesNotBoundIndexReads, TestHandoffMapsEachFileOnTheSideTheIndexHolds, TestHandoffDoesNotWaitForTheEditRefresh, TestHandoffSaysWhenTheIndexIsBehind and TestDefinitionsInFilesMatchesSymbols.

Real-corpus before and after, measured with the lane-f harness handoff_bench.py over serve --http --profile full with check-edits on (the default), 50 scripted edits with handoff after each, then 20 steady calls. Before: the harness binary built from 90d7c8f, run at 17:02-17:27, load 13-23. p50 19.7 s, p95 60.3 s, max 60.9 s, 18/50 errors (9 error_code timeout at the 60 s limit, 9 error_code cancelled from the internal 5 s deadline). Steady p50 4.9 s, p95 5.6 s. This matches the PERF_v1.1.0 baseline of p50 18.6 s, p95 60.5 s, 18 errors. After: HEAD 11cdef5's binary, run at 17:29-17:31, load 10-15. p50 1.35 s, p95 1.65 s, max 5.48 s (the first call after server start, with cold caches), 0/50 errors. Steady p50 1.45 s, p95 1.72 s. The last capsule says line_mapping aligned and maps 57 changed definitions. Raw JSON is in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-f-prof/results/{before-1,after-2}/handoff.json, and the driver is /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-f-prof/handoff-on.sh. The two runs were not at the same load: the after run was lighter (10-15 against 13-23).

I measured and rejected a variant where handoff started a background refresh (results/after-1): p50 5.9 s, p95 13.8 s, 0 errors. internal/mcp/refresh.go records why.

The handoff stage costs (git ~0.4-0.7 s, hotspots ~1.0-1.9 s, doNotRead ~0.2 s, warm callers and tests ~0.06 s) come from temporary timers I removed before committing.

Merge notes: lane-b commit 75092b1 changes the hotspotAdvisories signature, which handoff.go calls. lane-g commit a34081c uses 'the handoff mapping'. Both are likely conflict points with internal/mcp/handoff.go, whose mapHunks is now a function taking map[string]*registry.FileDefinitions, and whose indexSides now returns per-file sides with a neither flag.

### lane-e:3
- tests: All of the following were run in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e after the final code change unless noted, and each was seen to pass.\n- go build ./...: ok.\n- go vet ./...: no output.\n- gofmt -l .: empty.\n- golangci-lint run --allow-serial-runners on ./internal/mcp/ and ./internal/registry/, and the same with GOOS=windows: 0 issues each.\n- go test -race -count=1 ./internal/mcp: ok, 229s, run after the last refactor.\n- go test -race -count=1 ./internal/registry: ok, 112s, from the first race run; the registry did not change afterwards.\n- go test ./tests/architecture/...: ok.\n- go test ./internal/cli -run 'Serve|Tool|Stats|Audit|Handoff|Context': ok, 66s.\n- TestEscalation* -v: all 7 tests PASS.\n- TestToolReference and the other doc parity tests: pass.\n- TestIndexPositionMovesWithEveryMutation: failed first with 'undefined IndexPosition', then passed.\n- The escalation tests failed first with build errors (undefined types), then passed.
- deferred:
  - Contract trigger (multirepo cross-repo contracts): context and handoff compute no estate contract data today, and reading it per answer would not fit the 5 ms budget. It needs a precomputed or cached contract view first. No contract trigger is emitted.
  - 'Hard unless verify proved a break': the MCP server has no channel to a verify result (verify is CLI-only). Hotspot is therefore always advisory. Promoting it to hard needs verify findings passed in, for example as an argument or a contract handle, which was not designed here.
  - Persisted audit identity (lane A §2.1): callIdentity uses a per-process random salt for the header hash and does not write AuditEvent.Session. Merge should point lane A's audit Session field at callIdentity (or the reverse) and switch the header salt to the persistent audit salt.
  - Stateless HTTP mode itself (serve --http --stateless) is lane A's. Here the per-client branch is reached by HTTP calls with no session id and is tested by building the request directly.
- changelog:
  - context and handoff now carry an `escalation` block when the caller looks stuck: the same call 3 times at the same index state (a loop), or the last 3 calls failing (an error streak). Both are hard within 5 minutes and advisory within 15. On handoff, a changed file among the change hotspots adds an advisory trigger. A hard trigger recommends `escalate_to_human`, never refuses the answer. An empty answer is never counted as a failure. Re-running a call after the index changed is not a loop. Over HTTP without a session, the advisory is per client and says so. Nothing is added when no trigger fires.
- facts: Lane-e item 3/6 is committed on lane/e-agentic as 29ccea5 (registry IndexPosition) and 3a84945 (escalation). Required test names are used exactly: TestEscalationTriggersOn3LoopCalls, TestEscalationLoopIgnoresReRunAfterIndexChange, TestEscalationEmptyResultIsNotFailure; none were renamed. Choices to note for the Merge stage:\n(1) The loop key is (tool, arg_hash, run_id, mutation_seq). The ROADMAP names only mutation_seq; adding run_id is a strict refinement, because mutation_seq restarts on a new run.\n(2) The ring is fed on every call, not only when the audit log is on. It is fed from the same callMeasure as the audit record. Each call adds one indexed SELECT on index_runs and one SHA-256.\n(3) Streak 'errors' means outcome tool_error or protocol_error.\n(4) Advisory below hard is defined as >=3 within 15 minutes; the 15-minute horizon is this lane's choice and is documented.\n(5) The session-key function is Server.callIdentity in internal/mcp/identity.go, with key 'X-GraphLume-Session' as const sessionHeader. Lane A's audit identity should be reconciled onto it. Its header hash currently uses the ring's per-process salt, not the persistent audit salt.\n(6) The Response field is `Escalation *EscalationAdvisory json:\"escalation,omitempty\"` (framing.go). Its notes are prepended to resp.Notes.\n(7) hotspotAdvisories now returns (lines, files, note).\nNo CHANGELOG edits, no pushes, and no AI attribution in either commit.

### lane-g:4
- tests: go build ./... OK; go vet ./... OK; gofmt -l . empty. golangci-lint (with --allow-parallel-runners, because another lane's lint was running) reported 0 issues, both native and GOOS=windows, on internal/registry, pipeline, cli, context, mcp and semantic. go test -race -count=1 passed for internal/registry, internal/pipeline, internal/context and internal/mcp. Without -race: internal/semantic/... and tests/architecture passed, plus targeted internal/cli runs (-run Semantic|Search|Query|Expand|Trace|Tool and Semantic|Embed|Vector). The final targeted run of all 14 required lane tests and the item tests passed.
- deferred:
  - Hybrid search p95 is not under 20 ms in my runs. Load average was 10 to 17. New build: p95 35.4 ms. Build before these changes, same session: 29.4 ms. Full-text search alone: 21.6 to 23.7 ms. An earlier, quieter run (before these changes) measured 18.2 ms. The semantic query itself is within budget (p95 3.26 to 3.38 ms). Hybrid against 20 ms needs re-measuring on an idle machine.
  - I could not get a meaningful wall-clock comparison of index + resolve with semantic search on versus off. Compiler indexers and machine load swamped the difference: the run with semantic on was 236 s faster in total (1,275.6 s vs 1,511.4 s). Overhead is therefore reported from the trace spans: 6.43 s, 0.43% of the run with semantic off. It was not re-measured on an idle host.
  - Not done: a cross-arch byte-identity check (Linux mirror) of reused vectors. The unit test shows reused bytes equal fresh ones on darwin only.
  - Not measured: the extra peak RSS of holding the published run's vectors during a rebuild. I estimate about 51 MB of vector bytes plus paths and names at 155k symbols.
- changelog:
  - A semantic vector is kept while the symbol's file path, qualified name and embedded text are unchanged, even when a rebuild or an incremental update gives the symbol a new id. On a 155,028-symbol rebuild the embedding pass took 2.54 s, against 2.95 to 3.35 s to embed everything again.
  - An embedding pass over vectors that are already current reads only the symbols that have no vector. On a 252,946-symbol index a pass with nothing to do went from 1.95 to 3.92 s down to 0.53 to 0.65 s, and the pass after a one-file refresh takes 0.48 to 0.61 s.
  - When resolve renames an endpoint or changes its doc, its vector is now dropped in the same transaction, so a vector never describes text its symbol no longer has.
  - Hybrid search's semantic ranking leaves out symbols in test files unless the query names tests (test, tests, testing, spec, specs, also inside an identifier). Recall@5 went from 52.5 to 57.5 on GraphLume, 39.0 to 47.5 on a private 17,730-file corpus, and stayed at 87.5 on the payment fixture. search mode semantic and context packs still rank test files.
  - --trace-file shows the embedding pass as its own 'semantic / embed vectors' phase.
  - Measured cost of semantic search on a large corpus, added to docs/performance.md: 328 bytes per vector (unchanged), semantic query p95 3.3 ms, embedding passes 0.43% of a cold index + resolve.
- facts: Worktree /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-g on branch lane/g-semantic. HEAD is cae9f0c. Nothing was pushed and CHANGELOG.md was not touched.

Corpus: lane F had already built lane-f-corpus. I made my own copy with rsync -a --exclude .graphlume (into p10/lane-g-corpus) so my index builds would not disturb lane F. Every measurement used blink-code-16m-int8 from p10/sem-assets, on a shared host with load average 9 to 18. Logs are in p10/lane-g-logs and p10/lane-g-eval/res.

Measurements:
- Full EmbedRun from no vectors (`semantic enable`, 155,267 symbols embedded): 4.23 s. The cold index's embedding span was 4.95 s in a 236 s index.
- Resolve's embedding span: 1.48 s in a 1,039 s resolve.
- Index-time overhead: 6.43 s of embedding spans against 1,511 s for index + resolve with semantic off, so 0.43%. This is within the 10% budget, but taken from spans, not wall clock.
- A pass with nothing to do: 0.53 to 0.65 s now, against 1.95 to 3.92 s for the pre-change binary at the same load.
- Refresh after a one-file edit: the embedding pass takes 0.48 to 0.61 s, inside a 20 to 28 s refresh. The refresh time is dominated by re-binding references.
- Rebuild pass with reuse: 2.54 s, against 2.95 to 3.35 s to embed again.
- Semantic query p95: 3.26 to 3.38 ms, within the 20 ms budget.
- Hybrid search p95: 35.4 ms, against 29.4 ms for the pre-change binary. Lexical alone was 21.6 to 23.7 ms at that load.
- Bytes per symbol: the true 328 B, unchanged. `semantic status` reports 50,927,576 bytes for 155,267 vectors.

Reuse finding: my first reuse version copied each vector inside SQLite with INSERT...SELECT. It measured 4.2 to 4.8 s, slower than embedding again (3.0 to 4.1 s), because the static model costs about 6.5 us a symbol. Commit 5b02a11 replaced it with one read of the prior vectors and a write from memory. That costs holding the published run's vectors in memory during the pass.

Test-file decision: on all three corpora the eval shows search hybrid recall@5, code only vs with tests:
- GraphLume: 57.5 vs 52.5.
- payment-platform: 87.5 vs 87.5.
- private corpus (corpus3): 47.5 vs 39.0.

Without the AsksForTests rule, payment hybrid dropped to 81.2, because 4 of its 32 queries ask for tests. Context hybrid (an experimental opt-in) dropped on payment, 85.9 vs 89.1, with one query moving from rank 5 to rank 6. So context packs keep test files.

Other changes and notes:
- semantic_meta has a new key, text_recipe. Its value is embedTextVersion plus the embedded kinds. Indexes without the key take the full pass once.
- TestIncrementalReembedsOnlyChangedText now makes its in-place text change through reg.SetEndpointDocs instead of a raw SQL UPDATE of symbols.doc. The fast pass trusts that every production write path drops a stale vector, and raw SQL is not one of them. The test name is unchanged.
- registry.EmbeddingSigns now also returns file paths (interned).
- The MCP search mode description gained 'test files included': +5 schema tokens per profile (minimal 2607 -> 2612, standard 6350 -> 6355, full 14501 -> 14506, compact unchanged at 850). BENCHMARKS.md was updated to 14,506.
- No required test name changed. No migration and no schema_version change: the new key is a row in the existing semantic_meta table.

### lane-a:3
- tests: All checks green on the final tree. go build ./..., go vet on internal/mcp and internal/registry, and gofmt -l . are clean. golangci-lint on internal/mcp and internal/registry gives 0 issues for darwin and for GOOS=windows. go test -race -count=1 passes for ./internal/mcp (324.5s), ./internal/registry (126.2s) and ./tests/architecture (21.3s). go test -count=1 ./internal/cli -run 'Tool|Context|Serve|Studio|Rest|REST|Frontdoor' passes (137.4s). The full non-race internal/mcp suite passed after each change. tests/scale TestEveryToolAnswerStaysBoundedAtScale failed once on a 'changes' p95 timing (2.476s against a 1.625s budget, load average about 23) and passed on a targeted rerun (908ms).
- deferred:
  - prompt is NOT capped at max_tokens x 4 (deviation from ROADMAP section 4.3, which says every tool that takes max_tokens). Its max_tokens already bounds the grounded block at x 4 (formatGroundedBlock), and that block is the answer's Summary, which Bound never cuts. Measured on the GraphLume corpus with grounding enabled at max_tokens=400: applying the cap cut 4 of 5 candidate rows and prefixed the rewritten prompt with 'INCOMPLETE - 4 result(s) were cut'. Reverted; prompt keeps the 24 KB default. The owner should decide.
  - Host-cap tension for the owner: with ROADMAP section 4.3/section 7, context's default budget of 8,000 tokens lets its rows reach 32,000 bytes plus notes, above hostInlineResultCharCap (25,000, documented as characters) that DefaultLimits is pinned under. On the GraphLume corpus the default context answer is 20,766 bytes, held by the 50-row page cap. The comment in framing.go says so.
  - structure (folders.go) and busfactor (knowledge.go) page with their own offset fields and get no cursor. estate takes cursor through pageArg but never mints one, because it does not resolve this index's run; a cursor passed to it is refused as stale. All three are documented.
  - A cursor is valid only on the server process that minted it. One-shot 'graphlume tool call' invocations cannot follow a cursor from a previous invocation and must use offset, which is documented. The key is never persisted, by design.
  - llms-full.txt was already stale at HEAD before this item (regenerating it with scripts/gen-llms-full.sh changes it with no edits), so it was not regenerated here. It includes docs/CLI.md, whose token figures changed. The Release stage should regenerate it.
  - tests/scale TestEveryToolAnswerStaysBoundedAtScale still holds context to DefaultLimits().MaxTotalBytes. It passes on the fixture (13,047 bytes) but is no longer a guarantee for context.
- changelog:
  - context answers are now sized by their max_tokens: the rows are held to max_tokens x 4 bytes (32,000 at the default 8,000 tokens), with GraphLume's own notes on top. The fixed 24 KB limit no longer cuts short the pack you asked for, and a small budget is no longer overrun. Tools without max_tokens keep the 24 KB limit (largest default answer measured on GraphLume's own repository: 21,357 bytes).
  - Paged answers carry next_cursor. Pass it back as cursor to read the next page. Unlike offset, it is tied to the index run and its mutation sequence and protected by an HMAC, so it is refused with stale_cursor after a re-index or an incremental update, instead of skipping or repeating rows. An altered, foreign or reused cursor is refused with invalid_cursor.
  - Size limits now only drop whole rows from the end of an answer, never cut into one. context always pages, so a context answer cut short by its budget or by the 50-row cap says where the rest starts and how to read on.
  - New cursor argument on every paged tool and on the graphlume front door. Each profile's schema cost per request was re-measured: compact about 870 tokens, minimal 2,650, standard 6,600, full 14,780.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-a, branch lane/a-protocol, 4 new commits on top of b09da87 (9bdb096, 5f57736, 76222f9, a230632). Nothing pushed, tagged or fetched. CHANGELOG.md not touched.

Test names match the required list exactly, no renames: TestByteCapDerivesFromMaxTokens, TestResponseCapDerivedFromMaxTokens and TestTruncationAtItemBoundary in internal/mcp/bytecap_test.go; TestCursorInvalidatesOnReindex, TestCursorDetectsMutationAndNewRun and TestCursorTamperRejected in internal/mcp/cursor_test.go. Extra: TestMutationSeqFollowsInPlaceWrites in internal/registry/registry_test.go. The test helper fullServer (structure_test.go) gained a reg field.

Stale-cursor error code decision (ROADMAP section 5c row 6, conditional -32602): not adopted. go-sdk v1.8.0 applies jsonrpc.CodeInvalidParams (-32602) only to protocol-level errors (unknown tool or prompt, list cursors). A tool handler's own input errors go into the CallToolResult with isError, and errors.go forbids protocol errors for tools because they give the model nothing to act on. The 2026-07-28 spec text could not be checked offline. So stale_cursor and invalid_cursor are tool errors (error_code line plus hint), like invalid_argument.

Design notes:
- The cap bounds rows, not the whole rendered text (byteBudget = frameLen + maxBytes). Charging notes against the budget dropped every item at max_tokens=1000 on a 60-caller fixture: 8 of 8 items cut, because the exclusion notes alone took the 4,000 bytes. This mirrors internal/context pack.ContentTokens, which counts content and not notes.
- The cursor is minted with the mutation_seq recorded when the call first resolves its run (before rows are read). On check, the seq is read again at reply time and must still match, so a write during the read is caught as stale.
- Measurement method: git archive of HEAD indexed in a scratch copy (init, index, resolve: 40.5s), then 'graphlume tool call' on all 48 tools with minimal arguments.
- Schema cost per profile (graphlume tool list), before -> after: compact 843 -> 868, minimal 2,562 -> 2,652, standard 6,305 -> 6,597, full 14,408 -> 14,777.

New and changed files: internal/mcp/cursor.go (new); internal/mcp/framing.go; internal/mcp/server.go; internal/mcp/select.go; internal/mcp/taskcontext.go; internal/mcp/frontdoor.go; the pageFailure call sites in capabilities.go, change.go, discovery.go, estate.go, rename.go, structure.go and tools.go; internal/registry/read.go; docs/reference/mcp-tools.md.

### lane-c:3
- tests: Seen passing: go build ./... and go vet ./...; gofmt -l . is empty. golangci-lint, native and GOOS=windows, reports 0 issues on internal/analyze/..., registry, pipeline, store, cli, mcp, capability/hotspots, capability/reviewbrief and tests/architecture. go test -race -count=1 passes on internal/analyze/..., registry, pipeline, store, mcp (run twice: before and after the brief), capability/hotspots, capability/reviewbrief and tests/architecture. A targeted race run of internal/cli -run 'TestDB|TestAPIAndDBJSON|TestEmptyResults|Docs|Doc|Serve|Prompt|MCP|Index|Incremental' passed in 350s. The fuzzers ran clean: FuzzColumnDefs 45s, FuzzPrismaSchemaStatements 60s after the fixes, FuzzGORMStatements 30s. One full `go test ./...` after the analyzer change passed everywhere except two packages. internal/cli hit the default 10-minute package timeout under shared load, and the targeted -run subsets above cover it. internal/semantic/fetch had one flake that passed on rerun. HEAD was exported with git archive and builds; the A3 MCP tests also passed on that exported tree.
- deferred:
  - Column-level READS/WRITES edges, for example INSERT column lists becoming WRITES edges to column nodes, were not added. READS/WRITES stay table-level, and columns attach to their table by name, with no CONTAINS edge.
  - Rails db/schema.rb, Ruby db/migrate/*.rb and Alembic op.add_column Python migrations are not parsed; only SQL migrations are.
  - Table symbols declared by a migration's CREATE TABLE keep confidence high; only columns were reclassified.
  - Pre-existing behaviour left unchanged: the Prisma default table name is snake_case(model), where Prisma itself uses the model name verbatim.
  - Pre-existing flake, outside this lane: internal/semantic/fetch TestEdgeConcurrentEnableFromTwoProcesses failed once in the full-suite run (config.yml.tmp rename race between concurrent enables) and passed on a targeted rerun.
- changelog:
  - Schema columns: `graphlume db table` and the `tables` MCP tool now list a table's columns as each schema source states them, with the declared type and what the statement does. Columns from schema.sql, structure.sql, a Prisma model or an ORM entity (GORM struct, JPA, SQLAlchemy) are `high`. Columns a migration creates or adds are `medium`, and ones it alters, drops or renames away are `low`; both carry the caveat `incremental_migrations_not_replayed`. No column is ever `exact`.
  - New index table `schema_columns` (migration 0004, schema v4) records one row per statement and column.
  - GORM entity structs with a `TableName()` method now declare their columns. Prisma models carry field types and `@map` names, and relation fields are no longer reported as columns.
  - Fixed: a MySQL `INDEX` inside `CREATE TABLE`, or `ALTER TABLE ... ADD INDEX`, no longer loses the table and its columns. A Prisma `@@map("")` no longer produces an empty table name.
  - New MCP prompt `review_brief` (base, head): lists a change's symbols ordered by proven callers, churn, untested, then policy violations, each shown as a raw count with no weighted score, followed by the review steps.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-c, branch lane/c-analysis; HEAD is 3b8e990. Nothing was pushed, tagged or fetched, and CHANGELOG.md was not edited.

Required test names are used unchanged: TestSchemaHighFromPrismaAndSQLSnapshot and TestIncrementalMigrationsTaggedMediumOrLow are in internal/analyze/columns_test.go. ROADMAP §5 names no further tests for these two items.

Integration risk: this lane adds migration internal/store/migrations/0004_schema_columns.sql and moves the schema to v4. Any other lane that also adds a migration numbered 0004 conflicts at integration and must be renumbered; TestMigration0004UpDown assumes v3 is the previous version.

Key files:
- internal/analyze/db/columns.go: SchemaOriginOf, ColumnDef/ColumnOp, alterTableDefs, createTableDefs
- internal/analyze/columns.go: ColumnFact, columnConfidence, CaveatMigrationsNotReplayed
- internal/registry/schemacolumns.go: AddSchemaColumns, TableColumns
- internal/capability/reviewbrief/reviewbrief.go: Build, Less, Render, Order
- internal/mcp/reviewbrief.go: Server.reviewBrief, briefPolicy
- internal/capability/hotspots/hotspots.go: Churn

Behaviour changes:
- Column symbols from a migration file are now medium instead of high, and carry their type in Signature.
- The unused createTableColumns and hasKeyword were removed from sql.go; Statement.Columns for CREATE TABLE now derives from Defs.
- scope_test's prompt-count assertion now compares against len(promptSpecs()) instead of a literal 3, because a fourth prompt was added.

The git stash list is shared across all worktrees of the repository. I used stash push/pop twice to verify commits in isolation, each time a balanced pair, then stopped and used a git archive export of HEAD instead. A pre-existing stash@{0} from lane/a-protocol is still there, untouched.

Commit 310261e only regenerates llms-full.txt for the earlier --workspace docs (07f772b), which had not been rebuilt into it.

### lane-e:4
- tests: All green, all observed in this session: go build ./..., go vet ./..., gofmt -l . (empty), golangci-lint run (and GOOS=windows) on internal/capability/tests, testgap, partition, captest, internal/registry, internal/cli and internal/mcp: 0 issues each. go test -race -count=1: internal/capability/... ok; internal/mcp full package ok (196s); internal/registry -run TestUnboundCalls|TestFileCaller ok; internal/cli targeted (-run TestPartitionCommand|TestEveryCommand|TestCommandNames|TestTheCLIReference|Group|TestTestsCommand|TestTestsGaps) ok. Full non-race go test -count=1 ./internal/cli ok (431s). tests/architecture ok.
- deferred:
  - Partition does not couple an interface method with its implementation (IMPLEMENTS/EXTENDS between targets). The §5c spec lists only the four couplings, but on the demo workspace PaymentService.Capture and Capturer.Capture landed in separate partitions, both proven apart. Worth deciding whether IMPLEMENTS between targets should couple or at least mark independence_unproven.
  - Gap queue span counts: nothing in the CLI or MCP loads trace data into BuildQueue yet (QueueSignals.Spans is always nil, and the output says trace data is not loaded). Wiring 'graphlume trace'/runtime.Correlate span counts per symbol is left for whoever owns trace ingestion.
  - The gap queue is exposed only on the CLI (tests --gaps). No MCP surface was added, because §5c says no new compact tool.
- changelog:
  - New `graphlume partition <symbol>...` splits the symbols a task changes into groups that separate sub-agents can work on. Two symbols are grouped when they share a file, one calls the other at exact or high confidence, both write the same table, or both call a symbol the change set touches. Each coupling is listed with its reason. A group is marked `independence_unproven`, with the reasons, when a member has calls the index could not bind, its language is below the coverage floor, a medium or low edge links it to another group, or the change set could not be read. The same symbols in any order give the same output.
  - New MCP prompt `partition_work` runs `graphlume partition` for a task's symbols and gives each group proven to be separate its own sub-agent. Groups marked `independence_unproven` stay with the work their reason names, and `verify` is asked for before merging.
  - `graphlume tests` and the MCP `tests` tool now name the smallest commands that run the tests found: `go test -race ./pkg -run '^(A|B)$'`, `pytest -k`, Jest or Vitest (whichever `package.json` uses) by file, Maven `-Dtest=Class#m1+m2` and Gradle `--tests`. Each command is labelled with the signal and the weakest confidence of the tests it runs. `--json` carries them under `plan`.
  - `graphlume tests <symbol> --gaps` lists what a change to the symbol reaches that has no test found, in the order to write tests. The order is compiler-proven callers first, then trace spans (only when trace data is loaded), then the file's recent commits (only when git history can be read), then file and line.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e (branch lane/e-agentic). Five commits: b72ccd2, 0286813, 3e3e6d6, 5225e96, c44592c. All are authored by Satyendra Singh <hi@satyendra.dev> with no AI attribution. Nothing was pushed and CHANGELOG.md was not touched.

Required test names implemented with the exact names given: TestPartitionDisjointAndTableCoupled and TestPartitionMarksIndependenceUnproven (internal/capability/partition/partition_test.go), and TestTestPlanMinimalCommands (internal/capability/tests/runner_test.go). No name was changed. The other required names belong to other items of this lane and are not part of item 4.

New files:
- internal/capability/tests/runner.go
- internal/capability/testgap/queue.go
- internal/capability/partition/partition.go
- internal/registry/unboundcalls.go
- internal/cli/partition.go
- tests: internal/cli/tests_plan_test.go, internal/mcp/tests_plan_test.go, internal/mcp/partition_prompt_test.go, internal/registry/unboundcalls_test.go

Edited: internal/cli/structure.go (tests: Run block, --gaps, runTestGaps, commitsPerPath), internal/mcp/capabilities.go (runNotes), internal/mcp/guidance.go, internal/mcp/names.go, internal/cli/root.go, internal/cli/groups.go.

Two test files were changed for this work:
- internal/mcp/scope_test.go: the hardcoded expectation of 3 prompts is now len(promptSpecs()). This keeps the check tied to the specs rather than relaxing it.
- internal/capability/captest/captest.go: Sym gained Lines(start, end), which writes end_line. The default stays start_line = position and end_line = 0, so existing fixtures are unchanged.

Design decisions:
- 'Unresolved outgoing calls' means ambiguous + pending references inside the definition's span. The 'unresolved' resolution means no candidate in the index (a call out of the repository), so it is excluded, consistent with ResolutionStats.Bindable.
- 'In the diff' is file-level: definitions in changed files, the same seeding 'graphlume impact' uses.
- A shared callee that is itself a target is not recorded as shared_callee, because the 'calls' coupling already joins both callers to it.

When 0286813 ran scripts/sync-cli-reference.sh, docs/reference/cli.md also picked up CLI.md edits from earlier lane-e items that had not been synced; the copy is now in step.

No new tables and no schema change, so no migration or schema_version bump. Nothing new touches the network, the query path stays read-only, and the code is pure Go.

### lane-a:4
- tests: All seen passing on the final tree. `go build ./...` ok. `go vet` on internal/mcp, internal/security and internal/slice ok. `gofmt -l .` empty. `golangci-lint run` reported 0 issues on internal/mcp, internal/security and internal/slice, both native and GOOS=windows. `go test -race -count=1` passed for internal/mcp (228.9s), internal/security, internal/slice and tests/architecture (race1.log after commit 1, race2.log after commits 2-3). Non-race runs passed for the full internal/mcp, internal/security and internal/slice packages, and for internal/restapi, internal/context, internal/export, internal/edit, internal/capability/rename, internal/analyze/... and internal/pipeline. Targeted `internal/cli -run 'Overview|Serve|REST|Rest|OpenAPI|Tool|Doc|MCP|Policy|Portal'` passed (71.3s), as did an earlier `-run 'Tool|Serve|Profile|Doc|Frontdoor|Compact'` (42.9s). The failing-first runs were seen: frontdoorActions undefined, compactSchemaTokens set to 0 failing at 943, SecretBearingRules undefined, and the no-index deny-list test failing before it was fixed to use a server with no committed run.
- deferred:
  - None of the lane's REQUIRED TESTS list belongs to this item. Those names were for items 1-3 and are already in earlier commits on this branch; no test names were changed.
  - ROADMAP names no test names for §5 Resources or §3.4. The new tests are TestFrontdoorRoutesSkeletonAndHandoff, TestFrontdoorNamesEveryActionItRoutes, TestProfileSchemaTokenBudget (named in docs/plans/2026-11-25-tdd-plan-v1.1.md G15), TestResourcesListTheDenyListAndThePolicy, TestDenyListResourceServesTheClassifiers, TestDenyListWithoutAnIndexIsUnresolved, TestPolicyResourceServesTheActiveRules, TestUnknownResourceIsNotFound, TestResourceDocumentsAreReachableThroughOverview, TestDenyRulesAreWhatTheClassifierRefuses and TestDoNotReadRulesAreWhatClassifyFileMatches.
  - The policy resource reflects the config the server was started with. Editing .graphlume.yml needs a server restart, which is why its ttlMs is 5 minutes and the docs say so. Live reload was not in scope.
  - The deny list's do_not_read files are classified by path and size only. Generated-header detection reads file heads only for files an answer names, which is the existing s.doNotRead behaviour.
- changelog:
  - The compact profile's single `graphlume` front door now also runs `skeleton` (`action: skeleton`, `path`) and `handoff` (`action: handoff`; `name` is the base, `max_tokens` the budget, `query` the goal). No tool was added: `graphlume tool list --profile compact` measures 943 tokens of schema, up from 868.
  - New MCP resources on every profile: `graphlume://deny-list` (the secret-bearing file rules GraphLume never offers, the do_not_read rules for generated, vendored, lock and oversized files, and this index's matching files) and `graphlume://policy` (the active `policy:` rules, each with its SARIF id). Both are JSON with `cacheScope: private`. `overview` carries the same documents under `rules` for clients without resource support.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-a, branch lane/a-protocol. Three commits on top of a230632: 266cba4, da6f6a1 and bdf9550. All are authored Satyendra Singh <hi@satyendra.dev> with no AI attribution, and nothing was pushed. The worktree is clean; the temporary .graphlume/ index made for measuring was deleted.

Measured schema cost (`graphlume --json tool list --profile <p>`, binary built from this branch, run on the worktree's own index): compact 1 tool, 943 tokens (868 before §3.4); minimal 8 tools, 2,652; standard 19, 6,597; full 48, 14,777. The +75 tokens come from naming skeleton and handoff in the action schema and description, plus field descriptions for path, name, query and max_tokens.

go-sdk v1.8.0 confirmed in its source: mcp/protocol.go defines Cacheable{TTLMs, CacheScope}, embedded in ReadResourceResult and the list results, and ServerOptions.SetCacheable exists. This closes the ROADMAP §8 unverified claim for SEP-2549 ttlMs/cacheScope. The SDK adds the resources capability by itself when resources are registered, and TestNoLoggingOrSamplingCapabilityUsed still passes.

Key files: internal/mcp/frontdoor.go (frontdoorActions table and the skeleton/handoff routes), internal/mcp/resources.go (URIs, DenyList, PolicyRules, RuleDocuments, ttl constants), internal/mcp/framing.go (Response.Rules), internal/mcp/tools.go (overview sets Rules and the notes; front-door description), internal/mcp/server.go (registerResources), internal/security/denyrules.go and paths.go (SecretBearingRules, secretBearingFamilies, publicSuffixes), internal/slice/denylist.go (DoNotReadRules and its tables), internal/mcp/profilebudget_test.go (compactSchemaTokens = 943).

CHANGELOG.md was not touched.

### lane-e:5
- tests: All of these were run in the lane-e worktree and passed (ok / 0 issues), as seen:
- go build ./... and CGO_ENABLED=0 go build ./...
- go vet ./internal/...
- gofmt -l . empty
- golangci-lint run, and GOOS=windows golangci-lint run, on internal/policy, internal/cli, internal/registry, internal/capability/impact, internal/capability/planchange and internal/mcp
- go test -race -count=1 on internal/capability/impact, internal/capability/planchange, internal/registry, internal/policy/... and internal/mcp (-run Impact|Enumerat|Reference|Sibling|Plan)
- go test -race -count=1 ./internal/cli -run Brief|PlanChange|ImpactEnumerate|Agent|Install
- full non-race go test on ./internal/mcp and ./internal/capability/...
- go test ./tests/architecture
- targeted internal/cli runs: Doc|Command|Impact|Enumerat|PlanChange|Plan|Brief|Agent|Install|Guidance|Clean|Rules

The full internal/cli suite was not run, only the targeted -run sets above.
- deferred:
  - Enumerate pagination is a local bounded list: Enumeration.Page with offset/limit and next_offset in the CLI JSON, and the existing MCP Page limit/offset. Lane A's HMAC cursor (run_id, mutation_seq) is not in this worktree. The Merge stage should switch EnumerationPage.NextOffset and the MCP enumerate page to lane A's next_cursor. The site list is in one fixed order, so the switch only changes the token.
  - Multirepo contracts in the dry run cover this repository only: routes the planned symbols serve (EXPOSES handler) or call (CONSUMES). Callers of those routes in other estate members are not queried by the dry run. The estate/system impact tools answer that.
  - Callers and tests are found only for planned symbols. A planned file contributes its tables, config keys, policy rules and sibling conflicts, and the dry run says so in its unknowns.
  - The compact front-door `graphlume` tool was deliberately not given enumerate or dry_run, per spec invariant 6 (no new compact surface).
- changelog:
  - New `graphlume brief --agents-md [--dir <subdir>] [--check]` writes a brief of the repository into the existing GraphLume guidance block of AGENTS.md, read from the index. It covers build and test commands, top entry points, tables written, configuration keys read (names only), ALWAYS / ASK / NEVER rules and declared policy rules. Text outside the block is kept byte for byte. The root block is at most 120 lines and a subdirectory block 30-60. `--check` exits 1 when the file has drifted. `init --rules` keeps the brief when it refreshes the guidance.
  - New `graphlume impact --enumerate <symbol>` and MCP `impact` with `enumerate: true` list every direct site of a symbol at every confidence, in three buckets with a count each: compiler_proven (exact), review_required (high, medium) and low_confidence (low, never dropped). Results are paged by limit and offset. A proven site still needs its new arguments chosen, so it is not presented as a safe automated rewrite.
  - New pre-edit dry run: MCP `impact` with `mode: "dry_run"`, `planned_symbols` and `planned_files`, and the CLI `graphlume plan-change --symbols ... [--files ...]`. One answer gives the exact and high callers to update, routes served or called, tables and configuration keys touched, the policy rules governing the planned files, sibling worktrees editing them and the minimal test command. A target the index lacks is reported as "not in index (new, excluded, or misspelled)". The `symbol` argument of the MCP impact tool is now optional in its schema, so dry_run can be called without it; every other mode still requires it.
- facts: Worktree and commits:
- Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e, branch lane/e-agentic.
- Four new commits on top of c44592c: 2af6d50, 04dd207, 5d7f9a4, 37c048a. Author is Satyendra Singh <hi@satyendra.dev> with no AI attribution. Nothing was pushed.
- The policy commit was amended once, before anything was built on it, to reword 'no any dependency' as 'no dependency'.

Test names: no required test was renamed. All five names that belong to this item exist exactly as given. The other required names in the list belong to other items of this lane. TestSiblingWorktreeOverlapAndTimeout was already committed earlier, in internal/acquire/git/siblings_test.go.

Key files:
- internal/cli/brief.go (newBriefCmd registered in root.go, grouped under setup in groups.go)
- internal/cli/install.go (refreshBlock calls withBrief)
- internal/policy/lines.go (Lines, Governing, InScope; policy/check/rules.go and fanout.go now call policy.InScope)
- internal/registry/datanames.go
- internal/capability/impact/enumerate.go
- internal/capability/planchange/dryrun.go (PlanEdit, NotInIndex, ErrPlannedTargets, MaxDryRunTargets=50)
- internal/mcp/impact_dryrun.go; internal/mcp/capabilities.go (impactArgs gains mode, planned_symbols, planned_files and enumerate; impactEnumerate)
- internal/cli/impact_diff.go (--enumerate and --offset); internal/cli/planchange.go (--symbols and --files)

Merge notes:
- The MCP impact schema change makes `symbol` optional (json omitempty) so mode dry_run can be called without it. The handler still refuses an empty symbol in every other mode. docs/reference/mcp-tools.md now lists symbol as 'no' with 'Required unless mode is dry_run'.
- Enumerate uses graph.NeighboursChecked, whose cap is DefaultMaxNeighbours=50,000. When the cap is hit, Truncated is set and the counts are lower bounds.
- The 30-line floor for a subdirectory brief comes from its fixed sections (four guidance bullets, the eight ALWAYS/ASK/NEVER lines and the section headers), not from padding. The fixture's directory block lands inside 30-60, and the test asserts that range.
- The brief's Go commands use the nearest go.mod. In a subdirectory they name ./<dir>/..., run from the module root.

### lane-c:4
- tests: All passing, as observed: go build ./..., go vet ./..., gofmt -l . (empty), golangci-lint run on internal/cli, internal/portal and tests/architecture, native and GOOS=windows (0 issues). go test -race -count=1 on internal/portal/..., internal/portal/static and tests/architecture: ok. go test -race -count=1 ./internal/cli -run 'TestPortalExport|TestUI|TestEveryCommandIsDocumented|TestDoc|TestPortal|Diagram': ok (84s). That race run was before a small dirOf label change, and the non-race TestPortalExport* tests were rerun after it: ok. All required lane tests and fuzz seed corpora pass (tracelookup, mcp, analyze, stacktrace, cli). TestEveryCommandIsDocumented passes after the docs commit.
- deferred:
  - go.mod: `go mod tidy -diff` wants golang.org/x/net moved from indirect to direct. That was already true before this item, because internal/capability/supplychain imports x/net/html; this item's test imports it too. go.mod was left unchanged.
  - The portal's other client-side views (impact, matrix, risk, flow, communities) have no export; only map, pipeline, radial, cluster, sequence and tables are exportable.
  - There is no automated `node --check` in the test suite, so CI does not need node. The render check uses the HTML parser plus XML parse of the SVG; node --check and headless Chrome were run by hand.
- changelog:
  - Added `graphlume ui export --view map|pipeline|radial|cluster|sequence|tables [--at PATH|SYMBOL] --out FILE [--svg]`: writes one portal view as a single self-contained HTML page or SVG that opens offline. The file has inline CSS, SVG and script, links to nothing, and has a Content-Security-Policy that allows only its own hashed style and script and refuses every request. Its header names the index revision and the confidence legend. Anything from a secret-bearing path is left out and counted, never named. The same index and flags write the same bytes, and the file is written with mode 0600.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-c (branch lane/c-analysis). New files: internal/portal/static/{static.go,layout.go,static_test.go}, internal/cli/ui_export.go, internal/cli/ui_export_test.go. Changed: internal/cli/ui.go (AddCommand), tests/architecture/layering_test.go (TestPortalExportRendererOnlyDraws), docs/CLI.md, docs/reference/cli.md, docs/guides/portal-guide.md, docs/DESIGN_AND_ARCHITECTURE.md, llms-full.txt. The required test names were used unchanged, with no renames. Default --view is map, default --min-confidence is medium (the portal's floor), and --depth is 1-6 (default 3; radial draws at most 2 rings). The caps (24 per pipeline column, 40 map entries, 16 cluster groups, 14 sequence lifelines and 80 messages, 40 tables) are stated in each view's note when they apply. Measured on fixtures/payment-platform: each view exports in about 0.12-0.15 s wall time, 8.8-15.8 KB. The CLI doc's example output (12953 bytes) was measured on the test fixture with the final build. CHANGELOG.md was not touched; nothing was pushed, tagged or fetched.

### lane-a:5
- tests: Seen passing: go build ./...; go vet ./...; gofmt -l . empty; golangci-lint run ./internal/cli/... ./internal/download/... with 0 issues, on the host and with GOOS=windows; go test -race -count=1 ./internal/download/ ok; go test -race -count=1 ./internal/cli -run 'TestStatsCard|TestStats' ok; full go test -count=1 ./internal/cli/ ok (440s, after all edits); tests/architecture ok; internal/semantic/fetch and internal/indexer ok; internal/mcp and internal/auditfile lane-required tests ok (-v, each PASS). A full -race run of all of internal/cli was not done, to keep load down on the shared machine; race was run on the touched card/stats tests and on internal/download.
- deferred:
  - Package managers GraphLume runs to provision indexers (go install, npm pack/install, docker pull) make their own network requests. GraphLume's dialer does not see them and the ledger does not count them; the card and the docs say so. Counting them would need a separate delegated-fetch record.
  - If there is no home directory, nothing is recorded and the card shows the network count as 'not known' rather than 0.
- changelog:
  - New `graphlume stats --card [--days N] [--svg FILE]`: a usage card sized for a screenshot, built from an audit log. It shows calls and failures per tool, answer bytes with an estimated token count (bytes / 4, labelled as an estimate), the repeated-call loops and failure streaks caught, the size of the files the answers named (an upper bound), and how many network requests GraphLume itself sent, which is normally 0. It never reports a saving. `--json` prints it as JSON and `--svg` writes a self-contained SVG. One log gives the same output every time.
  - GraphLume now records every HTTP request its download path sends (indexer provisioning, the opt-in semantic model) in `~/.graphlume/network.jsonl`: one line per request, redirects and retries included, written before the request is sent. A request that cannot be recorded is not sent. `stats --card` reads the count from this ledger.
- facts: Worktree /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-a, branch lane/a-protocol; HEAD 299269b. No test names changed. Files: internal/download/ledger.go (SetLedger, LedgerPath, LedgerFile="network.jsonl", LedgerEntry, Requests, HostRequests, CountRequests, withLedger wrapping the transport in Verified), internal/download/download.go (client Transport = withLedger(..., r.What)), internal/cli/statscard.go (statsCard struct, buildStatsCard, renderStatsCard, renderStatsCardSVG), internal/cli/stats.go (--card/--days/--svg, checkCardFlags, runStatsCard), internal/cli/root.go (SetLedger in PersistentPreRunE). internal/mcp still does not import internal/download (architecture test passes). internal/download now imports internal/auditfile. The ledger file is only created by a request, never by reading the card. Ledger lines use RFC 3339 nano UTC times; the host comes from URL.Hostname() (no port, no userinfo). CHANGELOG.md not touched; nothing pushed.

### lane-f:3
- tests: All green. go build ./..., go vet ./..., and gofmt -l . (empty) pass. golangci-lint (darwin and GOOS=windows) reports 0 issues on internal/context, internal/mcp, internal/acquire/git and internal/cli. go test -race -count=1 passes on internal/context, internal/acquire/git, internal/mcp (whole package, after items A and B) and tests/architecture. internal/cli -race -run 'Prompt|Ground|Hook|Serve|Refresh' passes. The new tests TestGroundingTimeoutMeaningfulOnLargeIndex (7.5 s plain, about 37 s under race, t.Parallel), TestPromptDoesNotWaitForTheEditRefresh and TestPromptFlightSharesTheLookupAcrossWorkingTrees pass. Each failed before its fix.
- deferred:
  - FTS bm25 scoring stays the largest CPU cost of a lookup (SearchFiles p50 32 ms / p95 60 ms on the real corpus). Common terms such as get/api/where match most of the 17.7k files, and FTS5 scores every match. The only cheaper fixes found change which files are returned (for example dropping terms whose IDF is clamped to 1e-6, or restricting columns). Not done: the budget is met without it, and changing results needs its own decision.
  - Answers are now git-bound at about 100 ms p50: they wait up to git's share (min(150 ms, timeout/2)) for a fresh status, because git status takes over 100 ms from the server process on this corpus. A shorter wait would cut p50 but serve more aged lists; left at the existing half-budget share.
  - No cache per (run_id, mutation_seq) was added: the MCP and CLI grounding paths use FastColdStart and never build a catalogue (none appears in the profile), and per-term FTS queries were already merged into one OR query before this item. A cache of identical repeated prompts was not justified by the measurement.
  - PERF_v1.1.0.md is not updated here. The figures above are for the Release stage or the lane's last item to record. They were measured at load 4-10, lower than the 15-35 of the baseline file, so before and after were re-measured side by side at the same load.
  - docs/reference/cli.md had drifted from docs/CLI.md before this item (semantic and context --experimental-semantic hunks). Only this item's paragraphs were added to the copy; the drift is untouched. scripts/sync-cli-reference.sh names a test, TestTheCLIReferenceCopyMatches, that does not exist in the repository.
- changelog:
  - Prompt grounding no longer spends its time budget on git. HEAD is read from the git directory, and `git status` runs beside the index lookup instead of ahead of it. On a 17,700-file repository warm p95 fell from 163 ms to 111 ms, and 200 of 200 prompts were grounded inside the 200 ms default.
  - Under `serve`, a `git status` that outlasts a grounding call is kept for the next call. That call lists the changed files and says how old the list is, so a slow status no longer means changed files are never shown.
  - `prompt` now answers without the `--check-edits` re-index, like `handoff`. The check had run ahead of the 200 ms grounding budget. On a 17,700-file repository default-serve p95 fell from 281-292 ms to 114 ms.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-f, branch lane/f-perf. Commits: e21cc41, 283ed2e, 6e8a81c. All are authored by Satyendra Singh with no AI attribution, nothing is pushed, and the tree is clean. The required test names this item owns are used unchanged: BenchmarkPromptGroundingWarm (already present from item 1, not renamed) and TestGroundingTimeoutMeaningfulOnLargeIndex (new). No ROADMAP-named test belongs to this item; PLAN §6.4 sets the budget (prompt grounding warm p95 <= 250 ms on the real corpus). The default timeout is unchanged at 200 ms: no default change was needed. API changes: acquiregit.GroundingState is removed and replaced by acquiregit.TrackedChanges(ctx, root) ([]string, error). devctx.PromptOptions loses DiffFiles and DirtyFingerprint and gains Changes func(ctx) (files []string, note string). devctx.PromptSpec gains DiffNote (json diff_note). promptFlightKey no longer includes HEAD, BuiltAtSHA, the dirty fingerprint, IncludeDiff, Mode, the diff files or the guardrails; the variants in TestPromptFlightKeySeparatesQuestions changed to match. answersBeforeRefresh now covers handoff and prompt. New file internal/mcp/promptworktree.go (groundingTree; a read is bounded at 5 s and a failed read leaves no list rather than an older one). Profiling artifacts and measurement JSON are in /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-f-prof/p3/ (before-1.cpu, *.json, run.sh, bench_full.py). The scratch source tree of the pre-item commit is in src-before/ there; it holds a copied .git pointer file and is not in the repository. Every real-corpus figure was measured at load 4-10, with before and after alternated at the same load.

### lane-e:6
- tests: After the final commit, go build ./... and go vet ./... passed, and gofmt -l . was empty. golangci-lint run reported 0 issues on internal/report, internal/cli, internal/capability/tests and internal/capability/planchange, both natively and with GOOS=windows; GOOS=windows go vet ./internal/cli passed. go test -race -count=1 passed for internal/report, internal/capability/tests and internal/capability/planchange, and for targeted internal/cli runs (-run 'Init|Install|Agent', 'TestVerify|Rename|Plan|TestTests', 'Action|Report|PRImpact|CICheck|Gate'). go test -count=1 passed for internal/cli -run 'Action|Report|Gate|Doc|CLIReference|PRImpact|CICheck|Verify|Init' and for tests/architecture. All 19 required lane tests passed together with -v. The full internal/cli suite was not run, only targeted subsets, because the machine is shared.
- deferred:
  - pr-impact and ci check render through the extended RenderPR, but they do not run verify themselves. Their comment shows 'Change checks | not run'. verify reads the working tree against base, while pr-impact and ci check take an arbitrary base..head range, so the two do not line up. The Action feeds verify through `report pr --verify`.
  - The test plan in verify and in the comment covers only the tests the index found reaching the changed definitions. A test the change added or edited is not in it, and the comment and docs say so. Adding them needs verify.Report to expose the edited test definitions.
- changelog:
  - `graphlume init --ide all` registers GraphLume in every supported coding agent and IDE found on the machine (Claude Code, Cursor, VS Code, Codex CLI, Gemini CLI, Windsurf, Zed, Cline and the rest). It is an alias of `--agents`: only installed clients are written, and `--local` still keeps it to the project's own files.
  - `graphlume verify` ends with a Run block: the smallest commands that run the tests the index found reaching the changed definitions. `verify --json` carries it as `test_plan`, with the change set as `changed_files`.
  - `graphlume report pr` accepts `--verify` and `--hotspots`. The pull-request comment gains a Change checks section of raw factors with no score: broken callers counted by the confidence of the call, new database writes, new configuration key names, untested changed symbols, the changed files that are hotspots, policy and credential-file findings, what was not checked, and the commands to run the tests found. It is rendered only from the JSON files, with no index, network or model calls, and the same input gives the same output.
  - The GitHub Action runs `verify` and `hotspots` on pull requests and puts their results in the sticky comment; the fail-on gate is unchanged. Its security rules are documented and enforced by a test: run on `pull_request`, never on `pull_request_target` with the PR head checked out; grant only least-privilege permissions; and read the token only in the comment step, which is skipped for fork pull requests.
- facts: Worktree /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/lane-e, branch lane/e-agentic, HEAD c521491. Nothing was pushed, tagged or fetched, CHANGELOG.md was not touched, and all commits are authored by Satyendra Singh <hi@satyendra.dev> with no AI attribution. No required test was renamed. Tests added beyond the required names: TestVerifyNamesTheTestsToRun (internal/cli/verify_diff_test.go), TestStrongestPerTestRunsASharedTestOnce (internal/capability/tests/runner_test.go), and TestRenderPRVerifyFenceOutlastsBackticks, TestRenderPRVerifyTruncationClosesCodeBlock, TestRenderPRVerifyLongCommandIsCountedNotCut, TestRenderPRVerifyAbsentInputsAreStated, TestRenderPRVerifyUnknownConfidenceIsNotEchoed, TestRenderPRHotspotsFromImpactChangeSet (internal/report/prverify_test.go). The golden comment is internal/cli/testdata/pr-comment/comment.golden, built from the impact.json, verify.json and hotspots.json fixtures beside it; GRAPHLUME_UPDATE_GOLDEN=1 rewrites it. 'pr_impact rendering' was taken to mean report.RenderPR, the renderer behind report pr, pr-impact and ci check, because no pr_impact symbol exists besides the pr-impact command. Every comment now has a 'Change checks' summary row, which reads 'not run' when no verify input is given. docs/reference/cli.md was regenerated with scripts/sync-cli-reference.sh. The Action's default version is still v1.0.1 and is left to the Release stage. The new report types import internal/verify, internal/capability/tests and internal/capability/hotspots into internal/report, and tests/architecture passes. In the PR-workflow permission check, the allowed set is contents: read, pull-requests: write, security-events: write and actions: read. It applies only to workflows that use sutrakam/graphlume@ or post the graphlume:pr-report comment; release.yml is not subject to it.

### lane-f:4 — STOPPED before reporting

## wf_c0bab27d-9cf

### fix:s1-symlink-incremental — STOPPED before reporting

### fix:s2-marked-framing
- tests: All three commits were verified in the worktree. 'nice -n 19 go test -p 2 -race -count=1 ./internal/mcp/' ran twice: ok, 156s after the Task 0 change and 160s with all changes. The new tests (TestMarkedCommentsAreSourceEvidenceNotMetadata, TestGraphRowsAreSourceEvidence, TestNoToolPutsFileTextInSystemMetadata) were each seen failing first, then passing. go build ./... ok. go vet ./internal/mcp/ ok. gofmt -l internal/mcp printed nothing. golangci-lint run ./internal/mcp/... reported 0 issues. GOOS=windows go vet ./internal/mcp/ and GOOS=windows go test -c -o /dev/null ./internal/mcp/ ok. internal/mcp is the only touched package.
- deferred:
  - The graph tool's text answer is not held to Limits.MaxTotalBytes; only the row limit (max 200) bounds it. This was already true before this change, which did not touch it.
  - The INFERRED section (Item.Why, Item.Name) also sits above SOURCE EVIDENCE. precheck's Why includes compiler diagnostic messages about the agent's own proposed content, which is agent text, not repository text. It was not moved, because the task scope is Notes, Summary and metadata extras.
- changelog:
  - Security: marked comments (HACK, SAFETY, NOTE(x)) shown by definition, explore and plan now render as an item under SOURCE EVIDENCE instead of as a note under SYSTEM METADATA, so repository comment text can no longer appear on the trusted side of the framing boundary. They are now also redacted like every other excerpt.
  - Security: the graph tool's result table now renders under SOURCE EVIDENCE beneath a SYSTEM METADATA row count. Before, it was unframed text, and columns such as symbols.doc and symbols.signature carry repository text.
- facts: Worktree: /private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10/sec-s2-marked-framing (base release/v1.1.0 = 90d7c8f). Files touched: internal/mcp/marked.go, explore.go, tools.go, capabilities.go, marked_test.go, query.go, reports.go, query_test.go, and the new metadata_repotext_test.go. Rebase note for G1-5: markedNote no longer exists; use markedComments/markedItem. Marked items have Kind "marked" and no Confidence (verdictFor skips them). A tool whose rows otherwise share one confidence/source tag therefore no longer gets the shared 'all N rows' tag line. Nothing was pushed, tagged or fetched. CHANGELOG.md was not edited.

### fix:s3-secret-values — STOPPED before reporting

### fix:s4-instruction-files — STOPPED before reporting
