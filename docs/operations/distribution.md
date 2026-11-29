# Distribution channels

Every channel is fed from the same release archives and `SHA256SUMS`, so each one installs the release binary byte for byte. The Release workflow (`.github/workflows/release.yml`, run by hand with `gh workflow run Release`) builds and checks every channel on each run; a channel is *published* only when its secret is set, and otherwise its files are built, checked and attached to the release, with a notice saying so.

Run the workflow in the public repository: GitHub-hosted runners cost nothing there. The steps a script can do run on any machine too: each `scripts/release/*` command below takes the release's `dist/` directory.

| Channel | How users install | Release job | Secret that publishes | One-time setup |
|---|---|---|---|---|
| GitHub Releases | `install.sh`, `install.ps1`, direct download | `release` | (the workflow token) | none |
| `go install` | `go install …/cmd/graphlume@latest` | none | none | none: the Go module proxy serves every tag |
| Homebrew tap | `brew install sutrakam/tap/graphlume` | `homebrew` | `HOMEBREW_TAP_TOKEN` | the `sutrakam/homebrew-tap` repository |
| npm | `npm i -g @sutrakam/graphlume` | `npm` | `NPM_TOKEN` | the `@sutrakam` npm scope |
| Scoop, winget | `scoop install`, `winget install` | `scoop` | see the job | manifests in `packaging/` |
| PyPI | `pipx install graphlume`, `uvx graphlume` | `pypi` | `PYPI_TOKEN` | a PyPI account; the `graphlume` name was free on 2026-11-29 |
| VS Code Marketplace | Extensions view | `vscode` | `VSCE_PAT` | a Marketplace publisher matching `publisher` in `editors/vscode/package.json` |
| Open VSX (Cursor, Windsurf, VSCodium) | Extensions view | `vscode` | `OVSX_PAT` | an Open VSX account and the namespace (`npx ovsx create-namespace <publisher>`) |
| `.deb`, `.rpm` | `apt install ./…deb`, `rpm -i …rpm` | `linux-packages` | `RPM_GPG_PRIVATE_KEY`, `RPM_GPG_PASSPHRASE` (optional: signs the `.rpm`) | none |
| AUR (`graphlume-bin`) | `yay -S graphlume-bin` | `aur-nix` | `AUR_SSH_KEY` | an AUR account with that key; create the package once by pushing to `ssh://aur@aur.archlinux.org/graphlume-bin.git` |
| Nix flake | `nix run github:…/graphlume` | `aur-nix` | (the workflow token) | none: the job opens a pull request updating `packaging/nix/sources.json` |
| aqua, mise | `aqua g -i …`, `mise use -g aqua:…` | none | none | one pull request adding `packaging/aqua/registry.yaml` to [aquaproj/aqua-registry](https://github.com/aquaproj/aqua-registry) as `pkgs/<owner>/graphlume/registry.yaml`; it needs no change per release |
| Container image | `docker run ghcr.io/…` | `image` | (the workflow token) | none |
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
