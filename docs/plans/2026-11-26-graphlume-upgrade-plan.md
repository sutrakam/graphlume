# Plan: `graphlume upgrade`

Status: proposed, not started. Drafted 2026-11-26 from the v1.0.1 tree.

## What the design must respect

- **Release assets** (`.github/workflows/release.yml`):
  - per-platform archives: `graphlume_<tag>_{darwin,linux}_{amd64,arm64}.tar.gz`, `linux_*_cgo.tar.gz`, `windows_amd64.zip`;
  - `graphlume-mac.zip`, a bare `graphlume.exe`, and `SHA256SUMS`;
  - `SHA256SUMS.sigstore.json` (cosign keyless) and the attestations come from a **later** job, so a fresh release briefly has no signature;
  - the binary sits at the root of each archive; pre-releases are tags containing `-`.
- **Install channels:**
  - `install.sh` uses `REPO=sutrakam/graphlume` and installs to `~/.local/bin`; `install.ps1` installs to `%LOCALAPPDATA%\Programs\graphlume`;
  - Scoop and winget (`packaging/`), and the Homebrew tap `sutrakam/homebrew-tap`;
  - the container (`/usr/local/bin/graphlume`) and `.mcpb` bundles (`server/graphlume`);
  - the VS Code extension only runs the `graphlume.path` setting.
- **MCP configs** written by `init`/`install` use a bare `"command": "graphlume"`, so replacing the binary in place does not break them.
- **Code to reuse:**
  - `packageManagerOf` (`internal/cli/clean.go`);
  - `fetchVerified`, `fetchPart` and `sha256File` (`internal/indexer/provision.go`): https only, Range resume, digest checked over the finished file;
  - the hostile-zip rules in `index_artifact.go` and `scip_pull.go`;
  - `procreg.List()`;
  - `store.ErrSchemaNewer` and `store.ErrSchemaOutdated`.
- **Conflict:** `docs/security.md` promises no update check and no network request by default.

## Steps

1. **`internal/fetch`.** Move `fetchVerified`, `fetchPart` and `sha256File` here as `fetch.Verified(ctx, Opts{URL, WantSHA, Dest, Mode, MaxBytes, Client})`. Keep wrappers in `internal/indexer`; the indexer tests guard the behaviour.
2. **`internal/selfupdate`** (no cobra):
   - **`release.go`:** `Latest` and `ByTag` against `Source{APIBase, DownloadBase, Repo, Token}`.
     - Mirror override: `GRAPHLUME_RELEASES_URL` or `update.base_url`.
     - `GITHUB_TOKEN` is sent only to the default API host.
     - A rate limit gives a clear error.
     - Tags are compared with `x/mod/semver`.
   - **`asset.go`:** `AssetName(tag, goos, goarch, cgo)` produces exactly the workflow's names; the cgo variant is chosen when the running build used cgo.
   - **`verify.go`:**
     - Strict `ParseSums`. A missing sums file or a missing line for the asset is fatal.
     - `cosign verify-blob` runs only when `cosign` is installed; the signer identity is pinned to `release.yml@refs/tags/v*`.
     - Otherwise the result reports "signature: not checked (reason)", and `--require-signature` turns that into an error.
   - **`extract.go`:**
     - Accept only a regular `graphlume`/`graphlume.exe` (plus `LICENSE`, `NOTICE`, `README.md`), each once, with a size cap.
     - Reject symlinks, `..` and absolute paths.
     - **Nothing runs before the hash check.** Afterwards, a `version --json` smoke run must report the tag.
   - **`channel.go`:** `Detect` recognises Homebrew, Scoop, WinGet, go install, Container (add `GRAPHLUME_IN_CONTAINER=1` to the Dockerfile), MCPB, DevBuild and Direct.
     - Managed channels print their own command (for example `brew upgrade graphlume`) and exit 3 without writing anything.
   - **`swap_unix.go` / `swap_windows.go`:**
     - **Unix:** a temp file in the same directory, fsync, then rename; the old binary is kept in `previous/`; clear the macOS quarantine flag.
     - **Windows:** rename the running `.exe` aside, rename the new one into place, and clean up `*.old-*` files on the next start.
     - A permission error prints a sudo hint and never runs sudo itself.
   - **`state.go`:** `last_check.json`, `previous/` and a lock file, all beside the user config.
   - **`notice.go`:** a once-a-day "newer version available" line that:
     - runs only on a TTY, outside CI, unless `GRAPHLUME_NO_UPDATE_CHECK` is set;
     - makes one GET with a 2 s timeout and never blocks the command;
     - is **off by default** (opt-in), to keep security.md's promise.
3. **`internal/cli/upgrade.go`:**
   - **Flags:** `--check`, `--json`, `--version vX.Y.Z`, `--pre`, `--force`, `--rollback`, `--restart`, `--require-signature`, `--base-url`, `--from <dir>` (air-gapped machines), `--yes`.
   - **Flow:** detect the channel → resolve the release → list running GraphLume processes (`procreg`) → download `SHA256SUMS` and the archive, with resume → verify → extract → smoke run → swap → print a report.
   - **Running processes:** listed, never killed silently. `--restart` asks first and relaunches watch, ui and enrich only. Stdio `serve` processes belong to the agent, so the report says "restart your MCP client".
   - **Report:**
     - the index migrates on the next `graphlume index`;
     - changed compiler-indexer pins → `graphlume indexers install`;
     - `graphlume init` refreshes the agent guidance;
     - a VS Code `graphlume.path` that points elsewhere is flagged.
   - **`--rollback`:** restores the previous binary and warns that an index migrated by the newer build needs `graphlume index --rebuild`.
   - **Exit codes:** 0 up to date or done, 10 update available (`--check`), 3 managed channel, 2 verification failed, 4 network.
4. **Privacy:** only GETs to the releases API and the download host, with User-Agent `graphlume/<version>` and nothing identifying.

## Tests

- **`internal/selfupdate`**, against an `httptest` TLS server serving a release, archives and `SHA256SUMS`:
  - the happy path;
  - a tampered sums file or archive; an asset missing from the sums; a malformed sums line;
  - a 403 rate-limit reply;
  - a download cut part way, then resumed with Range; a server that ignores Range;
  - hostile archives: `../`, a symlink, a duplicate binary, an oversized entry, an extra executable;
  - a smoke-run version mismatch, a `--version` pin, pre-release filtering, an older target refused without `--force`.
- Table tests for `Detect` and `AssetName`.
- A fake Swapper for the Windows path: rename aside, failure in the middle followed by restore, cleanup.
- A real Unix swap in a temp directory; a read-only directory produces the sudo hint.
- Rollback, the state lock, and the notice's gating.
- **`internal/cli/upgrade_test.go`:** `--check --json`, exit codes, and process listing.
- **Release check:** extend `TestInstallersMatchTheReleaseWorkflow` so `AssetName` and the default repo match the workflow and install.sh; add `TestUpgradeSignerIdentityMatchesWorkflow`.

## Docs

- `docs/CLI.md` `### upgrade` section, then `scripts/sync-cli-reference.sh`.
- Tests: `TestUpgradeIsDocumented`, and the missing `TestTheCLIReferenceCopyMatches` that the sync script names.
- `docs/security.md`: rewrite the "no update check" bullet and say exactly what is verified.
- An "Upgrading" section in `docs/getting-started/installation.md`, `docs/operations/verifying-a-release.md`, and the CHANGELOG.

## Rollout

1. Ship `--check` and the managed-channel guidance first.
2. Add self-replacement one release later.

## Risks

- A release seen before the signing job finishes has no signature yet.
- Antivirus software locks the binary on Windows.
- After a rollback, the older binary cannot read an index the newer build migrated.

## Decisions needed

1. Should the passive update notice be opt-in (recommended) or opt-out? Opt-out contradicts `docs/security.md`.
2. Signature checking: external `cosign` only, or pure Go with `sigstore-go` (a large dependency)?
3. Default release repository: `sutrakam/graphlume`? The Scoop, Homebrew and winget manifests in this tree name `satyendrakumarsingh`.
4. Should `--restart` ever restart a `serve --http`?
5. Should `--rollback` keep only the last binary, or the last N?
