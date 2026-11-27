#!/usr/bin/env bash
#
# deps-eval.sh — answer real API questions from deps.db and grade them.
#
# Usage:
#   scripts/bench/deps-eval.sh <graphlume-binary> <indexed-repository> <questions.tsv>
#
# Runs `graphlume deps warm` on the repository (which must already be
# indexed), then one `graphlume deps lookup` per question, and grades each
# answer against the pinned source as the questions file states it:
#
#   ecosystem <TAB> package <TAB> symbol <TAB> expected
#
# expected is a substring of the right signature, or ABSENT for a name the
# pinned version does not declare. An ABSENT question is right only when the
# package was found and declares no such name; a package deps.db could not
# fill answers nothing, and is graded wrong. Lines starting with # are
# comments. scripts/bench/deps-eval/ holds the question sets.
#
# Prints each wrong answer, then the accuracy, the warm time, the lookup
# latency (wall time of the whole command, process start included) at p50,
# p95 and max, and the size of deps.db. Needs python3 to read the JSON.

set -uo pipefail

if [ "$#" -ne 3 ]; then
  sed -n '3,22p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$1
repo=$2
questions=$3

now_ms() { python3 -I -c 'import time; print(int(time.time() * 1000))'; }

start=$(now_ms)
if ! "$bin" --project "$repo" --quiet deps warm >/dev/null; then
  echo "deps warm failed" >&2
  exit 1
fi
warm_ms=$(( $(now_ms) - start ))

total=0
right=0
latencies=()
while IFS=$'\t' read -r eco pkg sym want; do
  case "$eco" in ''|'#'*) continue ;; esac
  total=$((total + 1))
  t0=$(now_ms)
  out=$("$bin" --project "$repo" --quiet --json deps lookup --ecosystem "$eco" "$pkg" "$sym" 2>/dev/null)
  latencies+=( $(( $(now_ms) - t0 )) )
  verdict=$(printf '%s' "$out" | python3 -I -c '
import json, sys
want = sys.argv[1]
try:
    a = json.load(sys.stdin)
except ValueError:
    print("no answer"); sys.exit()
syms = a.get("symbols") or []
if a.get("status") != "found":
    print("package " + str(a.get("status")))
elif want == "ABSENT":
    print("ok" if not syms else "claimed " + syms[0]["signature"])
elif any(want in s["signature"] for s in syms):
    print("ok")
else:
    print("got " + (syms[0]["signature"] if syms else "nothing"))
' "$want")
  if [ "$verdict" = "ok" ]; then
    right=$((right + 1))
  else
    printf 'WRONG  %s %s %s: %s\n' "$eco" "$pkg" "$sym" "$verdict"
  fi
done < "$questions"

sorted=$(printf '%s\n' "${latencies[@]}" | sort -n)
pick() { printf '%s\n' "$sorted" | awk -v q="$1" '{a[NR]=$1} END {i=int((NR*q)+0.999); if (i<1) i=1; print a[i]}'; }
db="$repo/.graphlume/deps.db"
db_bytes=$(wc -c < "$db" | tr -d ' ')
stored=$("$bin" --project "$repo" --quiet --json deps status | python3 -I -c 'import json,sys; a=json.load(sys.stdin); print(a["packages"], a["bytes"])')

printf 'accuracy: %d/%d\n' "$right" "$total"
printf 'warm: %d ms\n' "$warm_ms"
printf 'lookup latency: p50 %s ms, p95 %s ms, max %s ms (%d lookups)\n' "$(pick 0.5)" "$(pick 0.95)" "$(pick 1)" "$total"
printf 'deps.db: %s bytes on disk; %s package(s), %s bytes counted against deps.max_mb\n' "$db_bytes" "${stored% *}" "${stored#* }"
