#!/usr/bin/env bash
#
# baseline.sh — take a W0 baseline of one repository.
#
# Usage:
#   scripts/bench/baseline.sh <graphlume-binary> <clone> <out-dir> [label]
#
# <clone> must be a throwaway git clone: this script deletes its .graphlume.
# It runs init, a cold index and resolve with --trace-file and
# GRAPHLUME_TXSTATS, then `doctor --baseline` over the result, and writes
# <out-dir>/<label>.json. Nothing outside <clone> and <out-dir> is written;
# GRAPHLUME_CONFIG_HOME points at a temp directory.

set -euo pipefail
if [ "$#" -lt 3 ]; then
  sed -n '3,13p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)
mkdir -p "$3"
out=$(cd -- "$3" && pwd)
label=${4:-$(basename "$repo")}
cd "$repo"
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "baseline.sh: $repo has uncommitted changes; use a clone made for this" >&2
  exit 1
fi
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export GRAPHLUME_CONFIG_HOME="$scratch/config"
export GRAPHLUME_TXSTATS="$scratch/tx.jsonl"
rm -rf .graphlume
"$bin" init -q >/dev/null
"$bin" index --trace-file "$scratch/index.trace.json" >/dev/null
"$bin" resolve --foreground --trace-file "$scratch/resolve.trace.json" >/dev/null
unset GRAPHLUME_TXSTATS
"$bin" doctor --baseline --baseline-label "$label" --baseline-out "$out/$label.json" \
  --trace-in "$scratch/index.trace.json" --txstats "$scratch/tx.jsonl" \
  --baseline-sections disk,rows,tx,phases,enrich,coverage
"$bin" doctor --baseline --baseline-label "$label-resolve" --baseline-out "$out/$label-resolve.json" \
  --trace-in "$scratch/resolve.trace.json" --baseline-sections phases
echo "wrote $out/$label.json and $out/$label-resolve.json"
