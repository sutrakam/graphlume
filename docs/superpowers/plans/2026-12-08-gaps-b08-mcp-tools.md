# Batch 8: MCP Tools Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start. Golden-file changes are allowed only where a card says so. Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** agents get correct, complete and consistent answers with fewer round trips.
- Rename is safe across interfaces.
- Uncommitted changes can be analysed.
- Search returns lines.
- Paging survives edits.
- Every answer says whether its count is exact or a lower bound.
- The new questions listed in TF1–TF9 can be answered.

**Spec:** register §4 (T7, T8, T10–T27, T29–T32, TF1–TF9), §15 (GX5, GX13).

## Review Focus

1. **Token budgets.** Search snippets and new fields must keep the default answer of each tool within its current byte bound (`Response.Bound`). `TestDefaultAnswersWithinBound` runs every tool on a fixture.
2. **Clients that validate `outputSchema` strictly.** New fields must be optional in the schema. `TestOutputSchemaBackwardCompatible`.
3. **Stable cursors after a rename of the anchor symbol.** The cursor must report `anchor_gone`, not return wrong rows. `TestCursorAnchorRenamed`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 8.1 | T7 | `internal/mcp/rename.go:331-337,746` | Rename adds IMPLEMENTS, EXTENDS and override counterparts as sites; the interface declaration and sibling implementations are listed together | `TestRenameInterfaceMethodIncludesImplementations` (Go, TS and Java fixtures) → the applied plan compiles (Go fixture: `go build`) | Pass |
| 8.2 | T8 | `internal/mcp/renamecheck.go:99-124` | Look up `new_name` with `FindSymbolsByName` in the same package and owner; warn on a collision; in Go, flag an export flip (`foo` ↔ `Foo`) and list the importers it breaks | `TestRenameCollisionWarns`; `TestRenameGoExportFlipFlagged` | Pass |
| 8.3 | T10 + TF9 | `internal/mcp/change.go:32-45` (reuse `workingdiff.go`), `internal/mcp/server.go` (profiles), `internal/mcp/tools.go:532` | `changes head=WORKTREE|STAGED`; `changes` and `implementations` move into `standard` and the front door; `diff` is renamed `compress_diff`, with `diff` kept as an alias for one release | `TestChangesWorktreeMode`; `TestStandardProfileHasChanges`; `TestDiffAliasStillWorks` | Pass; tool count of `standard` noted in docs |
| 8.4 | T11 | `internal/mcp/search.go:286-291`, `internal/registry/read.go:557` | Return up to 3 matching lines per file with line numbers, from `file_blobs` (batch 3) | `TestSearchReturnsLines`; `TestDefaultAnswersWithinBound` | Pass |
| 8.5 | T12 | `internal/mcp/cursor.go:262-272` | Cursors are keyed on (anchor stable_key, last sort key) instead of the mutation sequence. They are invalidated only when the anchor is gone (`anchor_gone`) | `TestCursorSurvivesUnrelatedEdit`; `TestCursorAnchorRenamed` | Pass |
| 8.6 | T13 | `internal/mcp/tools.go:60` | Validate `kind` against the model's kinds; refuse an invalid kind with the list of valid ones | `TestSymbolUnknownKindListsValid` | Pass |
| 8.7 | T14 | `internal/mcp/tools.go:714-719`, new migration (committed-run views) | The `graph` tool SQL reads `*_v` views filtered to the committed run; the description lists the key columns | `TestGraphSQLIgnoresStagingRun` | Pass |
| 8.8 | T15 | `internal/mcp/tools.go:386`, `internal/mcp/guidance.go:52` | One rule in both places: start with `context`; `overview` is for orientation | `TestCallFirstWordingConsistent` | Pass |
| 8.9 | T16 | `internal/mcp/search.go:16-22`, `internal/mcp/frontdoor.go` (pass `mode`) | Add `within`, `lang` and `offset` | `TestSearchWithinLangOffset` | Pass |
| 8.10 | T17 | `internal/mcp/taskcontext.go:21-45` | Add `within` | `TestContextWithin` | Pass |
| 8.11 | T18 | `internal/mcp/tools.go:93` (callers, references, impact) | Add `exclude_tests`, using `capability.IsTestPath` | `TestCallersExcludeTests` | Pass |
| 8.12 | T19 | `internal/mcp/taskcontext.go`, `internal/mcp/frontdoor.go:135` | `limit` becomes an alias of `max_files`; the doc says `max_tokens` wins over both | `TestContextSizeKnobPrecedence` | Pass |
| 8.13 | T20 | `internal/mcp/cursor.go:164`, `internal/mcp/frontdoor.go:121-124,222,244,297` | `stale_cursor`, `anchor_gone` and "not resolved" go through `guide()`, not `failWith` | `TestRecoverableConditionsNotIsError` | Pass |
| 8.14 | T21 | `internal/mcp/server.go` (middleware) | Accept `name` and `symbol` as aliases on every symbol tool; rewrite SDK schema errors as `invalid_argument` with the expected names | `TestNameSymbolAliases`; `TestSchemaErrorRewritten` | Pass |
| 8.15 | T22 | `internal/mcp/query.go:48` | Use `invalid_argument`, plus a hint naming the tables and columns | `TestGraphErrorHasHint` | Pass |
| 8.16 | T23 | `internal/mcp/usage.go:585,680-683`, walkers in `internal/graph` | Walks take a deadline 3 s before the tool timeout and return what they reached, with `truncated_reason=deadline` | `TestImpactReturnsPartialAtDeadline` | Pass |
| 8.17 | T24 | `internal/mcp/reports.go:56,84`, `internal/mcp/folders.go:113-128` | Cap structured output at 256 KiB by default (configurable); wrap reports in the common envelope (summary, verdict, page) | `TestReportStructuredCapped`; `TestReportsUseEnvelope` | Pass |
| 8.18 | T25 | `internal/mcp/server.go:621`, `internal/mcp/tools.go:481,489`, `internal/mcp/folders.go` | One paging field name, `next_cursor`; `next_offset` is kept as a deprecated alias for one release | `TestPagingFieldConsistent` | Pass |
| 8.19 | T26 | `internal/mcp/explore.go:226-227` | Drop the portal note from MCP answers | `TestExploreNoPortalNote` | Pass |
| 8.20 | T27 | `internal/mcp/tools.go:526,619`, `internal/mcp/frontdoor.go` | `skeleton` becomes an alias of `outline` | `TestSkeletonAliasesOutline` | Pass |
| 8.21 | T29 | `internal/mcp/resources.go:96-115` | Add resource templates `graphlume://symbol/{name}`, `graphlume://outline/{path}` and `graphlume://status`; send `notifications/resources/updated` after a refresh | `TestResourceTemplatesListed`; `TestResourcesUpdatedAfterRefresh` | Pass |
| 8.22 | T30 | `internal/mcp/guidance.go:115-210` | Register a completion handler: a prefix lookup on symbol names, limit 20 | `TestPromptArgCompletion` | Pass |
| 8.23 | T31 | `internal/mcp/` (impact, changes, taint, hotspots) | Send `notifications/progress` per hop or batch when the client sends a `progressToken`, and check `ctx.Done()` in each loop | `TestImpactSendsProgress`; `TestImpactHonoursCancel` | Pass |
| 8.24 | T32 | `internal/mcp/server.go:619-621` | Minimal `items` schema: `kind`, `name`, `path`, `line`, `confidence`, `why`, each optional | `TestOutputSchemaItemsTyped`; `TestOutputSchemaBackwardCompatible` | Pass |
| 8.25 | GX5 | `internal/resolve/` (record unresolved receivers and overloads per member), a new migration (`unresolved_members` table), `internal/mcp/impact*.go`, `internal/mcp/taskcontext.go` | Persist per-member counts of unresolved in-program receivers. `impact` and `context` answer `epistemic: exact|lower-bound` with a `causes` list | `TestImpactLowerBoundWhenReceiversUnresolved`; `TestImpactExactWhenFullyResolved` | Pass |
| 8.26 | GX13 | `internal/mcp/` (answer header), `internal/cli/editrefresh.go` | Every read tool's header carries `freshness: current|behind|diverged|unknown`, from the indexed commit vs HEAD | `TestFreshnessStates` | Pass |
| 8.27 | TF1 | `internal/parse/` (assignment targets as WRITES), `pkg/model/model.go:128` | Record READS and WRITES edges for fields and module-level variables. `references` marks write sites; a new `writers` action answers "who writes this field" | `TestFieldWritersGo`; `TestFieldWritersTS` | Pass |
| 8.28 | TF2 | `internal/mcp/owners.go:133`, new `internal/codeowners/` | Parse `CODEOWNERS` (GitHub and GitLab syntax). `owners`, `changes` and `structure` add `codeowners` and `required_reviewers` | `TestCodeownersPrecedence` (last match wins); `TestOwnersIncludesCodeowners` | Pass |
| 8.29 | TF3 | new `internal/mcp/history.go` | `history name=X limit=N` runs `git log -L <start>,<end>:<file>` for the symbol's span and returns commits, authors and dates | `TestSymbolHistory` (temp repo with 3 commits) | Pass |
| 8.30 | TF4 | `internal/mcp/tests*.go` | `tests` accepts `files=[…]` or `changed=WORKTREE`, and returns the tests that reach any symbol in them, ranked | `TestTestsForChangedFiles` | Pass |
| 8.31 | TF5 | new `internal/analyze/flags/` | Detect flag checks for LaunchDarkly, Unleash, OpenFeature, GrowthBook, plus `isEnabled("x")`-style calls whose first argument is a literal; a `flags` action answers "where is flag X checked" | `TestFlagDetectionSDKs` | Pass |
| 8.32 | TF6 | `internal/analyze/api/clients*.go` | An `outbound` action lists HTTP, gRPC and GraphQL client calls within one repo (today this only shows up through `estate`) | `TestOutboundCallsListed` | Pass |
| 8.33 | TF7 | `internal/mcp/rename.go:33-53` | Expose start and end columns on each site | `TestRenameSitesHaveColumns` | Pass |
| 8.34 | TF8 | `internal/mcp/tools.go` (`symbol`) | `symbol` with no `name` but with `within` and/or `kind` lists symbols, paged | `TestSymbolListByPackageKind` | Pass |
