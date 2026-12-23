#!/bin/sh
# Installs the release's .deb and .rpm in local containers and runs `version`:
#
#   scripts/release/test-packages.sh <package-dir>
#
# Uses docker (or podman) with the host's architecture; the packages must be
# for that architecture. Debian installs the .deb with apt, Fedora the .rpm
# with --nosignature (the packages from a local build are unsigned). It pulls
# the base images and nothing else, and uploads nothing.
set -eu
dir=$(cd "$1" && pwd)
rt=$(command -v docker || command -v podman || true)
[ -n "$rt" ] || { echo "test-packages: docker or podman is required" >&2; exit 1; }
case $(uname -m) in
x86_64 | amd64) deb=amd64 rpm=x86_64 ;;
arm64 | aarch64) deb=arm64 rpm=aarch64 ;;
*) echo "test-packages: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac
ls "$dir"/graphlume_*_"$deb".deb >/dev/null 2>&1 || { echo "test-packages: no $deb .deb in $dir" >&2; exit 1; }
ls "$dir"/graphlume-*."$rpm".rpm >/dev/null 2>&1 || { echo "test-packages: no $rpm .rpm in $dir" >&2; exit 1; }
"$rt" run --rm -v "$dir:/pkg:ro" debian:stable-slim sh -c \
	"apt-get update -qq && apt-get install -y -qq /pkg/graphlume_*_$deb.deb >/dev/null && graphlume version && test \"\$(gl version)\" = \"\$(graphlume version)\""
"$rt" run --rm -v "$dir:/pkg:ro" fedora:latest sh -c \
	"rpm -i --nosignature /pkg/graphlume-*.$rpm.rpm && graphlume version && test \"\$(gl version)\" = \"\$(graphlume version)\""
echo "test-packages: ok"
