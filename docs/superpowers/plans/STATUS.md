# Hardening plan status (updated 2026-12-04 against `dev`)

Every task is implemented and committed. Nothing is pushed. What is left is verification that needs a live Claude Code session, Windows, or a real release run, and the maintainer decisions below.

| WS | State |
|---|---|
| W0 oracle | complete (T1-T19) |
| W1 live defects | complete (T1-T13) |
| W2 storage | complete (T1-T21); T21 built after the user overruled the skip; WAL guard added |
| W3 security and CI | complete (T0-T26) |
| W4 freshness and process | complete except T33 (needs a live Claude Code session); T26 governor wired with no key; T30 built |
| W5 identity and invalidation | complete (T1-T21); T21 adjacency cache built |
| W6 indexers | complete (T1-T25); T19 export-data cache built |
| W7 supply chain and launch | complete in code; T19 Winget and T24 SLSA L3 groundwork built, first submission and a real release run are maintainer steps |
| W8 agent UX and accuracy | complete; T10 needs a maintainer capture; T17 calibration table generated (66 cells, Java held) |

## Verified since the last update

- Pipeline suite under engine v1 and v2 with `-race`; history replay on four real repositories (Java, Rust, Astro/TS, Go) under both engines. Three incremental-versus-full divergences found and fixed.
- Dependencies: go-sdk 1.9.0, gotreesitter 0.58.0 (Groovy kept on the previous engine, `extractver.Shared` is "3"), scip 0.10.0, modernc sqlite 1.63.0.

## Open

- **Live Claude Code session** (`claude /login`): W4 T33 and W8 T10. W4 T35/T36 (`hook_pre_tool`, `init --claude --hook=mcp`) stay unverified until T33 runs. W8 T10: `GRAPHLUME_HOOK_CAPTURE=1 claude` in a scratch project, read a file over 300 lines, record the Read `tool_response` shape, then remove `internal/cli/hook_capture.go`.
- **Java calibration** needs `--allow-repo-build` (runs the 5 pinned repositories' Maven and Gradle builds on disposable copies). Until then Java is held.
- **Windows:** ticket rename, lockfile `FILE_SHARE_DELETE`, `install.ps1` under PowerShell, the weekly job. None has run on Windows.
- **Release:** a real run on a pre-release tag then `verify-published.sh`; real mcpb hashes in `server.json`; Winget first submission and `WINGET_TOKEN`; the DCO check as a required check; the Docker/strace egress run (W7 T14), the `publish.sh` round trip (T17), the stamper (T18). Docs say SLSA L2; do not claim L3 without an external review.
- **Decisions:** D9 (fix-time number in SECURITY.md, now 30 days); D-W8-1 (default MCP profile; kept `MCPMinimal`).
- **Unverified details:** the W6 Node pin was checked against nodejs.org SHASUMS256 but the `.asc` signature was not GPG-verified. The C alternate-retry parser may now be idle (gotreesitter 0.58 reads the construct to its end); measure on real C before deleting it. Groovy can leave the old engine once the core keeps up.
- **Switch collapse** (`FLAG-AUDIT.md`): rows #7, #8, #11, #12, #13, #29 done (one commit each); the rest still open.

## Known limits

- **Go package that stops parsing (decided, built).** GraphLume keeps the last good compiler proof (marked in the edge detail), in the incremental pass and in a full index over an existing one; no flag. Decision record: `docs/rfc-review/decisions/go-proof-carry.md`. The `go-types-syntax-error` gap is gone and `GRAPHLUME_ORACLE_STRICT=1` passes it. Limit: engine v1 (still the default) cannot keep an edge evidenced in the very file edited in that pass; engine v2 can.

- `GRAPHLUME_OFFLINE` allows loopback fetches (needed by `indexers bundle` and `install --from`).
- The `reindex-flip` crash gaps are closed (`index` binds before publishing); the remaining registered gaps are crashes inside the separate `resolve` and in `refresh`.
- Schema is v18. The next migration is `0019_`.
