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

case "$arch" in
  amd64) image="quay.io/pypa/manylinux2014_x86_64"; platform="linux/amd64" ;;
  arm64) image="quay.io/pypa/manylinux2014_aarch64"; platform="linux/arm64" ;;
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
