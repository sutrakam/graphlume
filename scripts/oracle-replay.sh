#!/usr/bin/env bash
# oracle-replay.sh: replay the git history of real repositories through the
# equivalence oracle (internal/pipeline, oracle_test.go: an incremental index
# must equal a full index of the same tree). Read-only on the repositories: trees are read with `git archive`.
#
#   scripts/oracle-replay.sh <repo>[@commits] [<repo>[@commits] ...]
#
# Writes the per-step precision report to $OUT (default oracle-report.jsonl).
set -euo pipefail
if [[ $# -eq 0 ]]; then
  echo "usage: $0 <repo>[@commits] ..." >&2
  exit 2
fi
here="$(cd "$(dirname "$0")/.." && pwd)"
out="${OUT:-$PWD/oracle-report.jsonl}"
specs=()
for arg in "$@"; do
  repo="${arg%@*}"
  [[ -d "$repo/.git" ]] || { echo "not a git repository: $repo" >&2; exit 2; }
  specs+=("$(cd "$repo" && pwd)${arg#"$repo"}")
done
: > "$out"
cd "$here"
GRAPHLUME_EQUIV_REPOS="$(IFS=,; echo "${specs[*]}")" GRAPHLUME_ORACLE_REPORT="$out" \
  go test ./internal/pipeline/ -run 'TestOracleGitReplay$' -count=1 -timeout "${TIMEOUT:-60m}" -v 2>&1 \
  | grep -E 'ORACLE|KNOWN GAP|shrinks to|^(---|ok|FAIL)' || true
echo "report: $out ($(wc -l < "$out") steps)"
jq -s '[.[].rules[]] | group_by(.rule) | map({rule: .[0].rule, selected: (map(.selected)|add), changed: (map(.changed)|add)}) | map(. + {precision: (if .selected > 0 then .changed / .selected else 0 end)})' "$out" 2>/dev/null || true
