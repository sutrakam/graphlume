# Installation & Setup

GraphLume ships as a single, self-contained binary with **zero external runtime dependencies** and **no CGO except the `_cgo` Linux archives**. It runs locally on macOS, Linux, and Windows.

---

## 1. Automated Installation (Recommended)

### macOS & Linux
```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
```
*Downloads the release archive for your OS and architecture, verifies its SHA-256 against the release's `SHA256SUMS` (there is no flag to skip this), installs `graphlume` to `~/.local/bin`, and on macOS removes the quarantine flag. If `~/.local/bin` is not on your `PATH` the script prints the line to add.*

To choose the directory or a specific release, pass the script its options:

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh -s -- --dir /usr/local/bin --version v1.0.0
```

It needs `curl`, `tar` and `awk`, and writing to `/usr/local/bin` needs permission to do so. From v1.1.0 the archives are `.tar.xz`, so `tar` must read xz: the `tar` on macOS does; on Linux, GNU `tar` needs the `xz` program (package `xz-utils` on Debian and Ubuntu, `xz` on Alpine and Fedora). Without it the script stops and says so. Earlier releases (`--version v1.0.0`) are `.tar.gz` and install as before.

To work offline from the first run, add `--full`:

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh -s -- --full
```

*After installing the binary it downloads `graphlume-toolchains_<tag>_<platform>.tar.gz`, the offline toolchain pack for your machine (every pinned compiler indexer, and Node.js except on musl Linux; about 150 MB), verifies it against `SHA256SUMS` like the archive, and runs `graphlume indexers install --from <pack> --yes`, which checks every file against the pins compiled into the binary. On musl Linux (Alpine) it fetches the `linux-musl_amd64` or `linux-musl_arm64` pack (the arm64 one holds the npm indexers only, since rust-analyzer and Node publish no arm64 musl build). 32-bit Linux and FreeBSD have no pack, and `--full` is refused there. On a machine with no network, download the pack for that machine's platform from the release and run `graphlume indexers install --from <pack>` yourself.*

### Windows (PowerShell)
```powershell
irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1 | iex
```
*Downloads `graphlume_<tag>_windows_amd64.zip` (`graphlume_<tag>_windows_arm64.zip` on Windows on Arm, from v1.1.0; earlier releases install the AMD64 build, which runs under emulation), verifies its SHA-256 against the release's `SHA256SUMS`, installs `graphlume.exe` to `%LOCALAPPDATA%\Programs\graphlume` and adds that directory to your user `PATH`. Open a new terminal afterwards.*

To choose the directory or a specific release, run the script as a block so it can take parameters:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1))) -Dir C:\Tools\graphlume -Version v1.0.0
```

### Retries and resuming

Both scripts retry a download that fails partway, up to four attempts. `install.sh` resumes the archive from where the connection dropped (`curl -C -`); `install.ps1` starts the file again, because Windows PowerShell 5.1 cannot resume. A missing tag or asset (HTTP 404) is reported at once and not retried. With `--version latest` (the default), `install.sh` reads the latest tag from the redirect github.com answers for `/releases/latest`, so it spends none of the GitHub API's 60 unauthenticated requests an hour; the API is its fallback.

---

## 2. Homebrew and npm

### Homebrew (macOS & Linux)

```bash
brew install sutrakam/tap/graphlume
```

*The formula is `Formula/graphlume.rb` in [sutrakam/homebrew-tap](https://github.com/sutrakam/homebrew-tap). Each release opens a pull request there with the new version and the SHA-256 of each archive; the version is installable once that pull request is merged. The formula installs the release binary for your OS and CPU (Apple silicon or Intel, Linux ARM64 or x86-64) and its bash, zsh and fish completions. `brew upgrade graphlume` follows new releases.*

### npm

```bash
npm install -g @sutrakam/graphlume
```

Or run it as an MCP server without installing it:

```bash
npx -y @sutrakam/graphlume --project /path/to/repo serve
```

*`@sutrakam/graphlume` holds a small Node launcher (Node 18 or newer) and no binary, and it runs no install script, so nothing is downloaded when it installs. npm installs the one platform package that matches your machine, listed as an optional dependency: `@sutrakam/graphlume-darwin-arm64`, `-darwin-x64`, `-linux-arm64`, `-linux-x64`, `-win32-x64` or `-win32-arm64` (from v1.1.0), each holding the release binary byte for byte. An install with optional dependencies turned off (`--omit=optional`) skips it, and `graphlume` then names the missing package.*

> Every release builds the npm packages and installs them offline as a test; they are published to npm only when the release runs with the project's npm token. `npm view @sutrakam/graphlume versions` shows what is published.

---

## 3. Install via Go Toolchain

If you have Go installed (Go 1.26 or newer, which is what `go.mod` requires):
```bash
go install github.com/sutrakam/graphlume/cmd/graphlume@latest
```
*Compiles the pure-Go binary with embedded Tree-sitter parsers and local SQLite, and puts it in `$(go env GOPATH)/bin`. Installed at a release tag (`@v1.1.0`, or `@latest`, which resolves to one), `graphlume version` reports that tag, read from the module version Go records in the binary; the commit and build time are stamped only by the release build, so they read `none` and `unknown`. A build from a checkout between tags reports `dev`.*

*A `go install` build is for your own machine. `go install` cannot pass the build tags that choose the grammar set, so the binary it makes embeds every grammar table the parser library carries, including four GraphLume does not ship or load because their repositories are under a copyleft licence (caddy, disassembly and jq GPL-3.0; nim MPL-2.0). Release binaries do not contain them. To build one like a release, clone the repository and run `make build`.*

---

## 4. Precompiled Release Binaries

Download precompiled, checksummed binaries from the [GitHub Releases page](https://github.com/sutrakam/graphlume/releases):

The archive names carry the release tag (e.g. `v1.1.0`; macOS and Linux archives end in `.tar.xz`, and Linux also offers `_cgo` archives):

| Target | Architecture | Archive |
|---|---|---|
| **macOS Universal** | Apple Silicon & Intel x86_64 in one binary | `graphlume-mac.zip` |
| **macOS ARM64** | Apple Silicon | `graphlume_v1.1.0_darwin_arm64.tar.xz` |
| **macOS AMD64** | Intel x86_64 | `graphlume_v1.1.0_darwin_amd64.tar.xz` |
| **Linux AMD64** | x86_64 servers & containers | `graphlume_v1.1.0_linux_amd64.tar.xz` (`_cgo` archive also available) |
| **Linux ARM64** | AWS Graviton, Raspberry Pi, ARM servers | `graphlume_v1.1.0_linux_arm64.tar.xz` (`_cgo` archive also available) |
| **Windows AMD64** | Windows 10 / 11 x86_64 | `graphlume_v1.1.0_windows_amd64.zip`, or the bare `graphlume.exe` |
| **Windows ARM64** | Windows 11 on Arm | `graphlume_v1.1.0_windows_arm64.zip` |
| **Windows x86** | 32-bit Windows | `graphlume_v1.1.0_windows_386.zip` |
| **Linux ARMv7** | 32-bit Raspberry Pi OS and other 32-bit ARM | `graphlume_v1.1.0_linux_armv7.tar.xz` |
| **Linux x86** | 32-bit Linux | `graphlume_v1.1.0_linux_386.tar.xz` |
| **FreeBSD AMD64** | FreeBSD on x86_64 | `graphlume_v1.1.0_freebsd_amd64.tar.xz` |
| **FreeBSD ARM64** | FreeBSD on arm64 (aarch64) | `graphlume_v1.1.0_freebsd_arm64.tar.xz` |

Every archive holds the binary, `LICENSE`, `NOTICE` and `README.md` at its top level, with no enclosing directory. Unpack it (`tar -xJf` for a `.tar.xz`) and move `graphlume` (or `graphlume.exe`) to a directory on your `PATH`. A binary downloaded with a browser on macOS is quarantined; `xattr -d com.apple.quarantine graphlume` clears it.

The macOS, Linux and FreeBSD archives also hold `man/`, a manual page per command. `sudo cp man/*.1 /usr/local/share/man/man1/` makes `man graphlume` and `man graphlume-index` work.

Verify integrity using `SHA256SUMS`, downloaded from the same release into the same directory:
```bash
shasum -a 256 -c SHA256SUMS --ignore-missing     # macOS
sha256sum -c SHA256SUMS --ignore-missing         # Linux
```

A checksum shows the download is intact, not who built it. `SHA256SUMS` is signed with Sigstore, every archive has a build provenance attestation, and each has a CycloneDX SBOM. [Verifying a release](../operations/verifying-a-release.md) has the exact commands.

## Minimum system versions

| System | Minimum | Notes |
|---|---|---|
| macOS | macOS 12 (Monterey) | Apple Silicon and Intel; set by the Go 1.26 toolchain the release is built with |
| Windows | Windows 10 (and Windows Server 2016) | amd64 and arm64 (Windows 11 on Arm) |
| Linux, glibc | glibc 2.17 (CentOS 7 / RHEL 7 and newer) | The pure-Go archives have no libc requirement; the `_cgo` archives are built in a manylinux2014 image and checked to import no symbol newer than GLIBC_2.17 |
| Linux, musl | Any musl libc (Alpine) | Use the pure-Go archive; the `_cgo` archives link glibc and do not run on musl |

---

---

## 5. Container Image

```bash
docker pull ghcr.io/sutrakam/graphlume:latest
```

The image is built for `linux/amd64` and `linux/arm64`, holds the static binary and nothing else (no shell, no package manager, no language toolchains), and runs as a non-root user (uid 65532). Without a Go toolchain, Go's standard-library imports are left as stubs, so fewer Go relationships are compiler-proven than with a native install. Tags carry no `v`: release `v1.0.2` is `:1.0.2`, `:1.0` and `:latest`.

GraphLume keeps its index inside the repository, in `.graphlume/`. Mount the repository at `/workspace`, which is the working directory:

```bash
# Create and build the index, then serve it over stdio to an MCP client
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume init --index
docker run --rm -i --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume serve

# Later, bring the index up to date
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume index
```

On Linux the container user must be able to write `.graphlume/` in your checkout, so run it as yourself by adding `--user "$(id -u):$(id -g)"` to each command. Docker Desktop on macOS and Windows maps ownership for you.

To keep the source tree read-only and the index out of it, mount the repository `:ro` and give `.graphlume` a volume of its own. The directory has to exist first, because Docker cannot create a mount point inside a read-only mount:

```bash
mkdir -p .graphlume
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace:ro" -v graphlume-index:/workspace/.graphlume \
  ghcr.io/sutrakam/graphlume init --index
```

Inside the container the project is named `workspace`, after the mount point, unless `.graphlume.yml` sets `project.name`.

---

## 6. Windows Package Managers

### Scoop

> The manifest is `packaging/scoop/graphlume.json` in this repository, updated with each release's checksums after the release is published. It is not in a Scoop bucket yet, so it is installed by URL.

```powershell
scoop install https://raw.githubusercontent.com/sutrakam/graphlume/main/packaging/scoop/graphlume.json
```

Scoop downloads the release archive, checks it against the SHA-256 in the manifest and puts `graphlume` on your `PATH`.

### winget

> **Not available yet.** The manifests are in `packaging/winget/` and are submitted to the community repository ([microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs)) once a release is published. The command below works once that submission is accepted, which is a review this project does not control.

```powershell
winget install Sutrakam.GraphLume
```

---

## 7. Linux Packages (.deb and .rpm)

> **From v1.1.0.** Each release attaches `.deb` and `.rpm` packages for x86-64 and ARM64, holding the release binary byte for byte, with shell completions and `LINUX_PACKAGES_SHA256SUMS` beside them.

```bash
# Debian, Ubuntu
curl -fsSLO https://github.com/sutrakam/graphlume/releases/latest/download/graphlume_<version>-1_amd64.deb
sudo apt install ./graphlume_<version>-1_amd64.deb

# Fedora, RHEL, openSUSE
sudo rpm --import https://github.com/sutrakam/graphlume/releases/latest/download/linux-packages-key.asc
sudo rpm -i https://github.com/sutrakam/graphlume/releases/latest/download/graphlume-<version>-1.x86_64.rpm
```

*Use `arm64` / `aarch64` in the names on ARM. rpm 6 (Fedora 43 and later) refuses an unsigned package: when a release carries no `linux-packages-key.asc`, its `.rpm` files are unsigned and install with `rpm -i --nosignature`.*

### Arch Linux (AUR)

> **From v1.1.0.** `graphlume-bin` is published to the AUR with each release; its `PKGBUILD` is also attached to the release as `graphlume-bin-<tag>.PKGBUILD`.

```bash
yay -S graphlume-bin     # or: paru -S graphlume-bin
```

---

## 8. Python Tooling (pipx, uv)

> **From v1.1.0.** The `graphlume` package on PyPI holds the release binary for your platform and no Python code, so nothing runs at install time.

```bash
pipx install graphlume
uv tool install graphlume
uvx graphlume --version          # run without installing
```

---

## 9. Nix, mise and aqua

```bash
nix run github:sutrakam/graphlume -- version
nix profile install github:sutrakam/graphlume
```

*The flake installs the release binary named in `packaging/nix/sources.json`, checked against its hash; each release updates that file.*

```bash
mise use -g aqua:sutrakam/graphlume    # once listed in the aqua registry
aqua g -i sutrakam/graphlume
```

> **aqua: not available yet.** The registry entry (`packaging/aqua/registry.yaml`) is submitted to [aquaproj/aqua-registry](https://github.com/aquaproj/aqua-registry); mise reads the same registry.

---

## 10. Editor Extension (VS Code, Cursor, Windsurf)

> **From v1.1.0.** The extension is published to the VS Code Marketplace and to Open VSX, which Cursor, Windsurf and VSCodium install from. Each release also attaches `graphlume-vscode-<tag>.vsix`, which any of them installs with **Extensions: Install from VSIX**.

---

## 11. Claude Desktop Extension (MCP Bundle)

Bundles are attached to each release as `graphlume_<tag>_<platform>.mcpb`.

An `.mcpb` file is a one-file extension for Claude Desktop and other clients that read the [MCPB format](https://github.com/modelcontextprotocol/mcpb). Download the one for your platform from the [GitHub Releases page](https://github.com/sutrakam/graphlume/releases) and open it; the client asks which repository to serve and then runs `graphlume serve` against it.

| Platform | Bundle |
|---|---|
| macOS (Apple Silicon & Intel) | `graphlume_<tag>_darwin_universal.mcpb` |
| Windows x86_64 | `graphlume_<tag>_windows_amd64.mcpb` |
| Linux x86_64 | `graphlume_<tag>_linux_amd64.mcpb` |
| Linux ARM64 | `graphlume_<tag>_linux_arm64.mcpb` |

The bundle serves an index; it does not build one. The repository you pick must already have been indexed with `graphlume init --all`, which needs the command-line tool from one of the methods above. Pointed at a repository with no index, the server still starts: it lists its tools and answers every call with the commands to run and the directory to run them in, and it begins answering from the index as soon as one exists, with no restart. It never starts indexing on its own.

---

## 12. Verification

Confirm installation:
```bash
graphlume version
```
Expected output, with your release, commit, build time and platform:
```text
graphlume v1.0.0 (commit 1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b, built 2026-11-12T09:30:00Z, darwin/arm64)
```
A build from source prints `graphlume dev (commit none, built unknown, darwin/arm64)`; `go install ...@v1.1.0` prints `graphlume v1.1.0 (commit none, built unknown, darwin/arm64)`.

---

## Next Steps
- Follow the [user guide](../USER_GUIDE.md) to index your first repository.
- Wire your coding environment with the [Agent Integration Guide](../agent-integration.md).
