#!/usr/bin/env bash
#
# stress-tests.sh — run tests many times beside a CPU-saturating load.
#
# Usage:
#   scripts/stress-tests.sh
#
# By default it runs the three tests that failed only when about a hundred test
# packages ran at once (docs/plans/2026-11-29-perf-coverage-release-design.md,
# section D), and the test that a timed-out probe is reported as one, COUNT
# times each, while HOGS busy loops keep every CPU occupied.
# A test that waits on the wall clock fails here long before it fails in CI.
#
#   COUNT=20          runs of each test
#   HOGS=<2 x CPUs>   busy loops started beside the tests
#   SUITE_LOAD=0      1 also runs the whole test suite in a loop beside them,
#                     the load the failures were first seen under
#   RUN, PKGS         the -run pattern and the packages (default: the tests above)
#   OUT               where the log goes (default: a new temporary directory)
#
# On Apple Silicon GOARCH defaults to arm64: the go command there may itself be
# an amd64 build running under Rosetta, and the failures were seen in native
# arm64 test binaries. Elsewhere the go command's own architecture is used. The
# -timeout below is the test binary's overall limit for COUNT runs under load;
# it is not a wait inside any test.
#
# Exit status is go test's: 0 means every run of every test passed.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

if [ -z "${GOARCH:-}" ] && [ "$(uname -s)" = Darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then
	export GOARCH=arm64
fi
COUNT="${COUNT:-20}"
HOGS="${HOGS:-$(($(getconf _NPROCESSORS_ONLN) * 2))}"
SUITE_LOAD="${SUITE_LOAD:-0}"
RUN="${RUN:-^(TestHooksInstalledFromLinkedWorktreeRun|TestCPPStandInIsPlannedRunCachedAndImported|TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported|TestATimedOutProbeIsReportedAsTimedOut)\$}"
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

# Each background job gets its own process group, so it is stopped whole. The
# load loops also stop on their own once this script is gone, however it went:
# a loop in its own process group is out of reach of a signal sent to ours.
set -m
load=()
stop_load() {
	for pgid in ${load[@]+"${load[@]}"}; do
		kill -TERM -- "-$pgid" 2>/dev/null
	done
	wait 2>/dev/null
}
trap stop_load EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

i=0
while [ "$i" -lt "$HOGS" ]; do
	(while kill -0 "$$" 2>/dev/null; do :; done) &
	load+=("$!")
	i=$((i + 1))
done
if [ "$SUITE_LOAD" = 1 ]; then
	(while kill -0 "$$" 2>/dev/null; do go test -count=1 -p 100 ./... >/dev/null 2>&1; done) &
	load+=("$!")
fi

echo "load: $HOGS busy loops, suite load $SUITE_LOAD; $COUNT runs each; GOARCH=${GOARCH:-native}"
start=$SECONDS
# The tests run as a background job that the script waits for: a signal
# interrupts the wait at once (it would wait for a foreground command to end),
# and stop_load stops the tests with the load.
# shellcheck disable=SC2086
go test -count="$COUNT" -p 16 -timeout 60m -run "$RUN" -v $PKGS >"$log" 2>&1 &
load+=("$!")
wait "$!"
status=$?
stop_load # the load is not needed past the tests; the EXIT trap covers every other way out
echo "took $((SECONDS - start))s; log: $log"
echo "passed: $(grep -c '^--- PASS' "$log")  failed: $(grep -c '^--- FAIL' "$log")"
grep -E -A4 '^--- FAIL' "$log" | head -80
exit "$status"
