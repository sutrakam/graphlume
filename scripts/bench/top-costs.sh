#!/usr/bin/env bash
#
# top-costs.sh — the largest costs in a profile-phases.sh output directory.
#
# Usage:
#   scripts/bench/top-costs.sh <out-dir>
#
# Writes <out-dir>/report/ and prints the short tables. For index and resolve:
#   <phase>-phases.txt      the clean runs' trace phases (trace_phases.py)
#   <phase>-cpu-areas.tsv   share of all CPU samples under named areas
#   <phase>-cpu-flat.txt    top functions by own CPU time
#   <phase>-cpu-cum.txt     top functions by CPU time including callees
#   <phase>-alloc-flat.txt  top allocation sites by bytes (alloc_space)
#   <phase>-alloc-cum.txt   the same, including callees
#   <phase>-block.txt       where goroutines waited on channels and locks
#   <phase>-mutex.txt       contended mutexes
#   <phase>-gc.tsv          collections and the GC's share of CPU (gctrace)
# and for resolve, indexers.tsv: each compiler indexer's run and import time
# in every clean run.
set -uo pipefail

if [ "$#" -ne 1 ]; then
	sed -n '3,20p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
	exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
out=$(cd -- "$1" && pwd) || exit 2
rep="$out/report"
p="$out/profiled"
mkdir -p "$rep"

# share <profile> <regexp>: percent of all samples whose stack has a function
# matching regexp (pprof reports focused nodes against the whole total).
share() {
	local v
	v=$(go tool pprof -top -nodecount=1000000 -focus="$2" "$1" 2>/dev/null |
		awk '/^Showing nodes accounting for/ {print $6; exit}')
	echo "${v:-0%}"
}

areas() {
	printf '%s\t%s\n' \
		sqlite 'modernc\.org/(sqlite|libc)' \
		parsing 'gotreesitter|graphlume/internal/parse\.' \
		allocation 'runtime\.mallocgc' \
		gc-background 'runtime\.(gcBgMarkWorker|bgsweep|bgscavenge)' \
		go-types 'go/types\.|go/parser\.|graphlume/internal/resolve/gotypes' \
		scip-import 'google\.golang\.org/protobuf|graphlume/internal/resolve/scipimport' \
		syscalls 'syscall\.|internal/poll\.' \
		regexp 'regexp\.' \
		scheduler-idle 'runtime\.findRunnable'
}

for ph in index resolve; do
	if [ "$ph" = index ]; then
		cpu="$p/index-prof/cpu.prof" blk="$p/index-prof/block.prof" mtx="$p/index-prof/mutex.prof"
	else
		cpu="$p/resolve-prof/resolve-cpu.pprof" blk="$p/resolve-prof/resolve-block.pprof" mtx="$p/resolve-prof/resolve-mutex.pprof"
	fi
	heap="$p/$ph-heap.pprof"
	python3 -I "$here/trace_phases.py" "$out"/clean-*/"$ph".trace.json >"$rep/$ph-phases.txt"
	{
		printf 'area\tshare of %s CPU\n' "$ph"
		areas | while IFS=$'\t' read -r name re; do
			printf '%s\t%s\n' "$name" "$(share "$cpu" "$re")"
		done
	} >"$rep/$ph-cpu-areas.tsv"
	go tool pprof -top -nodecount=30 "$cpu" >"$rep/$ph-cpu-flat.txt" 2>&1
	go tool pprof -top -cum -nodecount=50 "$cpu" >"$rep/$ph-cpu-cum.txt" 2>&1
	go tool pprof -sample_index=alloc_space -top -nodecount=30 "$heap" >"$rep/$ph-alloc-flat.txt" 2>&1
	go tool pprof -sample_index=alloc_space -top -cum -nodecount=50 "$heap" >"$rep/$ph-alloc-cum.txt" 2>&1
	go tool pprof -top -nodecount=20 "$blk" >"$rep/$ph-block.txt" 2>&1
	go tool pprof -top -nodecount=20 "$mtx" >"$rep/$ph-mutex.txt" 2>&1
	{
		printf 'collections\t%s\n' "$(grep -c '^gc ' "$p/$ph.err")"
		printf 'gc share of CPU since start (last unforced line)\t%s\n' \
			"$(grep '^gc ' "$p/$ph.err" | grep -v '(forced)' | tail -1 | awk '{sub(":", "", $4); print $4}')"
	} >"$rep/$ph-gc.tsv"

	echo "== $ph: phases (median of clean runs)"
	cat "$rep/$ph-phases.txt"
	echo "== $ph: CPU by area"
	column -t -s $'\t' "$rep/$ph-cpu-areas.tsv"
	echo "== $ph: top 10 by cumulative CPU"
	sed -n '/flat%/,$p' "$rep/$ph-cpu-cum.txt" | head -11
	echo "== $ph: top 10 allocation sites"
	sed -n '/flat%/,$p' "$rep/$ph-alloc-flat.txt" | head -11
	echo "== $ph: GC"
	column -t -s $'\t' "$rep/$ph-gc.tsv"
done

{
	printf 'run\tindexer\tdir\trun_ms\timport_ms\tskipped\n'
	for f in "$out"/clean-*/resolve.json; do
		python3 -I -c '
import json, sys
run = sys.argv[1]
with open(sys.argv[2], encoding="utf-8") as f:
    steps = json.load(f).get("compiler_indexers", {}).get("steps", [])
for s in steps:
    print("\t".join(str(x) for x in (run, s.get("indexer", ""), s.get("dir", ""), s.get("run_ms", ""), s.get("import_ms", ""), s.get("skipped", ""))))
' "$(basename "$(dirname "$f")")" "$f"
	done
} >"$rep/indexers.tsv"
echo "== compiler indexers (reported, not budgeted)"
column -t -s $'\t' "$rep/indexers.tsv"
echo "report: $rep"
