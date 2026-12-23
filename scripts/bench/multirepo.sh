#!/usr/bin/env bash
#
# multirepo.sh — full index, one-file updates and index size over a list of repositories.
#
# Usage:
#   scripts/bench/multirepo.sh [--bin <graphlume>] [--edits N] [--out <dir>] <repos.txt>
#
# <repos.txt> lists one local git repository (or git worktree) per line,
# absolute or relative to the directory the script is run from, optionally
# followed by the file the update runs edit, relative to the repository,
# with no `..` and not absolute. Blank lines and lines starting with # are
# skipped. Without a file, the first tracked source file is edited.
#
# The listed repositories are never touched: each is copied into a scratch
# directory (a worktree's git data is copied with it), and GraphLume runs
# there with a scratch HOME and offline.
#
# Per repository it records:
#   - full index: `init -q`, then `index --full`; wall time and peak RSS
#   - one-file update: N times (default 20), append to the file and run
#     `index`; p50 and p95 wall time (nearest rank) and peak RSS. The append
#     is a new top-level definition for .go .ts .tsx .js .jsx .mjs .py .java
#     .kt .cs .rs .rb .sh .c .h .cc .cpp .swift, and a comment for any other
#     extension; the JSON records which as edit_kind.
#   - the size of .graphlume/index.db afterwards
#
# It prints a table and writes <out>/bench-<YYYY-MM-DD>.json (default <out>:
# multirepo-results). The JSON names each repository by its directory name only
# (a repeated name gets -2, -3, ...).
#
# --bin defaults to `graphlume` on PATH. It must be built for this machine's
# CPU: a binary whose `version` names another arch (run under emulation) is
# refused. Wall time and peak memory come from /usr/bin/time (-l on macOS,
# -v on Linux).

set -euo pipefail
trap 'echo "multirepo.sh: line $LINENO failed" >&2' ERR

usage() {
  sed -n '3,34p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
}

bin=graphlume
edits=20
out=multirepo-results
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

# norm_arch <arch> — one name per CPU, whichever tool reported it.
norm_arch() {
  case "$1" in
    amd64|x86_64) echo x86_64 ;;
    arm64|aarch64) echo arm64 ;;
    *) echo "$1" ;;
  esac
}
# The hardware's arch: on macOS uname -m says x86_64 inside a translated shell.
if [ "$(uname)" = Darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then
  host_arch=arm64
else
  host_arch=$(norm_arch "$(uname -m)")
fi
version=$("$bin" version 2>/dev/null | sed -n 1p) || true
# `graphlume version` ends its first line with (..., <os>/<arch>).
bin_arch=$(printf '%s\n' "$version" | sed -n 's|.*[(,][^()]*/\([A-Za-z0-9_]*\))[[:space:]]*$|\1|p')
if [ -n "$bin_arch" ]; then
  bin_arch=$(norm_arch "$bin_arch")
  if [ "$bin_arch" != "$host_arch" ]; then
    echo "multirepo.sh: $bin is built for $bin_arch but this machine is $host_arch; build it natively (GOARCH=$( [ "$host_arch" = x86_64 ] && echo amd64 || echo "$host_arch" ))" >&2
    exit 2
  fi
else
  bin_arch=unknown
  echo "multirepo.sh: warning: cannot tell which arch $bin is built for" >&2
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

# edit_kind <file> — definition when edit appends one for its language, else comment.
edit_kind() {
  case "$1" in
    *.ts|*.tsx|*.js|*.jsx|*.mjs|*.py|*.go|*.java|*.kt|*.cs|*.rs|*.rb|*.sh|*.c|*.h|*.cc|*.cpp|*.swift) echo definition ;;
    *) echo comment ;;
  esac
}

# edit <file> <n> — append one new top-level definition (a comment where the
# language has none here; see edit_kind).
edit() {
  local f=$1 n=$2
  case "$f" in
    *.ts|*.tsx|*.js|*.jsx|*.mjs) printf '\nexport function benchProbe%s() { return %s; }\n' "$n" "$n" >>"$f" ;;
    *.py)                        printf '\n\ndef bench_probe_%s():\n    return %s\n' "$n" "$n" >>"$f" ;;
    *.go)                        printf '\nfunc benchProbe%s() int { return %s }\n' "$n" "$n" >>"$f" ;;
    *.java|*.cs)                 printf '\nclass BenchProbe%s { int probe() { return %s; } }\n' "$n" "$n" >>"$f" ;;
    *.kt)                        printf '\nfun benchProbe%s(): Int = %s\n' "$n" "$n" >>"$f" ;;
    *.rs)                        printf '\nfn bench_probe_%s() -> i32 { %s }\n' "$n" "$n" >>"$f" ;;
    *.rb)                        printf '\ndef bench_probe_%s\n  %s\nend\n' "$n" "$n" >>"$f" ;;
    *.sh)                        printf '\nbench_probe_%s() { echo %s; }\n' "$n" "$n" >>"$f" ;;
    *.c|*.h|*.cc|*.cpp)          printf '\nint bench_probe_%s(void) { return %s; }\n' "$n" "$n" >>"$f" ;;
    *.swift)                     printf '\nfunc benchProbe%s() -> Int { %s }\n' "$n" "$n" >>"$f" ;;
    *)                           printf '\n// bench probe %s\n' "$n" >>"$f" ;;
  esac
}

# copy_repo <src> <dest> — copy a repository; for a worktree, whose .git is a
# file pointing into another repository, also copy that git data and make the
# copy a standalone repository, so git in the copy never writes to the source.
copy_repo() {
  local src=$1 dest=$2 common gitdir
  cp -R "$src" "$dest"
  [ -f "$src/.git" ] || return 0
  common=$(git -C "$src" rev-parse --path-format=absolute --git-common-dir)
  gitdir=$(git -C "$src" rev-parse --absolute-git-dir)
  rm -f "$dest/.git"
  cp -R "$common" "$dest/.git"
  rm -rf "$dest/.git/worktrees"
  cp "$gitdir/HEAD" "$dest/.git/HEAD"
  [ ! -f "$gitdir/index" ] || cp "$gitdir/index" "$dest/.git/index"
  git -C "$dest" config core.bare false
}

# inside_copy <file> — the edit file is relative, has no .. and resolves
# (symlinks included) to a regular file inside the current scratch copy.
inside_copy() {
  local f=$1 dir
  case "$f" in /*|..|../*|*/..|*/../*) return 1 ;; esac
  [ -f "$f" ] && [ ! -L "$f" ] || return 1
  dir=$(cd -- "$(dirname -- "$f")" && pwd -P) || return 1
  case "$dir/" in "$(pwd -P)/"*) return 0 ;; esac
  return 1
}

# pct <p> — nearest-rank percentile of the numbers on stdin.
pct() {
  sort -n | awk -v p="$1" '{ v[NR] = $1 } END { r = int((p * NR + 99) / 100); if (r < 1) r = 1; print v[r] }'
}

rows=$scratch/rows.jsonl
: >"$rows"
printf '%-12s %6s %8s %8s %8s %8s %8s %8s\n' repo files full_s full_MB update_p50_ms update_p95_ms upd_MB db_MB
# Relative repository paths are read against the directory the script was
# started in; the loop below cds into each scratch copy.
start=$(pwd)
while read -r src file _; do
  case "$src" in ''|'#'*) continue ;; /*) ;; *) src=$start/$src ;; esac
  [ -e "$src/.git" ] && git -C "$src" rev-parse --git-dir >/dev/null 2>&1 ||
    { echo "multirepo.sh: $src is not a git repository" >&2; exit 1; }
  base=$(basename -- "$src")
  name=$base k=1
  while grep -qx -- "$name" "$scratch/names" 2>/dev/null; do k=$((k + 1)); name=$base-$k; done
  echo "$name" >>"$scratch/names"
  work=$scratch/repos/$name
  mkdir -p "$scratch/repos"
  rm -rf "$work"
  copy_repo "$src" "$work"
  rm -rf "$work/.graphlume"
  cd "$work"
  if [ -z "${file:-}" ]; then
    file=$(git ls-files '*.go' '*.java' '*.kt' '*.cs' '*.ts' '*.tsx' '*.js' '*.py' '*.rb' '*.rs' | sed -n 1p)
  fi
  [ -n "$file" ] || { echo "multirepo.sh: no file to edit in $name" >&2; exit 1; }
  inside_copy "$file" || { echo "multirepo.sh: $file is not a regular file inside $src (relative, no ..)" >&2; exit 1; }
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
  kind=$(edit_kind "$file")

  printf '%-12s %6s %8s %8s %8s %8s %8s %8s\n' "$name" "$nfiles" "$full_s" "$full_rss" "$p50" "$p95" "$upd_rss" "$db_mb"
  printf '{"repo":"%s","files":%s,"edit_ext":"%s","edit_kind":"%s","full_index_s":%s,"full_index_rss_mb":%s,"update_p50_ms":%s,"update_p95_ms":%s,"update_rss_mb":%s,"update_ms":[%s],"index_db_bytes":%s,"index_db_mb":%s}\n' \
    "$name" "$nfiles" "$ext" "$kind" "$full_s" "$full_rss" "$p50" "$p95" "$upd_rss" "$(paste -sd, "$scratch/upd")" "$db_bytes" "$db_mb" >>"$rows"
  cd "$scratch"
  rm -rf "$work"
  file=
done <"$list"

date=$(date +%Y-%m-%d)
dest=$out/bench-$date.json
version=$(printf '%s' "$version" | sed 's/\\/\\\\/g; s/"/\\"/g')
{
  printf '{"date":"%s","binary":"%s","binary_arch":"%s","os":"%s","host_arch":"%s","edits":%s,"repos":[' \
    "$date" "$version" "$bin_arch" "$(uname -s)" "$host_arch" "$edits"
  paste -sd, "$rows"
  printf ']}\n'
} >"$dest"
echo "wrote $dest"
