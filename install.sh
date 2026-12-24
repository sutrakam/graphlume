#!/usr/bin/env sh
# GraphLume installer for macOS and Linux.
#
# POSIX sh, not bash: this is piped to whatever /bin/sh the user has, and on
# Debian derivatives that is dash. The checksum verification is not optional
# and there is no flag to skip it — an installer that will happily run an
# unverified binary is not worth shipping.
set -eu

REPO="${REPO:-sutrakam/graphlume}"
INSTALL_DIR="${HOME}/.local/bin"
VERSION="latest"
FULL=0
MODIFY_PATH=1
SHORT_NAME=1
UNINSTALL=0
PURGE=0
REQUIRE_PROVENANCE="${GRAPHLUME_REQUIRE_PROVENANCE:-0}"

usage() {
  cat <<'USAGE'
Usage: install.sh [--dir <path>] [--version <tag>] [--full] [--no-modify-path] [--no-short-name] [--require-provenance]
       install.sh --uninstall [--dir <path>] [--purge]

  --dir                 install location (default: ~/.local/bin)
  --version             release tag such as v1.1.0 (default: latest)
  --full                also install the offline toolchain pack for this
                        platform (every pinned indexer, and Node.js except on
                        musl; about 150 MB), verified like the binary and
                        installed with `graphlume indexers install --from`,
                        so code is proven offline from the first run (not on
                        32-bit Linux or FreeBSD, which have no pack)
  --no-modify-path      never offer to add the install directory to PATH in
                        your shell rc file (the offer is made only at a
                        terminal, and only when the directory is not on PATH)
  --no-short-name       do not add gl, the short name for graphlume (a link
                        beside it; never added over a gl that is not ours)
  --require-provenance  fail unless the signature (cosign) or the build
                        provenance (gh 2.67+, signed in) was verified;
                        GRAPHLUME_REQUIRE_PROVENANCE=1 does the same
  --uninstall           remove the binary (and its gl link) from --dir, the Git hooks it wrote
                        (graphlume hooks remove --all) and the PATH lines this
                        installer added to your shell rc files; ~/.graphlume
                        (indexes, settings) is kept
  --purge               with --uninstall, also delete ~/.graphlume
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="$2"; shift 2 ;;
    --dir=*) INSTALL_DIR="${1#--dir=}"; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --version=*) VERSION="${1#--version=}"; shift ;;
    --full) FULL=1; shift ;;
    --no-modify-path) MODIFY_PATH=0; shift ;;
    --no-short-name) SHORT_NAME=0; shift ;;
    --require-provenance) REQUIRE_PROVENANCE=1; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    --purge) PURGE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

if [ "$PURGE" = 1 ] && [ "$UNINSTALL" != 1 ]; then
  echo "error: --purge only goes with --uninstall" >&2
  exit 2
fi

# --uninstall undoes what this installer did, and nothing else: the Git hooks
# GraphLume wrote (asked of the binary itself, before it is removed), the
# binary, and the PATH lines marked "added by the GraphLume installer" (that
# comment and the line after it, when that line names the install directory).
# ~/.graphlume holds indexes and settings the user may want back, so it stays
# unless --purge is given.
if [ "$UNINSTALL" = 1 ]; then
  bin="${INSTALL_DIR}/graphlume"
  # gl goes only when it is the link this installer made.
  if [ -L "${INSTALL_DIR}/gl" ] && [ "$(readlink "${INSTALL_DIR}/gl")" = "graphlume" ]; then
    rm -f "${INSTALL_DIR}/gl"
    echo "removed ${INSTALL_DIR}/gl"
  fi
  if [ -x "$bin" ]; then
    "$bin" hooks remove --all || echo "warning: could not remove the Git hooks with ${bin} hooks remove --all; in each repository, run: graphlume hooks uninstall" >&2
    rm -f "$bin"
    echo "removed ${bin}"
  else
    echo "no graphlume at ${bin}; nothing to remove there (use --dir if it is elsewhere)"
  fi
  for rc in "${ZDOTDIR:-$HOME}/.zshrc" "${HOME}/.zshrc" "${HOME}/.bashrc" "${HOME}/.bash_profile" "${HOME}/.profile" "${HOME}/.config/fish/config.fish"; do
    [ -f "$rc" ] && grep -qF '# added by the GraphLume installer' "$rc" 2>/dev/null || continue
    tmprc="${rc}.graphlume-uninstall.$$"
    awk -v dir="$INSTALL_DIR" '
      $0 == "# added by the GraphLume installer" { held = 1; next }
      held && index($0, dir) { held = 0; next }
      { held = 0; print }
    ' "$rc" > "$tmprc" && cat "$tmprc" > "$rc"
    rm -f "$tmprc"
    echo "removed the installer's PATH line from ${rc}"
  done
  if [ "$PURGE" = 1 ]; then
    rm -rf "${HOME}/.graphlume"
    echo "removed ${HOME}/.graphlume"
  elif [ -d "${HOME}/.graphlume" ]; then
    echo "kept ${HOME}/.graphlume (indexes and settings); --purge deletes it"
  fi
  exit 0
fi

for tool in tar awk; do
  command -v "$tool" >/dev/null 2>&1 || { echo "error: $tool is required" >&2; exit 1; }
done
# curl is preferred; wget is the fallback. With neither there is no way to
# download anything, which is exit 3 rather than the generic 1.
if command -v curl >/dev/null 2>&1; then
  HTTP=curl
elif command -v wget >/dev/null 2>&1; then
  HTTP=wget
else
  echo "error: curl or wget is required to download the release; install one and run this again" >&2
  exit 3
fi

os="$(uname -s)"
case "$os" in
  Darwin) os="darwin" ;;
  Linux)  os="linux" ;;
  FreeBSD) os="freebsd" ;;
  *) echo "error: unsupported OS: $os (use the Windows installer, or build from source)" >&2; exit 1 ;;
esac

arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  # 32-bit ARM: armv8l is a 32-bit userland on a 64-bit core, which runs the
  # GOARM=7 build; armv6l (the first Raspberry Pi) does not.
  armv7l|armv7|armv8l) arch="armv7" ;;
  i386|i486|i586|i686) arch="386" ;;
  *) echo "error: unsupported architecture: $arch" >&2; exit 1 ;;
esac
# The release builds these combinations only.
case "${os}_${arch}" in
  darwin_amd64|darwin_arm64|linux_amd64|linux_arm64|linux_armv7|linux_386|freebsd_amd64|freebsd_arm64) ;;
  *) echo "error: unsupported platform: ${os} ${arch} (the release has no build for it; build from source)" >&2; exit 1 ;;
esac
# A shell running under Rosetta on Apple silicon reports x86_64; the native
# arm64 build is the right one for that machine.
if [ "$os" = "darwin" ] && [ "$arch" = "amd64" ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = "1" ]; then
  arch="arm64"
fi

# is_musl: a Linux whose C library is musl (Alpine), as GraphLume itself
# decides it: ldd says musl, or /lib/ld-musl-*.so.1 exists and every
# /lib*/ld-linux-*.so.* leads to the musl loader or to gcompat (what
# Alpine's libc6-compat and gcompat install). A real glibc loader beside
# musl's means glibc.
is_musl() {
  case "$(ldd --version 2>&1)" in
    *musl*) return 0 ;;
  esac
  for f in /lib/ld-musl-*.so.1; do
    [ -e "$f" ] || return 1
    for g in /lib*/ld-linux-*.so.*; do
      [ -e "$g" ] || continue
      target="$(readlink -f "$g" 2>/dev/null || echo "$g")"
      case "${target##*/}" in
        ld-musl-*|*gcompat*) ;;
        *) return 1 ;;
      esac
    done
    return 0
  done
  return 1
}

# --full adds the toolchain pack for this machine's platform, as GraphLume
# names it: on musl Linux (Alpine) that is linux-musl. Packs exist for
# darwin, linux (glibc and musl) and windows on amd64 and arm64 only; refuse
# before downloading anything rather than fetch a pack the binary would
# refuse. The plain binary runs everywhere the release builds it.
pack_os="$os"
if [ "$FULL" = 1 ]; then
  case "${os}_${arch}" in
    linux_armv7|linux_386|freebsd_amd64|freebsd_arm64)
      echo "error: there is no toolchain pack for ${os} ${arch}." >&2
      echo "  Run this installer without --full; graphlume init then sets up the indexers this machine can run." >&2
      exit 1 ;;
  esac
  if [ "$os" = "linux" ] && is_musl; then pack_os="linux-musl"; fi
fi

# The latest release is read from the redirect github.com answers for
# /releases/latest, which needs no API call: the API allows 60 unauthenticated
# requests an hour per address, and a shared CI runner or office NAT spends
# them. The API is the fallback.
# http_get_stdout <url>: the body on standard output, with whichever of curl
# and wget this machine has.
http_get_stdout() {
  if [ "$HTTP" = curl ]; then curl -fsSL "$1"; else wget -qO- "$1"; fi
}

if [ "$VERSION" = "latest" ]; then
  VERSION=""
  if [ "$HTTP" = curl ]; then
    VERSION="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest" 2>/dev/null | sed -n 's#.*/releases/tag/##p')"
  fi
  case "$VERSION" in
    v[0-9]*) ;;
    *) VERSION="$(http_get_stdout "https://api.github.com/repos/${REPO}/releases/latest" \
         | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)" ;;
  esac
  [ -n "$VERSION" ] || { echo "error: could not resolve the latest release tag" >&2; exit 1; }
fi

archive="graphlume_${VERSION}_${os}_${arch}.tar.xz"
pack=""
if [ "$FULL" = 1 ]; then
  pack="graphlume-toolchains_${VERSION}_${pack_os}_${arch}.tar.gz"
fi
base="https://github.com/${REPO}/releases/download/${VERSION}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# fetch <url> <file>: a dropped connection is resumed where it stopped
# (-C -), up to four attempts, rather than starting a large download again.
# An HTTP error (curl exit 22: a missing release or asset) is not retried,
# and a server that cannot resume (33) is asked for the whole file again.
# Whatever arrives is still checked against SHA256SUMS below.
fetch() {
  attempt=1
  while :; do
    rc=0
    if [ "$HTTP" = curl ]; then
      curl -fsSL -C - "$1" -o "$2" || rc=$?
    else
      wget -q -c -O "$2" "$1" || rc=$?
    fi
    case "$rc" in
      0) return 0 ;;
      22|8) echo "error: could not download $1" >&2; return 1 ;;
      33) rm -f "$2" ;;
    esac
    if [ "$attempt" -ge 4 ]; then
      echo "error: could not download $1 after ${attempt} attempts (${HTTP} exit ${rc})" >&2
      return 1
    fi
    attempt=$((attempt + 1))
    echo "download of ${1##*/} interrupted (${HTTP} exit ${rc}); resuming, attempt ${attempt} of 4" >&2
    sleep "$attempt"
  done
}

# sum_of <name>: the SHA-256 SHA256SUMS records for exactly that file name,
# "<hash>  <name>", or "<hash> *<name>" as sha256sum writes in binary mode.
sum_of() {
  awk -v name="$1" '$2 == name || $2 == "*" name { print $1; exit }' "${tmp}/SHA256SUMS"
}

# verify <name>: the downloaded file matches SHA256SUMS, or the install stops.
verify() {
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "${tmp}/$1" | cut -d' ' -f1)"
  elif command -v sha256 >/dev/null 2>&1; then
    actual="$(sha256 -q "${tmp}/$1")"
  else
    actual="$(shasum -a 256 "${tmp}/$1" | cut -d' ' -f1)"
  fi
  expected="$(sum_of "$1")"
  [ -n "$expected" ] || { echo "error: $1 is absent from SHA256SUMS" >&2; exit 1; }
  [ "$actual" = "$expected" ] || {
    echo "error: checksum mismatch for $1" >&2
    echo "  expected ${expected}" >&2
    echo "  actual   ${actual}" >&2
    exit 1
  }
}

fetch "${base}/SHA256SUMS" "${tmp}/SHA256SUMS"
# The archives are .tar.xz from v1.1.0; v1.0.0 published .tar.gz.
if [ -z "$(sum_of "$archive")" ] && [ -n "$(sum_of "${archive%.tar.xz}.tar.gz")" ]; then
  archive="${archive%.tar.xz}.tar.gz"
fi
[ -n "$(sum_of "$archive")" ] || { echo "error: ${archive} is absent from SHA256SUMS" >&2; exit 1; }
if [ -n "$pack" ] && [ -z "$(sum_of "$pack")" ]; then
  echo "error: ${VERSION} publishes no toolchain pack for ${pack_os}/${arch} (${pack}); run this installer without --full" >&2
  exit 1
fi

echo "downloading ${archive} (${VERSION})"
fetch "${base}/${archive}" "${tmp}/${archive}"
if [ -n "$pack" ]; then
  echo "downloading ${pack} (the offline toolchain pack)"
  fetch "${base}/${pack}" "${tmp}/${pack}"
fi

echo "verifying checksum"
verify "$archive"
[ -z "$pack" ] || verify "$pack"

# Provenance: verify what this machine can, and say what it could not.
# SHA256SUMS above binds the archive to the checksum file; the cosign
# signature binds the checksum file to the release workflow run for this tag.
# gh verifies the archive's build-provenance attestation directly. A
# verification that FAILS always aborts; one that cannot run is reported.
cert_identity="https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${VERSION}"
oidc_issuer="https://token.actions.githubusercontent.com"
provenance=""

# gh_new_enough: gh 2.67 or later (CVE-2025-25204 affects attestation
# verification in 2.49.0 up to 2.67.0).
gh_new_enough() {
  v="$(gh --version 2>/dev/null | sed -n 's/^gh version \([0-9][0-9]*\)\.\([0-9][0-9]*\).*/\1 \2/p' | head -n1)"
  [ -n "$v" ] || return 1
  # shellcheck disable=SC2086
  set -- $v
  [ "$1" -gt 2 ] || { [ "$1" -eq 2 ] && [ "$2" -ge 67 ]; }
}

if command -v cosign >/dev/null 2>&1; then
  if fetch "${base}/SHA256SUMS.sigstore.json" "${tmp}/SHA256SUMS.sigstore.json"; then
    echo "verifying the signature on SHA256SUMS (cosign)"
    if cosign verify-blob --bundle "${tmp}/SHA256SUMS.sigstore.json" \
         --certificate-identity "$cert_identity" \
         --certificate-oidc-issuer "$oidc_issuer" \
         "${tmp}/SHA256SUMS" >"${tmp}/verify.log" 2>&1; then
      provenance="signature on SHA256SUMS verified with cosign (${cert_identity})"
    else
      cat "${tmp}/verify.log" >&2
      echo "error: the signature on SHA256SUMS does not verify; do not use this download" >&2
      exit 1
    fi
  fi
fi
if [ -z "$provenance" ] && command -v gh >/dev/null 2>&1 && gh_new_enough && gh auth status >/dev/null 2>&1; then
  echo "verifying the build provenance (gh attestation verify)"
  # Archives are attested by build-release.yml; releases before it was split
  # out were attested by release.yml. Either is this repository's own workflow
  # at the release tag.
  for file in "$archive" $pack; do
    attested=""
    for signer in build-release.yml release.yml; do
      if gh attestation verify "${tmp}/${file}" -R "$REPO" \
           --signer-workflow "${REPO}/.github/workflows/${signer}" \
           --source-ref "refs/tags/${VERSION}" \
           --deny-self-hosted-runners >"${tmp}/verify.log" 2>&1; then
        attested=1
        break
      fi
    done
    if [ -z "$attested" ]; then
      cat "${tmp}/verify.log" >&2
      echo "error: the build provenance of ${file} does not verify; do not use this download" >&2
      exit 1
    fi
  done
  provenance="build provenance verified with gh attestation verify"
fi
if [ -n "$provenance" ]; then
  echo "$provenance"
elif [ "$REQUIRE_PROVENANCE" = 1 ]; then
  echo "error: provenance not checked: install cosign, or gh 2.67 or later signed in (gh auth login), or drop --require-provenance" >&2
  exit 1
else
  echo "warning: provenance not checked (install cosign, or gh 2.67 or later signed in, to check it); checksum OK" >&2
fi

# The release workflow packs graphlume, LICENSE, NOTICE and README.md at the
# ROOT of the archive (.github/workflows/build-release.yml), so the binary is
# directly under $tmp. TestInstallersMatchTheReleaseWorkflow keeps this path
# and the workflow in step. The checksum already matched, so a .tar.xz that
# does not unpack means this tar cannot read xz.
case "$archive" in
  *.tar.xz)
    tar -xJf "${tmp}/${archive}" -C "$tmp" 2>"${tmp}/tar.log" || {
      cat "${tmp}/tar.log" >&2
      echo "error: could not unpack ${archive}: this machine's tar cannot read .tar.xz archives." >&2
      echo "  Install xz (xz-utils on Debian and Ubuntu, xz on Alpine, Fedora and Homebrew) and run this again." >&2
      exit 1
    } ;;
  *) tar -xzf "${tmp}/${archive}" -C "$tmp" ;;
esac
mkdir -p "$INSTALL_DIR"
# Absolute and with links resolved, so the paths printed below are the real
# ones even for a relative --dir (such as .).
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
extracted="${tmp}/graphlume"
[ -f "$extracted" ] || { echo "error: graphlume is not where ${archive} should hold it" >&2; exit 1; }

# The binary is written once, as graphlume; gl, added below, is only a link to
# it, never a second copy. (A link from a name to itself once replaced the
# binary just installed with a symlink to itself, and the version check below
# then failed on every install: TestInstallersDoNotOperateOnOneFileTwice.)
#
# The new binary is written beside the old one and renamed into place: a
# rename in one directory is atomic, so a serve or watch started from the old
# binary keeps running from the file it opened until it restarts. Writing into
# the old file instead fails with "text file busy" on Linux and gets the
# running process killed on macOS. TestInstallShUpgradeWhileRunning.
staged="${INSTALL_DIR}/graphlume.new"
rm -f "$staged"
{ cp "$extracted" "$staged" && chmod 0755 "$staged" && mv -f "$staged" "${INSTALL_DIR}/graphlume"; } || {
  rm -f "$staged"
  echo "error: could not install graphlume into ${INSTALL_DIR}" >&2
  exit 1
}

# Gatekeeper quarantines anything curl wrote. Without this the first run dies
# with a dialog the user cannot dismiss from a terminal.
if [ "$os" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "${INSTALL_DIR}/graphlume" 2>/dev/null || true
fi

echo "installed ${INSTALL_DIR}/graphlume"
"${INSTALL_DIR}/graphlume" version

# gl is the short name: a relative link beside graphlume, so every command
# runs as either. A gl that is anything but that link is someone else's and
# stays; a gl earlier on PATH would win, so say so.
if [ "$SHORT_NAME" = 1 ]; then
  gl="${INSTALL_DIR}/gl"
  if [ -L "$gl" ] && [ "$(readlink "$gl")" = "graphlume" ]; then
    :
  elif [ -e "$gl" ] || [ -L "$gl" ]; then
    echo "skipping gl: ${gl} already exists and is not GraphLume's; use graphlume"
  elif ln -s graphlume "$gl"; then
    echo "linked ${gl} -> graphlume (the short name)"
  else
    echo "skipping gl: could not link ${gl}; use graphlume"
  fi
  if [ -L "$gl" ] && [ "$(readlink "$gl")" = "graphlume" ]; then
    first=$(command -v gl 2>/dev/null || true)
    case "$first" in
      "") ;;
      /*) [ "$first" -ef "$gl" ] || echo "note: ${first} comes before ${gl} on PATH, so gl runs that; use graphlume" ;;
      *) echo "note: gl is a shell ${first} here, so gl does not run GraphLume in this shell; use graphlume" ;;
    esac
  fi
fi

# --full: the binary installs the pack itself, checking every file against the
# pins compiled into it, into its toolchain cache for this user. --yes because
# asking for --full was the consent; a policy that forbids installs still
# refuses. It runs in the download folder, so no project's settings apply.
if [ -n "$pack" ]; then
  echo "installing the offline toolchain pack (${pack})"
  (cd "$tmp" && "${INSTALL_DIR}/graphlume" indexers install --from "${tmp}/${pack}" --yes) || {
    echo "error: graphlume is installed, but the toolchain pack was not. Run this installer with --full again, or run graphlume init to install indexers one by one." >&2
    exit 1
  }
  echo "in a project, graphlume doctor --offline says what it can prove with no network"
fi

# SHELL is not set everywhere: a container or a CI job may leave it out.
user_shell="${SHELL:-}"

# offer_path_line: at a terminal, ask before appending the PATH line to the
# rc file of the user's shell (zsh, bash or fish). The answer is read from
# /dev/tty so it works under `curl ... | sh`, where stdin is the script. With
# no terminal, or --no-modify-path, nothing is asked and nothing is written.
offer_path_line() {
  [ "$MODIFY_PATH" = 1 ] || return 0
  [ -t 1 ] || return 0
  (exec </dev/tty) 2>/dev/null || return 0
  case "${user_shell##*/}" in
    zsh)  rc="${ZDOTDIR:-$HOME}/.zshrc"; line="export PATH=\"${INSTALL_DIR}:\$PATH\"" ;;
    bash) rc="${HOME}/.bashrc"; [ "$os" = "darwin" ] && rc="${HOME}/.bash_profile"
          line="export PATH=\"${INSTALL_DIR}:\$PATH\"" ;;
    fish) rc="${HOME}/.config/fish/config.fish"; line="fish_add_path \"${INSTALL_DIR}\"" ;;
    *) return 0 ;;
  esac
  if [ -f "$rc" ] && grep -qF "$line" "$rc" 2>/dev/null; then return 0; fi
  printf 'Add that line to %s? [y/N] ' "$rc"
  answer=""
  read -r answer </dev/tty || answer=""
  case "$answer" in
    y|Y|yes|YES)
      mkdir -p "$(dirname "$rc")"
      printf '\n# added by the GraphLume installer\n%s\n' "$line" >> "$rc"
      echo "added to ${rc}; open a new shell to pick it up" ;;
    *) echo "left ${rc} alone" ;;
  esac
}

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo ""; echo "note: ${INSTALL_DIR} is not on PATH. Add:"
    case "${user_shell##*/}" in
      fish) echo "  fish_add_path \"${INSTALL_DIR}\"" ;;
      *) echo "  export PATH=\"${INSTALL_DIR}:\$PATH\"" ;;
    esac
    offer_path_line ;;
esac

echo ""
echo "Next: cd into a project and run"
echo "  graphlume init --all   # index it and connect your coding agents"
