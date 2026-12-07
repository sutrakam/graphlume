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
REQUIRE_PROVENANCE="${GRAPHLUME_REQUIRE_PROVENANCE:-0}"

usage() {
  cat <<'USAGE'
Usage: install.sh [--dir <path>] [--version <tag>] [--full] [--require-provenance]

  --dir                 install location (default: ~/.local/bin)
  --version             release tag such as v1.1.0 (default: latest)
  --full                the full edition: also installs every pinned indexer and Node.js into <dir>/../share/graphlume/toolchains, so code is proven offline from the first run (about 150 MB; macOS and glibc Linux only, not musl/Alpine)
  --require-provenance  fail unless the signature (cosign) or the build
                        provenance (gh 2.67+, signed in) was verified;
                        GRAPHLUME_REQUIRE_PROVENANCE=1 does the same
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="$2"; shift 2 ;;
    --dir=*) INSTALL_DIR="${1#--dir=}"; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --version=*) VERSION="${1#--version=}"; shift ;;
    --full) FULL=1; shift ;;
    --require-provenance) REQUIRE_PROVENANCE=1; shift ;;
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

# The full edition's toolchains are built for glibc Linux. On musl GraphLume
# looks for linux-musl toolchains and would ignore them all, so refuse before
# downloading about 150 MB that would never be used. The plain binary is
# static and runs on musl.
if [ "$FULL" = 1 ] && [ "$os" = "linux" ] && is_musl; then
  echo "error: --full has no build for musl Linux (such as Alpine): its toolchains need glibc and would not be used here." >&2
  echo "  Run this installer without --full; graphlume init then sets up the indexers this machine can run." >&2
  exit 1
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
if [ "$FULL" = 1 ]; then
  archive="graphlume-full_${VERSION}_${os}_${arch}.tar.gz"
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
  for signer in build-release.yml release.yml; do
    if gh attestation verify "${tmp}/${archive}" -R "$REPO" \
         --signer-workflow "${REPO}/.github/workflows/${signer}" \
         --source-ref "refs/tags/${VERSION}" \
         --deny-self-hosted-runners >"${tmp}/verify.log" 2>&1; then
      provenance="build provenance verified with gh attestation verify"
      break
    fi
  done
  if [ -z "$provenance" ]; then
    cat "${tmp}/verify.log" >&2
    echo "error: the build provenance of ${archive} does not verify; do not use this download" >&2
    exit 1
  fi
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
# ROOT of the archive (.github/workflows/release.yml), so the binary is
# directly under $tmp. TestInstallersMatchTheReleaseWorkflow keeps this path
# and the workflow in step.
tar -xzf "${tmp}/${archive}" -C "$tmp"
mkdir -p "$INSTALL_DIR"
# Absolute and with links resolved, as GraphLume finds its own directory:
# the full edition's share folder goes beside it, and dirname of a relative
# --dir (such as .) named the wrong place.
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
extracted="${tmp}/graphlume"
if [ "$FULL" = 1 ]; then
  extracted="${tmp}/bin/graphlume"
  [ -f "${tmp}/share/graphlume/toolchains/.graphlume-toolchains.json" ] \
    || { echo "error: ${archive} holds no share/graphlume/toolchains" >&2; exit 1; }
fi
[ -f "$extracted" ] || { echo "error: graphlume is not where ${archive} should hold it" >&2; exit 1; }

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

# The full edition's toolchains go beside the binary's directory, where it
# looks for them (<bin>/../share/graphlume/toolchains). Replaced whole, so an
# older edition's files never mix with this one's.
if [ "$FULL" = 1 ]; then
  share="$(dirname "$INSTALL_DIR")/share/graphlume"
  mkdir -p "$share"
  rm -rf "${share}/toolchains.new"
  cp -R "${tmp}/share/graphlume/toolchains" "${share}/toolchains.new"
  rm -rf "${share}/toolchains"
  mv "${share}/toolchains.new" "${share}/toolchains"
  if [ "$os" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "${share}/toolchains" 2>/dev/null || true
  fi
  echo "installed ${share}/toolchains (the full edition's indexers; GraphLume only reads them)"
  echo "check them any time with: graphlume doctor --verify-toolchains"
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
