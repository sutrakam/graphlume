#!/usr/bin/env bash
# Regression gate: indexing time grows no faster than the tree, fixed questions
# keep their golden answers, and every framework the docs claim has a fixture.
# Runs no model and touches no real project: every tree is a temp directory.
set -euo pipefail
cd "$(dirname "$0")/../.."
exec go test ./tests/regression/ -count=1 -run 'TestGrowthLinear|TestGrowthCheckFailsSuperlinear|TestGoldenAnswers|TestEveryClaimedFrameworkHasFixture' "$@"
