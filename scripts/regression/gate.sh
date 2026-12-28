#!/usr/bin/env bash
# Release gate: indexing time grows no faster than the tree, fixed questions
# keep their golden answers, every framework the docs claim has a fixture, the
# answers the December 2026 audit found wrong stay right, agent answers and
# common commands stay inside their size and processor-time limits, and an
# index made by the last release is still usable.
# Runs no model and touches no real project: every tree is a temp directory.
#
# Usage: scripts/regression/gate.sh [--old-index] [go test flags]
#   --old-index   only the check that needs the last release's binary
#
# That binary is built from the tag below, which must be in this clone;
# GRAPHLUME_LAST_RELEASE_REPO=<clone> reads the tag from another clone, and
# GRAPHLUME_OLD_BIN=<file> uses a binary already built. After a release, move the
# tag to it.
set -euo pipefail
last_release=v1.0.0

cd "$(dirname "$0")/../.."
run='TestGrowthLinear|TestGrowthCheckFailsSuperlinear|TestGoldenAnswers|TestEveryClaimedFrameworkHasFixture|TestAudit'
if [ "${1:-}" = --old-index ]; then run='TestAuditIndexOfTheLastRelease'; shift; fi

if [ -z "${GRAPHLUME_OLD_BIN:-}" ]; then
  from="${GRAPHLUME_LAST_RELEASE_REPO:-.}"
  if ! git -C "$from" rev-parse -q --verify "refs/tags/$last_release^{commit}" >/dev/null; then
    echo "gate: the tag $last_release is not in the clone $from, so the index of the last release cannot be checked: git fetch origin tag $last_release" >&2
    exit 1
  fi
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  mkdir "$tmp/src"
  git -C "$from" archive "refs/tags/$last_release" | tar -x -C "$tmp/src"
  (cd "$tmp/src" && CGO_ENABLED=0 go build -o "$tmp/graphlume-$last_release" ./cmd/graphlume)
  export GRAPHLUME_OLD_BIN="$tmp/graphlume-$last_release"
fi
go test ./tests/regression/ -tags "$(sh scripts/grammar-tags.sh)" -count=1 -timeout 20m -run "$run" "$@"
