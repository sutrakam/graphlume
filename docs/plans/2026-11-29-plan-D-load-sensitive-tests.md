# D. Tests that time out under heavy load — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The three tests that failed only with about a hundred test packages running at once pass 20 times in a row beside a CPU-saturating load, without raising any deadline, and a version probe that runs out of time is reported as "timed out" instead of "not installed" or an empty version.

**Architecture:** Two waits depend on the wall clock. (1) Version probes: `Provisioner.Available` (`internal/indexer/provision.go:570`) and `probeOne` (`internal/indexer/toolchain.go:190`) run `<tool> --version` through `probeCommand` with `probeTimeout` = 10 s (`toolchain.go:35`). A probe killed by that deadline is treated like any other failure: for `rust-analyzer` it makes the indexer "not available" (`provision.go:592-598`), so `planStep` reports `rust-analyzer is not installed` (`orchestrate.go:550-553`); for `scip-clang` the version stays `""` and the user-channel pin has no version to fall back to (`provision.go:338-345`, `pipeline/compilerindex.go:276-289`). The product fix marks a timed-out probe (`Installed.ProbeTimedOut`, `ToolStatus.TimedOut`) and says "timed out" where it used to say "not installed" or nothing. The tests fix: the stand-in tests answer version probes through an injected `indexer.Runner` whose answer does not depend on scheduling, while the indexing run itself still executes the stand-in script. (2) The hooks test polls a record file for a fixed 100 × 50 ms (`internal/cli/hooks_worktree_test.go:76-83`); it now waits on a completion marker the stand-in writes atomically.

**Tech Stack:** Go 1.26 (the `go` command on this Mac is darwin/amd64, so every test command sets `GOARCH=arm64` to build and run native arm64 test binaries, as the failing run did), POSIX sh stand-ins, bash for the harness. Design: `docs/plans/2026-11-29-perf-coverage-release-design.md` §D.

**Rules:** no `t.Skip`, retries, longer timeouts, build tags, `//nolint`, weakened assertions or relaxed budgets. `probeTimeout`, `DefaultTimeout`, `DefaultCompilerIndexTimeout` and `waitDelay` are not touched. Work on `dev`. Commit with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution. Never push. This plan file and the design are never committed.

---

## File map

| File | Responsibility |
|---|---|
| `scripts/stress-tests.sh` (create) | runs chosen tests COUNT times beside busy loops (and optionally the whole suite); the reproduction and the acceptance gate |
| `internal/indexer/toolchain.go` (modify: imports, `ToolStatus` ~line 93, `Summary` line 132, `probeOne` line 190; add `probeTimedOut`) | classify a probe stopped by its deadline; `Toolchain.Summary` says "timed out" |
| `internal/indexer/provision.go` (modify: `Installed` line 516, `Available` line 570, `dockerAvailable` line 603) | `Installed.ProbeTimedOut`; a slow tool is not reported absent |
| `internal/indexer/orchestrate.go` (modify: `planStep` lines 544-549; add `probeTimedOutNote`, `probeTimedOutReason`) | a step says "timed out": a note when the tool still runs, the blocked reason when it cannot |
| `internal/indexer/probetimeout_test.go` (create) | unit tests with the fake runner: `Available`, `NewPlanWith`, `Probe`/`Summary` |
| `internal/pipeline/standin_runner_test.go` (create) | `standInRunner`: answers stand-ins' version probes from their banners, runs everything else for real; the end-to-end timed-out test |
| `internal/pipeline/compilerindex_cpprust_test.go` (modify) | the C/C++ and Rust stand-in tests pass `Runner: standInRunner{…}` |
| `internal/pipeline/compilerrestore_test.go` (modify `restoreRepo`, line 53) | same, for the Rust stand-in the restore tests share |
| `internal/cli/hooks_worktree_test.go` (modify lines 47-86) | stand-in renames its record into place; the test waits for it with no budget of its own |

---

## Before you start

- [ ] **Record the base commit** (Task 8 compares against it):

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git switch dev
git rev-parse HEAD > "${TMPDIR:-/tmp}/graphlume-plan-d-base"
cat "${TMPDIR:-/tmp}/graphlume-plan-d-base"
```

Expected: one commit SHA (at the time of writing `9987240…`).

- [ ] **Confirm the three tests pass alone:**

```bash
GOARCH=arm64 go test -count=1 -run '^TestHooksInstalledFromLinkedWorktreeRun$' ./internal/cli
GOARCH=arm64 go test -count=1 -run '^(TestCPPStandInIsPlannedRunCachedAndImported|TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported)$' ./internal/pipeline
```

Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/cli` and `ok  	github.com/satyendrakumarsingh/graphlume/internal/pipeline`. If either fails without load, stop: this plan's premise does not hold.

---

### Task 1: Stress harness and baseline reproduction

**Files:**
- Create: `scripts/stress-tests.sh`

- [ ] **Step 1: Write the harness**

Create `scripts/stress-tests.sh`:

```bash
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
```

Then:

```bash
chmod +x scripts/stress-tests.sh
bash -n scripts/stress-tests.sh && echo syntax-ok
```

Expected: `syntax-ok`.

- [ ] **Step 2: Check the harness itself, without load**

```bash
HOGS=0 COUNT=1 scripts/stress-tests.sh
```

Expected (last lines): `passed: 3  failed: 0`, exit status 0.

Then check a loaded run leaves nothing behind: run `HOGS=2 COUNT=1 scripts/stress-tests.sh`, and after it returns run `pgrep -fl stress-tests.sh`. Expected: `passed: 3  failed: 0`, and no output from `pgrep` (the busy loops are subshells of the script and show its command line; none survive it).

- [ ] **Step 3: Reproduce under load**

```bash
OUT="${TMPDIR:-/tmp}/graphlume-plan-d-baseline" scripts/stress-tests.sh
```

Expected: a non-zero exit and at least one `--- FAIL` line among `TestHooksInstalledFromLinkedWorktreeRun`, `TestCPPStandInIsPlannedRunCachedAndImported` and `TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported`, with the messages seen in the full run: `the hook did not target the worktree …; recorded ""`, `version "": want what the tool reports about itself`, `without build opt-in: […rust-analyzer is not installed…]`.

If it prints `failed: 0`, raise the load to the one the failures were first seen under and run again:

```bash
OUT="${TMPDIR:-/tmp}/graphlume-plan-d-baseline" SUITE_LOAD=1 COUNT=20 scripts/stress-tests.sh
```

If that still prints `failed: 0`, note it, keep the settings that came closest (the slowest per-test times in the log), and continue: the waits fixed below are wall-clock waits by reading of the code, and Task 8 runs with the heaviest load used here.

- [ ] **Step 4: Write the baseline down**

```bash
B="${TMPDIR:-/tmp}/graphlume-plan-d-baseline"
{ echo "settings: HOGS=default SUITE_LOAD=<0 or 1, whichever reproduced> COUNT=20"
  grep -E '^--- (PASS|FAIL)' "$B/stress.log" | awk '{print $2, $3}' | sort | uniq -c; } > "$B/summary.txt"
cat "$B/summary.txt"
```

Edit the first line of `summary.txt` to the settings actually used. Expected: one count per test and outcome, for example `17 PASS: TestRustStandIn…` / `3 FAIL: TestRustStandIn…`.

- [ ] **Step 5: Commit the harness**

```bash
git add scripts/stress-tests.sh
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "scripts: a stress harness that runs tests beside a CPU-saturating load"
```

---

### Task 2: Find which wait expires (temporary diagnostics, nothing committed)

**Files:**
- Temporarily modify, then restore: `internal/pipeline/compilerindex_cpprust_test.go`, `internal/cli/hooks_worktree_test.go`
- Temporarily create, then delete: `internal/pipeline/zz_diag_test.go`

- [ ] **Step 1: Make the pipeline tests print every subprocess audit record**

```bash
cat > internal/pipeline/zz_diag_test.go <<'EOF'
package pipeline

import (
	"log/slog"
	"os"
)

// Temporary (plan D, Task 2): every subprocess audit record on stderr, so a
// stress run shows which wait expired. Deleted at the end of the task.
func diagLogger() *slog.Logger { return slog.New(slog.NewTextHandler(os.Stderr, nil)) }
EOF
sed -i '' 's/Config: allowAll()/Config: allowAll(), Logger: diagLogger()/g' internal/pipeline/compilerindex_cpprust_test.go
GOARCH=arm64 go vet ./internal/pipeline && echo vet-ok
```

Expected: `vet-ok`.

- [ ] **Step 2: Run the two pipeline tests under the load that reproduced**

```bash
D="${TMPDIR:-/tmp}/graphlume-plan-d-diag-pipeline"
OUT="$D" PKGS=./internal/pipeline \
  RUN='^(TestCPPStandInIsPlannedRunCachedAndImported|TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported)$' \
  scripts/stress-tests.sh
grep 'action=probe' "$D/stress.log" | grep -c 'timed_out=true'
grep 'action=probe' "$D/stress.log" | grep 'level=WARN' | grep -v 'timed_out=true' | head
```

(Add `SUITE_LOAD=1` if Task 1 needed it.) Expected: the first count is at least the number of pipeline failures; the second command prints nothing. A probe line looks like `level=WARN msg="indexer subprocess failed" action=probe argv="…/rust-analyzer --version" exit_code=-1 duration_ms=10003 indexer=rust-analyzer language=rust timed_out=true error="indexer: rust-analyzer timed out after 10s: context deadline exceeded"`.

If a failing run has a probe failure that is **not** `timed_out=true` (for example `text file busy` or `exec format error`), stop and report it to the owner: the cause is not the probe deadline and Tasks 3-6 do not address it.

- [ ] **Step 3: Restore the pipeline test**

```bash
git checkout -- internal/pipeline/compilerindex_cpprust_test.go
rm internal/pipeline/zz_diag_test.go
git status --short internal/pipeline
```

Expected: no output.

- [ ] **Step 4: Make the hooks test say whether the hook ran late or never**

```bash
python3 -I - <<'EOF'
p = 'internal/cli/hooks_worktree_test.go'
s = open(p).read()
anchor = '\tif !strings.Contains(got, "--project "+wt) {\n'
diag = '''\tif got == "" {
\t\tlate := time.Now()
\t\tfor time.Since(late) < 2*time.Minute {
\t\t\tif b, err := os.ReadFile(record); err == nil {
\t\t\t\tt.Logf("DIAG: the record appeared %s after the 5 s window closed: %q", time.Since(late).Round(time.Millisecond), b)
\t\t\t\tbreak
\t\t\t}
\t\t\ttime.Sleep(50 * time.Millisecond)
\t\t}
\t}
'''
assert s.count(anchor) == 1
open(p, 'w').write(s.replace(anchor, diag + anchor))
EOF
GOARCH=arm64 go vet ./internal/cli && echo vet-ok
```

Expected: `vet-ok`.

- [ ] **Step 5: Run the hooks test under load**

```bash
D="${TMPDIR:-/tmp}/graphlume-plan-d-diag-hooks"
OUT="$D" PKGS=./internal/cli RUN='^TestHooksInstalledFromLinkedWorktreeRun$' scripts/stress-tests.sh
grep 'DIAG:' "$D/stress.log"
```

Expected: one `DIAG: the record appeared …s after the 5 s window closed: "--project /…/wt auto-index\n"` line per failure — the hook ran, late. If a failure has no `DIAG:` line, the hook did not run within two more minutes either; stop and report that to the owner (the cause is not the fixed wait).

- [ ] **Step 6: Restore the hooks test and write the findings down**

```bash
git checkout -- internal/cli/hooks_worktree_test.go
git status --short internal/cli
```

Expected: no output. Append to `${TMPDIR:-/tmp}/graphlume-plan-d-baseline/summary.txt` one line per test: which wait expired (`probe deadline 10s` / `hook poll window 5s`) and the observed lateness (`duration_ms` of the timed-out probes; the `DIAG` delays). Task 8 quotes them.

---

### Task 3: `Available` says a probe timed out

**Files:**
- Create: `internal/indexer/probetimeout_test.go`
- Modify: `internal/indexer/toolchain.go` (imports; add `probeTimedOut` after `probeCommand`, line ~187)
- Modify: `internal/indexer/provision.go` (`Installed`, line 516; `Available`, lines 582-599; `dockerAvailable`, lines 617-619)

- [ ] **Step 1: Write the failing test**

Create `internal/indexer/probetimeout_test.go`:

```go
package indexer

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// timedOut answers a command the way ExecRunner does when the command's
// deadline kills it: the Result marked, the error wrapping DeadlineExceeded.
func timedOut(c Command) (Result, error) {
	return Result{ExitCode: -1, TimedOut: true},
		fmt.Errorf("indexer: %s timed out after %s: %w", filepath.Base(c.Path), probeTimeout, context.DeadlineExceeded)
}

// A version probe that runs out of time is not a missing tool. scip-clang on
// PATH is still found, with its version unknown; rust-analyzer cannot be told
// apart from a rustup proxy without the component, so it is not usable, but
// the reason is recorded as a timeout; a container image whose inspect timed
// out is likewise unknown, not absent.
func TestAvailableSaysATimedOutProbeTimedOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	clang, _ := PinFor(LangCPP)
	r := newFakeRunner("scip-clang")
	r.handle("scip-clang", timedOut)
	inst, ok := (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, clang)
	if !ok || inst.Path == "" {
		t.Fatalf("scip-clang on PATH whose probe timed out: ok=%v inst=%+v, want it found", ok, inst)
	}
	if !inst.ProbeTimedOut || inst.Version != "" {
		t.Errorf("inst = %+v, want ProbeTimedOut and no version", inst)
	}

	ra, _ := PinFor(LangRust)
	r = newFakeRunner("rust-analyzer")
	r.handle("rust-analyzer", timedOut)
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, ra)
	if ok || !inst.ProbeTimedOut {
		t.Errorf("rust-analyzer whose probe timed out: ok=%v inst=%+v, want not usable and ProbeTimedOut", ok, inst)
	}

	// The rustup proxy without the component exits non-zero at once: that is
	// absence, and stays absence.
	r = newFakeRunner("rust-analyzer")
	r.handle("rust-analyzer", func(Command) (Result, error) {
		return Result{ExitCode: 1, Stderr: []byte("error: Unknown binary 'rust-analyzer'")}, nil
	})
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, ra)
	if ok || inst.ProbeTimedOut {
		t.Errorf("proxy without the component: ok=%v inst=%+v, want absent and not a timeout", ok, inst)
	}

	ts, _ := PinFor(LangTypeScript)
	r = newFakeRunner("docker")
	r.handle("docker", timedOut)
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever, RunnerKind: RunnerDocker}).Available(ctx, ts)
	if ok || !inst.ProbeTimedOut {
		t.Errorf("docker image inspect timed out: ok=%v inst=%+v, want not usable and ProbeTimedOut", ok, inst)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `GOARCH=arm64 go test -count=1 -run '^TestAvailableSaysATimedOutProbeTimedOut$' ./internal/indexer`
Expected: FAIL to compile with `inst.ProbeTimedOut undefined (type Installed has no field or method ProbeTimedOut)`.

- [ ] **Step 3: Add the classification**

In `internal/indexer/toolchain.go`, add `"errors"` to the import block (it becomes `"context"`, `"errors"`, `"os"`, `"sort"`, `"strings"`, `"time"`), and add after `probeCommand` (which ends at line ~187):

```go
// probeTimedOut reports whether a probe was stopped by its deadline rather
// than answering. Runner.Run marks the Result and wraps
// context.DeadlineExceeded; either is enough, since a fake runner may set one.
// A tool that is slow to answer on a busy machine is not a tool that is
// absent, and the two are never reported the same way.
func probeTimedOut(res Result, err error) bool {
	return res.TimedOut || errors.Is(err, context.DeadlineExceeded)
}
```

In `internal/indexer/provision.go`, in `type Installed struct`, after the `Preexisting bool` field (end of the struct), add:

```go

	// ProbeTimedOut means the version probe (or, for an image, `docker image
	// inspect`) did not answer within probeTimeout. The tool was found; what
	// it is, or whether it can run, is unknown. It is said as a timeout, never
	// as "not installed" and never as an empty version.
	ProbeTimedOut bool
```

In `Available`, replace:

```go
		if runErr == nil && res.ExitCode == 0 {
			inst.Version = firstLine(string(res.Stdout))
			if inst.Version == "" {
				inst.Version = firstLine(string(res.Stderr))
			}
		} else if pin.Indexer == SCIPRustAnalyzer {
			// rustup puts a `rust-analyzer` proxy on PATH whether or not the
			// component is installed; without it the proxy exits non-zero on
			// every call. A binary that cannot report its version is not
			// something to run, and setup offers the component instead.
			return Installed{}, false
		}
```

with:

```go
		switch {
		case runErr == nil && res.ExitCode == 0:
			inst.Version = firstLine(string(res.Stdout))
			if inst.Version == "" {
				inst.Version = firstLine(string(res.Stderr))
			}
		case probeTimedOut(res, runErr):
			// Slow is not absent: a loaded machine misses the deadline, and
			// reading that as "not installed" sent people to install a tool
			// they have. rust-analyzer stays unusable, since a slow binary
			// cannot be told from a proxy without the component, but the
			// caller is told why.
			inst.ProbeTimedOut = true
			if pin.Indexer == SCIPRustAnalyzer {
				return inst, false
			}
		case pin.Indexer == SCIPRustAnalyzer:
			// rustup puts a `rust-analyzer` proxy on PATH whether or not the
			// component is installed; without it the proxy exits non-zero on
			// every call. A binary that cannot report its version is not
			// something to run, and setup offers the component instead.
			return Installed{}, false
		}
```

In `dockerAvailable`, replace:

```go
	if runErr != nil || res.ExitCode != 0 {
		return Installed{}, false
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Image: ref, Preexisting: true}, true
```

with:

```go
	if probeTimedOut(res, runErr) {
		// The daemon did not answer in time, so whether the image is here is
		// unknown: not usable now, and said as a timeout rather than absence.
		return Installed{Indexer: pin.Indexer, Image: ref, ProbeTimedOut: true}, false
	}
	if runErr != nil || res.ExitCode != 0 {
		return Installed{}, false
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Image: ref, Preexisting: true}, true
```

- [ ] **Step 4: Run the test and the package**

Run: `GOARCH=arm64 go test -count=1 -run '^TestAvailableSaysATimedOutProbeTimedOut$' ./internal/indexer`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/indexer`

Run: `GOARCH=arm64 go test -count=1 ./internal/indexer`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/indexer`

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/indexer
git add internal/indexer/toolchain.go internal/indexer/provision.go internal/indexer/probetimeout_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: a version probe that times out is a timeout, not a missing tool"
```

Expected: `gofmt -l` prints nothing.

---

### Task 4: The plan says "timed out" where it said "not installed"

**Files:**
- Modify: `internal/indexer/probetimeout_test.go`
- Modify: `internal/indexer/orchestrate.go` (`planStep`, lines 544-549; add two message functions after `missingToolsReason`, line ~611)

- [ ] **Step 1: Write the failing test**

Append to `internal/indexer/probetimeout_test.go` (add `"strings"` to its imports):

```go
// What a user reads. rust-analyzer whose probe timed out is blocked with a
// reason that says so, never "not installed", and nothing is offered for
// install; scip-clang that timed out still runs, with a note that its version
// is unknown.
func TestPlanSaysTimedOutWhereAProbeTimedOut(t *testing.T) {
	t.Parallel()
	rust := writeRepo(t, map[string]string{"Cargo.toml": "[package]\nname = \"a\"\n"})
	r := newFakeRunner("rust-analyzer", "cargo")
	r.handle("rust-analyzer", timedOut)
	plan, err := NewPlanWith(context.Background(), rust, nativeCfg(), Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Steps[0]
	if !s.Blocked || s.NeedsProvision || !strings.Contains(s.Reason, "timed out") || strings.Contains(s.Reason, "not installed") {
		t.Errorf("rust-analyzer probe timed out: blocked=%v needsProvision=%v reason %q; want blocked, said as a timeout, never as not installed",
			s.Blocked, s.NeedsProvision, s.Reason)
	}

	cpp := writeRepo(t, map[string]string{"compile_commands.json": "[]"})
	r = newFakeRunner("scip-clang")
	r.handle("scip-clang", timedOut)
	plan, err = NewPlanWith(context.Background(), cpp, nativeCfg(), Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	s = plan.Steps[0]
	if s.Blocked || s.Installed.Path == "" {
		t.Fatalf("scip-clang found but slow to answer: %+v, want it runnable", s)
	}
	if len(s.Notes) == 0 || !strings.Contains(s.Notes[len(s.Notes)-1], "timed out") {
		t.Errorf("notes %q: want the last one to say the version probe timed out", s.Notes)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `GOARCH=arm64 go test -count=1 -run '^TestPlanSaysTimedOutWhereAProbeTimedOut$' ./internal/indexer`
Expected: FAIL with `rust-analyzer probe timed out: blocked=true needsProvision=true reason "rust-analyzer is not installed; it is user-installed, and GraphLume does not install it …"` and `notes []: want the last one to say the version probe timed out`.

- [ ] **Step 3: Say it in the plan**

In `internal/indexer/orchestrate.go`, `planStep`, replace:

```go
	if inst, available := availableOnce(ctx, prov, pin, found); available {
		step.Installed = inst
		return step
	}

	step.NeedsProvision = true
```

with:

```go
	inst, available := availableOnce(ctx, prov, pin, found)
	if available {
		step.Installed = inst
		if inst.ProbeTimedOut {
			step.Notes = append(step.Notes, probeTimedOutNote(pin))
		}
		return step
	}
	if inst.ProbeTimedOut {
		// Found, but it did not answer in time, so whether it can run is
		// unknown. "Not installed" here sent people to install a tool they
		// have; nothing is offered or installed for a timeout.
		step.Blocked = true
		step.Reason = probeTimedOutReason(pin, inst)
		return step
	}

	step.NeedsProvision = true
```

After `missingToolsReason` (the function that ends `return reason` / `}` at line ~611), add:

```go
// probeTimedOutNote goes with a step whose indexer was found but did not
// answer its version probe in time: it runs, with its version unknown.
func probeTimedOutNote(pin Pin) string {
	return fmt.Sprintf("%s did not answer %s within %s (timed out); its version is unknown for this run",
		pin.Binary, strings.Join(pin.VersionArgs, " "), probeTimeout)
}

// probeTimedOutReason is why a step is blocked when the probe that decides
// whether its indexer can run timed out.
func probeTimedOutReason(pin Pin, inst Installed) string {
	if inst.Image != "" {
		return fmt.Sprintf("docker did not answer `docker image inspect %s` within %s (timed out), so whether the "+
			"pinned image is present is unknown; nothing was pulled or run: resolve again when the machine is less busy",
			inst.Image, probeTimeout)
	}
	return fmt.Sprintf("%s was found but did not answer %s within %s (timed out), so whether it can run is unknown; "+
		"nothing was installed or run: resolve again when the machine is less busy",
		pin.Binary, strings.Join(pin.VersionArgs, " "), probeTimeout)
}
```

(`fmt` and `strings` are already imported in `orchestrate.go`.)

- [ ] **Step 4: Run the test and the package**

Run: `GOARCH=arm64 go test -count=1 -run '^TestPlanSaysTimedOutWhereAProbeTimedOut$' ./internal/indexer`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/indexer`

Run: `GOARCH=arm64 go test -count=1 ./internal/indexer ./internal/pipeline ./internal/cli`
Expected: three `ok` lines.

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/indexer
git add internal/indexer/orchestrate.go internal/indexer/probetimeout_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: a plan says a probe timed out instead of calling the tool not installed"
```

---

### Task 5: `indexers list` says a toolchain probe timed out

**Files:**
- Modify: `internal/indexer/probetimeout_test.go`
- Modify: `internal/indexer/toolchain.go` (`ToolStatus`, after `ProbeErr` at line 93; `Summary`, lines 140-148; `probeOne`, lines 214-220)

- [ ] **Step 1: Write the failing test**

Append to `internal/indexer/probetimeout_test.go`:

```go
// The toolchain line `graphlume indexers list` prints: node on PATH stays
// present with the timeout said; docker, whose probe is the proof a daemon
// answers, is not usable, and is said to have timed out rather than be missing.
func TestProbeSaysATimedOutToolTimedOut(t *testing.T) {
	t.Parallel()
	r := newFakeRunner("node", "docker")
	r.handle("node", timedOut)
	r.handle("docker", timedOut)
	tc := Probe(context.Background(), r, nil, ToolNode, ToolDocker)
	if st := tc.Tools[ToolNode]; !st.Present || !st.TimedOut {
		t.Errorf("node = %+v, want present (it is on PATH) and TimedOut", st)
	}
	if st := tc.Tools[ToolDocker]; st.Present || !st.TimedOut {
		t.Errorf("docker = %+v, want not usable and TimedOut", st)
	}
	want := "docker: timed out (no answer within 10s), node: present, version probe timed out"
	if got := tc.Summary(); got != want {
		t.Errorf("Summary() = %q, want %q", got, want)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `GOARCH=arm64 go test -count=1 -run '^TestProbeSaysATimedOutToolTimedOut$' ./internal/indexer`
Expected: FAIL to compile with `st.TimedOut undefined (type ToolStatus has no field or method TimedOut)`.

- [ ] **Step 3: Implement**

In `internal/indexer/toolchain.go`, in `type ToolStatus struct`, after the `ProbeErr string` field, add:

```go

	// TimedOut means the probe did not answer within probeTimeout. A tool on
	// PATH stays Present (only its version is unknown); Docker, whose probe
	// is the proof of use, is not usable. Either way it is said as a timeout.
	TimedOut bool
```

In `Summary`, replace:

```go
		switch {
		case !st.Present:
			parts = append(parts, n+": missing")
		case st.Version != "":
			parts = append(parts, n+": "+st.Version)
		default:
			parts = append(parts, n+": present")
		}
```

with:

```go
		switch {
		case !st.Present && st.TimedOut:
			parts = append(parts, n+": timed out (no answer within "+probeTimeout.String()+")")
		case !st.Present:
			parts = append(parts, n+": missing")
		case st.Version != "":
			parts = append(parts, n+": "+st.Version)
		case st.TimedOut:
			parts = append(parts, n+": present, version probe timed out")
		default:
			parts = append(parts, n+": present")
		}
```

In `probeOne`, replace:

```go
	if runErr != nil {
		st.ProbeErr = runErr.Error()
		if p.requiresSuccess {
```

with:

```go
	if runErr != nil {
		st.ProbeErr = runErr.Error()
		st.TimedOut = probeTimedOut(res, runErr)
		if p.requiresSuccess {
```

- [ ] **Step 4: Run the test and the package**

Run: `GOARCH=arm64 go test -count=1 -run '^TestProbe' ./internal/indexer`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/indexer` (this also runs the existing `TestProbeToleratesAMissingTool`, `TestProbeDockerRequiresADaemon`, `TestProbeSurvivesARunnerError`, whose outputs are unchanged).

Run: `GOARCH=arm64 go test -count=1 ./internal/indexer ./internal/cli`
Expected: two `ok` lines.

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/indexer
git add internal/indexer/toolchain.go internal/indexer/probetimeout_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: the toolchain summary says a probe timed out instead of missing"
```

---

### Task 6: Stand-in tests answer version probes without depending on scheduling

**Files:**
- Create: `internal/pipeline/standin_runner_test.go`
- Modify: `internal/pipeline/compilerindex_cpprust_test.go` (lines 251-263, 449-461, 516-519)
- Modify: `internal/pipeline/compilerrestore_test.go` (lines 70-71)

- [ ] **Step 1: Write the failing end-to-end test**

Create `internal/pipeline/standin_runner_test.go`:

```go
package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A version probe that runs out of time is said as a timeout all the way to
// the step a user reads: rust-analyzer is not run and not called "not
// installed"; scip-clang runs, with a note that its version is unknown.
func TestATimedOutProbeIsReportedAsTimedOut(t *testing.T) {
	skipWithoutShell(t)
	ctx := context.Background()

	rf := rustFixture(t, singlePackage)
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", rustDocument())
	standIn(t, bins, "rust-analyzer", "rust-analyzer 1.80.0", " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho cargo 1.80.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	onlyPath(t, bins)
	r := standInRunner{banners: map[string]string{"cargo": "cargo 1.80.0"}, timedOut: map[string]bool{"rust-analyzer": true}}
	out := RunCompilerIndexers(ctx, rf.reg, rf.runID, CompilerIndexOptions{Root: rf.root, Config: allowAll(), AllowRepoBuild: true, Runner: r})
	if len(out.Steps) != 1 || out.Steps[0].Ran ||
		!strings.Contains(out.Steps[0].Skipped, "timed out") || strings.Contains(out.Steps[0].Skipped, "not installed") {
		t.Fatalf("rust steps = %+v, want one skipped step that says the probe timed out", out.Steps)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Error("rust-analyzer ran although whether it can run was unknown")
	}

	cf := nativeRepo(t, "src/geo.cpp", "cpp", map[string]string{
		"compile_commands.json": `[{"directory":"/build/repo","command":"c++ -c src/geo.cpp","file":"src/geo.cpp"}]`,
		"src/geo.cpp":           cppSource,
	})
	bins, scratch = t.TempDir(), t.TempDir()
	fixture, logFile = filepath.Join(scratch, "cpp.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "scip-clang", cppDocument())
	standIn(t, bins, "scip-clang", "scip-clang 0.3.2", "--index-output-path=", fixture, logFile)
	onlyPath(t, bins)
	r = standInRunner{timedOut: map[string]bool{"scip-clang": true}}
	out = RunCompilerIndexers(ctx, cf.reg, cf.runID, CompilerIndexOptions{Root: cf.root, Config: allowAll(), AllowRepoBuild: true, Runner: r})
	if len(out.Steps) != 1 || !out.Steps[0].Ran {
		t.Fatalf("cpp steps = %+v, want scip-clang to have run", out.Steps)
	}
	if notes := strings.Join(out.Steps[0].Notes, "\n"); !strings.Contains(notes, "scip-clang did not answer --version within 10s (timed out)") {
		t.Errorf("notes %q: want one saying scip-clang's version probe timed out", notes)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `GOARCH=arm64 go test -count=1 -run '^TestATimedOutProbeIsReportedAsTimedOut$' ./internal/pipeline`
Expected: FAIL to compile with `undefined: standInRunner`.

- [ ] **Step 3: Add the runner**

Append to `internal/pipeline/standin_runner_test.go` (and add `"fmt"` and `"github.com/satyendrakumarsingh/graphlume/internal/indexer"` to its imports):

```go
// standInRunner is the indexer.Runner the stand-in tests use. A version probe
// (a stand-in run with the single argument --version) is answered from the
// banner the stand-in was written with, or as a timeout for a binary named in
// timedOut; every other command, the indexing run included, runs the stand-in
// for real through ExecRunner.
//
// With a real subprocess the answer depended on the probe's 10 s deadline,
// which a machine running a hundred test packages at once missed: the step
// then read "not installed" or had no version, and the test failed for a
// reason that had nothing to do with what it tests.
type standInRunner struct {
	indexer.ExecRunner
	banners  map[string]string
	timedOut map[string]bool
}

func (r standInRunner) Run(ctx context.Context, c indexer.Command) (indexer.Result, error) {
	name := filepath.Base(c.Path)
	if len(c.Args) == 1 && c.Args[0] == "--version" {
		if r.timedOut[name] {
			return indexer.Result{Argv: c.Argv(), Dir: c.Dir, ExitCode: -1, TimedOut: true},
				fmt.Errorf("indexer: %s timed out after %s: %w", name, c.Timeout, context.DeadlineExceeded)
		}
		if b, ok := r.banners[name]; ok {
			return indexer.Result{Argv: c.Argv(), Dir: c.Dir, Stdout: []byte(b + "\n")}, nil
		}
	}
	return r.ExecRunner.Run(ctx, c)
}
```

Note: `indexer.ExecRunner` provides `LookPath`, so PATH lookup is unchanged; because the runner is not an `ExecRunner` itself, the off-PATH JDK search (`searchesOffPath`, `internal/indexer/jvmtools.go:137`) is off, which these tests (PATH is only the stand-ins' directory) want anyway.

- [ ] **Step 4: Run the new test**

Run: `GOARCH=arm64 go test -count=1 -run '^TestATimedOutProbeIsReportedAsTimedOut$' ./internal/pipeline`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/pipeline`

- [ ] **Step 5: Use the runner in the C/C++ stand-in test**

In `internal/pipeline/compilerindex_cpprust_test.go`, `TestCPPStandInIsPlannedRunCachedAndImported`, replace:

```go
	standIn(t, bins, "scip-clang", "scip-clang 0.3.2", "--index-output-path=", fixture, logFile)
	onlyPath(t, bins)

	// Without the opt-in the installed stand-in is not run: the compilers and
	// flags in compile_commands.json are the repository's to choose.
	blocked := RunCompilerIndexers(ctx, f.reg, f.runID, CompilerIndexOptions{Root: f.root, Config: allowAll()})
```

with:

```go
	standIn(t, bins, "scip-clang", "scip-clang 0.3.2", "--index-output-path=", fixture, logFile)
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"scip-clang": "scip-clang 0.3.2"}}

	// Without the opt-in the installed stand-in is not run: the compilers and
	// flags in compile_commands.json are the repository's to choose.
	blocked := RunCompilerIndexers(ctx, f.reg, f.runID, CompilerIndexOptions{Root: f.root, Config: allowAll(), Runner: probes})
```

and, a few lines below in the same test, replace:

```go
	opts := CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true}
	out := RunCompilerIndexers(ctx, f.reg, f.runID, opts)
	if out.Err != nil {
		t.Fatalf("pass: %v", out.Err)
	}
```

with:

```go
	opts := CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes}
	out := RunCompilerIndexers(ctx, f.reg, f.runID, opts)
	if out.Err != nil {
		t.Fatalf("pass: %v", out.Err)
	}
```

The `second` and `third` passes reuse `opts`, so they get the runner too. No assertion changes.

- [ ] **Step 6: Use the runner in the two Rust stand-in tests**

In `TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported`, replace:

```go
	onlyPath(t, bins)

	// Without the opt-in: rust-analyzer runs with safe config (no build scripts/macros, offline).
	out := RunCompilerIndexers(ctx, f.reg, f.runID, CompilerIndexOptions{Root: f.root, Config: allowAll()})
```

with:

```go
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"rust-analyzer": "rust-analyzer 1.80.0", "cargo": "cargo 1.80.0"}}

	// Without the opt-in: rust-analyzer runs with safe config (no build scripts/macros, offline).
	out := RunCompilerIndexers(ctx, f.reg, f.runID, CompilerIndexOptions{Root: f.root, Config: allowAll(), Runner: probes})
```

and replace:

```go
	opts := CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true}
	out = RunCompilerIndexers(ctx, f.reg, f.runID, opts)
```

with:

```go
	opts := CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes}
	out = RunCompilerIndexers(ctx, f.reg, f.runID, opts)
```

In `TestRustWorkspaceRunsFromRootAndCoversMembers` (same file, line ~518), replace:

```go
	out := RunCompilerIndexers(context.Background(), f.reg, f.runID,
		CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true})
```

with:

```go
	probes := standInRunner{banners: map[string]string{"rust-analyzer": "rust-analyzer 1.80.0", "cargo": "cargo 1.80.0"}}
	out := RunCompilerIndexers(context.Background(), f.reg, f.runID,
		CompilerIndexOptions{Root: f.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes})
```

- [ ] **Step 7: Use the runner in the restore tests' shared stand-in**

In `internal/pipeline/compilerrestore_test.go`, `restoreRepo`, replace:

```go
	onlyPath(t, bins)
	opts := CompilerIndexOptions{Root: h.root, Config: allowAll(), AllowRepoBuild: true}
```

with:

```go
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"rust-analyzer": "rust-analyzer 1.80.0", "cargo": "cargo 1.80.0"}}
	opts := CompilerIndexOptions{Root: h.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes}
```

- [ ] **Step 8: Run the package, then the stand-in tests under load**

Run: `GOARCH=arm64 go test -count=1 ./internal/pipeline`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/pipeline`

Run (add `SUITE_LOAD=1` if Task 1 needed it):

```bash
OUT="${TMPDIR:-/tmp}/graphlume-plan-d-task6" PKGS=./internal/pipeline \
  RUN='^(TestCPPStandInIsPlannedRunCachedAndImported|TestRustStandInRunsOnlyWithTheBuildOptInAndIsImported|TestRustWorkspaceRunsFromRootAndCoversMembers|TestATimedOutProbeIsReportedAsTimedOut|TestRefresh.*)$' \
  scripts/stress-tests.sh
```

Expected: `failed: 0`, exit status 0.

- [ ] **Step 9: Commit**

```bash
gofmt -l internal/pipeline
git add internal/pipeline/standin_runner_test.go internal/pipeline/compilerindex_cpprust_test.go internal/pipeline/compilerrestore_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: stand-in tests answer version probes without a wall-clock deadline

The C/C++ and Rust stand-in tests failed when about a hundred test packages
ran at once: the stand-in's --version probe missed its 10 s deadline. Their
probes are now answered from the stand-in's banner; the indexing run still
executes the stand-in. A new test shows a timed-out probe reaches the step
as \"timed out\"."
```

---

### Task 7: The hooks test waits for the hook's completion marker

**Files:**
- Modify: `internal/cli/hooks_worktree_test.go` (lines 47-53 the stand-in; lines 75-86 the wait; add `waitForHookRecord`)

- [ ] **Step 1: Make the stand-in's record its completion marker**

In `internal/cli/hooks_worktree_test.go`, replace:

```go
	// A stand-in binary that records the project it was asked to index.
	record := filepath.Join(base, "record.txt")
	bin := filepath.Join(base, "fakebin.sh")
	script := "#!/bin/sh\necho \"$@\" >> " + shellQuote(record) + "\n"
```

with:

```go
	// A stand-in binary that records the project it was asked to index. It
	// writes the record whole and renames it into place, so the record
	// existing is the hook's completion marker: once it is there, it is
	// complete.
	record := filepath.Join(base, "record.txt")
	bin := filepath.Join(base, "fakebin.sh")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" > " + shellQuote(record+".tmp") + "\n" +
		"mv " + shellQuote(record+".tmp") + " " + shellQuote(record) + "\n"
```

- [ ] **Step 2: Replace the fixed wait**

Replace:

```go
	var got string
	for i := 0; i < 100 && got == ""; i++ {
		if b, err := os.ReadFile(record); err == nil {
			got = string(b)
		} else {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !strings.Contains(got, "--project "+wt) {
```

with:

```go
	got := waitForHookRecord(t, record)
	if !strings.Contains(got, "--project "+wt) {
```

and add at the end of the file:

```go
// waitForHookRecord returns the stand-in's record once it exists. The hook
// starts the stand-in in the background after `git commit` has returned, so
// how long it takes depends only on how busy the machine is, and the wait has
// no budget of its own: it ends at the record, or, if the hook never ran,
// shortly before the test binary's own -timeout with a failure that says so.
func waitForHookRecord(t *testing.T, record string) string {
	t.Helper()
	deadline, bounded := t.Deadline()
	for {
		if b, err := os.ReadFile(record); err == nil {
			return string(b)
		}
		if bounded && time.Until(deadline) < 10*time.Second {
			t.Fatalf("the hook never wrote %s before the test binary's -timeout", record)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
```

- [ ] **Step 3: Run it alone**

Run: `GOARCH=arm64 go test -count=1 -run '^TestHooksInstalledFromLinkedWorktreeRun$' -v ./internal/cli`
Expected: `--- PASS: TestHooksInstalledFromLinkedWorktreeRun` and `ok  	github.com/satyendrakumarsingh/graphlume/internal/cli`.

- [ ] **Step 4: Run it under load**

```bash
OUT="${TMPDIR:-/tmp}/graphlume-plan-d-task7" PKGS=./internal/cli RUN='^TestHooksInstalledFromLinkedWorktreeRun$' scripts/stress-tests.sh
```

(Add `SUITE_LOAD=1` if Task 1 needed it.) Expected: `passed: 20  failed: 0`, exit status 0.

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/cli
git add internal/cli/hooks_worktree_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "cli: the worktree hook test waits for the hook's completion marker, not 5 s"
```

---

### Task 8: Acceptance under load

**Files:** none changed.

- [ ] **Step 1: The three tests, 20 runs each, under the heaviest load from Task 1**

```bash
OUT="${TMPDIR:-/tmp}/graphlume-plan-d-accept" COUNT=20 scripts/stress-tests.sh
```

(With `SUITE_LOAD=1` if Task 1 needed it to reproduce.) Expected: `passed: 60  failed: 0`, exit status 0. If anything fails, stop: do not raise a timeout or add a retry; read the failure, go back to Task 2's diagnostics for that test, and report to the owner.

- [ ] **Step 2: No deadline was raised**

```bash
BASE=$(cat "${TMPDIR:-/tmp}/graphlume-plan-d-base")
git diff "$BASE"..HEAD -- '*.go' | grep -E '^[-+].*(probeTimeout *=|DefaultTimeout *=|DefaultCompilerIndexTimeout *=|waitDelay *=|imagePullTimeout *=)'
```

Expected: no output.

- [ ] **Step 3: The touched packages pass normally, vet and lint are clean**

```bash
GOARCH=arm64 go test -count=1 ./internal/indexer ./internal/pipeline ./internal/cli
go vet ./internal/indexer ./internal/pipeline ./internal/cli
golangci-lint run ./internal/indexer/... ./internal/pipeline/... ./internal/cli/...
```

Expected: three `ok` lines; `go vet` silent; `golangci-lint` prints `0 issues.`

- [ ] **Step 4: Report**

Tell the owner, in a few lines: the baseline (`${TMPDIR:-/tmp}/graphlume-plan-d-baseline/summary.txt`: settings, failures per test, which wait expired and by how much), the acceptance result (`passed: 60  failed: 0` and the settings), and that no deadline changed (Step 2). Nothing is pushed. The CHANGELOG line ("a version probe that times out is reported as timed out, not as a missing tool") is written in plan F.

---

## Not in this plan

- `internal/cli/watch_test.go:100` and `internal/cli/symlink_escape_test.go:103` poll with `time.Sleep(50 * time.Millisecond)` too. They did not fail in the full run; if a stress run of `./internal/cli` with `RUN=.` shows them failing, they get the same treatment in a follow-up.
- `suggestInstalled` (`internal/indexer/suggest.go:140`) asks `Available` only for container images and keeps reading a timed-out `docker image inspect` as "not installed" in `status` suggestions; it is a suggestion, not a plan step, and is left as is.
- Tests in `internal/indexer` that probe a real `#!/bin/sh` binary (`provision_test.go:447`, `jvmtools_test.go:43`) keep the real deadline; they did not fail and they are the only tests that show a real banner is read from a real process.
