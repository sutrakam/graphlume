#!/bin/sh
# Builds a signed apt repository from the release's .deb files:
#
#   GPG_KEY_ID=<id> scripts/release/build-apt-repo.sh <deb-dir> <out-dir>
#
# Writes <out-dir>/pool/main/*.deb, dists/stable/main/binary-<arch>/Packages(.gz),
# dists/stable/Release, InRelease and Release.gpg, and graphlume.gpg (the public
# key). It needs dpkg-scanpackages (dpkg-dev) or apt-ftparchive, and gpg with
# the signing key in the keyring. It refuses to write an unsigned repository.
# Nothing is uploaded.
set -eu
debs=$1 out=$2
[ -n "${GPG_KEY_ID:-}" ] || { echo "build-apt-repo: set GPG_KEY_ID to the signing key" >&2; exit 1; }
set -- "$debs"/*.deb
[ -f "$1" ] || { echo "build-apt-repo: no .deb files in $debs" >&2; exit 1; }
command -v gpg >/dev/null || { echo "build-apt-repo: gpg is required" >&2; exit 1; }
mkdir -p "$out/pool/main"
cp "$@" "$out/pool/main/"
cd "$out"
for arch in amd64 arm64; do
	d=dists/stable/main/binary-$arch
	mkdir -p "$d"
	if command -v dpkg-scanpackages >/dev/null; then
		dpkg-scanpackages --arch "$arch" pool/main >"$d/Packages"
	elif command -v apt-ftparchive >/dev/null; then
		apt-ftparchive --arch "$arch" packages pool/main >"$d/Packages"
	else
		echo "build-apt-repo: dpkg-scanpackages or apt-ftparchive is required" >&2
		exit 1
	fi
	gzip -9nk "$d/Packages"
done
(cd dists/stable && apt-ftparchive release . >Release 2>/dev/null) || {
	{
		echo "Origin: GraphLume"
		echo "Suite: stable"
		echo "Codename: stable"
		echo "Architectures: amd64 arm64"
		echo "Components: main"
		echo "Date: $(date -u '+%a, %d %b %Y %H:%M:%S UTC')"
		echo "SHA256:"
		(cd dists/stable && find main -type f | sort | while read -r f; do
			printf ' %s %s %s\n' "$(sha256sum "$f" | cut -d' ' -f1)" "$(wc -c <"$f" | tr -d ' ')" "$f"
		done)
	} >dists/stable/Release
}
gpg --batch --yes --default-key "$GPG_KEY_ID" --clearsign -o dists/stable/InRelease dists/stable/Release
gpg --batch --yes --default-key "$GPG_KEY_ID" --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
gpg --batch --yes --armor --export "$GPG_KEY_ID" >graphlume.gpg
echo "$out/dists/stable/InRelease"
