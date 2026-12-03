#!/usr/bin/env bash
# inittrace.sh: how long GraphLume's own package initialisation takes at
# process start, which every `graphlume hook pre-tool` pays on every tool call.
#
# Builds the binary, runs `graphlume version` RUNS times with
# GODEBUG=inittrace=1, and sums the "ms clock" of init lines for packages in
# this module. Prints the median per package and in total, the total for all
# packages, and fails when this module's median total exceeds OWN_INIT_MAX_MS.
#
#   scripts/bench/inittrace.sh             # RUNS=7 OWN_INIT_MAX_MS=3.0
#   RUNS=15 OWN_INIT_MAX_MS=2 scripts/bench/inittrace.sh
set -euo pipefail
RUNS="${RUNS:-7}"
OWN_INIT_MAX_MS="${OWN_INIT_MAX_MS:-3.0}"
MODULE="github.com/satyendrakumarsingh/graphlume"
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 go build -trimpath -o "$tmp/graphlume" ./cmd/graphlume
for i in $(seq 1 "$RUNS"); do
  GODEBUG=inittrace=1 "$tmp/graphlume" version 2>"$tmp/run$i.txt" >/dev/null
done
# Line shape: "init <pkg> @<start> ms, <clock> ms clock, <bytes> bytes, <allocs> allocs"
awk -v module="$MODULE" -v runs="$RUNS" -v max="$OWN_INIT_MAX_MS" '
  FNR == 1 { file++ }
  $1 == "init" {
    pkg = $2; clock = $5 + 0
    per[pkg, file] += clock; pkgs[pkg] = 1
    total[file] += clock
    if (index(pkg, module) == 1) own[file] += clock
  }
  function median(arr, n,   i, j, t, v) {
    for (i = 1; i <= n; i++) v[i] = arr[i] + 0
    for (i = 1; i <= n; i++) for (j = i + 1; j <= n; j++) if (v[j] < v[i]) { t = v[i]; v[i] = v[j]; v[j] = t }
    return v[int((n + 1) / 2)]
  }
  END {
    for (p in pkgs) {
      for (f = 1; f <= runs; f++) col[f] = per[p, f]
      m = median(col, runs)
      if (m >= 0.2) printf "%8.2f ms  %s\n", m, p | "sort -rn"
    }
    close("sort -rn")
    mt = median(total, runs); mo = median(own, runs)
    printf "\nall packages: %.2f ms (median of %d)\n", mt, runs
    printf "this module:  %.2f ms (budget %.2f ms)\n", mo, max
    if (mo > max) { print "FAIL: this module'"'"'s init exceeds the budget"; exit 1 }
    print "PASS"
  }' "$tmp"/run*.txt
