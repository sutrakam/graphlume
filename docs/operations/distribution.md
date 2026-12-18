# Distribution channels

Every channel is fed from the same release archives and `SHA256SUMS`, so each one installs the release binary byte for byte. There is one edition: every release binary carries the semantic search model (built with `-tags embedmodel` after `scripts/release/build-model.sh`). The macOS and Linux archives are `graphlume_<tag>_<os>_<arch>.tar.xz` (v1.0.0 published `.tar.gz`); the Windows archives and `graphlume-mac.zip` are `.zip`.

The offline toolchain pack replaces the old full edition: one `graphlume-toolchains_<tag>_<platform>.tar.gz` per platform (`darwin_amd64`, `darwin_arm64`, `linux_amd64`, `linux_arm64`, `linux-musl_amd64`, `linux-musl_arm64`, `windows_amd64`, `windows_arm64`), listed in `SHA256SUMS` and attested like the archives. `install.sh --full` installs the binary, then downloads the pack for the machine, checks it against `SHA256SUMS` and runs `graphlume indexers install --from <pack>`; on any other machine, download the pack and run that command yourself. No package manager carries the pack. The Release workflow (`.github/workflows/release.yml`, run by hand with `gh workflow run Release`) builds and checks every channel on each run; a channel is *published* only when its secret is set, and otherwise its files are built, checked and attached to the release, with a notice saying so.

Run the workflow in the public repository: GitHub-hosted runners cost nothing there. The steps a script can do run on any machine too: each `scripts/release/*` command below takes the release's `dist/` directory.

| Channel | How users install | Release job | Secret that publishes | One-time setup |
|---|---|---|---|---|
| GitHub Releases | `install.sh`, `install.ps1`, direct download | `release` | (the workflow token) | none |
| `go install` | `go install …/cmd/graphlume@latest` | none | none | none: the Go module proxy serves every tag. Built on the user's machine without the grammar tags, so unlike a release binary it embeds every grammar table gotreesitter carries (GraphLume loads none of the four copyleft ones) |
| Homebrew tap | `brew install sutrakam/tap/graphlume` | `homebrew` | `HOMEBREW_TAP_TOKEN` | the `sutrakam/homebrew-tap` repository |
| npm | `npm i -g @sutrakam/graphlume` | `npm` | `NPM_TOKEN` | the `@sutrakam` npm scope |
| Scoop | [install by manifest URL](../getting-started/installation.md#scoop) | `scoop` | `SCOOP_BUCKET_TOKEN` | the `sutrakam/scoop-bucket` repository |
| winget | `winget install Sutrakam.GraphLume` | `winget` | `WINGET_TOKEN` | the first version by hand, see [Winget](#winget) |
| PyPI | `pipx install graphlume`, `uvx graphlume` | `pypi` | `PYPI_TOKEN` | a PyPI account; the `graphlume` name was free on 2026-11-29 |
| VS Code Marketplace | Extensions view | `vscode` | `VSCE_PAT` | a Marketplace publisher matching `publisher` in `editors/vscode/package.json` |
| Open VSX (Cursor, Windsurf, VSCodium) | Extensions view | `vscode` | `OVSX_PAT` | an Open VSX account and the namespace (`npx ovsx create-namespace <publisher>`) |
| `.deb`, `.rpm` | `apt install ./…deb`, `rpm -i …rpm` | `linux-packages` | `RPM_GPG_PRIVATE_KEY`, `RPM_GPG_PASSPHRASE` (optional: signs the `.rpm`) | none |
| apt and yum repositories | `apt install graphlume`, `dnf install graphlume` | none (owner, by hand) | a signing GPG key; `scripts/release/build-apt-repo.sh` and `build-yum-repo.sh` write the signed metadata (see `packaging/apt/README.md`), and the owner uploads the output | a web host for the repository |
| Chocolatey | `choco install graphlume` | none (owner, by hand) | a Chocolatey API key; `scripts/release/render-choco.sh` writes the nuspec and install script, the owner runs `choco pack` and `choco push` | a Chocolatey community account |
| Package check | `scripts/release/test-packages.sh <dir>` | none | none | docker or podman; installs the `.deb` and `.rpm` in Debian and Fedora containers and runs `graphlume version` |
| AUR (`graphlume-bin`) | `yay -S graphlume-bin` | `aur-nix` | `AUR_SSH_KEY` | an AUR account with that key; create the package once by pushing to `ssh://aur@aur.archlinux.org/graphlume-bin.git` |
| Nix flake | `nix run github:…/graphlume` | `aur-nix` | (the workflow token) | none: the job opens a pull request updating `packaging/nix/sources.json` |
| aqua, mise | `aqua g -i …`, `mise use -g aqua:…` | none | none | one pull request adding `packaging/aqua/registry.yaml` to [aquaproj/aqua-registry](https://github.com/aquaproj/aqua-registry) as `pkgs/<owner>/graphlume/registry.yaml`; it needs no change per release |
| Container image | `docker run ghcr.io/…` (with the toolchain pack staged: the `-full` tags, from `Dockerfile.full`) | `image`, `image-full` | (the workflow token) | none |
| MCP Registry | MCP clients | `mcp-registry` | see the job | none |
| Claude Desktop (`.mcpb`) | open the bundle | `bundle` | none | none |
| Docker MCP Catalog | Docker Desktop's MCP Toolkit | none | none | one pull request adding `packaging/docker-mcp/server.yaml` to [docker/mcp-registry](https://github.com/docker/mcp-registry) as `servers/graphlume/server.yaml` |
| Smithery | smithery.ai | none | none | sign in at smithery.ai and add the repository; it reads `smithery.yaml` |
| Cursor directory | cursor.directory | none | none | submit the MCP server at cursor.directory |

## By hand, without the workflow

From a `dist/` holding the release archives and `SHA256SUMS`:

```bash
python3 -I scripts/release/build-pypi.py v1.1.0 dist wheels         # then: twine upload wheels/*.whl
scripts/release/build-linux-packages.sh v1.1.0 dist linux-packages  # then: gh release upload v1.1.0 linux-packages/*
scripts/release/render-aur.sh v1.1.0 dist/SHA256SUMS aur            # then: push PKGBUILD and .SRCINFO to the AUR
python3 -I scripts/release/render-nix.py v1.1.0 dist/SHA256SUMS > packaging/nix/sources.json
scripts/release/render-homebrew-formula.sh v1.1.0 dist/SHA256SUMS > graphlume.rb
scripts/release/build-npm.sh v1.1.0 dist npm                         # then: npm publish each file in npm/NPM_PACKAGES, in order
```

## What was checked

On 2026-11-29, against the published v1.0.0 archives: the PyPI wheel for macOS ARM installed with `pip` and ran the arm64 binary; the `.deb` installed and ran on Debian (ARM64), with completions; the `.rpm` installed on Fedora unsigned with `--nosignature`, and signed (with a throwaway key) after `rpm --import`; the AUR and Nix files carry the archives' checksums. Not run here: `makepkg` on Arch, `nix run` (no Nix on the machine), mise and aqua, and publishing to any store.

## Winget

`Sutrakam.GraphLume` enters `microsoft/winget-pkgs` once, by a pull request the
winget moderators review. Komac's `update` only updates a package that is
already there, so until that first version merges the release's `winget` job
checks the repository, prints a notice and succeeds. After it merges, the job
submits each non-prerelease version with a pinned, checksum-verified Komac.

**First submission (maintainer, once, after the release is published):**

1. `scripts/release/update-manifests.sh <tag> dist/SHA256SUMS` fills
   `packaging/winget/` from the release checksums.
2. From a Windows machine run `winget validate --manifest packaging/winget`,
   then `wingetcreate submit packaging/winget`; or, from any machine,
   `komac new Sutrakam.GraphLume` with the release's Windows zip URL.
3. Wait for the pull request to merge.

**Secret (maintainer, after the pull request merges):** add `WINGET_TOKEN` to
the repository's Actions secrets: a *classic* personal access token with the
`public_repo` scope, from the account that owns the fork of `microsoft/winget-pkgs`
Komac pushes to. Komac cannot open the pull request with a fine-grained token.
With no secret the job renders the exact `komac update ... --submit` command in
a notice.

**Updating Komac:** change `KOMAC_VERSION` and `KOMAC_SHA256` together in the
job; the checksum is the `digest` of the release's
`komac-<version>-x86_64-unknown-linux-gnu.tar.gz` asset.
