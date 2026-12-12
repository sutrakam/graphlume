#!/bin/sh
# Renders the AUR PKGBUILD (graphlume-bin) and its .SRCINFO for one release
# from that release's SHA256SUMS:
#
#   scripts/release/render-aur.sh v1.1.0 dist/SHA256SUMS <out-dir>
#
# The two files go to the AUR repository ssh://aur@aur.archlinux.org/graphlume-bin.git
# (see docs/operations/distribution.md). It refuses a missing checksum rather
# than write a package that cannot be verified.
set -eu
tag=$1 sums=$2 out=$3
ver=${tag#v}
here=$(cd "$(dirname "$0")" && pwd)
sum() {
	s=$(awk -v n="graphlume_v${ver}_$1.tar.xz" '$2 == n || $2 == "*" n { print $1; exit }' "$sums")
	[ -n "$s" ] || { echo "render-aur: no checksum for $1 in $sums" >&2; exit 1; }
	echo "$s"
}
amd=$(sum linux_amd64)
arm=$(sum linux_arm64)
mkdir -p "$out"
sed -e "s/@VERSION@/v${ver}/" -e "s/@PKGVER@/${ver}/" -e "s/@SHA_LINUX_AMD64@/${amd}/" -e "s/@SHA_LINUX_ARM64@/${arm}/" \
	"$here/../../packaging/aur/PKGBUILD.in" >"$out/PKGBUILD"
url=https://github.com/sutrakam/graphlume
cat >"$out/.SRCINFO" <<SRCINFO
pkgbase = graphlume-bin
	pkgdesc = Compiler-proven code intelligence for AI coding agents: callers, blast radius and tests over MCP, each with file:line evidence and a confidence level. Local, one Go binary.
	pkgver = ${ver}
	pkgrel = 1
	url = ${url}
	arch = x86_64
	arch = aarch64
	license = Apache-2.0
	optdepends = git: answers that read history
	provides = graphlume
	conflicts = graphlume
	source_x86_64 = ${url}/releases/download/v${ver}/graphlume_v${ver}_linux_amd64.tar.xz
	sha256sums_x86_64 = ${amd}
	source_aarch64 = ${url}/releases/download/v${ver}/graphlume_v${ver}_linux_arm64.tar.xz
	sha256sums_aarch64 = ${arm}

pkgname = graphlume-bin
SRCINFO
echo "$out/PKGBUILD"
echo "$out/.SRCINFO"
