#!/bin/sh
# Builds the .deb and .rpm packages from the release archives:
#
#   scripts/release/build-linux-packages.sh v1.1.0 dist <out-dir>
#
# For amd64 and arm64 it extracts graphlume_<tag>_linux_<arch>.tar.xz, writes
# shell completions with the binary for the build machine's own platform when
# it can run it (else with the packaged one), and runs nfpm with
# packaging/nfpm/nfpm.yaml. The packages hold the release binary byte for
# byte; LINUX_PACKAGES_SHA256SUMS in <out-dir> lists them.
#
# nfpm is run through `go run` at a pinned version, so nothing is installed.
# Set RPM_SIGNING_KEY_FILE (and NFPM_RPM_PASSPHRASE) to sign the .rpm files.
set -eu
tag=$1 dist=$2 out=$3
ver=${tag#v}
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
nfpm="go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.41.1"
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for arch in amd64 arm64; do
	archive="$dist/graphlume_v${ver}_linux_${arch}.tar.xz"
	[ -f "$archive" ] || { echo "build-linux-packages: missing $archive" >&2; exit 1; }
	dir="$work/$arch"
	mkdir -p "$dir/completions"
	tar -xJf "$archive" -C "$dir"
	# Completions need a binary that runs here: the packaged one on a Linux
	# machine of that architecture, otherwise this checkout's own build.
	gen="$dir/graphlume"
	if ! "$gen" version >/dev/null 2>&1; then
		gen="$work/gen-graphlume"
		[ -x "$gen" ] || (cd "$root" && go build -tags "$(scripts/grammar-tags.sh)" -o "$gen" ./cmd/graphlume)
	fi
	"$gen" completion bash >"$dir/completions/graphlume.bash"
	"$gen" completion zsh >"$dir/completions/_graphlume"
	"$gen" completion fish >"$dir/completions/graphlume.fish"
	# nfpm expands variables in some fields and not in file paths, so the
	# config is filled in here.
	sed -e "s|\${GRAPHLUME_ARCH}|$arch|g" -e "s|\${GRAPHLUME_VERSION}|$ver|g" -e "s|\${GRAPHLUME_DIR}|$dir|g" \
		"$root/packaging/nfpm/nfpm.yaml" >"$work/nfpm-$arch.yaml"
	# An unsigned .rpm is refused by rpm 6 (Fedora 43 and later) unless the
	# user passes --nosignature. RPM_SIGNING_KEY_FILE (an armored GPG private
	# key; its passphrase in NFPM_RPM_PASSPHRASE) signs it.
	if [ -n "${RPM_SIGNING_KEY_FILE:-}" ]; then
		printf 'rpm:\n  signature:\n    key_file: %s\n' "$RPM_SIGNING_KEY_FILE" >>"$work/nfpm-$arch.yaml"
	fi
	for pkg in deb rpm; do
		$nfpm package --config "$work/nfpm-$arch.yaml" --packager "$pkg" --target "$out/"
	done
done
(cd "$out" && { command -v sha256sum >/dev/null && sha256sum *.deb *.rpm || shasum -a 256 *.deb *.rpm; } >LINUX_PACKAGES_SHA256SUMS)
ls "$out"
