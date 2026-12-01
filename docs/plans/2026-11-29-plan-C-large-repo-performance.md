# C. Indexing and resolve speed on large repositories — Measurement Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Measure where a cold `graphlume index --full` and `graphlume resolve --foreground` spend time and memory on two large public repositories (and the private corpus when the owner provides it), and write the top costs, a fix per cost and a budget per fix into the design as an addendum the owner approves. No product code changes in this plan; each fix gets its own plan afterwards.

**Architecture:** Three small scripts under `scripts/bench/` make the measurement repeatable, so every later fix plan measures its before/after the same way: `profile-phases.sh` runs init/index/resolve cold N times under `/usr/bin/time -l` with `--trace-file`, then once more with every profile the binary can write; `trace_phases.py` turns Chrome traces into a phase table; `top-costs.sh` turns a run directory into CPU-by-area shares, top functions, top allocation sites, waits, GC load and compiler-indexer times. Everything runs from a throwaway `HOME` and `GRAPHLUME_CONFIG_HOME` under `$HOME/graphlume-perf-c`, on a native arm64 build (`CGO_ENABLED=0 GOARCH=arm64`, as the release builds are made), with `GOMAXPROCS` unset.

**Tech Stack:** bash 3.2-compatible scripts, Python 3 (standard library, run with `-I`), `go tool pprof`, macOS `/usr/bin/time -l`. Design: `docs/plans/2026-11-29-perf-coverage-release-design.md` §C.

**What the binary can record (read from the code):**
- `--trace-file <f>` (`internal/cli/root.go:148`, written in `executeRoot`, `root.go:471`): Chrome trace JSON (`internal/phasetrace/phasetrace.go`). Phases recorded today: index — `parse files` (`internal/cli/index.go:464`) and `wait for the index lock` (`indexlock.go:52`); resolve — `bind references` (`resolve.go:154`), `go/types` (`resolve.go:250`), `count edges` (`resolve.go:329`), one parallel lane per compiler indexer and the import phases (`tracesteps.go:25,48`). Everything else in `index` (flush, deferred index build, publish) shows only as time outside any phase.
- `--pprof cpu|heap|block|mutex` and `--pprof-out <f>` (`root.go:146-147`, `internal/cli/pprof.go`): one profile kind per run.
- `GRAPHLUME_PROFILE_DIR=<dir>` (`internal/cli/profile.go:14`, used by `runIndex`, `index.go:313`): `cpu.prof`, `block.prof` (one sample per µs blocked), `mutex.prof`.
- `GRAPHLUME_RESOLVE_PROFILE=<dir>` (`internal/cli/resolve_profile.go:18`, `resolve.go:82`): `resolve-cpu.pprof`, `resolve-block.pprof`, `resolve-mutex.pprof`.
- `--pprof cpu` cannot be combined with the two environment variables (both start the one CPU profiler). The profiled run therefore uses the environment variables for CPU/block/mutex and `--pprof heap` for allocations; the heap profile's `alloc_space` view counts every allocation of the run.

**Rules:** measurement only; no product code changes. The machine is otherwise idle during timed runs. External indexers' run time (scip-typescript, scip-python) is reported, never budgeted. Work on `dev`. Commit the scripts with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution. Never push. The design document and this plan are never committed. Nothing writes under the real `~` or the real GraphLume config: every measurement command runs in a subshell that sources `$HOME/graphlume-perf-c/env.sh` first.

---

## File map

| File | Responsibility |
|---|---|
| `scripts/bench/profile-phases.sh` (create) | N cold runs of init/index/resolve with traces, then one profiled run; `summary.tsv` and medians |
| `scripts/bench/trace_phases.py` (create) | median per-phase seconds from one or more `--trace-file` outputs |
| `scripts/bench/top-costs.sh` (create) | `report/` of a run directory: CPU areas, top functions, allocations, waits, GC, indexer times |
| `docs/plans/2026-11-29-perf-coverage-release-design.md` (modify, never committed) | the `C addendum` section after `## C.` |
| `$HOME/graphlume-perf-c/` (scratch, not in the repository) | binary, throwaway HOME and config, clones, module cache, raw results |

---

### Task 1: Scratch workspace, throwaway home, native build

**Files:** none in the repository.

- [ ] **Step 1: Create the workspace and the environment file**

```bash
mkdir -p $HOME/graphlume-perf-c/{bin,home,config,gomodcache,gocache,gopath,clone,out}
cat > $HOME/graphlume-perf-c/env.sh <<'EOF'
# Sourced (in a subshell) by every measurement command of plan C. Nothing here
# points at the real home, the real GraphLume config or the real Go caches.
export WORK=$HOME/graphlume-perf-c
export HOME="$WORK/home"
export GRAPHLUME_CONFIG_HOME="$WORK/config"
export GOMODCACHE="$WORK/gomodcache"
export GOCACHE="$WORK/gocache"
export GOPATH="$WORK/gopath"
export GOFLAGS=-modcacherw
export GOTOOLCHAIN=local
unset GOMAXPROCS GOMEMLIMIT GOGC GODEBUG CI \
	GRAPHLUME_MEMORY_LIMIT GRAPHLUME_ENRICH GRAPHLUME_OFFLINE \
	GRAPHLUME_PROFILE_DIR GRAPHLUME_RESOLVE_PROFILE
export PATH="$WORK/bin:$PATH"
export REPO=/Users/satyendra/Documents/AI-TOOLS/graphlume
EOF
(. $HOME/graphlume-perf-c/env.sh && echo "HOME=$HOME" && echo "config=$GRAPHLUME_CONFIG_HOME")
```

Expected: `HOME=$HOME/graphlume-perf-c/home` and `config=$HOME/graphlume-perf-c/config`.

- [ ] **Step 2: Build the native arm64 binary from the current commit**

Run from the repository with the real environment (the build reuses the real Go build cache; nothing else is touched):

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git status --short -- '*.go' go.mod go.sum
CGO_ENABLED=0 GOARCH=arm64 go build -trimpath -o $HOME/graphlume-perf-c/bin/graphlume ./cmd/graphlume
file $HOME/graphlume-perf-c/bin/graphlume
git rev-parse HEAD > $HOME/graphlume-perf-c/built-from.txt
```

Expected: `git status` prints nothing (the binary is the committed tree); `file` prints `Mach-O 64-bit executable arm64`. (The `go` command on this Mac is itself a darwin/amd64 build; `GOARCH=arm64` is what makes the binary native.)

- [ ] **Step 3: Record the conditions**

```bash
(. $HOME/graphlume-perf-c/env.sh && {
	echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "graphlume commit: $(cat "$WORK/built-from.txt")"
	echo "binary: $(file -b "$WORK/bin/graphlume")"
	echo "machine: $(sysctl -n machdep.cpu.brand_string), $(sysctl -n hw.ncpu) CPUs, $(( $(sysctl -n hw.memsize) / 1073741824 )) GiB"
	echo "macOS: $(sw_vers -productVersion)"
	echo "go: $(go version)"
	echo "GOMAXPROCS: unset; memory limit: graphlume default; parse workers: graphlume default"
	echo "node: $(command -v node) $(node --version 2>/dev/null)"
	echo "scip-typescript: $(command -v scip-typescript) $(scip-typescript --version 2>/dev/null)"
	echo "scip-python: $(command -v scip-python) $(scip-python --version 2>/dev/null)"
} > "$WORK/conditions.txt"; cat "$WORK/conditions.txt")
```

Expected: every line filled. An indexer with an empty path is simply not installed; it is then reported as skipped in `resolve` and that is part of the record. Do not install anything to fill the gap.

---

### Task 2: The measurement scripts

**Files:**
- Create: `scripts/bench/profile-phases.sh`
- Create: `scripts/bench/trace_phases.py`
- Create: `scripts/bench/top-costs.sh`

- [ ] **Step 1: Write `scripts/bench/profile-phases.sh`**

```bash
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
# under /usr/bin/time -l, keeping each command's stdout (<step>.json) and
# stderr (<step>.err, which ends with time's report).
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
	sed -n '3,27p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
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

# step <run> <dir> <name> <command...>: one command, from the repository,
# under /usr/bin/time -l, with one line added to summary.tsv.
step() {
	local run=$1 dir=$2 name=$3
	shift 3
	(cd "$repo" && /usr/bin/time -l "$@" </dev/null >"$dir/$name.json" 2>"$dir/$name.err")
	local code=$? times rss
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
```

(The `"${times%%	*}"` in the second `printf` of `step` contains a literal tab between `%%` and `*`: it cuts the wall seconds off the tab-separated `times`. Keep it a tab when saving.)

- [ ] **Step 2: Write `scripts/bench/trace_phases.py`**

```python
#!/usr/bin/env python3
"""Where a GraphLume command's time went, from its --trace-file output.

Usage: python3 -I scripts/bench/trace_phases.py TRACE.json [TRACE.json ...]

Given one or more traces of the same command (the clean runs of
profile-phases.sh), prints one line per phase, longest first: the median over
the files of the phase's total seconds, how many times it occurred in a run,
and whether it ran on the main lane or beside others (a compiler indexer). The
command's own span comes first; "outside any main-lane phase" is the part of
the command that no main-lane phase covers (setup, writing, publishing).
"""
import json
import statistics
import sys
from collections import defaultdict


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)["traceEvents"]


def covered(spans):
    """Microseconds covered by the union of [start, stop) spans."""
    total, end = 0, None
    for start, stop in sorted(spans):
        if end is None or start >= end:
            total += stop - start
            end = stop
        elif stop > end:
            total += stop - end
            end = stop
    return total


def summarize(events):
    name, whole, main = "?", 0, []
    phases = defaultdict(lambda: [0, 0, set()])
    for e in events:
        if e.get("cat") == "command":
            name, whole = e["name"], e["dur"]
            continue
        p = phases[(e.get("cat", ""), e["name"])]
        p[0] += e["dur"]
        p[1] += 1
        p[2].add("main" if e["tid"] == 1 else "parallel")
        if e["tid"] == 1:
            main.append((e["ts"], e["ts"] + e["dur"]))
    return name, whole, phases, whole - covered(main)


def seconds(values):
    return statistics.median(values) / 1e6


def main(paths):
    runs = [summarize(load(p)) for p in paths]
    print(f"{seconds([r[1] for r in runs]):10.1f}s  command   {runs[0][0]}  (median of {len(runs)} runs)")
    keys = {k for r in runs for k in r[2]}

    def total(k):
        return [r[2][k][0] if k in r[2] else 0 for r in runs]

    for k in sorted(keys, key=lambda k: (-seconds(total(k)), k)):
        count = max(r[2][k][1] for r in runs if k in r[2])
        lanes = "/".join(sorted(set().union(*(r[2][k][2] for r in runs if k in r[2]))))
        print(f"{seconds(total(k)):10.1f}s  {k[0]:9} {k[1]}  (x{count}, {lanes})")
    print(f"{seconds([r[3] for r in runs]):10.1f}s  -         outside any main-lane phase")


if __name__ == "__main__":
    if len(sys.argv) < 2:
        print(__doc__, file=sys.stderr)
        sys.exit(2)
    main(sys.argv[1:])
```

- [ ] **Step 3: Write `scripts/bench/top-costs.sh`**

```bash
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
```

- [ ] **Step 4: Make them executable and check their syntax**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
chmod +x scripts/bench/profile-phases.sh scripts/bench/top-costs.sh scripts/bench/trace_phases.py
bash -n scripts/bench/profile-phases.sh && bash -n scripts/bench/top-costs.sh && python3 -I -m py_compile scripts/bench/trace_phases.py && echo syntax-ok
grep -c "$(printf '%%\t\\*')" scripts/bench/profile-phases.sh
```

Expected: `syntax-ok`, then `1` (the literal tab in `"${times%%	*}"` survived).

- [ ] **Step 5: The guard refuses the real home**

```bash
scripts/bench/profile-phases.sh $HOME/graphlume-perf-c/bin/graphlume . $HOME/graphlume-perf-c/out/guard 1; echo "exit $?"
```

Expected: `profile-phases.sh: point HOME and GRAPHLUME_CONFIG_HOME at throwaway directories first` and `exit 2`; this repository's `.graphlume` is untouched (`git status --short .graphlume` prints nothing new).

- [ ] **Step 6: Smoke test on a tiny repository**

```bash
(. $HOME/graphlume-perf-c/env.sh && set -e
	rm -rf "$WORK/clone/tiny" "$WORK/out/tiny"
	mkdir -p "$WORK/clone/tiny" && cd "$WORK/clone/tiny"
	printf 'module tiny\n\ngo 1.22\n' > go.mod
	printf 'package main\n\nfunc helper() int { return 1 }\n\nfunc main() { _ = helper() }\n' > main.go
	git init -q . && git add . && git -c user.email=t@example.com -c user.name=t commit -qm init
	"$REPO/scripts/bench/profile-phases.sh" "$WORK/bin/graphlume" "$WORK/clone/tiny" "$WORK/out/tiny" 2
	"$REPO/scripts/bench/top-costs.sh" "$WORK/out/tiny" | head -40
	ls "$WORK/out/tiny/report")
```

Expected: nine step lines ending `exit 0` (two clean runs and the profiled run, three steps each); the medians block; `== index: phases` listing `parse files`; `== resolve: phases` listing `bind references`, `go/types`, `count edges`; a `== index: GC` line with `collections` and a percentage; `report/` holding the 18 per-phase files and `indexers.tsv` (header only: a Go module runs no external indexer).

- [ ] **Step 7: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git add scripts/bench/profile-phases.sh scripts/bench/trace_phases.py scripts/bench/top-costs.sh
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "bench: profile a cold index and resolve phase by phase, and list the top costs"
```

---

### Task 3: Clone the two public repositories at their pins

**Files:** none in the repository (clones under `$HOME/graphlume-perf-c/clone/`).

- [ ] **Step 1: Shallow-clone `ts-large` and `go-multimodule` exactly as `scripts/compat/run.sh` does**

```bash
(. $HOME/graphlume-perf-c/env.sh
for id in ts-large go-multimodule; do
	line=$(awk -F'\t' -v id="$id" '$1 == id' "$REPO/scripts/compat/corpus.tsv")
	url=$(printf '%s\n' "$line" | cut -f3)
	pin=$(printf '%s\n' "$line" | cut -f4)
	repo="$WORK/clone/$id"
	rm -rf "$repo" && mkdir -p "$repo"
	if (cd "$repo" && git init -q . && git remote add origin "$url" &&
		git fetch -q --depth 1 origin "$pin" && git checkout -q FETCH_HEAD); then
		printf '%s\t%s\t%s\t%s\t%s\n' "$id" "$url" "$pin" "$(git -C "$repo" rev-parse HEAD)" \
			"$(git -C "$repo" ls-files | wc -l | tr -d ' ')"
	else
		echo "clone of $id at $pin failed" >&2
	fi
done | tee "$WORK/corpus-pins.tsv")
```

Expected: two lines, `ts-large	https://github.com/calcom/cal.com	@calcom/atoms@1.12.1	<sha>	<files>` and `go-multimodule	https://github.com/open-telemetry/opentelemetry-go	v1.47.0	<sha>	<files>`. The design's evidence says about 9,000 files for cal.com. If a clone fails, stop and report it: the pin is the comparison point and is not replaced.

---

### Task 4: Give opentelemetry-go its module dependencies

GraphLume's Go type check (`internal/resolve/gotypes`) runs in process and reads dependencies from the module cache (`gotypes/env.go:138`, `findModCache`); a user who builds the repository has them. They are downloaded into the throwaway `GOMODCACHE`, never the real one. `go mod download` fetches modules from the Go proxy and runs nothing from the repository. cal.com gets no `node_modules`: GraphLume never runs a package manager, and the compatibility corpus measures it the same way.

**Files:** none in the repository.

- [ ] **Step 1: Download every module's dependencies**

```bash
(. $HOME/graphlume-perf-c/env.sh
cd "$WORK/clone/go-multimodule"
n=0 failed=0
for m in $(git ls-files '*go.mod'); do
	n=$((n + 1))
	if ! (cd "$(dirname "$m")" && go mod download) >"$WORK/out/gomod-$n.log" 2>&1; then
		failed=$((failed + 1))
		echo "failed: $m (see $WORK/out/gomod-$n.log)"
	fi
done
echo "modules: $n, failed: $failed" | tee "$WORK/out/gomod-summary.txt"
du -sh "$GOMODCACHE")
```

Expected: `modules: <several dozen>, failed: 0` and the cache size. A failure (for example a module asking for a newer Go than `go version` with `GOTOOLCHAIN=local`) is recorded as it is; those modules are then measured as a user without their dependencies sees them, and the addendum says so.

---

### Task 5: Measure go-multimodule

**Files:** none in the repository (results in `$HOME/graphlume-perf-c/out/go-multimodule/`).

- [ ] **Step 1: Quiet the machine and record its load**

Close other heavy work (builds, test runs, other agents' sessions). Then:

```bash
uptime | tee $HOME/graphlume-perf-c/out/go-multimodule.load-before.txt
```

Expected: 1-minute load average below 2. If it is higher, wait and check again before starting.

- [ ] **Step 2: Three clean runs and one profiled run**

```bash
(. $HOME/graphlume-perf-c/env.sh
"$REPO/scripts/bench/profile-phases.sh" "$WORK/bin/graphlume" "$WORK/clone/go-multimodule" "$WORK/out/go-multimodule" 3 \
	2>&1 | tee "$WORK/out/go-multimodule.log")
```

Expected: twelve step lines, every one `exit 0`, then the medians. This takes roughly 15–30 minutes (the design's evidence is 147 s for one `init --index --indexers` under compatibility conditions). If a step exits non-zero, read its `.err` file under `clean-N/` or `profiled/`, record the failure, and do not retry with different flags.

---

### Task 6: Measure ts-large (cal.com)

**Files:** none in the repository (results in `$HOME/graphlume-perf-c/out/ts-large/`).

- [ ] **Step 1: Quiet the machine and record its load**

```bash
uptime | tee $HOME/graphlume-perf-c/out/ts-large.load-before.txt
```

Expected: 1-minute load average below 2.

- [ ] **Step 2: Three clean runs and one profiled run**

```bash
(. $HOME/graphlume-perf-c/env.sh
"$REPO/scripts/bench/profile-phases.sh" "$WORK/bin/graphlume" "$WORK/clone/ts-large" "$WORK/out/ts-large" 3 \
	2>&1 | tee "$WORK/out/ts-large.log")
```

Expected: twelve step lines, every one `exit 0`. Each `resolve` includes scip-typescript's run when it is on `PATH` (see `conditions.txt`), so the total can be an hour or more; the design's evidence is 207 s and 1.9 GB peak for one `init --index --indexers` under compatibility conditions, which runs no indexer.

---

### Task 7: Reconcile with the design's evidence numbers

The design's corpus numbers (cal.com 207 s / 1.9 GB, opentelemetry-go 147 s / 1 GB) match the shape of `scripts/compat/run.sh`: one `graphlume init --index --indexers` with no terminal, `GOMAXPROCS=2`, `nice -n 19`. They are not the same measurement as Tasks 5–6 (separate commands, all CPUs). One run under those conditions says whether the evidence still holds on this build.

**Files:** none in the repository.

- [ ] **Step 1: One compatibility-condition run per repository**

```bash
(. $HOME/graphlume-perf-c/env.sh
for id in go-multimodule ts-large; do
	repo="$WORK/clone/$id" d="$WORK/out/$id/compat-conditions"
	mkdir -p "$d" && rm -rf "$repo/.graphlume"
	(cd "$repo" && GOMAXPROCS=2 nice -n 19 /usr/bin/time -l "$WORK/bin/graphlume" init --index --indexers \
		</dev/null >"$d/init.out" 2>"$d/init.err")
	echo "$id: exit $?, $(awk '/ real +[0-9.]+ user/ {w = $1} /maximum resident set size/ {r = $1} END {printf "%s s wall, %.0f MB peak", w, r / 1048576}' "$d/init.err")"
done | tee "$WORK/out/compat-conditions.txt")
```

Expected: two lines with exit 0. Write both numbers into the addendum beside the evidence; a difference of more than 20% from 207 s / 147 s means the evidence was taken under other conditions or on another build, and the addendum says which numbers it budgets against (the ones measured here).

---

### Task 8: The private corpus (only when the owner provides it)

The real corpus (24k files; parse 4m05s, index 4m27s, resolve 2m42s; scip-python 4–7 min per project) is private. It is measured on a copy, never in place: `profile-phases.sh` deletes the repository's `.graphlume`.

**Files:** none in the repository.

- [ ] **Step 1: Ask the owner for the path of the corpus and whether its indexers in the real `~/.graphlume/bin` may be run (read-only) for this measurement.** If the owner declines or has no corpus ready, skip to Task 9 and mark the real corpus "not measured" in the addendum.

- [ ] **Step 2: Copy it and run it once (it is long)**

With `REAL_CORPUS` set to the path the owner gave in Step 1:

```bash
real_home=$(python3 -I -c 'import os, pwd; print(pwd.getpwuid(os.getuid()).pw_dir)')
real_modcache=$(go env GOMODCACHE)
(. $HOME/graphlume-perf-c/env.sh
export GOMODCACHE="$real_modcache"                 # read only: the type check reads dependencies, writes nothing
export PATH="$real_home/.graphlume/bin:$PATH"      # only if the owner agreed in Step 1
rsync -a --exclude .graphlume "$REAL_CORPUS"/ "$WORK/clone/real/"
uptime | tee "$WORK/out/real.load-before.txt"
"$REPO/scripts/bench/profile-phases.sh" "$WORK/bin/graphlume" "$WORK/clone/real" "$WORK/out/real" 1 \
	2>&1 | tee "$WORK/out/real.log")
```

Expected: six step lines (one clean run, one profiled run), every one `exit 0`. Compare the clean run's `index` and `resolve` with the evidence (4m27s, 2m42s) in the addendum.

---

### Task 9: Extract the top costs

**Files:** none in the repository (reports under `$HOME/graphlume-perf-c/out/<id>/report/`).

- [ ] **Step 1: One report per measured repository**

```bash
(. $HOME/graphlume-perf-c/env.sh
for id in go-multimodule ts-large real; do
	[ -d "$WORK/out/$id/profiled" ] || continue
	echo "######## $id"
	"$REPO/scripts/bench/top-costs.sh" "$WORK/out/$id"
done 2>&1 | tee "$WORK/out/top-costs.txt")
```

Expected: for each repository, the index and resolve phase tables, CPU-by-area tables (nine areas with percentages), the top 10 cumulative functions, the top 10 allocation sites, the GC lines, and the compiler-indexer table (for ts-large, a `scip-typescript` row per clean run with `run_ms` and `import_ms`, or a `skipped` reason).

- [ ] **Step 2: Read the waits**

```bash
(. $HOME/graphlume-perf-c/env.sh
for id in go-multimodule ts-large real; do
	[ -d "$WORK/out/$id/report" ] || continue
	for f in index-block index-mutex resolve-block resolve-mutex; do
		echo "== $id $f"; sed -n '/flat%/,$p' "$WORK/out/$id/report/$f.txt" | head -6
	done
done | tee "$WORK/out/waits.txt")
```

Expected: the top waits per phase. Block samples are taken at one per µs blocked (index) and one per ms (resolve), so compare waits within a phase, not across the two.

- [ ] **Step 3: Compute CPU use per step**

```bash
(. $HOME/graphlume-perf-c/env.sh
for id in go-multimodule ts-large real; do
	s="$WORK/out/$id/summary.tsv"; [ -f "$s" ] || continue
	awk -F'\t' -v id="$id" -v n="$(sysctl -n hw.ncpu)" '$1 ~ /^clean-/ && $3 > 0 {
		printf "%s %s %s: %.1f CPUs busy of %d (%.0f%%)\n", id, $1, $2, ($4 + $5) / $3, n, 100 * ($4 + $5) / ($3 * n) }' "$s"
done | tee "$WORK/out/cpu-use.txt")
```

Expected: one line per clean step. A step using a small fraction of the CPUs for most of its wall time is waiting (I/O, a single-threaded section, a lock, or an external process); that is a cost in its own right and goes into the addendum with the phase it falls in.

---

### Task 10: Write the addendum into the design

**Files:**
- Modify: `docs/plans/2026-11-29-perf-coverage-release-design.md` — insert after the `## C. Indexing and resolve speed on large repositories` section, before the `---` that precedes `## E. Coverage gaps`. Never committed.

**How a cost is chosen.** Per repository and step, a cost is listed when it is at least 5% of the step's median wall time (trace phase, or CPU-by-area share × CPU time when the area runs on the critical path), or at least 10% of the step's allocated bytes, or a wait in the block/mutex profile or the trace's "outside any main-lane phase" of at least 5% of wall time. The same function appearing for both repositories is one cost with two measurements. External indexers' `run_ms` are listed in their own table and never get a budget; GraphLume's `import_ms` for their output is a GraphLume cost like any other.

**How a budget is set.** A budget is the median wall time (and, when the fix is about memory, peak RSS) of the affected step after the fix, on the same machine, binary build settings and pins, measured with `scripts/bench/profile-phases.sh … 3`. It is computed as `now × (1 − 0.75 × share)` where `share` is the measured share of the step the fix removes, rounded up to the next 5 s for steps over 60 s and the next 1 s otherwise. A cost with no fix that can be stated in one sentence naming the function and the change is listed under "Not fixed" with its number, not given a budget.

- [ ] **Step 1: Insert the addendum skeleton**

Insert exactly this text (with a blank line before and after) at the place named above:

```markdown
---

## C addendum: measured costs

Status: draft for owner approval. Raw data: `$HOME/graphlume-perf-c/out/` (not committed).
Measured with `scripts/bench/profile-phases.sh` (3 clean runs, medians; profiles from one
separate run) and `scripts/bench/top-costs.sh`.

**Conditions.** <machine line from conditions.txt>; macOS <version>; graphlume
<commit> built `CGO_ENABLED=0 GOARCH=arm64`; GOMAXPROCS unset; graphlume's default memory
limit and parse workers; cold (`.graphlume` deleted before each run); throwaway HOME and
config; opentelemetry-go with its module dependencies downloaded (<n> modules, <failed>
failed); cal.com without `node_modules`; scip-typescript <version or "not installed">.

### Wall time and memory

| Repository (pin, files) | Step | Median wall | Range | CPUs busy | Peak RSS | Evidence in this design |
|---|---|---|---|---|---|---|
| go-multimodule (v1.47.0, <files>) | index --full | <s> | <min–max s> | <n> of <ncpu> | <MB> | 147 s, 1 GB for init --index --indexers |
| go-multimodule | resolve --foreground | <s> | <min–max s> | <n> | <MB> | — |
| ts-large (@calcom/atoms@1.12.1, <files>) | index --full | <s> | <min–max s> | <n> | <MB> | 207 s, 1.9 GB for init --index --indexers |
| ts-large | resolve --foreground | <s> | <min–max s> | <n> | <MB> | — |
| real corpus (<files> or "not measured") | index --full | <s> | — | <n> | <MB> | 4m27s (parse 4m05s) |
| real corpus | resolve --foreground | <s> | — | <n> | <MB> | 2m42s |

Under compatibility conditions (`GOMAXPROCS=2 nice -n 19 graphlume init --index --indexers`):
go-multimodule <s> s, <MB> MB; ts-large <s> s, <MB> MB.

### Where the time goes

One block per repository and step, copied from `report/`: the trace phases (median), the
CPU-by-area shares, the five largest cumulative functions, the five largest allocation sites,
the GC lines and the largest waits.

#### go-multimodule — index --full
<phases, areas, top functions, top allocations, GC, waits>

#### go-multimodule — resolve --foreground
<same>

#### ts-large — index --full
<same>

#### ts-large — resolve --foreground
<same>

### External indexers (reported, not budgeted)

| Repository | Indexer | Run time (median of clean runs) | Import time (GraphLume's; median) |
|---|---|---|---|
| ts-large | scip-typescript | <ms or skipped: reason> | <ms> |

### Costs, fixes and budgets

| # | Cost (step, where, evidence file) | Share | Proposed fix (one sentence: function and change) | Now | Budget | Measured by |
|---|---|---|---|---|---|---|
| C1 | <step: function or area, report file> | <% of wall or bytes> | <fix> | <s / MB> | <s / MB> | `profile-phases.sh <repo> 3`, median |

### Not fixed

<costs that met the listing rule but have no stated fix, with their numbers; or "none">
```

- [ ] **Step 2: Fill it from the measurements**

Replace every `<…>` with numbers and text from `conditions.txt`, `corpus-pins.tsv`, `gomod-summary.txt`, each `summary.tsv` and the script's printed medians (`*.log`), `cpu-use.txt`, `compat-conditions.txt`, `top-costs.txt`, `waits.txt` and `report/indexers.tsv`. Apply the two rules above to fill "Costs, fixes and budgets": one row per cost, numbered C1, C2, …, each fix named concretely (for example "`registry.Writer.AddSymbols`: batch inserts in one prepared statement per 1,000 rows instead of one per row"), each budget computed with the formula. Delete the real-corpus rows' numbers only if Task 8 was skipped, writing "not measured" instead.

- [ ] **Step 3: Check nothing is left unfilled**

```bash
awk '/^## C addendum: measured costs/,/^## E\. Coverage gaps/' docs/plans/2026-11-29-perf-coverage-release-design.md | grep -n '<[a-zA-Z]'
```

Expected: no output.

- [ ] **Step 4: Check every budget follows the rule**

For each row of "Costs, fixes and budgets", recompute `now × (1 − 0.75 × share)` and the rounding by hand; the "Budget" cell must equal it. Expected: every row matches; a row that does not is corrected, not argued.

---

### Task 11: Owner approval

**Files:** `docs/plans/2026-11-29-perf-coverage-release-design.md` (status line only).

- [ ] **Step 1: Present the addendum to the owner**

Give the owner: the wall time and memory table, the "Costs, fixes and budgets" table, the external-indexer table, and any evidence number that did not reproduce (Task 7). Ask for approval of the costs chosen, the fixes and the budgets.

- [ ] **Step 2: Record the decision**

When the owner approves, change the addendum's status line to `Status: approved by the owner on <date>.` (with the real date; Task 10 Step 3's check is run again and prints nothing). If the owner changes a fix or a budget, edit that row and record the change in one sentence under the table. Nothing is committed (the design is never committed) and nothing is pushed.

**This plan ends here.** Each approved fix (C1, C2, …) gets its own plan, which measures its before and after with `scripts/bench/profile-phases.sh` on the same pins and states the budget from this addendum as its acceptance number.
