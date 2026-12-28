#!/usr/bin/env bash
#
# ci-local.sh: run the lint, test and build jobs of .github/workflows/ci.yml
# on this machine, in the same order and with the same commands, and stop at
# the first failure. A green run here is what a green CI run checks, so run it
# before starting CI. When you change a step in ci.yml, change it here too.
#
# Usage: scripts/ci-local.sh [--quick]
#   --quick   lint and the race-detector tests only (skips the end-to-end run,
#             the fixture benchmark, the portal tests, cross-compilation,
#             govulncheck, the CGO differential and the zero-egress gate)
#
# The end-to-end steps run on a temporary worktree of HEAD, so commit first.
# Not reproduced: the optional Windows and deep jobs (fuzz, scale, soak,
# latency, real repositories). Start those from the Actions tab.
#
# Three CI jobs need what not every machine has, and are skipped with a
# notice when it is missing:
#   portal end-to-end   npx, and Playwright installed in tests/portal
#                       ((cd tests/portal && npm ci && npx playwright install chromium))
#   CGO differential    a C compiler (go env CC)
#   built-in model      the pinned model asset: GRAPHLUME_MODEL_ASSET=<file>,
#   and zero egress     or scripts/release/build-model.sh rebuilding it from
#                       the upstream weights; zero egress also needs a running
#                       docker
# GRAPHLUME_CI_STRICT=1 turns each of those skips into a failure, so a gate
# that must match CI cannot pass having run less than CI does.
set -euo pipefail

GOLANGCI_LINT_VERSION="v2.15.0"
QUICK=0
case "${1:-}" in
  --quick) QUICK=1 ;;
  "") ;;
  *) echo "usage: $0 [--quick]" >&2; exit 2 ;;
esac

cd "$(git rev-parse --show-toplevel)"
step() { printf '\n\033[1m==> %s\033[0m\n' "$1"; }
# skip <step> <why>: a step whose prerequisite this machine lacks. A notice,
# or with GRAPHLUME_CI_STRICT=1 a failure.
skipped=""
skip() {
  if [ "${GRAPHLUME_CI_STRICT:-0}" = 1 ]; then
    printf '\n\033[31mFAILED\033[0m at: %s: %s (GRAPHLUME_CI_STRICT=1 requires this step)\n' "$1" "$2" >&2
    exit 1
  fi
  printf '\033[33mskipped:\033[0m %s\n' "$2" >&2
  skipped="${skipped}  - $1: $2"$'\n'
}
trap 'printf "\n\033[31mFAILED\033[0m at: %s\n" "${current:-setup}" >&2' ERR
# finished is set at the end of a run. An unset variable ends bash 3.2 (macOS)
# without the ERR trap, and an EXIT trap then turned that into exit 0.
finished=0
leave() { local rc=$?; eval "${cleanup:-:}"; [ "$finished" = 1 ] || [ "$rc" -ne 0 ] || { echo "stopped at: ${current:-setup}" >&2; rc=1; }; exit "$rc"; }
trap leave EXIT

# --- toolchain architecture --------------------------------------------------
# An amd64 Go on an Apple-silicon Mac runs under Rosetta: timing tests and
# benchmarks run slower and noisier than CI's, and default builds are x86.
# The race detector under Rosetta is many times slower, enough for the large
# packages to pass their 30-minute timeout. Unless GOARCH is set, the tests are
# built for arm64 and run natively; the compiler itself stays translated.
if [ "$(uname -s)" = Darwin ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ] &&
	[ "$(go env GOHOSTARCH)" != arm64 ]; then
	printf '\033[33mwarning:\033[0m go is %s/%s on an arm64 Mac (Rosetta); install the darwin-arm64 Go from https://go.dev/dl/.\n' \
		"$(go env GOHOSTOS)" "$(go env GOHOSTARCH)" >&2
	if [ -z "${GOARCH:-}" ]; then
		export GOARCH=arm64
		printf '         Building the tests for arm64 (GOARCH=arm64) so they run natively.\n' >&2
	fi
fi

# --- lint -------------------------------------------------------------------
current="gofmt"; step "$current"
# Tracked files only, as a CI checkout holds: `gofmt -l .` also walked the
# untracked worktrees agents leave under .claude/, and failed on their copies.
unformatted=$(git ls-files -z -- '*.go' | xargs -0 gofmt -l)
if [ -n "$unformatted" ]; then echo "run gofmt on:"; echo "$unformatted"; exit 1; fi

current="go vet"; step "$current"
go vet ./...
go vet -tags soak ./tests/soak/...
go vet -tags perf ./internal/context/...
go vet -tags otel ./internal/observe/...

current="golangci-lint"; step "$current"
if ! golangci-lint version 2>/dev/null | grep -q "version ${GOLANGCI_LINT_VERSION#v}"; then
  echo "CI uses golangci-lint $GOLANGCI_LINT_VERSION. Install it with:"
  echo "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$GOLANGCI_LINT_VERSION"
  exit 1
fi
golangci-lint run ./...

current="go.mod is tidy"; step "$current"
# Checked in a scratch copy, so a failure here never rewrites your go.mod.
tmp=$(mktemp -d); cleanup='rm -rf "$tmp"'
cp go.mod go.sum "$tmp/"
go mod tidy
if ! diff -q go.mod "$tmp/go.mod" >/dev/null || ! diff -q go.sum "$tmp/go.sum" >/dev/null; then
  cp "$tmp/go.mod" "$tmp/go.sum" .
  echo "go.mod or go.sum is not tidy: run go mod tidy and commit the result"; exit 1
fi

current="THIRD_PARTY.md matches the module graph"; step "$current"
go run ./cmd/graphlume licenses --check

# --- test -------------------------------------------------------------------
# The tests run with PATH cut down to go and git, as on a hosted runner. With
# this machine's own PATH, a test can quietly depend on a tool installed here
# (claude, node, an indexer) and pass locally while it fails in CI.
minbin="$tmp/minbin"
mkdir -p "$minbin"
for tool in go gofmt git; do ln -sf "$(command -v "$tool")" "$minbin/$tool"; done
fullpath="$PATH"
export PATH="$minbin:/usr/bin:/bin:/usr/sbin:/sbin"

current="unit and integration tests (race detector, coverage)"; step "$current"
pkgs=$(go list ./... | grep -v -e '/internal/cli$' -e '/internal/mcp$' -e '/internal/parse$' -e '/internal/pipeline$')
# Four test binaries at a time, as on CI's 4-core runners: with one per CPU
# the race detector's memory (5-10x) sends a laptop into swap and the large
# packages pass their timeout. GRAPHLUME_CI_PARALLEL overrides it.
go test -race -p "${GRAPHLUME_CI_PARALLEL:-4}" -covermode=atomic -coverprofile="$tmp/coverage.out" -timeout 30m $pkgs

# CI splits internal/mcp across two runners, internal/parse across four and
# internal/pipeline across twelve (ci.yml test-sharded), each shard with a
# 25-minute bound and its own profile; the coverage job checks them together.
# internal/mcp and internal/parse run one shard after another. internal/pipeline
# runs its tests one at a time, so its shards run 4 at once (each uses about
# one core).
shard_list() { # pkg shard of
  go test -race -covermode=atomic -list . "./internal/$1/" | grep -E '^(Test|Example|Fuzz)' | awk -v n="$3" -v s="$2" 'NR % n == s % n' | paste -sd '|' -
}
for part in "mcp 1 2" "mcp 2 2" "parse 1 4" "parse 2 4" "parse 3 4" "parse 4 4"; do
  read -r pkg shard of <<< "$part"
  current="internal/$pkg tests, shard $shard of $of (race detector)"; step "$current"
  go test -race -covermode=atomic -coverprofile="$tmp/coverage-$pkg-$shard.out" -timeout 25m \
    -run "^($(shard_list "$pkg" "$shard" "$of"))\$" "./internal/$pkg/"
  cat "$tmp/coverage-$pkg-$shard.out" >> "$tmp/coverage.out"
done
for wave in "1 2 3 4" "5 6 7 8" "9 10 11 12"; do
  current="internal/pipeline tests, shards $wave of 12 (race detector)"; step "$current"
  pids=""
  for shard in $wave; do
    go test -race -covermode=atomic -coverprofile="$tmp/coverage-pipeline-$shard.out" -timeout 25m \
      -run "^($(shard_list pipeline "$shard" 12))\$" ./internal/pipeline/ >"$tmp/pipeline-$shard.log" 2>&1 &
    pids="$pids $!"
  done
  failed=0
  for pid in $pids; do wait "$pid" || failed=1; done
  for shard in $wave; do echo "-- shard $shard of 12"; cat "$tmp/pipeline-$shard.log"; done
  [ "$failed" -eq 0 ] || exit 1
  for shard in $wave; do cat "$tmp/coverage-pipeline-$shard.out" >> "$tmp/coverage.out"; done
done

current="coverage by package, held to tests/coverage/ci-floors.txt"; step "$current"
GRAPHLUME_CI_COVER_PROFILE="$tmp/coverage.out" go test -count=1 -run TestCoverageHoldsTheCIFloors ./tests/coverage/

# CI splits internal/cli across twelve runners (ci.yml test-cli), each with a
# 25-minute bound. The same split and bound here, three at a time with a CI
# runner's four CPUs each, so a shard that would time out there does so here.
for wave in "1 2 3" "4 5 6" "7 8 9" "10 11 12"; do
  current="internal/cli tests, shards $wave of 12 (race detector)"; step "$current"
  pids=""
  for shard in $wave; do
    tests=$(go test -tags slow -race -list . ./internal/cli/ | grep -E '^(Test|Example|Fuzz)' | awk -v n=12 -v s="$shard" 'NR % n == s % n')
    [ -n "$tests" ]
    GOMAXPROCS=4 go test -tags slow -race -timeout 25m -run "^($(echo "$tests" | paste -sd '|' -))\$" ./internal/cli/ >"$tmp/cli-$shard.log" 2>&1 &
    pids="$pids $!"
  done
  failed=0
  for pid in $pids; do wait "$pid" || failed=1; done
  for shard in $wave; do echo "-- shard $shard of 12"; cat "$tmp/cli-$shard.log"; done
  [ "$failed" -eq 0 ] || exit 1
done

if [ "$QUICK" = 1 ]; then finished=1; printf '\n\033[32mquick checks passed\033[0m\n'; exit 0; fi

gl="$tmp/graphlume"
# The end-to-end steps register projects and write agent configs under HOME,
# so they get a throwaway one: your own registry and configs stay untouched.
mkdir -p "$tmp/home"
realhome="$HOME" realxdg="${XDG_CONFIG_HOME-}"
# GOENV keeps the settings made with `go env -w` (proxy, private modules,
# toolchain), whose file lives under the real HOME.
GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" GOPATH="$(go env GOPATH)" GOENV="$(go env GOENV)"
export GOMODCACHE GOCACHE GOPATH GOENV
export HOME="$tmp/home" XDG_CONFIG_HOME="$tmp/home/.config"
current="end-to-end on this repository"; step "$current"
go build -tags "$(scripts/grammar-tags.sh)" -o "$gl" ./cmd/graphlume
work="$tmp/self"; git worktree add --quiet --detach "$work" HEAD
cleanup='git worktree remove --force "$work" 2>/dev/null; rm -rf "$tmp"'
(
  cd "$work"
  "$gl" -q init && "$gl" -q index && "$gl" -q resolve
  "$gl" compile "Add a confidence floor to impact traversal" --json > "$tmp/contract.json"
  test -s "$tmp/contract.json"
  set +e
  "$gl" verify --contract "$tmp/contract.json" --changed internal/capability/impact/impact.go >/dev/null
  code=$?
  set -e
  [ "$code" -lt 2 ] || { echo "verify had nothing to check against (exit $code)"; exit 1; }
  "$gl" accuracy > "$tmp/accuracy.txt" 2>&1 || { cat "$tmp/accuracy.txt"; exit 1; }
  grep -q "NOT MEASURED\|Not measured" "$tmp/accuracy.txt"
  "$gl" docs --out "$tmp/docs-a" >/dev/null && "$gl" docs --out "$tmp/docs-b" >/dev/null
  diff -u "$tmp/docs-a/ARCHITECTURE.md" "$tmp/docs-b/ARCHITECTURE.md"
  diff -u "$tmp/docs-a/CAPABILITIES.md" "$tmp/docs-b/CAPABILITIES.md"
)

current="an index of the last release is still usable"; step "$current"
scripts/regression/gate.sh --old-index

current="retrieval benchmark on the bundled fixture"; step "$current"
(
  cd "$work/fixtures/payment-platform"
  "$gl" -q init && "$gl" -q index && "$gl" -q resolve
  "$gl" bench ../../fixtures/bench/payment.yml --fail-on-regression
)

export PATH="$fullpath" HOME="$realhome"
if [ -n "$realxdg" ]; then export XDG_CONFIG_HOME="$realxdg"; else unset XDG_CONFIG_HOME; fi

# ci.yml portal-e2e. CI installs Playwright and Chromium on every run; here
# they must already be installed, since that is a large download.
current="portal end-to-end (graphlume ui)"; step "$current"
if ! command -v npx >/dev/null 2>&1; then
  skip "$current" "npx is not installed (CI uses Node 22)"
elif [ ! -x tests/portal/node_modules/.bin/playwright ]; then
  skip "$current" "Playwright is not installed; run: (cd tests/portal && npm ci && npx playwright install chromium)"
else
  (cd tests/portal && npm run typecheck && CI=1 npm run test:ci)
fi

# --- build ------------------------------------------------------------------
current="wall-clock parser tests (without -race)"; step "$current"
go test -count=1 -run 'TestSwiftMaskRetryIsSkippedForAFileWithManyErrors|TestAnAbsurdlyNestedFileIsRecordedAsPartialQuickly|TestRetriesDoNotDisturbConcurrentParses|TestStatedTypesLinear|TestStatedTypesAdversarialScope' ./internal/parse/

current="write-ahead log bound (alone, without -race)"; step "$current"
go test -count=1 -run 'TestWriterBoundsWALWithoutGuard|TestWALStaysBoundedUnderReaders' ./internal/store/

current="shared-server memory bound (alone, without -race)"; step "$current"
go test -tags slow -count=1 -run '^TestSharedThirtyRelayProcessesMemory$' ./internal/cli/

current="cross-compile without CGO"; step "$current"
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  CGO_ENABLED=0 GOOS="${target%/*}" GOARCH="${target#*/}" go build -tags "$(scripts/grammar-tags.sh)" -trimpath -o /dev/null ./cmd/graphlume
done

current="release grammar set"; step "$current"
grammar_tags="$(scripts/grammar-tags.sh)"
go vet -tags "$grammar_tags" ./internal/grammarset/ ./internal/parse/ ./internal/langdetect/
GRAPHLUME_REQUIRE_RELEASE_GRAMMARS=1 go test -count=1 -tags "$grammar_tags" ./internal/grammarset/ ./internal/langdetect/ ./scripts/release/checkgrammars/
CGO_ENABLED=0 go build -tags "$grammar_tags" -trimpath -ldflags "-s -w" -o "$tmp/graphlume-release-grammars" ./cmd/graphlume
go run ./scripts/release/checkgrammars "$tmp/graphlume-release-grammars"

current="govulncheck"; step "$current"
go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# ci.yml cgo-differential.
current="CGO parser differential"; step "$current"
cc="$(go env CC)"
cc="${cc%% *}"
if [ -z "$cc" ] || ! command -v "$cc" >/dev/null 2>&1; then
  skip "$current" "no C compiler for cgo (go env CC is '${cc}')"
else
  CGO_ENABLED=1 go test -count=1 -tags cgo_parser -run 'Differential|TestBothBackendsLoadAndParse|TestCGO' ./internal/parse/
  CGO_ENABLED=1 go test -count=1 -tags cgo_parser -race -run 'TestGoPointer' ./internal/parse/
fi

# The model release binaries carry (-tags embedmodel): obtained once, checked
# against its pin by build-model.sh, then used by the built-in tests and the
# zero-egress gate.
asset_name=blink-code-16m-int8.glsm
model="$tmp/$asset_name"
if ! scripts/release/build-model.sh --out "$model" >/dev/null 2>"$tmp/build-model.err"; then
  model=""
fi

current="built-in semantic model (-tags embedmodel)"; step "$current"
if [ -z "$model" ]; then
  skip "$current" "the model asset $asset_name is not available (set GRAPHLUME_MODEL_ASSET to a local copy, or let scripts/release/build-model.sh reach huggingface.co): $(tail -n1 "$tmp/build-model.err")"
else
  builtin_asset="internal/semantic/builtin/$asset_name"
  placed=0
  if [ ! -f "$builtin_asset" ]; then cp "$model" "$builtin_asset"; placed=1; fi
  rc=0
  go vet -tags embedmodel ./internal/semantic/... ./internal/cli/ &&
    go test -count=1 -tags embedmodel ./internal/semantic/... &&
    go test -count=1 -tags embedmodel -run 'Builtin|Semantic|Init' ./internal/cli/ || rc=$?
  if [ "$placed" -eq 1 ]; then rm -f "$builtin_asset"; fi
  [ "$rc" -eq 0 ] || exit "$rc"
fi

# ci.yml zero-egress: the negative control must fail, and the gate must pass,
# with every connect traced.
current="zero egress (no network, every connect traced)"; step "$current"
if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  skip "$current" "docker is not installed or not running"
elif [ -z "$model" ]; then
  skip "$current" "the model asset $asset_name is not available (see the built-in model step)"
else
  rc=0
  scripts/verify-zero-egress.sh --model-asset "$model" --strace --negative-control || rc=$?
  if [ "$rc" -ne 1 ]; then
    printf '\n\033[31mFAILED\033[0m at: %s: the gate did not catch the negative control (exit %s)\n' "$current" "$rc" >&2
    exit 1
  fi
  scripts/verify-zero-egress.sh --model-asset "$model" --strace
fi

finished=1
if [ -n "$skipped" ]; then
  printf '\n\033[33mskipped, for want of a prerequisite (GRAPHLUME_CI_STRICT=1 makes these failures):\033[0m\n%s' "$skipped"
  printf '\033[32mevery other CI check passed\033[0m\n'
else
  printf '\n\033[32mall CI checks passed\033[0m\n'
fi
