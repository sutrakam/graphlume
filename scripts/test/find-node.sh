#!/bin/sh
# Prints the path of the Node the portal browser tests run with, or exits 1.
# Order: GRAPHLUME_NODE; GraphLume's toolchain pack or cache (node@*/bin/node);
# a pinned local install at .tools/node; then node on PATH.
set -u

root=$(cd "$(dirname "$0")/../.." && pwd)

usable() { [ -n "$1" ] && [ -x "$1" ]; }

if usable "${GRAPHLUME_NODE:-}"; then
  echo "$GRAPHLUME_NODE"
  exit 0
fi

dirs=""
[ -n "${GRAPHLUME_TOOLCHAIN_DIR:-}" ] && dirs="$GRAPHLUME_TOOLCHAIN_DIR"
dirs="$dirs /usr/local/share/graphlume/toolchains"
if [ -n "${HOME:-}" ]; then
  dirs="$dirs ${XDG_CACHE_HOME:-$HOME/.cache}/graphlume/toolchains $HOME/Library/Caches/graphlume/toolchains"
fi
for d in $dirs; do
  for n in $(ls -d "$d"/node@*/bin/node 2>/dev/null | sort -r); do
    if usable "$n"; then
      echo "$n"
      exit 0
    fi
  done
done

if usable "$root/.tools/node/bin/node"; then
  echo "$root/.tools/node/bin/node"
  exit 0
fi

if n=$(command -v node 2>/dev/null) && usable "$n"; then
  echo "$n"
  exit 0
fi

echo "portal browser tests not run: no Node (set GRAPHLUME_NODE, install the toolchain pack with install.sh --full, or put a Node 22 under .tools/node)" >&2
exit 1
