#!/bin/sh
# Renders the Chocolatey package sources (nuspec and install script) for one
# release from that release's SHA256SUMS:
#
#   scripts/release/render-choco.sh v1.1.0 dist/SHA256SUMS <out-dir>
#
# The owner runs `choco pack` in <out-dir> and pushes the .nupkg. It refuses a
# missing checksum rather than write a package that cannot be verified.
set -eu
tag=$1 sums=$2 out=$3
ver=${tag#v}
here=$(cd "$(dirname "$0")" && pwd)
src="$here/../../packaging/choco"
name="graphlume_v${ver}_windows_amd64.zip"
sha=$(awk -v n="$name" '$2 == n || $2 == "*" n { print $1; exit }' "$sums")
[ -n "$sha" ] || { echo "render-choco: no checksum for windows_amd64 in $sums" >&2; exit 1; }
mkdir -p "$out/tools"
sed -e "s/@PKGVER@/${ver}/" "$src/graphlume.nuspec.in" >"$out/graphlume.nuspec"
sed -e "s|@URL_AMD64@|https://github.com/sutrakam/graphlume/releases/download/v${ver}/${name}|" \
	-e "s/@SHA_WINDOWS_AMD64@/${sha}/" "$src/tools/chocolateyinstall.ps1.in" >"$out/tools/chocolateyinstall.ps1"
cp "$src/tools/chocolateyuninstall.ps1" "$out/tools/chocolateyuninstall.ps1"
echo "$out/graphlume.nuspec"
