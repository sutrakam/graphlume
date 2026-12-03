#!/bin/sh
# Measures the opt-in storage switches (W2 tasks 16 and 17) on a repository you
# name, with a throwaway user-config home and a throwaway copy of the index
# directory: nothing under your real GRAPHLUME_CONFIG_HOME or .graphlume is
# read or written.
#
#   scripts/storage/measure-storage-switches.sh <graphlume-binary> <repo-dir> [bulk_checkpoint|publish]
#
# bulk_checkpoint: a first build with storage.bulk_checkpoint auto, then deferred;
#                  prints wall time and the largest -wal size sampled each 100 ms.
# publish:         a second full index (index --full) with storage.publish atomic, then flip;
#                  prints wall time and the longest single stall a concurrent
#                  reader saw while the publish ran.
set -eu
bin=$1 repo=$2 what=${3:-bulk_checkpoint}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
size() { stat -f %z "$1" 2>/dev/null || stat -c %s "$1" 2>/dev/null || echo 0; }
now() { python3 -c 'import time; print(time.time())'; }

run_mode() { # key mode first
  key=$1 mode=$2 first=$3
  export GRAPHLUME_CONFIG_HOME=$tmp/cfg-$key-$mode
  mkdir -p "$GRAPHLUME_CONFIG_HOME"
  printf 'storage:\n  %s: %s\n' "$key" "$mode" > "$GRAPHLUME_CONFIG_HOME/config.yml"
  work=$tmp/work-$key-$mode
  rm -rf "$work"; mkdir -p "$work"
  cp -R "$repo"/. "$work"/ 2>/dev/null || true
  rm -rf "$work/.graphlume"
  (cd "$work" && "$bin" init >/dev/null 2>&1)
  db=$work/.graphlume/index.db
  if [ "$first" = no ]; then (cd "$work" && "$bin" index --quiet >/dev/null 2>&1); fi
  peak=0 stall=0
  t0=$(now)
  extra=
  [ "$first" = no ] && extra=--full
  (cd "$work" && "$bin" index --quiet $extra >/dev/null 2>&1) &
  pid=$!
  last=$(now)
  while kill -0 "$pid" 2>/dev/null; do
    s=$(size "$db-wal"); [ "$s" -gt "$peak" ] && peak=$s
    if [ "$what" = publish ]; then
      a=$(now)
      (cd "$work" && "$bin" status >/dev/null 2>&1) || true
      b=$(now)
      stall=$(python3 -c "print(max($stall, $b - $a))")
    fi
    sleep 0.1
  done
  wait "$pid" || true
  t1=$(now)
  printf '%s=%s wall=%.2fs peak_wal=%s db=%s longest_status_call=%.2fs\n' "$key" "$mode" \
    "$(python3 -c "print($t1 - $t0)")" "$peak" "$(size "$db")" "$stall"
}

case $what in
  bulk_checkpoint) for m in auto deferred; do run_mode bulk_checkpoint "$m" yes; done ;;
  publish)         for m in atomic flip;    do run_mode publish "$m" no; done ;;
  *) echo "unknown measurement: $what" >&2; exit 2 ;;
esac
