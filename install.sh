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

usage() {
  cat <<'USAGE'
Usage: install.sh [--dir <path>] [--version <tag>]

  --dir      install location (default: ~/.local/bin)
  --version  release tag such as v1.0.0 (default: latest)
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="$2"; shift 2 ;;
    --dir=*) INSTALL_DIR="${1#--dir=}"; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --version=*) VERSION="${1#--version=}"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

for tool in curl tar awk; do
  command -v "$tool" >/dev/null 2>&1 || { echo "error: $tool is required" >&2; exit 1; }
done

os="$(uname -s)"
case "$os" in
  Darwin) os="darwin" ;;
  Linux)  os="linux" ;;
  *) echo "error: unsupported OS: $os (use the Windows installer, or build from source)" >&2; exit 1 ;;
esac

arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  *) echo "error: unsupported architecture: $arch" >&2; exit 1 ;;
esac
# A shell running under Rosetta on Apple silicon reports x86_64; the native
# arm64 build is the right one for that machine.
if [ "$os" = "darwin" ] && [ "$arch" = "amd64" ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = "1" ]; then
  arch="arm64"
fi

# The latest release is read from the redirect github.com answers for
# /releases/latest, which needs no API call: the API allows 60 unauthenticated
# requests an hour per address, and a shared CI runner or office NAT spends
# them. The API is the fallback.
if [ "$VERSION" = "latest" ]; then
  VERSION="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest" 2>/dev/null | sed -n 's#.*/releases/tag/##p')"
  case "$VERSION" in
    v[0-9]*) ;;
    *) VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" \
         | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)" ;;
  esac
  [ -n "$VERSION" ] || { echo "error: could not resolve the latest release tag" >&2; exit 1; }
fi

archive="graphlume_${VERSION}_${os}_${arch}.tar.gz"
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
    curl -fsSL -C - "$1" -o "$2" || rc=$?
    case "$rc" in
      0) return 0 ;;
      22) echo "error: could not download $1" >&2; return 1 ;;
      33) rm -f "$2" ;;
    esac
    if [ "$attempt" -ge 4 ]; then
      echo "error: could not download $1 after ${attempt} attempts (curl exit ${rc})" >&2
      return 1
    fi
    attempt=$((attempt + 1))
    echo "download of ${1##*/} interrupted (curl exit ${rc}); resuming, attempt ${attempt} of 4" >&2
    sleep "$attempt"
  done
}

echo "downloading ${archive} (${VERSION})"
fetch "${base}/${archive}" "${tmp}/${archive}"
fetch "${base}/SHA256SUMS" "${tmp}/SHA256SUMS"

echo "verifying checksum"
if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "${tmp}/${archive}" | cut -d' ' -f1)"
else
  actual="$(shasum -a 256 "${tmp}/${archive}" | cut -d' ' -f1)"
fi
# "<hash>  <name>", or "<hash> *<name>" as sha256sum writes in binary mode.
expected="$(awk -v name="$archive" '$2 == name || $2 == "*" name { print $1; exit }' "${tmp}/SHA256SUMS")"
[ -n "$expected" ] || { echo "error: ${archive} is absent from SHA256SUMS" >&2; exit 1; }
[ "$actual" = "$expected" ] || {
  echo "error: checksum mismatch for ${archive}" >&2
  echo "  expected ${expected}" >&2
  echo "  actual   ${actual}" >&2
  exit 1
}

# The release workflow packs graphlume, LICENSE, NOTICE and README.md at the
# ROOT of the archive (.github/workflows/release.yml), so the binary is
# directly under $tmp. TestInstallersMatchTheReleaseWorkflow keeps this path
# and the workflow in step.
tar -xzf "${tmp}/${archive}" -C "$tmp"
mkdir -p "$INSTALL_DIR"
extracted="${tmp}/graphlume"
[ -f "$extracted" ] || { echo "error: graphlume is not at the root of ${archive}" >&2; exit 1; }

# There is one command and it has one name. This script once also linked a
# second name beside it; when the two names became the same, that line turned
# into `ln -sf X X`, which replaces the binary just installed with a symlink
# to itself, and the version check below then failed on every install.
install -m 0755 "$extracted" "${INSTALL_DIR}/graphlume" 2>/dev/null \
  || { cp "$extracted" "${INSTALL_DIR}/graphlume" && chmod 0755 "${INSTALL_DIR}/graphlume"; }

# Gatekeeper quarantines anything curl wrote. Without this the first run dies
# with a dialog the user cannot dismiss from a terminal.
if [ "$os" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "${INSTALL_DIR}/graphlume" 2>/dev/null || true
fi

echo "installed ${INSTALL_DIR}/graphlume"
"${INSTALL_DIR}/graphlume" version

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) echo ""; echo "note: ${INSTALL_DIR} is not on PATH. Add:"; echo "  export PATH=\"${INSTALL_DIR}:\$PATH\"" ;;
esac

echo ""
echo "Next: cd into a project and run"
echo "  graphlume init --all   # index it and connect your coding agents"
