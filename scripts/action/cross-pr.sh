#!/bin/sh
# Cross-PR overlap for the Action (input cross-pr, off by default).
#
#   cross-pr.sh <this pull request's evidence> <overlap output>
#
# Lists the repository's open pull requests, newest first, at most MAX_PRS
# (20) besides this one, and for each downloads the evidence its own GraphLume
# run uploaded (the graphlume-evidence-<sha> artifact of the newest run of its
# head commit). Pull requests without evidence are skipped. It stops looking
# after TIME_CAP_SECONDS (120). Then `graphlume --json overlap` compares the
# files and writes <overlap output>.
#
# Read-only: it calls the GitHub API with the job's token (actions: read,
# pull-requests: read) and only parses the downloaded JSON; nothing from
# another pull request is run. Any failure prints one notice, leaves no
# output, and exits 0: the note is skipped, the job goes on.
#
# Environment: GH_TOKEN, REPO (owner/name), PR (this pull request's number),
# MAX_PRS, TIME_CAP_SECONDS, WORK_DIR (download directory).
set -u
this="${1:?usage: cross-pr.sh EVIDENCE OUT}"
out="${2:?usage: cross-pr.sh EVIDENCE OUT}"
max="${MAX_PRS:-20}"
cap="${TIME_CAP_SECONDS:-120}"
work="${WORK_DIR:-${RUNNER_TEMP:-/tmp}/graphlume-cross-pr}"
pr="${PR:-}"

skip() {
  echo "::notice::GraphLume cross-PR overlap skipped: $1"
  rm -f "$out"
  exit 0
}

case "$max" in '' | *[!0-9]*) skip "MAX_PRS is not a number" ;; esac
case "$cap" in '' | *[!0-9]*) skip "TIME_CAP_SECONDS is not a number" ;; esac
case "${REPO:-}" in */*) ;; *) skip "REPO is not owner/name" ;; esac
command -v gh >/dev/null 2>&1 || skip "gh is not installed"
command -v graphlume >/dev/null 2>&1 || skip "graphlume is not on PATH"
[ -f "$this" ] || skip "this pull request has no evidence file"

# Each API call is bounded where timeout(1) exists, so one stalled request
# cannot hold the job.
ghc() {
  if command -v timeout >/dev/null 2>&1; then
    timeout 30 gh "$@"
  else
    gh "$@"
  fi
}

start=$(date +%s)
rm -rf "$work"
mkdir -p "$work" || skip "cannot create $work"

list=$(ghc api "repos/$REPO/pulls?state=open&sort=created&direction=desc&per_page=$((max + 1))" \
  --jq '.[] | "\(.number) \(.user.login) \(.head.sha)"' 2>/dev/null) || skip "cannot list open pull requests"

set --
looked=0
while read -r number login sha; do
  case "$number" in '' | *[!0-9]*) continue ;; esac
  case "$sha" in '' | *[!0-9a-f]*) continue ;; esac
  login="${login%"[bot]"}"
  case "$login" in '' | *[!A-Za-z0-9-]*) login="unknown" ;; esac
  [ "$number" = "$pr" ] && continue
  [ "$looked" -ge "$max" ] && break
  if [ $(($(date +%s) - start)) -ge "$cap" ]; then
    echo "::notice::GraphLume cross-PR overlap stopped looking after ${cap}s ($looked pull requests)"
    break
  fi
  looked=$((looked + 1))
  runs=$(ghc api "repos/$REPO/actions/runs?event=pull_request&head_sha=$sha&per_page=10" \
    --jq '.workflow_runs[].id' 2>/dev/null) || continue
  for run in $runs; do
    case "$run" in '' | *[!0-9]*) continue ;; esac
    name=$(ghc api "repos/$REPO/actions/runs/$run/artifacts" \
      --jq '.artifacts[] | select(.expired | not) | select(.name | startswith("graphlume-evidence-")) | .name' 2>/dev/null | head -n 1)
    case "$name" in graphlume-evidence-*) ;; *) continue ;; esac
    case "$name" in *[!A-Za-z0-9-]*) break ;; esac
    dir="$work/$number"
    mkdir -p "$dir"
    if ghc run download "$run" --repo "$REPO" --name "$name" --dir "$dir" >/dev/null 2>&1 &&
      [ -f "$dir/evidence-pr-impact.json" ]; then
      set -- "$@" "#$number ($login)=$dir/evidence-pr-impact.json"
    fi
    break
  done
done <<EOF
$list
EOF

# The token is for the API calls above only.
unset GH_TOKEN GITHUB_TOKEN
echo "GraphLume cross-PR overlap: evidence from $# of $looked open pull requests"
graphlume --json overlap "$this" "$@" >"$out" 2>/dev/null || skip "graphlume overlap failed"
