#!/usr/bin/env bash
#
# run-deterministic.sh — the deterministic track of graphlume-bench.
#
# Usage:
#   bench/run-deterministic.sh <graphlume-binary> <work-dir>
#
# For every repository in scripts/bench/calibrate/corpus.json (public GitHub URLs only, each
# pinned to a sha): clone, then time init, index and resolve, then measure
# warm MCP latency per tool with scripts/bench/mcp-latency. Writes
# <work-dir>/deterministic.jsonl (one line per step, from measure.py) and
# <work-dir>/latency-<repo>.json. Every row is kept, including failures and
# slow repositories: a step that fails is a row with its exit code.
#
# HOME and GRAPHLUME_CONFIG_HOME point into <work-dir>. No model runs here.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '3,16p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi

bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
mkdir -p "$2"
work=$(cd -- "$2" && pwd)
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/.." && pwd)
out=$work/deterministic.jsonl
export HOME=$work/home GRAPHLUME_CONFIG_HOME=$work/config
mkdir -p "$HOME" "$GRAPHLUME_CONFIG_HOME" "$work/repos"
: >"$out"

echo "binary: $("$bin" version)"
while IFS=$'\t' read -r name url sha; do
  case $url in
    https://github.com/*) ;;
    *) echo "refusing $name: only public GitHub URLs are benchmarked" >&2; exit 1 ;;
  esac
  dir=$work/repos/$name
  [ -d "$dir/.git" ] || git clone --quiet "$url" "$dir"
  git -C "$dir" checkout --quiet --detach "$sha"
  rm -rf "$dir/.graphlume"
  (
    cd "$dir"
    python3 "$here/measure.py" "$name" init -- "$bin" init -q >>"$out" || true
    python3 "$here/measure.py" "$name" index -- "$bin" index >>"$out" || true
    python3 "$here/measure.py" "$name" resolve -- "$bin" resolve >>"$out" || true
    python3 "$here/measure.py" "$name" noop-index -- "$bin" index >>"$out" || true
  )
  (cd "$root" && go run ./scripts/bench/mcp-latency -bin "$bin" -project "$dir" -n 200 -warmup 20 -cold 10 \
    >"$work/latency-$name.json") || echo "{\"repo\": \"$name\", \"step\": \"mcp-latency\", \"exit\": 1}" >>"$out"
done < <(python3 -c 'import json,sys
for r in json.load(open(sys.argv[1]))["repos"]:
    print(r["name"], r["url"], r["sha"], sep="\t")' "$root/scripts/bench/calibrate/corpus.json")
echo "rows: $(wc -l <"$out") in $out"
