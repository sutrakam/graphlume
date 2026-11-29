#!/usr/bin/env bash
#
# stress-tests.sh — run tests many times beside a CPU-saturating load.
#
# Usage:
#   scripts/stress-tests.sh
#
# By default it runs the three tests that failed only when about a hundred test
# packages ran at once (docs/plans/2026-11-29-perf-coverage-release-design.md,
# section D), COUNT times each, while HOGS busy loops keep every CPU occupied.
# A test that waits on the wall clock fails here long before it fails in CI.
#
#   COUNT=20          runs of each test
#   HOGS=<2 x CPUs>   busy loops started beside the tests
#   SUITE_LOAD=0      1 also runs the whole test suite in a loop beside them,
#                     the load the failures were first seen under
#   RUN, PKGS         the -run pattern and the packages (default: the three tests)
#   OUT               where the log goes (default: a new temporary directory)
#
# GOARCH defaults to arm64: on Apple Silicon the go command may itself be an
# amd64 build, and the failures were seen in native arm64 test binaries. The
# -timeout below is the test binary's overall limit for COUNT runs under load;
# it is not a wait inside any test.
#
# Exit status is go test's: 0 means every run of every test passed.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

export GOARCH="${GOARCH:-arm64}"
COUNT="${COUNT:-20}"
HOGS="${HOGS:-$(($(getconf _NPROCESSORS_ONLN) * 2))}"
SUITE_LOAD="${SUITE_LOAD:-0}"
RUN="${RUN:-^(TestHooksInstalledFromLinkedWorktreeRun|TestCPPStandInIsPlannedRunCachedAndImported|TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported)\$}"
PKGS="${PKGS:-./internal/cli ./internal/pipeline}"
OUT="${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/graphlume-stress.XXXXXX")}"
mkdir -p "$OUT"
log="$OUT/stress.log"

# Compile first, without load, so build time is not what the load slows.
# shellcheck disable=SC2086 # PKGS is a list of packages
if ! go test -count=1 -run '^$' $PKGS >"$OUT/build.log" 2>&1; then
	cat "$OUT/build.log" >&2
	exit 2
fi

set -m # each background job gets its own process group, so it is stopped whole
load=()
stop_load() {
	for pgid in ${load[@]+"${load[@]}"}; do
		kill -TERM -- "-$pgid" 2>/dev/null
	done
	wait 2>/dev/null
}
trap stop_load EXIT INT TERM

i=0
while [ "$i" -lt "$HOGS" ]; do
	(while :; do :; done) &
	load+=("$!")
	i=$((i + 1))
done
if [ "$SUITE_LOAD" = 1 ]; then
	(while :; do go test -count=1 -p 100 ./... >/dev/null 2>&1; done) &
	load+=("$!")
fi

echo "load: $HOGS busy loops, suite load $SUITE_LOAD; $COUNT runs each; GOARCH=$GOARCH"
start=$SECONDS
# shellcheck disable=SC2086
go test -count="$COUNT" -p 16 -timeout 60m -run "$RUN" -v $PKGS >"$log" 2>&1
status=$?
echo "took $((SECONDS - start))s; log: $log"
echo "passed: $(grep -c '^--- PASS' "$log")  failed: $(grep -c '^--- FAIL' "$log")"
grep -E -A4 '^--- FAIL' "$log" | head -80
exit "$status"
