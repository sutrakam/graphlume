#!/usr/bin/env bash
# Proves that GraphLume works with no network at all: a Linux build runs in a
# container started with --network none and goes through what an air-gapped
# machine does —
#
#   init, index and resolve on the payment fixture;
#   semantic enable --model-dir (the pinned model from a local directory);
#   a hybrid search, a skeleton, verify and doctor;
#   deps warm and deps lookup on a small Go module, read from a module cache
#   mounted read-only.
#
# Any command that fails, or any output that shows a network attempt (a DNS
# lookup, a dial, an unreachable network), fails the check. Inside the
# container the script refuses to run when any network interface besides
# loopback is up, so it cannot pass with the network on.
#
#   scripts/verify-zero-egress.sh (--model-asset FILE | --full-image TAG) [--arch amd64|arm64] [--strace] [--negative-control]
#
# --strace runs every step under strace (connect, sendto, sendmsg) and fails
# on any AF_INET/AF_INET6 address other than loopback, so an attempt the
# program swallows still fails the check; the image gains strace before the
# network is cut. --negative-control adds one step that opens a TCP connection
# and hides the error: with --strace the check must then FAIL. CI runs both.
#
# FILE is the pinned model asset (blink-code-16m-int8.glsm; build it with
# go run ./scripts/release/semanticmodel). The architecture defaults to the
# Docker engine's own. Before the container starts, the Go module the deps
# check reads is fetched into a scratch module cache on this machine; that is
# the only download, and it happens outside the container. ZERO_EGRESS_LOG=FILE
# keeps every command's output.
#
# --full-image TAG checks the full image (Dockerfile.full) instead:
# no binary is built, no model asset is read and no module cache is made. The
# image runs with --network none, as root so the script can write its mixed
# repository (Go, TypeScript and Python: go.mod, tsconfig.json, pyproject.toml)
# and, with --strace, so the strace image can install strace. It runs init,
# index, resolve --accuracy exact and indexers list --strict, and fails unless
# each of the three languages has compiler-proven files: the toolchains the
# image ships must prove them with no download.
set -euo pipefail

asset=""
full_image=""
arch=""
strace_on=0
negative=0
while [ $# -gt 0 ]; do
  case $1 in
  --model-asset) asset=$2; shift 2 ;;
  --full-image) full_image=$2; shift 2 ;;
  --arch) arch=$2; shift 2 ;;
  --strace) strace_on=1; shift ;;
  --negative-control) negative=1; shift ;;
  --inside) shift; break ;;
  *) echo "verify-zero-egress: unknown argument $1" >&2; exit 2 ;;
  esac
done

# --- inside the container -----------------------------------------------
if [ "${ZERO_EGRESS_INSIDE:-}" = 1 ]; then
  for nic in /sys/class/net/*; do
    # An interface that is up (IFF_UP) besides loopback; the kernel's tunnel
    # devices are listed but down, and plain files there are not interfaces.
    [ -L "$nic" ] && [ "$(basename "$nic")" != lo ] || continue
    if [ $(($(cat "$nic/flags") & 1)) -ne 0 ]; then
      echo "verify-zero-egress: the container has the network interface $(basename "$nic"); run it with --network none" >&2
      exit 3
    fi
  done
  if [ "${ZERO_EGRESS_FULL:-}" = 1 ]; then
    # The image's own user and HOME, as the image runs: a toolchain or cache
    # that only root can read or write fails here.
    [ "$(id -u)" != 0 ] || { echo "verify-zero-egress: the full image is checked as its own user, not root" >&2; exit 3; }
    gl=/usr/local/bin/graphlume
  else
    export HOME=/tmp/home GOMODCACHE=/modcache GOFLAGS=-mod=mod GOTOOLCHAIN=local GOPROXY=off
    gl=/gl/graphlume
  fi
  mkdir -p "$HOME"
  log=/out/run.log
  : >"$log"
  n=0
  step() {
    n=$((n + 1))
    echo "== $*" | tee -a "$log"
    if [ "${ZERO_EGRESS_STRACE:-0}" = 1 ]; then
      strace -f -qq -e trace=connect,sendto,sendmsg -o "/out/strace.$n" "$@" >>"$log" 2>&1 \
        || { echo "verify-zero-egress: failed: $*" | tee -a "$log"; tail -20 "$log"; exit 1; }
    else
      "$@" >>"$log" 2>&1 || { echo "verify-zero-egress: failed: $*" | tee -a "$log"; tail -20 "$log"; exit 1; }
    fi
  }
  if [ "${ZERO_EGRESS_FULL:-}" = 1 ]; then
    # A mixed repository: Go, TypeScript and Python, each a real project the
    # image's toolchains must prove with no network.
    mkdir -p /tmp/mixed/util /tmp/mixed/src /tmp/mixed/app
    cd /tmp/mixed
    cat >go.mod <<'EOF'
module example.com/mixed

go 1.22
EOF
    cat >main.go <<'EOF'
package main

import "example.com/mixed/util"

func main() { util.Hello() }
EOF
    cat >util/util.go <<'EOF'
package util

func Hello() {}
EOF
    cat >package.json <<'EOF'
{"name":"mixed","version":"1.0.0","private":true}
EOF
    cat >tsconfig.json <<'EOF'
{"compilerOptions":{"strict":true,"module":"commonjs","target":"es2020"},"include":["src"]}
EOF
    cat >src/greet.ts <<'EOF'
export function greet(n: string): string { return "hi " + n; }
EOF
    cat >src/main.ts <<'EOF'
import { greet } from "./greet"; console.log(greet("x"));
EOF
    cat >pyproject.toml <<'EOF'
[project]
name = "mixed"
version = "0.1.0"
EOF
    : >app/__init__.py
    cat >app/util.py <<'EOF'
def helper():
    return 1
EOF
    cat >app/main.py <<'EOF'
from app.util import helper

print(helper())
EOF
    git init -q && git add -A && git -c user.name=t -c user.email=t@t commit -qm mixed
    step "$gl" init
    step "$gl" index
    step env GRAPHLUME_ENRICH=foreground "$gl" resolve --accuracy exact
    step "$gl" indexers list --strict
    for lang in go typescript python; do
      awk -v l="$lang" '$1 == l && /[1-9][0-9.]*%/ { ok = 1 } END { exit !ok }' "$log" \
        || { echo "verify-zero-egress: $lang has no compiler-proven files" | tee -a "$log"; exit 1; }
    done
  else
    cp -R /fixtures/payment-platform /tmp/payment
    cd /tmp/payment
    git init -q && git add -A && git -c user.name=t -c user.email=t@t commit -qm fixture
    step "$gl" init
    step "$gl" index
    step env GRAPHLUME_ENRICH=foreground "$gl" resolve --accuracy fast
    step "$gl" semantic enable --model-dir /assets --yes
    step "$gl" semantic status
    step "$gl" tool call search --args '{"query":"refund a captured payment","mode":"hybrid"}'
    if ! grep -q 'Semantic search: on' "$log" || ! grep -q 'discovery_mode=semantic_seed' "$log"; then
      echo "verify-zero-egress: the hybrid search found nothing by meaning" | tee -a "$log"
      exit 1
    fi
    java=$(git ls-files 'src/main/java/*.java' | head -1)
    step "$gl" tool call skeleton path="$java"
    echo "// changed" >>"$java"
    step "$gl" verify --changed "$java"
    step "$gl" doctor
    step bash -c 'echo "{\"context_window\":{\"used_percentage\":8}}" | '"$gl"' statusline'
    grep -q 'Ctx 8%' "$log" || { echo "verify-zero-egress: statusline did not read its input" | tee -a "$log"; exit 1; }

    cp -R /gomod /tmp/gomod
    cd /tmp/gomod
    git init -q && git add -A && git -c user.name=t -c user.email=t@t commit -qm module
    step "$gl" init
    step "$gl" index
    step "$gl" deps warm
    step "$gl" deps lookup github.com/google/uuid New
    grep -q 'func New' "$log" || { echo "verify-zero-egress: deps lookup did not return uuid.New" | tee -a "$log"; exit 1; }
  fi

  if [ "${ZERO_EGRESS_NEGATIVE:-0}" = 1 ]; then
    # A connection attempt whose error is thrown away: only the trace sees it.
    step bash -c '(exec 3<>/dev/tcp/192.0.2.1/443) 2>/dev/null; true'
  fi
  if [ "${ZERO_EGRESS_STRACE:-0}" = 1 ]; then
    if grep -h -E 'sa_family=AF_INET6?' /out/strace.* 2>/dev/null \
         | grep -v -E 'inet_addr\("127\.|inet_pton\(AF_INET6, "::1"' | tee -a "$log" | grep -q .; then
      echo "verify-zero-egress: a command tried to connect to a non-loopback address (lines above)" | tee -a "$log"
      exit 1
    fi
  fi

  if grep -n -i -E 'dial tcp|dial udp|no such host|network is unreachable|lookup [^ ]+ on|connection refused|i/o timeout' "$log"; then
    echo "verify-zero-egress: a command tried the network (lines above)" | tee -a "$log"
    exit 1
  fi
  echo "verify-zero-egress: PASS, no network used" | tee -a "$log"
  exit 0
fi

# --- on the host ----------------------------------------------------------
if [ -z "$asset" ] && [ -z "$full_image" ]; then
  echo "usage: scripts/verify-zero-egress.sh (--model-asset FILE | --full-image TAG) [--arch amd64|arm64] [--strace] [--negative-control]" >&2
  exit 2
fi
[ -n "$full_image" ] || [ -f "$asset" ] || { echo "verify-zero-egress: no model asset at $asset" >&2; exit 2; }
if ! command -v docker >/dev/null || ! docker info >/dev/null 2>&1; then
  echo "verify-zero-egress: Docker is not running" >&2
  exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
if [ -z "$arch" ]; then
  case $(docker info --format '{{.Architecture}}') in
  aarch64 | arm64) arch=arm64 ;;
  *) arch=amd64 ;;
  esac
fi
image=golang:1.26.12
[ -z "$full_image" ] || image=$full_image
docker_args=()
if [ "$strace_on" = 1 ]; then
  # strace is installed while the network is still there, into a local image;
  # the check itself runs with --network none.
  docker build -q -t graphlume-zero-egress:strace - >/dev/null <<EOF
FROM $image
USER root
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends strace && rm -rf /var/lib/apt/lists/*
EOF
  image=graphlume-zero-egress:strace
  docker_args+=(--cap-add SYS_PTRACE -e ZERO_EGRESS_STRACE=1)
fi
[ "$negative" = 1 ] && docker_args+=(-e ZERO_EGRESS_NEGATIVE=1)

# finish reports the container's verdict. A pass is only the inner script's
# own PASS line: a container that never ran it (a docker run that could not
# start, an expansion the host shell refused) is a failure, not a quiet 0.
finish() {
  [ -z "${ZERO_EGRESS_LOG:-}" ] || cp "$work/out/run.log" "$ZERO_EGRESS_LOG" 2>/dev/null || true
  if [ "${rc:-0}" = 0 ] && ! grep -q 'verify-zero-egress: PASS' "$work/out/run.log" 2>/dev/null; then
    echo "verify-zero-egress: the check did not run to its PASS line" >&2
    rc=1
  fi
  exit "${rc:-0}"
}

work=$(mktemp -d "${TMPDIR:-/tmp}/zero-egress.XXXXXX")
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

if [ -n "$full_image" ]; then
  # The full image brings its own binary and toolchains: nothing is built or
  # fetched here. It runs as the image's own user (65532) with the image's
  # HOME, so the proof covers the image as it ships; the repository is
  # written under /tmp, and /out is opened to that user.
  mkdir -p "$work/out"
  chmod 0777 "$work/out"
  docker run --rm --network none --user 65532:65532 --entrypoint bash -e ZERO_EGRESS_INSIDE=1 -e ZERO_EGRESS_FULL=1 ${docker_args[@]+"${docker_args[@]}"} \
    -v "$root/scripts/verify-zero-egress.sh:/verify.sh:ro" \
    -v "$work/out:/out" \
    "$image" /verify.sh || rc=$?
  finish
fi

mkdir -p "$work/gl" "$work/assets" "$work/out" "$work/gomod" "$work/modcache"
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags "$("$root/scripts/grammar-tags.sh")" -trimpath -o "$work/gl/graphlume" ./cmd/graphlume)
cp "$asset" "$work/assets/"

# The Go module the deps check reads, and its module cache, made here.
cat >"$work/gomod/go.mod" <<'EOF'
module example.com/zeroegress

go 1.22

require github.com/google/uuid v1.6.0
EOF
cat >"$work/gomod/main.go" <<'EOF'
package main

import (
	"fmt"

	"github.com/google/uuid"
)

func main() { fmt.Println(uuid.New()) }
EOF
(cd "$work/gomod" && GOMODCACHE="$work/modcache" GOFLAGS=-mod=mod go mod download github.com/google/uuid && GOMODCACHE="$work/modcache" go mod tidy) >/dev/null

# Not as root: graphlume refuses root without --allow-root, and the proof is of
# the binary as a user runs it. The same unprivileged user as the full image;
# /out is opened to it.
chmod 0777 "$work/out"
docker run --rm --network none --platform "linux/$arch" --user 65532:65532 ${docker_args[@]+"${docker_args[@]}"} \
  -e ZERO_EGRESS_INSIDE=1 \
  -v "$root/scripts/verify-zero-egress.sh:/verify.sh:ro" \
  -v "$root/fixtures:/fixtures:ro" \
  -v "$work/gl:/gl:ro" \
  -v "$work/assets:/assets:ro" \
  -v "$work/gomod:/gomod:ro" \
  -v "$work/modcache:/modcache:ro" \
  -v "$work/out:/out" \
  "$image" bash /verify.sh || rc=$?
finish
