#!/usr/bin/env bash
#
# multirepo.sh — full index, one-file updates and index size over a list of repositories.
#
# Usage:
#   scripts/bench/multirepo.sh [--bin <graphlume>] [--edits N] [--out <dir>] <repos.txt>
#
# <repos.txt> lists one local git repository per line, optionally followed by
# the file (relative to the repository) the update runs edit. Blank lines and
# lines starting with # are skipped. Without a file, the first tracked source
# file is edited.
#
# The listed repositories are never touched: each is copied into a scratch
# directory, and GraphLume runs there with a scratch HOME and offline.
#
# Per repository it records:
#   - full index: `init -q`, then `index --full`; wall time and peak RSS
#   - one-file update: N times (default 20), append one definition to the
#     file and run `index`; p50 and p95 wall time (nearest rank) and peak RSS
#   - the size of .graphlume/index.db afterwards
#
# It prints a table and writes <out>/bench-<YYYY-MM-DD>.json (default <out>:
# bench/results). The JSON names each repository by its directory name only.
#
# --bin defaults to `graphlume` on PATH. Wall time and peak memory come from
# /usr/bin/time (-l on macOS, -v on Linux).

set -euo pipefail
trap 'echo "multirepo.sh: line $LINENO failed" >&2' ERR

usage() {
  sed -n '3,26p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
}

bin=graphlume
edits=20
out=bench/results
list=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --bin) bin=${2:?}; shift 2 ;;
    --edits) edits=${2:?}; shift 2 ;;
    --out) out=${2:?}; shift 2 ;;
    -h|--help) usage ;;
    -*) echo "multirepo.sh: unknown flag $1" >&2; usage ;;
    *) [ -z "$list" ] || usage; list=$1; shift ;;
  esac
done
[ -n "$list" ] || usage
[ -f "$list" ] || { echo "multirepo.sh: $list is not a file" >&2; exit 2; }
case "$edits" in ''|*[!0-9]*|0) echo "multirepo.sh: --edits must be a positive integer" >&2; exit 2 ;; esac

if [[ "$bin" == */* ]]; then
  bin=$(cd -- "$(dirname -- "$bin")" && pwd)/$(basename -- "$bin")
else
  bin=$(command -v "$bin") || { echo "multirepo.sh: $bin is not on PATH" >&2; exit 2; }
fi
mkdir -p "$out"
out=$(cd -- "$out" && pwd)

if [ "$(uname)" = Darwin ]; then time_flag=-l; else time_flag=-v; fi

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$scratch/home"
export HOME=$scratch/home GRAPHLUME_OFFLINE=1 GRAPHLUME_NO_UPDATE_CHECK=1

now_ms() { perl -MTime::HiRes=time -e 'printf "%d\n", time * 1000'; }

# timed <command...> — run it, set $ms (wall) and $rss (peak MB). Fails loudly.
timed() {
  local t0 t1
  t0=$(now_ms)
  /usr/bin/time "$time_flag" "$@" >"$scratch/out" 2>"$scratch/err" || {
    cat "$scratch/out" "$scratch/err" >&2
    echo "multirepo.sh: '$*' failed in $(pwd)" >&2
    exit 1
  }
  t1=$(now_ms)
  ms=$((t1 - t0))
  # macOS prints bytes, Linux prints kilobytes.
  rss=$(awk '/maximum resident set size/ { printf "%.0f", $1 / 1048576; exit }
             /Maximum resident set size/ { printf "%.0f", $NF / 1024; exit }' "$scratch/err")
  rss=${rss:-0}
}

# edit <file> <n> — append one new definition.
edit() {
  local f=$1 n=$2
  case "$f" in
    *.ts|*.tsx|*.js|*.jsx|*.mjs) printf '\nexport function benchProbe%s() { return %s; }\n' "$n" "$n" >>"$f" ;;
    *.py)                        printf '\n\ndef bench_probe_%s():\n    return %s\n' "$n" "$n" >>"$f" ;;
    *.go)                        printf '\nfunc benchProbe%s() int { return %s }\n' "$n" "$n" >>"$f" ;;
    *.rb|*.sh)                   printf '\n# bench probe %s\n' "$n" >>"$f" ;;
    *)                           printf '\n// bench probe %s\n' "$n" >>"$f" ;;
  esac
}

# pct <p> — nearest-rank percentile of the numbers on stdin.
pct() {
  sort -n | awk -v p="$1" '{ v[NR] = $1 } END { r = int((p * NR + 99) / 100); if (r < 1) r = 1; print v[r] }'
}

rows=$scratch/rows.jsonl
: >"$rows"
printf '%-12s %6s %8s %8s %8s %8s %8s %8s\n' repo files full_s full_MB update_p50_ms update_p95_ms upd_MB db_MB
while read -r src file _; do
  case "$src" in ''|'#'*) continue ;; esac
  [ -d "$src/.git" ] || { echo "multirepo.sh: $src is not a git repository" >&2; exit 1; }
  name=$(basename -- "$src")
  work=$scratch/repos/$name
  mkdir -p "$scratch/repos"
  rm -rf "$work"
  cp -R "$src" "$work"
  rm -rf "$work/.graphlume"
  cd "$work"
  if [ -z "${file:-}" ]; then
    file=$(git ls-files '*.go' '*.java' '*.kt' '*.cs' '*.ts' '*.tsx' '*.js' '*.py' '*.rb' '*.rs' | sed -n 1p)
  fi
  [ -n "$file" ] && [ -f "$file" ] || { echo "multirepo.sh: no file to edit in $name" >&2; exit 1; }
  nfiles=$(git ls-files | wc -l | tr -d ' ')

  "$bin" init -q </dev/null >/dev/null 2>&1 || { echo "multirepo.sh: init failed in $name" >&2; exit 1; }
  timed "$bin" index --full
  full_ms=$ms full_rss=$rss

  : >"$scratch/upd"
  upd_rss=0
  for i in $(seq 1 "$edits"); do
    edit "$file" "$i"
    timed "$bin" index
    echo "$ms" >>"$scratch/upd"
    [ "$rss" -gt "$upd_rss" ] && upd_rss=$rss
  done
  p50=$(pct 50 <"$scratch/upd")
  p95=$(pct 95 <"$scratch/upd")
  db_bytes=$(wc -c <.graphlume/index.db | tr -d ' ')
  db_mb=$(awk -v b="$db_bytes" 'BEGIN { printf "%.1f", b / 1048576 }')
  full_s=$(awk -v m="$full_ms" 'BEGIN { printf "%.2f", m / 1000 }')
  ext=${file##*.}

  printf '%-12s %6s %8s %8s %8s %8s %8s %8s\n' "$name" "$nfiles" "$full_s" "$full_rss" "$p50" "$p95" "$upd_rss" "$db_mb"
  printf '{"repo":"%s","files":%s,"edit_ext":"%s","full_index_s":%s,"full_index_rss_mb":%s,"update_p50_ms":%s,"update_p95_ms":%s,"update_rss_mb":%s,"update_ms":[%s],"index_db_bytes":%s,"index_db_mb":%s}\n' \
    "$name" "$nfiles" "$ext" "$full_s" "$full_rss" "$p50" "$p95" "$upd_rss" "$(paste -sd, "$scratch/upd")" "$db_bytes" "$db_mb" >>"$rows"
  cd "$scratch"
  rm -rf "$work"
  file=
done <"$list"

date=$(date +%Y-%m-%d)
dest=$out/bench-$date.json
version=$("$bin" version 2>/dev/null | sed -n 1p | sed 's/"/\\"/g')
{
  printf '{"date":"%s","binary":"%s","os":"%s","arch":"%s","edits":%s,"repos":[' \
    "$date" "$version" "$(uname -s)" "$(uname -m)" "$edits"
  paste -sd, "$rows"
  printf ']}\n'
} >"$dest"
echo "wrote $dest"
