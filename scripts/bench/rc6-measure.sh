#!/usr/bin/env bash
#
# rc6-measure.sh — root cause 6: does enrichment lose compiler proof to
# contention for the index lock?
#
# Usage:
#   scripts/bench/rc6-measure.sh <graphlume-binary> <clone> <file> <out-dir> [reps] [interval]
#
# <clone> must be a throwaway git clone with at least one compiler indexer
# installed: this script deletes its .graphlume, appends newlines to <file>
# (relative to the clone) and puts it back with `git checkout` at the end.
# Three conditions, [reps] times each (default 3):
#   A  quiet: index, then enrichment in the foreground, nothing else running
#   B  load:  the same while a loop appends to <file> and runs `index` every 5 s
#   C  load, with GRAPHLUME_ENRICH_LOCK_RETRIES=1000 (an unbounded wait)
# While enrichment runs, `doctor --baseline` samples coverage every
# [interval] seconds (default 30) into <out-dir>/<cond>-<rep>-<seq>.json.
# Then rc6verdict prints the decision.

set -euo pipefail
if [ "$#" -lt 4 ]; then
  sed -n '3,19p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)
file=$3
mkdir -p "$4"
out=$(cd -- "$4" && pwd)
reps=${5:-3}
interval=${6:-30}
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo"
[ -f "$file" ] || { echo "rc6-measure.sh: $file is not a file in $repo" >&2; exit 1; }
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "rc6-measure.sh: $repo has uncommitted changes; use a clone made for this" >&2
  exit 1
fi
scratch=$(mktemp -d)
loader=""
restore() {
  [ -n "$loader" ] && kill "$loader" 2>/dev/null || true
  git checkout -q -- "$file" || true
  rm -rf "$scratch"
}
trap restore EXIT
export GRAPHLUME_CONFIG_HOME="$scratch/config"

sample() { # <label>
  "$bin" doctor --baseline --baseline-label "$1" --baseline-out "$out/$1.json" \
    --baseline-sections coverage,enrich >/dev/null 2>&1 || echo "sample $1 failed" >&2
}

load() {
  while true; do
    printf '\n' >>"$file"
    "$bin" index >/dev/null 2>&1 || true
    sleep 5
  done
}

for cond in A B C; do
  for rep in $(seq 1 "$reps"); do
    rm -rf .graphlume
    git checkout -q -- "$file"
    "$bin" init -q >/dev/null
    "$bin" index >/dev/null
    "$bin" resolve >/dev/null 2>&1 || true   # heuristic graph; enrichment below is the measured part
    [ "$cond" != A ] && { load & loader=$!; }
    if [ "$cond" = C ]; then export GRAPHLUME_ENRICH_LOCK_RETRIES=1000; else unset GRAPHLUME_ENRICH_LOCK_RETRIES; fi
    "$bin" enrich >"$scratch/enrich.out" 2>&1 &
    enricher=$!
    seq=0
    while kill -0 "$enricher" 2>/dev/null; do
      seq=$((seq + 1)); sample "$(printf '%s-%s-%03d' "$cond" "$rep" "$seq")"
      sleep "$interval"
    done
    wait "$enricher" || echo "enrich exited non-zero in $cond-$rep (see the samples)" >&2
    seq=$((seq + 1)); sample "$(printf '%s-%s-%03d' "$cond" "$rep" "$seq")"
    if [ -n "$loader" ]; then kill "$loader" 2>/dev/null || true; wait "$loader" 2>/dev/null || true; loader=""; fi
    echo "$cond-$rep: $seq samples"
  done
done
unset GRAPHLUME_ENRICH_LOCK_RETRIES
(cd "$here" && go run ./internal/baseline/rc6verdict "$out")
