#!/bin/sh
# Builds signed yum/dnf repository metadata from the release's .rpm files:
#
#   GPG_KEY_ID=<id> scripts/release/build-yum-repo.sh <rpm-dir> <out-dir> <base-url>
#
# Copies the .rpm files, runs createrepo_c (or createrepo), signs
# repodata/repomd.xml (repomd.xml.asc), writes graphlume.gpg (the public key)
# and graphlume.repo (from packaging/yum/graphlume.repo.in). It refuses to
# write an unsigned repository. Nothing is uploaded.
set -eu
rpms=$1 out=$2 base=$3
here=$(cd "$(dirname "$0")" && pwd)
[ -n "${GPG_KEY_ID:-}" ] || { echo "build-yum-repo: set GPG_KEY_ID to the signing key" >&2; exit 1; }
set -- "$rpms"/*.rpm
[ -f "$1" ] || { echo "build-yum-repo: no .rpm files in $rpms" >&2; exit 1; }
command -v gpg >/dev/null || { echo "build-yum-repo: gpg is required" >&2; exit 1; }
if command -v createrepo_c >/dev/null; then cr=createrepo_c
elif command -v createrepo >/dev/null; then cr=createrepo
else echo "build-yum-repo: createrepo_c is required" >&2; exit 1; fi
mkdir -p "$out"
cp "$@" "$out/"
$cr "$out"
gpg --batch --yes --default-key "$GPG_KEY_ID" --armor --detach-sign -o "$out/repodata/repomd.xml.asc" "$out/repodata/repomd.xml"
gpg --batch --yes --armor --export "$GPG_KEY_ID" >"$out/graphlume.gpg"
sed -e "s|@BASEURL@|${base}|g" "$here/../../packaging/yum/graphlume.repo.in" >"$out/graphlume.repo"
echo "$out/repodata/repomd.xml.asc"
