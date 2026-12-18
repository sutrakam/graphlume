#!/bin/sh
# Sets up the competitive benchmark under $BENCH_ROOT (default
# /tmp/graphlume-competitive-bench): pinned clones of the five corpus
# repositories, GraphLume built from this checkout, the go/types oracle, the
# compilers the TypeScript and Python oracles ask, and the five competitor
# tools in isolated prefixes. Nothing is written to the
# GraphLume working tree or to the real home directory.
#
# Versions are pinned to the ones the last report measured. To benchmark newer
# releases, change them here and say so in the report.
set -eu

R=${BENCH_ROOT:-/tmp/graphlume-competitive-bench}
T=$R/tools
HERE=$(cd "$(dirname "$0")/../.." && pwd)
ARCH=$(uname -m)   # arm64 or x86_64
mkdir -p "$R/bin" "$R/repos" "$T/dl" "$R/results" "$R/logs" "$R/home" "$T/cbm" "$T/codegraph" "$T/uv" "$T/gitnexus"

# GraphLume and the oracle, built for the machine's own architecture. A Go
# toolchain of another architecture (an amd64 Go on Apple Silicon) would
# otherwise produce a binary that runs under emulation.
GOARCH_NATIVE=$([ "$ARCH" = arm64 ] || [ "$ARCH" = aarch64 ] && echo arm64 || echo amd64)
(cd "$HERE" && CGO_ENABLED=0 GOARCH=$GOARCH_NATIVE go build -o "$R/bin/graphlume" ./cmd/graphlume)
(cd "$HERE" && CGO_ENABLED=0 GOARCH=$GOARCH_NATIVE go build -o "$R/bin/oracle" ./scripts/bench-competitive/oracle)

# Corpus: shallow clones, each pinned to the commit the last report used.
clone() { # name url sha
    [ -d "$R/repos/$1" ] || git clone -q --depth=200 "$2" "$R/repos/$1"
    if ! git -C "$R/repos/$1" checkout -q "$3" 2>/dev/null; then
        echo "note: $1 is at $(git -C "$R/repos/$1" rev-parse HEAD); $3 is outside the shallow clone" >&2
    fi
    printf '%s %s %s files\n' "$1" "$(git -C "$R/repos/$1" rev-parse HEAD)" "$(git -C "$R/repos/$1" ls-files | wc -l | tr -d ' ')"
}
{
    clone gitleaks https://github.com/gitleaks/gitleaks 5f6ec56cfa6f8c67648d863582c7ae2f206d5c1c
    clone prometheus https://github.com/prometheus/prometheus e4a0707fa516e4a9f7d59ac6f5d167827ef6a86e
    clone fastapi https://github.com/fastapi/fastapi be154114d8e42cb8700f6da5e674581ee45acca0
    clone trpc https://github.com/trpc/trpc 933338b6684c2ac1de55672384d5d0d507ee5089
    clone opentelemetry-demo https://github.com/open-telemetry/opentelemetry-demo 64e6e8d48ea10d91f2e221d62b727f0c74440ef8
} | tee "$R/results/repos.txt"

fetch() { curl -fsSL --retry 2 -o "$2" "$1"; }
check() { # file sums-file name-in-sums
    want=$(grep " $3\$" "$2" | head -1 | cut -d' ' -f1)
    got=$(shasum -a 256 "$1" | cut -d' ' -f1)
    [ -n "$want" ] && [ "$want" = "$got" ] || { echo "checksum mismatch for $3" >&2; exit 1; }
}
case "$(uname -s)-$ARCH" in
    Darwin-arm64) CBM=darwin-arm64; CG=aarch64-apple-darwin; UV=aarch64-apple-darwin ;;
    Darwin-x86_64) CBM=darwin-amd64; CG=x86_64-apple-darwin; UV=x86_64-apple-darwin ;;
    Linux-x86_64) CBM=linux-amd64; CG=x86_64-unknown-linux-musl; UV=x86_64-unknown-linux-gnu ;;
    Linux-aarch64) CBM=linux-arm64; CG=aarch64-unknown-linux-musl; UV=aarch64-unknown-linux-gnu ;;
    *) echo "unsupported platform" >&2; exit 1 ;;
esac

# 1. codebase-memory-mcp v0.13.0 (native binary, checksum verified)
fetch "https://github.com/DeusData/codebase-memory-mcp/releases/download/v0.13.0/codebase-memory-mcp-$CBM.tar.gz" "$T/dl/cbm.tgz"
fetch "https://github.com/DeusData/codebase-memory-mcp/releases/download/v0.13.0/checksums.txt" "$T/dl/cbm.sums"
check "$T/dl/cbm.tgz" "$T/dl/cbm.sums" "codebase-memory-mcp-$CBM.tar.gz"
tar -xzf "$T/dl/cbm.tgz" -C "$T/cbm"

# 2. codegraph-rust v0.57.1 (native binary, checksum verified)
fetch "https://github.com/sunerpy/codegraph-rust/releases/download/v0.57.1/codegraph-0.57.1-$CG.tar.gz" "$T/dl/cg.tgz"
fetch "https://github.com/sunerpy/codegraph-rust/releases/download/v0.57.1/SHA256SUMS" "$T/dl/cg.sums"
check "$T/dl/cg.tgz" "$T/dl/cg.sums" "codegraph-0.57.1-$CG.tar.gz"
tar -xzf "$T/dl/cg.tgz" -C "$T/codegraph"

# uv, for the two Python tools, with its own Python and caches under $T
fetch "https://github.com/astral-sh/uv/releases/latest/download/uv-$UV.tar.gz" "$T/dl/uv.tgz"
tar -xzf "$T/dl/uv.tgz" -C "$T/uv" --strip-components=1
export UV_TOOL_DIR=$T/uvtools UV_TOOL_BIN_DIR=$T/uvbin UV_PYTHON_INSTALL_DIR=$T/uvpython UV_CACHE_DIR=$T/uvcache UV_NO_CONFIG=1

# 3. GitNexus 1.6.12 (isolated npm prefix). Licence: PolyForm-Noncommercial-1.0.0.
(cd "$T/gitnexus" && npm install --prefix . --no-audit --no-fund --cache "$T/npmcache" gitnexus@1.6.12 >"$R/logs/install-gitnexus.log" 2>&1) \
    || echo "gitnexus: install failed, see $R/logs/install-gitnexus.log" >&2
# 4. graphify 0.9.130 (PyPI name graphifyy; the mcp extra is needed for graphify-mcp)
"$T/uv/uv" tool install --force --python 3.12 'graphifyy[mcp]==0.9.130' >"$R/logs/install-graphify.log" 2>&1 \
    || echo "graphify: install failed, see $R/logs/install-graphify.log" >&2
# 5. repowise 0.64.1
"$T/uv/uv" tool install --force --python 3.12 repowise==0.64.1 >"$R/logs/install-repowise.log" 2>&1 \
    || echo "repowise: install failed, see $R/logs/install-repowise.log" >&2

# The TypeScript and Python oracles ask a compiler, so each needs one: the
# typescript package, pyright, and an environment holding fastapi's own
# dependencies, without which pyright cannot bind a call on a value one of
# them returns. pnpm is what `bench.py oracle` installs trpc's dependencies
# with, into its own copy of the repository. Versions are the ones the last
# oracle run used.
mkdir -p "$T/ts-oracle" "$T/py-oracle" "$T/pnpm" "$R/venvs"
(cd "$T/ts-oracle" && npm install --prefix . --no-audit --no-fund --cache "$T/npmcache" typescript@5.9.3 >"$R/logs/install-ts-oracle.log" 2>&1) \
    || echo "typescript: install failed, see $R/logs/install-ts-oracle.log" >&2
(cd "$T/py-oracle" && npm install --prefix . --no-audit --no-fund --cache "$T/npmcache" pyright@1.1.414 >"$R/logs/install-py-oracle.log" 2>&1) \
    || echo "pyright: install failed, see $R/logs/install-py-oracle.log" >&2
(cd "$T/pnpm" && npm install --prefix . --no-audit --no-fund --cache "$T/npmcache" pnpm@12.4.1 >"$R/logs/install-pnpm.log" 2>&1) \
    || echo "pnpm: install failed, see $R/logs/install-pnpm.log" >&2
{ "$T/uv/uv" venv --python 3.12 "$R/venvs/py-oracle" && "$T/uv/uv" pip install --python "$R/venvs/py-oracle/bin/python" \
    starlette==1.10.0 anyio==4.16.0 pydantic==2.14.4 typing-extensions==4.16.0 typing-inspection==0.4.5 \
    annotated-doc==0.0.7 opentelemetry-api==1.46.2 httpx==0.29.0 pytest==9.2.0 sqlmodel==0.0.51; } >>"$R/logs/install-py-oracle.log" 2>&1 \
    || echo "py-oracle environment: install failed, see $R/logs/install-py-oracle.log" >&2

[ "$(uname -s)" = Darwin ] && xattr -dr com.apple.quarantine "$T/cbm" "$T/codegraph" "$T/uv" 2>/dev/null || true

{
    uname -a
    [ "$(uname -s)" = Darwin ] && { sysctl -n machdep.cpu.brand_string hw.physicalcpu hw.logicalcpu hw.memsize; sw_vers; }
    go version; node --version; python3 --version; rustc --version 2>/dev/null || true
    "$T/uv/uv" --version
    "$T/cbm/codebase-memory-mcp" --version
    "$T/codegraph/codegraph" --version
    "$T/gitnexus/node_modules/.bin/gitnexus" --version
    "$T/uvbin/graphify" --version
    "$T/uvbin/repowise" --version
    file "$R/bin/graphlume"
} 2>&1 | tee "$R/results/machine.txt"
