# Hardening plan status (updated 2026-12-03 against `dev`)

Every task below is implemented and committed except the ones listed under "Not done". Nothing is pushed.

| WS | State |
|---|---|
| W0 oracle | complete (T1-T19) |
| W1 live defects | complete (T1-T13) |
| W2 storage | complete (T1-T20); T21 skipped (measured: context handling is under the 5% rule) |
| W3 security and CI | complete (T0-T26) |
| W4 freshness and process | complete except T30 (condition did not fire: 0 dropped lines at the default lock wait) and T33 (needs a live Claude Code session) |
| W5 identity and invalidation | complete except T21 (decision record says do not build: edge reads are 0% of tool time, `docs/rfc-review/decisions/read-path.md`) |
| W6 indexers | complete except T19 (measured: dependency loading is 30-31% of the type-check, below the 40% rule) |
| W7 supply chain and launch | complete except T19 (Winget needs a manual first submission) and T24 (SLSA L3, deferred until after v1.1.0) |
| W8 agent UX and accuracy | complete; T10 needs a maintainer capture, T18 does nothing until the calibration table is generated |

## Maintainer steps (not code)

- W4 T33 and W8 T10: run a live Claude Code session. W4 T35/T36 (`hook_pre_tool`, `init --claude --hook=mcp`) are unverified until T33 runs. W8 T10: `GRAPHLUME_HOOK_CAPTURE=1 claude` in a scratch project, read a file over 300 lines, record the Read `tool_response` shape in the W8 plan, then remove `internal/cli/hook_capture.go`.
- W8 T17: `go build -o /tmp/graphlume-cal ./cmd/graphlume`, then `scripts/bench/calibrate/run.sh /tmp/graphlume-cal /tmp/graphlume-calibration` (needs network; rewrites `internal/calibration/table_gen.go`). Until then `accuracy.calibrated_tiers` has no effect. The SHAs in `corpus.json` were copied from the plan and not re-checked.
- W7: real mcpb hashes in `server.json`; make the DCO check required in branch protection after the next publish; the Docker/strace egress run (T14 step 5), the `publish.sh` round trip (T17 step 6), the stamper (T18).
- Decisions: D9 (fix-time number in SECURITY.md, now 30 days); D-W8-1 (default MCP profile; kept `MCPMinimal`, so `init` writes minimal where it wrote compact and `setup` writes minimal where it wrote standard).
- Platform checks: `install.ps1` under PowerShell; the ticket file rename on Windows (`internal/ticket`).
- The W6 Node pin was checked against nodejs.org SHASUMS256 but the `.asc` signature was not GPG-verified.

## Known limits

- `GRAPHLUME_OFFLINE` now allows loopback fetches (needed by `indexers bundle` and `install --from`).
- WAL soak test (`GRAPHLUME_WAL_SOAK=1`) fails today: back-to-back readers pin the WAL (3.7 GB without `-race`). The bound is not tuned.
- Four known crash-recovery gaps are registered for the `reindex-flip` scenario (crash after publish, before resolve).
- Schema is v18. The next migration is `0019_`.
