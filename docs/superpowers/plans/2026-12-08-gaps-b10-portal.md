# Batch 10: Portal and Hub Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start.
>
> **UI rules:**
> - No literal colours in `app.css`; use the tokens (`TestEveryColourIsADefinedToken`).
> - The DOM is built with `h()` and `textContent` only, never `innerHTML`.
> - Each UI card adds a Playwright spec under `tests/portal/`, run locally at 1280×800.
>
> Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** the hub stays light while agents edit, shows fresh data honestly, handles big repos and many projects, is keyboard-accessible, and gains the views users expect.

**Spec:** register §6 (P2–P4, P8–P11, P13–P17, P19–P26, PF1–PF10). P1, P6 and P7 were done in batch 1; P5 in batch 2; P12 and P18 in batch 6.

## Review Focus

1. **Server-sent events behind a proxy or after sleep and wake:** the page must reconnect and refetch, never show a frozen "live" badge. `live-reconnect.spec`.
2. **The source view of a file with a secret:** it must show the stored, redacted text, never the raw disk file. `TestSourceViewServesRedactedText`.
3. **Open-in-editor links must not let a page open arbitrary URLs:** only a fixed scheme set and repo-relative paths. `TestEditorLinkSchemesWhitelisted`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 10.1 | P2 | `internal/answercache/cache.go:108,481-506` | Re-warm only after 30 s with no further revision change; only calls asked in the last 10 min plus the seed list; skip runtimes with no page activity for 5 min | `TestRewarmDebounced`; `TestRewarmSkipsIdleRuntime` | Pass; hub CPU during 10-repo edits is under 5% (measured) |
| 10.2 | P3 | `internal/portal/assets/app.js:3914`, `internal/uihub/` (new `GET /p/{id}/api/v1/revision`), batch 5 `Pool` | The freshness poll hits `revision` (a stat plus HEAD, with no runtime acquired); the runtime limit is by bytes (batch 5) | `TestRevisionEndpointNoRuntime`; Playwright `many-tabs.spec` (8 tabs, no runtime rebuild in the log) | Pass |
| 10.3 | P4 | `internal/portal/assets/app.js:467-475,892` | `answerBlock` gets a "Load more" button driven by `next_cursor` | `symbol-tabs-paging.spec` | Pass |
| 10.4 | P8 | `internal/portal/assets/app.js:838-841,892,3348-3355` | Count slots are held in closure variables; an AbortController per render aborts in-flight preloads | `late-answer.spec` → a fast switch from A to B shows only B's counts | Pass |
| 10.5 | P9 | `internal/portal/assets/app.js:70-76` | `call()` takes a signal and a 30 s timeout; the error names the tool and the timeout | `call-timeout.spec` (route stalled through Playwright) | Pass |
| 10.6 | P10 | `internal/portal/assets/app.js:65,119-127` | A persistent banner, "Index changed at HH:MM — Reload", until reload | `stale-banner.spec` | Pass |
| 10.7 | P11 | `internal/uihub/catalog.go:78`, `internal/portal/assets/app.js:3292` | "Last indexed" comes from the index's committed-run time, plus a HEAD-match flag | `TestCatalogLastIndexedFromIndex` | Pass |
| 10.8 | P13 | `internal/uihub/catalog.go:90-98` | Stat each project in a goroutine with a 500 ms timeout, cache it for 10 s, report `unreachable` | `TestCatalogHungRootDoesNotBlock` (fake stat) | Pass |
| 10.9 | P14 | `internal/uihub/server.go:370-377`, `internal/cli/ui.go` | `graphlume ui relocate <id> <newpath>`; a `ui` run at a new path with the same origin and root commit offers to rebind | `TestUIRelocate`; `TestUIRebindsSameRepo` | Pass |
| 10.10 | P15 | `internal/cli/ui.go:271-347` | Exit after `ui.idle_exit` (default 8 h) with no requests | `TestHubIdleExit` (short value) | Pass |
| 10.11 | P16 | `internal/cli/ui.go:427-430`, `internal/uihub` (`schema_newer` fix text) | `ui` offers to restart an older hub; the hub's `schema_newer` fix says `graphlume ui stop && graphlume ui` | `TestUIRestartsOlderHub` | Pass |
| 10.12 | P17 | `internal/cli/ui_hub.go:364-404`, `internal/uihub/server.go` (health) | Health returns `owner` (a hash of the uid); `ui` joins only a hub with the same owner, otherwise it picks the next free port | `TestUIDoesNotJoinOtherUsersHub` | Pass |
| 10.13 | P19 | `internal/cli/ui_enrich.go:18-25` | A hub-wide semaphore (default 1), with a `queued` state shown in the page | `TestEnrichQueuedAcrossProjects` | Pass |
| 10.14 | P20 | new `internal/mcp/rollup.go` (`structure` rollup tool), `internal/portal/assets/map.js:90-111` | Map levels come from a server-side rollup query (children with counts, top 36 by weight, `others` bucket), not ad-hoc SQL | `TestRollupTopChildren`; `map-big-dir.spec` | Pass |
| 10.15 | P21 | new symbol FTS (`defs_fts` exists; add prefix queries), `app.js:673,3462` | Prefix and fuzzy (trigram, from batch 3) symbol search with paging and "more results" | `TestSymbolPrefixSearch`; `search-more.spec` | Pass |
| 10.16 | P22 | `internal/portal/assets/app.js:892`, tools (`limit:0` count mode) | Preload counts only; fetch a tab's body when it opens | `TestToolsCountMode`; `symbol-lazy-tabs.spec` | Pass |
| 10.17 | P23 | `internal/portal/assets/app.js:3382` | A "No page at #/…" view with links | `unknown-route.spec` | Pass |
| 10.18 | P24 | `internal/portal/assets/app.js:3453-3458`, `index.html` | Option ids, `aria-activedescendant`, `role="group"` with labels | `combobox-a11y.spec` (axe) | Pass |
| 10.19 | P25 | `internal/portal/assets/map.js:230,1776-1783` | Arrow and Tab focus over scene nodes, Enter opens the inspector, an `aria-live` region announces the focused node | `map-keyboard.spec` | Pass |
| 10.20 | P26 | `docs/portal-architecture.md:53`, `internal/portal/portal.go:28` | List every write route (attach, detach, clean plan/apply, enrich) and its guard | `TestPortalDocListsWriteRoutes` → the routes in `uihub.Handler` that use POST or DELETE are all named in the doc | Pass |
| 10.21 | PF1 | `internal/portal/assets/app.js` (file and symbol pages), `GET /p/{id}/api/v1/source?path&from&to` | A source view with line anchors, served from the stored (redacted) text | `TestSourceViewServesRedactedText`; `source-view.spec` | Pass |
| 10.22 | PF2 | `internal/portal/assets/app.js` | Open-in-editor links: `vscode://file/`, `cursor://file/`, `idea://open?file=`, with the scheme chosen in settings | `TestEditorLinkSchemesWhitelisted` (JS unit through Playwright eval) | Pass |
| 10.23 | PF3 | `internal/uihub/` (new `GET /api/v1/hub/search`) | Fan out across attached projects (at most 6 concurrently, through the Pool) and merge with RRF (k=60) | `TestHubSearchMergesProjects` | Pass |
| 10.24 | PF4 | `internal/uihub/` (`GET /p/{id}/api/v1/events`, SSE), `app.js` | Push a revision change; the page reconnects with backoff | `TestSSERevisionEvent`; `live-reconnect.spec` | Pass |
| 10.25 | PF5 | `internal/uihub/catalog.go`, `app.js` (Indexes page) | Per-project columns: HEAD moved, pending updates, watcher running | `TestCatalogFreshnessColumns` | Pass |
| 10.26 | PF6 | `app.js` (new `#/settings`), `GET /p/{id}/api/v1/config` (read-only) | Show the effective config with each value's layer (user, repo, default) and any clamp warnings (batch 1, task 1.5) | `TestEffectiveConfigEndpoint`; `settings.spec` | Pass |
| 10.27 | PF7 | `app.js` `#/impact` | A diff view: changed hunks beside the blast-radius list (uses `changes head=WORKTREE` from batch 8) | `diff-view.spec` | Pass |
| 10.28 | PF8 | `app.js` (router) | Permalinks carry `@rev=<run id>`; opening a stale one shows "answer from revision X; current is Y" | `permalink-stale.spec` | Pass |
| 10.29 | PF9 | `app.js`, `GET /api/v1/hub` (version), `POST /api/v1/hub/stop` (token-guarded) | Show the hub version against the CLI version; add stop and restart controls | `TestHubStopRequiresToken`; `hub-controls.spec` | Pass |
| 10.30 | PF10 | `internal/cli/studio.go`, `internal/studio/` (stays unexported), `internal/uihub` | Studio is served under the hub's `/p/<id>/studio/`, with the same token and cookie, the 409 contract, and runtime pool. This is in-tree only: Studio stays out of the public export until its own release decision | `TestStudioUnderHubRequiresSession` | Pass |
