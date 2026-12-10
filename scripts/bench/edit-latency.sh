#!/usr/bin/env bash
#
# edit-latency.sh — time the edit path against its budgets and fail over them.
#
# Usage:
#   scripts/bench/edit-latency.sh <graphlume-binary> <clone> <file> <symbol> [runs]
#
# <clone> must be a throwaway git clone already indexed and resolved
# (`graphlume init`, `index`, `resolve`); <file> is a path in it and <symbol>
# a name defined in <file>. [runs] defaults to 20. On every run the script
# appends a comment line to <file>; it puts the file back with `git checkout`
# when it finishes.
#
# Budgets (seconds, overridable through the environment):
#   EDIT_ACK_P95=0.15   `index` after one edit: the edit is acknowledged
#   RELATIONS_MAX=1.5   `symbol <symbol>` right after the edit
#   PROOF_MAX=5         `resolve` after the edit: the proof is restored
#
# The edit acknowledgement is the p95 over the runs; the other two are the
# slowest run. Every run is printed. Exit status 1 when a budget is missed.

set -euo pipefail

if [ "$#" -lt 4 ]; then
  sed -n '3,20p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi

bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)
file=$3
symbol=$4
runs=${5:-20}
ack_budget=${EDIT_ACK_P95:-0.15}
rel_budget=${RELATIONS_MAX:-1.5}
proof_budget=${PROOF_MAX:-5}

cd "$repo"
[ -f "$file" ] || { echo "edit-latency.sh: $file is not a file in $repo" >&2; exit 1; }
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "edit-latency.sh: $repo has uncommitted changes; use a clone made for this" >&2
  exit 1
fi
trap 'git checkout -q -- "$file" || true' EXIT

now() { python3 -c 'import time; print(time.time())'; }
elapsed() { python3 -c "print(f'{$2 - $1:.3f}')"; }

acks=() rels=() proofs=()
for i in $(seq 1 "$runs"); do
  printf '\n// edit-latency run %s\n' "$i" >>"$file"
  t0=$(now); "$bin" index >/dev/null 2>&1; t1=$(now)
  "$bin" symbol "$symbol" >/dev/null 2>&1; t2=$(now)
  "$bin" resolve >/dev/null 2>&1; t3=$(now)
  a=$(elapsed "$t0" "$t1"); r=$(elapsed "$t1" "$t2"); p=$(elapsed "$t2" "$t3")
  echo "run $i: ack=${a}s relations=${r}s proof=${p}s"
  acks+=("$a"); rels+=("$r"); proofs+=("$p")
done

fail=0
check() { # name value budget
  if python3 -c "import sys; sys.exit(0 if $2 <= $3 else 1)"; then
    echo "ok   $1 $2s <= ${3}s"
  else
    echo "FAIL $1 $2s > ${3}s"; fail=1
  fi
}
p95=$(printf '%s\n' "${acks[@]}" | sort -n | awk '{a[NR]=$1} END{i=int(NR*0.95); if (i<NR*0.95) i++; if (i<1) i=1; print a[i]}')
maxrel=$(printf '%s\n' "${rels[@]}" | sort -n | tail -1)
maxproof=$(printf '%s\n' "${proofs[@]}" | sort -n | tail -1)
check "edit acknowledged (p95)" "$p95" "$ack_budget"
check "relations (max)" "$maxrel" "$rel_budget"
check "proof restored (max)" "$maxproof" "$proof_budget"
exit "$fail"
