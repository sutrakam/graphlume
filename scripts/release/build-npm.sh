#!/usr/bin/env bash
#
# build-npm.sh — build the npm packages from the release archives.
#
# @sutrakam/graphlume is a launcher with no binary and no install script. Each
# platform has a package of its own holding the release binary, which the
# launcher lists as an optional dependency; its "os" and "cpu" fields make
# npm install only the one the machine can run. Nothing is compiled or
# downloaded: each binary is byte for byte the one in the matching archive.
#
#   graphlume_<tag>_darwin_arm64.tar.xz   -> @sutrakam/graphlume-darwin-arm64
#   graphlume_<tag>_darwin_amd64.tar.xz   -> @sutrakam/graphlume-darwin-x64
#   graphlume_<tag>_linux_arm64.tar.xz    -> @sutrakam/graphlume-linux-arm64
#   graphlume_<tag>_linux_amd64.tar.xz    -> @sutrakam/graphlume-linux-x64
#   graphlume_<tag>_windows_amd64.zip     -> @sutrakam/graphlume-win32-x64
#   graphlume_<tag>_windows_arm64.zip     -> @sutrakam/graphlume-win32-arm64
#
# Every package is stamped with the version of the tag, and `npm pack` writes
# one .tgz for each into <out-dir>, with NPM_PACKAGES listing them in the order
# to publish: the platform packages first, so the launcher never names a
# version that is not there yet.
#
# Usage:
#   scripts/release/build-npm.sh <version> <dist-dir> <out-dir>
#
#   <version>   the release tag, with or without the leading "v"
#   <dist-dir>  the directory holding the release archives and SHA256SUMS
#   <out-dir>   where the tarballs are written (created if missing)
set -euo pipefail

usage() { sed -n '2,/^set -euo/p' "$0" | sed -e '$d' -e 's/^# \{0,1\}//'; }

if [ "$#" -ne 3 ]; then
  usage
  exit 2
fi

for tool in jq npm tar unzip; do
  command -v "$tool" >/dev/null 2>&1 || { echo "error: $tool is required" >&2; exit 1; }
done

ver="${1#v}"
if ! [[ "$ver" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: '$1' is not a release version (want e.g. v1.2.3)" >&2
  exit 2
fi
tag="v${ver}"
dist="$(cd "$2" && pwd)"
mkdir -p "$3"
out="$(cd "$3" && pwd)"
root="$(cd "$(dirname "$0")/../.." && pwd)"
src="$root/packaging/npm"

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$@"; }
else
  sha256() { shasum -a 256 "$@"; }
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Every archive is checked against SHA256SUMS before its binary is packed.
[ -f "$dist/SHA256SUMS" ] || { echo "error: $dist/SHA256SUMS is missing" >&2; exit 1; }
check() {
  local name="$1" want got
  want="$(awk -v f="$name" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print $1; exit } }' "$dist/SHA256SUMS")"
  [ -n "$want" ] || { echo "error: $name is absent from SHA256SUMS" >&2; exit 1; }
  got="$(sha256 "$dist/$name" | cut -d' ' -f1)"
  [ "$got" = "$want" ] || { echo "error: $name does not match SHA256SUMS" >&2; exit 1; }
}

# pack <dir>: npm pack into $out, and append the tarball's name to the list.
pack() {
  local file
  file="$(cd "$1" && npm pack --ignore-scripts --silent --pack-destination "$out")"
  file="$(printf '%s\n' "$file" | tail -n1)"
  [ -f "$out/$file" ] || { echo "error: npm pack wrote no $file" >&2; exit 1; }
  echo "$file" >> "$out/NPM_PACKAGES"
  echo "packed $file"
}

: > "$out/NPM_PACKAGES"

# platform <npm os-cpu> <archive> <binary>
platform() {
  local target="$1" archive="$2" binary="$3"
  local os="${target%-*}" cpu="${target#*-}"
  local stage="$work/$target" unpacked="$work/$target.unpacked"

  [ -f "$dist/$archive" ] || { echo "error: missing release archive: $dist/$archive" >&2; exit 1; }
  check "$archive"
  mkdir -p "$stage/bin" "$unpacked"
  case "$archive" in
    *.zip) unzip -q "$dist/$archive" -d "$unpacked" ;;
    *)     tar -xJf "$dist/$archive" -C "$unpacked" ;;
  esac
  [ -f "$unpacked/$binary" ] || { echo "error: $archive holds no $binary" >&2; exit 1; }
  cp "$unpacked/$binary" "$stage/bin/$binary"
  chmod 0755 "$stage/bin/$binary"
  cp "$unpacked/LICENSE" "$unpacked/NOTICE" "$stage/"
  cp "$src/README.md" "$stage/README.md"
  jq --arg t "$target" --arg v "$ver" --arg os "$os" --arg cpu "$cpu" \
    '.name |= sub("PLATFORM"; $t) | .description |= gsub("PLATFORM"; $t)
     | .version = $v | .os = [$os] | .cpu = [$cpu]' \
    "$src/platform/package.json" > "$stage/package.json"
  pack "$stage"
}

platform darwin-arm64 "graphlume_${tag}_darwin_arm64.tar.xz" graphlume
platform darwin-x64   "graphlume_${tag}_darwin_amd64.tar.xz" graphlume
platform linux-arm64  "graphlume_${tag}_linux_arm64.tar.xz"  graphlume
platform linux-x64    "graphlume_${tag}_linux_amd64.tar.xz"  graphlume
platform win32-x64    "graphlume_${tag}_windows_amd64.zip"   graphlume.exe
platform win32-arm64  "graphlume_${tag}_windows_arm64.zip"   graphlume.exe

# The launcher, naming exactly this version of every platform package.
main="$work/graphlume"
mkdir -p "$main/bin"
cp "$src/graphlume/bin/graphlume.js" "$main/bin/graphlume.js"
chmod 0755 "$main/bin/graphlume.js"
cp "$root/LICENSE" "$root/NOTICE" "$main/"
cp "$src/README.md" "$main/README.md"
jq --arg v "$ver" '.version = $v | .optionalDependencies |= with_entries(.value = $v)' \
  "$src/graphlume/package.json" > "$main/package.json"
for target in $(jq -r '.optionalDependencies | keys[] | sub("^@sutrakam/graphlume-"; "")' "$main/package.json"); do
  [ -d "$work/$target" ] || { echo "error: the launcher names @sutrakam/graphlume-$target, which was not built" >&2; exit 1; }
done
pack "$main"

(cd "$out" && while IFS= read -r f; do sha256 "$f"; done < NPM_PACKAGES > NPM_SHA256SUMS)
cat "$out/NPM_SHA256SUMS"
