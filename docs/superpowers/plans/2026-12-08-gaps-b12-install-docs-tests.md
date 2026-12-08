# Batch 12: Install, Packaging, Docs and Tests Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. Expand the cards at batch start.
>
> **Rules for this batch:**
> - Nothing is published from here. Changes to the release workflow, manifests and packaging are local edits, tested in local CI runs only. The owner publishes through `scripts/publish.sh`.
> - Doc cards are checked by `go test ./internal/doccheck/...` (create it in 12.30 if it doesn't exist). It verifies every command, flag and exit code a doc names against the CLI's own help.
>
> Master rules: [2026-12-08-gaps-master.md](2026-12-08-gaps-master.md).

**Goal:** installs and upgrades work on every supported platform without surprises; the docs match the code; CI catches platform breakage.

**Spec:** register §9 (I1–I22, IF1–IF9), §10 (D1–D12), §11 (Q1–Q5) and X19.

**Done elsewhere:**
- I3 in batch 2 (2.8);
- D1, D2 and D6 in batch 2;
- X20 in batch 9 (9.3);
- D12's hub-token part in batch 1 (1.9), leaving only the `~/.graphlume` permissions text for 12.27.

## Review Focus

1. **An upgrade while a `serve` or `watch` runs:** on Windows, Linux and macOS the upgrade succeeds, and the running process keeps working until it restarts. `TestInstallShUpgradeWhileRunning`, plus the pwsh test in 12.32.
2. **A container run as an arbitrary uid** (`--user 12345:12345`): it can write `.graphlume` and `HOME`. `TestContainerArbitraryUID` in 12.34.
3. **Docs that name a flag or command the CLI no longer has:** the doccheck test fails. `TestDocsNameRealFlags`.

## Task cards

| # | ID | Files | Change | Test (name → assertion) | Done when |
|---|---|---|---|---|---|
| 12.1 | I1 | `install.ps1:168` | Rename the running exe to `graphlume.exe.old`, copy the new one, and delete `*.old` on the next run | pwsh test (12.32): `upgrade while serve runs` | Pass |
| 12.2 | I2 + I15 + I16 | `Dockerfile:10,62,92`, `Dockerfile.full:75`, `README.md:147`, `docs/USER_GUIDE.md:102`, `server.json:13`, `packaging/docker-mcp/server.yaml` | Every example passes `--user "$(id -u):$(id -g)"`; the image sets `HOME=/home/graphlume` with `chmod 1777`; registry and catalog entries add the user arg | `TestContainerArbitraryUID` (12.34); `TestDocsDockerExamplesHaveUser` | Pass |
| 12.3 | I4 | `install.ps1:55` | Resolve "latest" through the `releases/latest` redirect (Location header), not the API | pwsh test: `latest via redirect` (the httptest server has no API route) | Pass |
| 12.4 | I5 | `install.ps1:173` | Also add the install dir to `$env:Path` for the current session | pwsh test: `path set for session` | Pass |
| 12.5 | I6 | `install.ps1:117` | A 404 on the sigstore bundle → warn and fall back to the checksum check (as `install.sh` does) | pwsh test: `missing bundle warns` | Pass |
| 12.6 | I7 | `install.ps1` | Add `-Full`, which also installs the toolchain pack (the same asset names as `install.sh --full`) | pwsh test: `full installs pack` | Pass |
| 12.7 | I8 | `install.sh:47` | Prefer curl; fall back to `wget -qO-`; with neither, exit 3 with a message | `TestInstallShWgetFallback` (PATH without curl) | Pass |
| 12.8 | I9 | `install.sh:296` | Copy to `<dest>.new` in the same dir, then `mv` (an atomic rename) | `TestInstallShUpgradeWhileRunning` | Pass |
| 12.9 | I10 | `install.sh:320` | On a TTY, offer to append the PATH line to the detected shell rc (zsh, bash or fish); `--no-modify-path` skips the offer; without a TTY, only print | `TestInstallShPathOffer` (a pty fixture); `TestInstallShNoModifyPath` | Pass |
| 12.10 | I11 + I12 | `.github/workflows/build-release.yml:143`, `docs/getting-started/installation.md:93` | Build `_cgo` Linux archives on an older-glibc builder (manylinux2014 image, glibc 2.17), and document the minimum versions: macOS, Windows, glibc, musl | Local `act` dry-run or `objdump -T` check in `scripts/release/check-glibc.sh`; `TestDocsListMinOS` | Highest GLIBC symbol ≤ 2.17 |
| 12.11 | I13 + IF9 | `scripts/release/update-manifests.sh:127`, `packaging/aqua/registry.yaml:26`, `packaging/mcpb/` | Add windows-arm64 entries to Scoop, winget, aqua and MCPB | `TestManifestsCoverWindowsArm64` (parses the generated manifests from a fixture release) | Pass |
| 12.12 | I14 | `docs/operations/distribution.md:15`, `docs/getting-started/installation.md:152` | Keep one Scoop instruction; the other doc links to it | `TestDocsNameRealFlags` | Pass |
| 12.13 | I17 | `.github/workflows/release.yml` | Before the push: `docker run --rm --user 12345:12345 <img> version` and `init --index` on a fixture | Local workflow lint (`actionlint`) | Step present; lint clean |
| 12.14 | I18 | `smithery.yaml:13` | Fix the command, args and config schema to match `graphlume serve` | `TestSmitheryConfigValid` (YAML schema plus the command exists in the CLI) | Pass |
| 12.15 | I19 | `packaging/mcpb/manifest.json` | `init --all` | `TestMCPBManifestCommandsExist` | Pass |
| 12.16 | I20 + I21 | `action.yml:93,212` | Fetch with `--deepen`, not `--depth=1`, when the clone is already full; Windows-safe paths and shell (`pwsh` branch); honour `version` even when a binary is on PATH | `TestActionFetchKeepsFullClone` (script test); actionlint | Pass |
| 12.17 | I22 | `editors/vscode/package.json:18` | `engines.vscode: ^1.90.0`, with a guard against APIs newer than that | `npm run compile` against `@types/vscode@1.90` | Compiles |
| 12.18 | IF1 | `install.sh`, `install.ps1` | `--uninstall` / `-Uninstall` removes the binary, hooks (through `graphlume hooks remove --all`) and PATH lines; it keeps `~/.graphlume` unless `--purge` is given | `TestInstallShUninstall`; pwsh `uninstall` | Pass |
| 12.19 | IF2 + IF3 | `packaging/apt/`, `packaging/yum/`, `packaging/choco/`, `scripts/release/` | nfpm-built .deb and .rpm, signed repo metadata scripts and a Chocolatey nuspec. Publishing stays with the owner | `scripts/release/test-packages.sh` (installs the .deb and .rpm in local containers) | Installs and runs `version` |
| 12.20 | IF4 + IF5 | `.github/workflows/build-release.yml`, `install.sh:98`, toolchain-pack scripts | Add linux-armv7, linux-386, windows-386 and freebsd-amd64 build targets, plus an arm64 musl toolchain pack | Cross-build in local CI; `TestInstallShDetectsArmv7` | Builds |
| 12.21 | IF6 | `editors/vscode/src/`, `package.json` | Register through `mcpServerDefinitionProviders`, resolving the binary and project root | Extension test: `provider returns serve definition` | Pass |
| 12.22 | IF7 | new `editors/jetbrains/` (an MCP config writer plugin), `editors/nvim/` (a Lua module) | Each writes the client's MCP config through `graphlume setup <client>` (batch 7 client table) | `TestSetupJetBrains`; `TestSetupNeovim` (in Go, against the config writer) | Pass |
| 12.23 | IF8 | `docs/guides/ci/{gitlab,jenkins,azure}.md`, `examples/ci/` | Recipes for `index`, `pr-impact` and `verify` with exit-code gating (table from batch 9) | `TestDocsNameRealFlags`; YAML lint on the examples | Pass |
| 12.24 | D3 + D4 | `docs/troubleshooting.md` | An Install section (xz, Gatekeeper, PATH, file in use, SmartScreen, rate limit, proxy, Docker uid) and an Agents/MCP section (no tools, binary not found, wrong project, tool cap, writer lease, hooks silent), each with symptom → `doctor` check → fix | `TestDocsNameRealFlags`; `TestTroubleshootingCoversDoctorChecks` (each `doctor` check id has an entry) | Pass |
| 12.25 | D5 + D9 | `docs/USER_GUIDE.md:333`, new `docs/guides/many-agents.md` | `watch --all`, writer lease and fair lock defaults, the post-rewrite hook; a worktrees + many agents + many repos guide (shared store from batch 4, `serve --shared` from batch 7) | `TestDocsNameRealFlags` | Pass |
| 12.26 | D7 + D8 | `docs/operations/troubleshooting.md`, `docs/concepts/architecture.md`, `docs/operations/performance.md`, `editors/vscode/CHANGELOG.md:5` | Replace the superseded docs with one-line pointers to their successors; add a 1.1.0 changelog entry | `TestNoSupersededDocs` (a pointer file is under 5 lines) | Pass |
| 12.27 | D10 + D11 + D12 | `docs/CLI.md:143-155,5011`, `docs/accuracy.md:~2766`, `docs/security.md:575` | Exit codes from the batch-9 table; Go IMPLEMENTS edges described as they are now; `~/.graphlume` 0700 per batch 1 | `TestDocsExitCodesMatchCLI` (the doc table is parsed and compared with `cli.ExitCodes`) | Pass |
| 12.28 | X19 | `internal/cli/index_artifact.go:459`, `internal/indexer/provision.go:1023`, shared `netledger.Record` | Write a ledger line (tool, host, purpose) before spawning `gh`, `docker pull`, npm or dotnet when they may reach the network | `TestLedgerRecordsSubprocessFetch` (a fake exec runner) | Pass |
| 12.29 | Q1 | `.github/workflows/ci.yml:6-16,210` | Add a `macos-latest` job (unit plus integration short); Windows joins the default chain but stays started on request | actionlint; a local run of the job's commands on this Mac | Pass on this Mac |
| 12.30 | — | new `internal/doccheck/` | The doc-checking test used by the cards above: it extracts `graphlume <cmd> --flag` mentions from `docs/**/*.md` and `README.md` and checks them against the cobra tree | `TestDocsNameRealFlags` | Pass (it fails first on the current docs, which shows it works) |
| 12.31 | Q4 | packages from the register's Q4 table | Direct unit tests for each listed package, hostile config first (empty, huge, wrong types, symlinks) | `Test<Pkg>Hostile…` per package | Coverage of each listed package ≥ 60% |
| 12.32 | Q2 | `internal/cli/installers_test.go:187`, new `scripts/test/install_ps1.Tests.ps1` | Pester tests against an httptest release server (latest redirect, bundle 404, upgrade while running, `-Full`, `-Uninstall`); skipped when `pwsh` is missing | `TestInstallPS1` (it runs Pester) | Pass where pwsh exists |
| 12.33 | Q5 | `cli/editrefresh_yield_test.go:50`, `cli/writerlease_test.go:76`, `lease/lease_test.go:22`, `pipeline/pipeline_writer_test.go:169`, `cli/lock_starvation_test.go:112` | Replace sleeps with channels or an injected `clock.Clock` | `go test -race -count=20` over these packages | No flakes in 20 runs |
| 12.34 | Q3 | new `tests/integration/container_test.go` (build tag `container`) | Build the image locally; run `version`, `init --index` and `serve --stdio` handshake as an arbitrary uid; run an Alpine musl binary test; run arm64 via binfmt where available | `TestContainerArbitraryUID`; `TestAlpineBinary`; `TestArm64Binary` (skipped without binfmt) | Pass locally |
