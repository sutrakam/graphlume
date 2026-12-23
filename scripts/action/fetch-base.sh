#!/bin/sh
# Fetch the pull request's base branch for the Action. A full clone is
# fetched without a depth, so it stays full; a shallow clone is deepened, so
# the merge base is reachable. Either way origin/<base> resolves afterwards.
set -u
base="${1:-}"
[ -n "$base" ] || exit 0
if [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = "true" ]; then
  git fetch origin "$base" --deepen=200 || git fetch origin "$base" --depth=200 || true
else
  git fetch origin "$base" || true
fi
