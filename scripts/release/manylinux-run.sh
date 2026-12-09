#!/usr/bin/env bash
# Runs a command inside a manylinux2014 image (glibc 2.17), with the repository
# mounted at /src and the host's Go toolchain at /usr/local/go. The cgo-parser
# Linux archives are built this way so they run on every glibc from 2.17 up,
# not only on a distribution as new as the CI runner.
#
# usage: manylinux-run.sh <amd64|arm64> VAR=value... <command> [args...]
# The words after the arch run under env(1), so leading VAR=value pairs set the
# build environment. The output must be written under the repository (/src).
# arm64 runs the aarch64 image under qemu (docker/setup-qemu-action).
set -euo pipefail

arch="${1:?usage: manylinux-run.sh <amd64|arm64> VAR=value... <command> [args...]}"
shift
[ "$#" -gt 0 ] || { echo "manylinux-run.sh: no command" >&2; exit 2; }

# The images are pinned by digest (the dated tag is for a reader): the shipped
# _cgo binaries are compiled in them, so a signed release must not pick up
# whatever the upstream tag points at that day. To move to a newer image, read
# the digest of a dated tag for each arch from the registry and update both.
case "$arch" in
  amd64) image="quay.io/pypa/manylinux2014_x86_64:2026.12.09-1@sha256:cc6823d5b35a317f75c55431a036eb74dbf8b1e2d1bcdc46da5a6d3033e61e9c"; platform="linux/amd64" ;;
  arm64) image="quay.io/pypa/manylinux2014_aarch64:2026.12.09-1@sha256:0cc97fd7dd03b7cc3165d195da5740db842514d4759238b9c33bafefd27529f5"; platform="linux/arm64" ;;
  *) echo "unsupported arch: $arch" >&2; exit 2 ;;
esac

root="$(cd "$(dirname "$0")/../.." && pwd)"
goroot="${GOROOT_HOST:-$(go env GOROOT)}"
gomod="$(go env GOMODCACHE)"
mkdir -p "$gomod"

exec docker run --rm --platform "$platform" \
  -v "$root:/src" -v "$goroot:/usr/local/go:ro" -v "$gomod:/gomod" \
  -e GOFLAGS=-buildvcs=false -e GOMODCACHE=/gomod -e GOCACHE=/tmp/gocache \
  -e PATH=/usr/local/go/bin:/usr/bin:/bin \
  -w /src "$image" env "$@"
