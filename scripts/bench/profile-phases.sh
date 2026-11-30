#!/usr/bin/env bash
#
# profile-phases.sh — where a cold index and resolve of one repository spend
# their time and memory.
#
# Usage:
#   scripts/bench/profile-phases.sh <graphlume-binary> <repository> <out-dir> [repetitions]
#
# Clean runs (default 3): each deletes <repository>/.graphlume and runs
#   graphlume init
#   graphlume --trace-file <out>/clean-N/index.trace.json index --full --json
#   graphlume --trace-file <out>/clean-N/resolve.trace.json resolve --foreground --json
# under /usr/bin/time -l, keeping each command's stdout (<step>.json),
# stderr (<step>.err, which ends with time's report) and its resident size
# sampled once a second (<step>.rss.tsv; scripts/bench/rss_by_phase.py names
# the phase that held the peak).
#
# Then one profiled run of the same commands, in <out>/profiled/: CPU, block
# and mutex profiles (GRAPHLUME_PROFILE_DIR for index, GRAPHLUME_RESOLVE_PROFILE
# for resolve), a heap profile (--pprof heap; its alloc_space view counts every
# allocation of the run) and the garbage collector's trace (GODEBUG=gctrace=1).
# Profiling costs time, so the profiled run's timings are not used as timings.
#
# <out>/summary.tsv has one line per run and step:
#   run step wall_s user_s sys_s peak_rss_mb exit_code
# and the medians of the clean runs are printed at the end.
#
# It writes nothing outside <repository>/.graphlume and <out-dir>, and refuses
# to run while HOME is the real home or GRAPHLUME_CONFIG_HOME is unset.
set -uo pipefail

if [ "$#" -lt 3 ]; then
	sed -n '3,29p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
	exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd) || exit 2
mkdir -p "$3" || exit 2
out=$(cd -- "$3" && pwd) || exit 2
reps=${4:-3}

real_home=$(python3 -I -c 'import os, pwd; print(pwd.getpwuid(os.getuid()).pw_dir)')
if [ -z "${GRAPHLUME_CONFIG_HOME:-}" ] || [ "$HOME" = "$real_home" ]; then
	echo "profile-phases.sh: point HOME and GRAPHLUME_CONFIG_HOME at throwaway directories first" >&2
	exit 2
fi

printf 'run\tstep\twall_s\tuser_s\tsys_s\tpeak_rss_mb\texit_code\n' >"$out/summary.tsv"

# sample_rss <pid> <tsv>: the resident size of <pid>'s child (the graphlume
# process /usr/bin/time runs) once a second, as "second<TAB>rss_mb", until
# <pid> exits. rss_by_phase.py lines it up with the step's trace.
sample_rss() {
	local parent=$1 tsv=$2 t0=$SECONDS child rss
	printf 'second\trss_mb\n' >"$tsv"
	while kill -0 "$parent" 2>/dev/null; do
		child=$(pgrep -P "$parent" | head -1)
		if [ -n "$child" ]; then
			rss=$(ps -o rss= -p "$child" 2>/dev/null | awk '{printf "%.0f", $1 / 1024}')
			[ -n "$rss" ] && printf '%s\t%s\n' "$((SECONDS - t0))" "$rss" >>"$tsv"
		fi
		sleep 1
	done
}

# step <run> <dir> <name> <command...>: one command, from the repository,
# under /usr/bin/time -l, with one line added to summary.tsv.
step() {
	local run=$1 dir=$2 name=$3
	shift 3
	(cd "$repo" && exec /usr/bin/time -l "$@" </dev/null >"$dir/$name.json" 2>"$dir/$name.err") &
	local tpid=$!
	sample_rss "$tpid" "$dir/$name.rss.tsv" &
	local spid=$!
	wait "$tpid"
	local code=$? times rss
	wait "$spid" 2>/dev/null
	times=$(awk '/ real +[0-9.]+ user/ {w = $1; u = $3; s = $5} END {print w "\t" u "\t" s}' "$dir/$name.err")
	rss=$(awk '/maximum resident set size/ {v = $1} END {printf "%.0f", v / 1048576}' "$dir/$name.err")
	printf '%s\t%s\t%s\t%s\t%s\n' "$run" "$name" "$times" "$rss" "$code" >>"$out/summary.tsv"
	printf '  %-9s %-8s %s s wall, %s MB peak, exit %s\n' "$run" "$name" "${times%%	*}" "$rss" "$code"
}

for i in $(seq 1 "$reps"); do
	d="$out/clean-$i"
	mkdir -p "$d"
	rm -rf "$repo/.graphlume"
	echo "clean run $i of $reps"
	step "clean-$i" "$d" init "$bin" init
	step "clean-$i" "$d" index "$bin" --trace-file "$d/index.trace.json" index --full --json
	step "clean-$i" "$d" resolve "$bin" --trace-file "$d/resolve.trace.json" resolve --foreground --json
done

d="$out/profiled"
mkdir -p "$d"
rm -rf "$repo/.graphlume"
echo "profiled run"
step profiled "$d" init "$bin" init
step profiled "$d" index env GRAPHLUME_PROFILE_DIR="$d/index-prof" GODEBUG=gctrace=1 \
	"$bin" --trace-file "$d/index.trace.json" --pprof heap --pprof-out "$d/index-heap.pprof" index --full --json
step profiled "$d" resolve env GRAPHLUME_RESOLVE_PROFILE="$d/resolve-prof" GODEBUG=gctrace=1 \
	"$bin" --trace-file "$d/resolve.trace.json" --pprof heap --pprof-out "$d/resolve-heap.pprof" resolve --foreground --json
(cd "$repo" && "$bin" status --json </dev/null >"$out/status.json" 2>/dev/null)

median() { sort -n | awk '{v[NR] = $1} END {if (NR) print v[int((NR + 1) / 2)]}'; }
echo "clean runs ($reps): median wall, highest peak"
for s in init index resolve; do
	w=$(awk -F'\t' -v s="$s" '$1 ~ /^clean-/ && $2 == s {print $3}' "$out/summary.tsv" | median)
	r=$(awk -F'\t' -v s="$s" '$1 ~ /^clean-/ && $2 == s {print $6}' "$out/summary.tsv" | sort -n | tail -1)
	printf '  %-8s %8s s %8s MB\n' "$s" "$w" "$r"
done
if awk -F'\t' 'NR > 1 && $7 != 0 {bad = 1} END {exit !bad}' "$out/summary.tsv"; then
	echo "some step exited non-zero: see summary.tsv and the .err files" >&2
	exit 1
fi
