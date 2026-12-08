# Batch 7: Agent Clients Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Before cards C7 and C8, read each client's current hook and statusline documentation (check the latest upstream, per the memory rule "verify upstream before rejecting"). Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** every supported client starts the right server for the right project, every time. Client configs are edited without races or reformatting, and many editor windows share one server process.

**Spec:** register §3 (C1–C11), §9 (R4), §4 (T28), §15 (GX9).

## Review Focus

1. **A client that sends `roots/list_changed` while a tool call is in flight:** the call finishes against the old root, and the next one uses the new root. `TestRootsChangeMidCall`.
2. **A `~/.claude.json` that is several MB with deeply nested projects:** the patch edits only GraphLume's key, and the rest is byte-identical. `TestClaudeJSONUntouchedOutsideKey`.
3. **`serve --shared` with a client from another uid on the same machine:** the socket is 0600 in a 0700 directory, and is refused for other users. `TestSharedSocketOwnerOnly`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 7.1 | C1 | `internal/cli/serve_noindex.go:296-305,357`, `internal/mcp/server.go` | Ask `roots/list` whenever the client advertises roots, not just when there is no index; retry at 0.5, 1, 2 and 4 s; handle `notifications/roots/list_changed`; prefer a root over a working-directory guess; ignore an index above `$HOME` | `TestRootsRetriedUntilAnswered`; `TestRootsChangeMidCall`; `TestRootBeatsStrayIndexAboveCwd` | Pass |
| 7.2 | C2 | `internal/cli/install.go` (entry writer) | User-level entries for GUI clients (Claude Desktop, Antigravity, LM Studio, Goose, JetBrains) write the absolute shim path (the batch 2 L5 rule), not bare `graphlume` | `TestGUIClientEntryUsesAbsolutePath` | Pass |
| 7.3 | C3 | `internal/cli/serve_noindex.go:357`, `internal/mcp/` (`project` argument on every tool) | Serve every indexed root. Tools take an optional `project` (a root path or basename), and `estate` lists the roots; a root without an index is named in answers along with `graphlume init --all` | `TestMultiRootServesAll`; `TestProjectArgRoutes` | Pass |
| 7.4 | C4 | new `internal/claudeconfig/patch.go` (an order-preserving JSON edit), `internal/cli/install.go`, `internal/cli/clean.go` | Edit JSON configs with a token-level patch: change only the GraphLume key, keep key order and number literals. Before the rename, re-stat; if mtime or size changed, re-read and retry once, then fail with a message | `TestClaudeJSONUntouchedOutsideKey`; `TestLargeIntegerPreserved`; `TestConcurrentClientWriteRetried` | Pass |
| 7.5 | C5 | `internal/cli/install.go` (client table), `internal/mcp/server.go` (profiles) | Each client has a known tool limit (Cursor 40). The install default is `standard` for Cursor; `install` and `doctor` warn when the profile's tool count goes over the limit | `TestCursorDefaultsToStandard`; `TestProfileOverLimitWarns` | Pass |
| 7.6 | C6 | `internal/cli/install_codex.go` (the TOML splice) | Handle quoted keys, inline tables and `[mcp_servers."graphlume"]`; uninstall removes the `.env` sub-table and Continue's config file | `TestCodexTOMLQuotedAndInline`; `TestUninstallRemovesCodexEnvAndContinue` | Pass |
| 7.7 | C7 | `internal/cli/install.go`, `internal/hookrouter/` | For clients with a documented hook mechanism (checked when the batch starts), register the read and search interception that Claude Code gets. For the rest, `install --list` shows `hooks: none (client has no hook API)` | `TestHookInstalledForSupportedClients` (per client, from fixtures of their config formats); `TestInstallListShowsHookSupport` | Pass |
| 7.8 | C8 | `internal/cli/init.go`, `internal/cli/statusline.go` | `init --all` installs the statusline when Claude Code is detected and neither user nor project settings have a `statusLine`. It never replaces another statusline, and prints the command to switch. Add `--no-statusline` | `TestInitInstallsStatuslineWhenFree`; `TestInitLeavesOtherStatuslineAlone` | Pass |
| 7.9 | C9 | `internal/cli/serve.go` | On stdin EOF, exit; also poll the parent pid every 5 s and exit when it changes to 1 (Unix) or the parent handle closes (Windows) | `TestServeExitsOnParentDeath` (subprocess) | Pass |
| 7.10 | C10 | new `docs/guides/remote-development.md` | Cover SSH, devcontainers, WSL and Codespaces: install inside the remote, and how each client's server entry maps there; link it from `docs/agent-integration.md` | `TestDocsLinksResolve` (existing link check) | Doc merged |
| 7.11 | C11 | `internal/cli/install.go:445` | `install --list` gets a `name` column with the short names that `--only`/`--client` accept, plus `--json` (this also covers the `install` part of L18) | `TestInstallListShowsShortNames` | Pass |
| 7.12 | R4 | new `internal/cli/serve_shared.go`, `internal/cli/serve.go` | `serve --shared` runs one per-user daemon on a Unix socket (`~/.graphlume/run/serve.sock`, 0600; a named pipe on Windows). A stdio entry becomes a thin relay that starts the daemon on demand. The daemon holds per-repo runtimes in the batch 5 `Pool`, one semantic model, and one writer per repo | `TestSharedServerServesTwoClients`; `TestSharedSocketOwnerOnly`; `TestRelayStartsDaemon` | Bench: 30 simulated clients use under 600 MB in total (now about 2.7 GB) |
| 7.13 | T28 | `internal/mcp/server.go` (tool registration), `internal/mcp/frontdoor.go:415-456` | Annotate every tool with `readOnlyHint`, `destructiveHint`, `idempotentHint` and a `title`. Split the front door's write actions into a `graphlume_edit` tool that is listed only with `--allow-edits` | `TestEveryToolAnnotated`; `TestEditActionsNotInReadOnlyFrontDoor` | Pass |
| 7.14 | GX9 | `internal/mcp/rename.go` (apply path) | A dry run returns a single-use `plan_token` (HMAC of the plan plus file hashes, 15-minute life). Apply requires the token, re-checks each file's hash before writing, and makes exactly the planned edits. In read-only mode only previews are allowed | `TestRenameApplyNeedsToken`; `TestRenameApplyRefusesChangedFile`; `TestRenameTokenSingleUse` | Pass |
