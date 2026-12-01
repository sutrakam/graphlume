# Audit plan 6: coverage gaps and guard tests

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the test gaps the 2026-11-30 audit found (`.tmp/graphlume-audit/TEST_GAPS.md`) that plans 1 to 4 do not, with tests of behaviour that matters rather than line-chasing; add the guard tests the audit asked for (large-index performance, portal repo switch and layout shift, one brand colour across portal, Studio and the README); and make the weekly coverage and performance runs part of CI.

**Architecture:** Measure first. The audit's low numbers came from a per-package profile (`go test -cover ./...`), which credits a function only to its own package's tests. A cross-package profile (`-coverpkg=./...`), measured for this plan on 2026-11-30 (`dev` at `eafff13`, arm64, `HOME` in a temp dir, 105 packages ok, about 12 minutes), tells a different story: total 85.7%, 211 functions at 0% instead of 661.

| Package | Audit (per package) | Cross-package | Floor now | Target after this plan |
|---|---|---|---|---|
| `internal/policy` | 36.0% | 91.0% | 90 | 90 (already met) |
| `internal/resolve/infer` | 53.4% | 89.0% | 88 | 88 (already met) |
| `internal/registry` | 55.1% | 81.4% | 80 | 81.5 (Task 9) |
| `internal/capability/missed` | 56.0% | 85.0% | 84 | 84 (already met) |
| `internal/enrich` | 58.1% | 64.5% | 63.5 | 85 (Task 7) |
| `internal/lsp` | 63.3% | 63.1% | 62 | 75 (Task 6) |
| `internal/procreg` | 67.2% | 70.3% | 69 | 90 (Task 8) |
| `pkg/model` | 67.3% | 93.1% | 92 | 92 (already met) |
| `internal/capability/captest` | — | 74.2% | 73 | 74 (Tasks 10, 11) |
| `internal/store` | — | 79.2% | 78 | 80.5 (Task 10) |
| `internal/capability/impact` | — | 86.5% | 85.5 | 88 (Task 5) |
| `internal/cli` (`ui.go` 57.4%, `ui_hub.go` 58.6%) | — | 77.0% | 76 | 77.5 (Tasks 2 to 4) |

So most of the "lowest packages" are covered from other packages' tests and need nothing. What remains at 0% and matters: the `ui` lifecycle (`ui stop`, `spawnHub`, `findHub`, `printProjects`, `portInUseGuidance`, `openInBrowser`, `humanAge`); `impact`'s `mergeImpacted` (25%) and `unrebase` (33%); the LSP client's `References`, RPC errors, `workspace/configuration` replies and `lookupEnclosing`; `enrich.OwnedCommand` (23.5%) and `Terminate` (0%), which decide whether GraphLume signals a process; `procreg`'s skip and refusal paths; `RejectInvariant` (0%) and an incremental update of a file's deployment units (`ReplaceFileInfra`, 0%); `store.LatestVersion`'s failure paths and `isBusy`. `TotalReached` in `capability/impact/fromdiff.go`, listed at 0% by the audit, is 100% covered cross-package and needs no task. `Registry.FreeSpace` and `captest.Sym.PartialParse` have no caller at all and are deleted (Task 10).

A Go test in a new package `tests/coverage` holds the floors; it skips unless `GRAPHLUME_COVER_PROFILE` names a profile, so `go test ./...` stays fast, and the weekly workflow sets it. The large-index performance smoke lives in `tests/scale` and follows that suite's rule (`tests/scale/doc.go`: not a build tag; small by default, large when `GRAPHLUME_SCALE_SYMBOLS` asks). The portal guards are Playwright specs in plan 3's `tests/portal` suite, using plan 5's second registered project.

**Tech Stack:** Go 1.26 (`GOARCH=arm64` locally: the toolchain is amd64 under Rosetta), `go tool cover`, Playwright 1.62.0 with plan 3's fixture, GitHub Actions (written, never triggered here), Python Pillow only for reading the README PNGs in a manual check.

**Ground rules for every task**

- Branch `dev`. Never push, tag or run CI on origin. Task 16 writes a workflow file; it does not run it.
- Commit with `git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "<area>: <sentence>"`. No `Co-Authored-By` or AI attribution line.
- Every command that indexes, opens a hub or runs the whole suite runs with `HOME` in a temp dir and Go's caches pinned, so it never reads or writes the real `~/.graphlume`:

```bash
export GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE) GOPATH=$(go env GOPATH)
export HOME=$(mktemp -d) XDG_CONFIG_HOME= GRAPHLUME_CONFIG_HOME=
```

  Without the first line Go downloads its toolchain again into the empty home (seen while measuring this plan).
- Test names below were checked against plans 1 to 4; none repeats one of theirs.

---

## File structure

| Path | Status | Responsibility |
|---|---|---|
| `tests/coverage/floors_test.go` | create | Merges a cross-package profile; fails a package below its floor |
| `tests/coverage/floors.txt` | create | Per-package floors |
| `internal/cli/ui.go` | modify | `startBrowser`, `hubProcesses`, `stopProcess` seams; `hubStartWait` becomes a variable |
| `internal/cli/ui_browser_test.go`, `ui_stop_test.go`, `ui_hubstart_test.go` | create | The `ui` lifecycle |
| `internal/capability/impact/fromdiff_merge_test.go` | create | `mergeImpacted`, `unrebase` through `AnalyzeDiff` |
| `internal/lsp/client_script_test.go` | create | References, RPC errors, configuration replies, cancellation, `lookupEnclosing`, `AvailableServers` |
| `internal/enrich/identity_unix_test.go` | create | `OwnedCommand`, `Terminate` |
| `internal/procreg/procreg_edges_test.go` | create | Skipped files, refusal when the registry path is a file |
| `internal/registry/invariants_reject_test.go` | create | A rejected invariant is never delivered |
| `internal/pipeline/incremental_infra_test.go` | create | An incremental update replaces a file's deployment units |
| `internal/store/migrate_latest_test.go` | create | `LatestVersion` on bad migration sets; `isBusy` |
| `internal/registry/compact.go`, `internal/capability/captest/captest.go` | modify | Delete `FreeSpace`, `PartialParse` (no callers) |
| `internal/capability/captest/synthetic.go` | modify | `CallRefsPerFile`, `SyntheticInfo.CallRefs` |
| `tests/scale/context_scale_test.go` | create | `context` < 10 s and `status` < 2 s at 300k symbols / 1.05M references |
| `internal/portal/assets/app.js` | modify | Recents kept per project |
| `tests/portal/specs/repo-switch.spec.ts`, `tests/portal/specs/cls.spec.ts` | create | Portal guards |
| `internal/portal/brand_test.go` | create | One brand colour: portal, favicons, Studio, README badge, doc images |
| `docs/assets/*.svg`, `README.md` | modify | Brand colours |
| `.github/workflows/weekly.yml` | create | Weekly coverage with floors, and the large-index smoke |
| `CHANGELOG.md` | modify | One `### Fixed` line (recents per project) |

---

## Task 0: Baseline

**Files:** none.

- [ ] **Step 1: What this plan builds on**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
git log --oneline -150 | grep -E "testhome|tests/portal: a Playwright suite|tests/portal: an estate of two more" 
ls tests/scale/main_test.go tests/portal/fixtures/portal.ts
```

Expected: three matching commits (plan 4 Task 5's `testhome`, plan 3 Task 1's suite, plan 5 Task 1's estate fixture) and both files present. Tasks 1 to 11 and 14 to 16 need only plan 4 Task 5 (every package that can reach the registry runs under a temp `HOME`); Task 12 needs plan 5 Task 1; Task 13 needs plan 3.

---

## Task 1: Measure true coverage, and hold it with per-package floors

**Files:**
- Create: `tests/coverage/floors_test.go`, `tests/coverage/floors.txt`

- [ ] **Step 1: Failing test for the merge**

`tests/coverage/floors_test.go`:

```go
// Package coverage holds GraphLume's per-package coverage floors (audit plan
// 6). The numbers are cross-package: a function counts as covered when any
// test in the module ran it, which is what go test -coverpkg=./... measures.
// A per-package profile credits a function only to its own package's tests,
// and on 2026-11-30 that made internal/policy look 36% covered when it was 91%.
package coverage

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/satyendrakumarsingh/graphlume/"

// packageCoverage reads a profile and returns each package's statement
// coverage and the total. A -coverpkg=./... profile lists one block once per
// test binary that compiled it; a block is covered when any of them hit it.
func packageCoverage(profile string) (map[string]float64, float64, error) {
	f, err := os.Open(profile) //nolint:gosec // G304: a path the caller names
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	type block struct {
		stmts int
		hit   bool
	}
	blocks := map[string]block{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		// github.com/x/y/file.go:12.3,14.5 2 1
		cut := strings.LastIndexByte(line, ' ')
		rest := line[:cut]
		cut2 := strings.LastIndexByte(rest, ' ')
		if cut < 0 || cut2 < 0 {
			return nil, 0, fmt.Errorf("%s: not a coverage line: %q", profile, line)
		}
		count, err1 := strconv.Atoi(line[cut+1:])
		stmts, err2 := strconv.Atoi(rest[cut2+1:])
		if err1 != nil || err2 != nil {
			return nil, 0, fmt.Errorf("%s: not a coverage line: %q", profile, line)
		}
		key := rest[:cut2]
		b := blocks[key]
		b.stmts, b.hit = stmts, b.hit || count > 0
		blocks[key] = b
	}
	if err := sc.Err(); err != nil {
		return nil, 0, err
	}
	per := map[string][2]int{}
	var all, hit int
	for key, b := range blocks {
		file := key[:strings.IndexByte(key, ':')]
		pkg := strings.TrimPrefix(path.Dir(file), module)
		p := per[pkg]
		p[0] += b.stmts
		all += b.stmts
		if b.hit {
			p[1] += b.stmts
			hit += b.stmts
		}
		per[pkg] = p
	}
	out := map[string]float64{}
	for pkg, p := range per {
		if p[0] > 0 {
			out[pkg] = 100 * float64(p[1]) / float64(p[0])
		}
	}
	return out, 100 * float64(hit) / float64(max(all, 1)), nil
}

// readFloors reads "package percent" lines; # starts a comment; TOTAL is the
// whole module.
func readFloors(name string) (map[string]float64, error) {
	b, err := os.ReadFile(name) //nolint:gosec // G304: a file next to this test
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for i, line := range strings.Split(string(b), "\n") {
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(f[len(f)-1], 64)
		if len(f) != 2 || err != nil {
			return nil, fmt.Errorf("%s:%d: want \"<package> <percent>\", got %q", name, i+1, line)
		}
		out[f[0]] = v
	}
	return out, nil
}

func TestPackageCoverageMergesBlocksAcrossTestBinaries(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.out")
	if err := os.WriteFile(p, []byte("mode: set\n"+
		module+"internal/a/a.go:1.1,2.1 3 0\n"+
		module+"internal/a/a.go:1.1,2.1 3 1\n"+ // the same block, hit by another binary
		module+"internal/a/a.go:3.1,4.1 1 0\n"+
		module+"internal/b/b.go:1.1,9.1 4 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, total, err := packageCoverage(p)
	if err != nil {
		t.Fatal(err)
	}
	if got["internal/a"] != 75 || got["internal/b"] != 100 {
		t.Errorf("per package = %v; want internal/a 75 (3 of 4 statements), internal/b 100", got)
	}
	if total != 87.5 {
		t.Errorf("total = %.1f; want 87.5 (7 of 8 statements)", total)
	}
}

// TestCoverageMeetsTheFloors needs a whole-suite profile, which takes about
// twelve minutes to make, so it skips unless GRAPHLUME_COVER_PROFILE names one.
// The weekly workflow sets it.
func TestCoverageMeetsTheFloors(t *testing.T) {
	profile := os.Getenv("GRAPHLUME_COVER_PROFILE")
	if profile == "" {
		t.Skip("set GRAPHLUME_COVER_PROFILE to a go test -coverpkg=./... profile to check the floors")
	}
	got, total, err := packageCoverage(profile)
	if err != nil {
		t.Fatal(err)
	}
	floors, err := readFloors("floors.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(floors))
	for name := range floors {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		floor := floors[name]
		have, ok := total, true
		if name != "TOTAL" {
			have, ok = got[name]
		}
		if !ok {
			t.Errorf("%s has a floor and no statements in the profile; fix its path or remove the line", name)
			continue
		}
		t.Logf("%-32s %5.1f%%  (floor %.1f%%)", name, have, floor)
		if have < floor {
			t.Errorf("%s: %.1f%% of statements covered, below its floor of %.1f%%", name, have, floor)
		}
	}
}
```

- [ ] **Step 2: Run, then make the floors test fail on purpose**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./tests/coverage/ -count=1 -v
```

Expected: `TestPackageCoverageMergesBlocksAcrossTestBinaries` passes (the merge lives in the test file) and `TestCoverageMeetsTheFloors` is `SKIP`. To see the floors test fail, make a profile and a floor it cannot meet:

```bash
mkdir -p .tmp/coverage
( export GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE) GOPATH=$(go env GOPATH); \
  HOME=$(mktemp -d) GOARCH=arm64 go test -count=1 -coverpkg=./... -coverprofile=.tmp/coverage/cover.out ./... > .tmp/coverage/test.log 2>&1 ); tail -3 .tmp/coverage/test.log
printf 'internal/procreg 99\n' > tests/coverage/floors.txt
GRAPHLUME_COVER_PROFILE=$PWD/.tmp/coverage/cover.out GOARCH=arm64 go test ./tests/coverage/ -run TestCoverageMeetsTheFloors -count=1 -v
```

Expected: the suite run ends with `ok` lines and no `FAIL` (about 12 minutes; the profile is about 650 MB, which is why it lives in `.tmp/`, ignored by `.git/info/exclude`); the floors test fails with `internal/procreg: 70.3% of statements covered, below its floor of 99.0%`.

- [ ] **Step 3: The floors as measured, and the list of what is really at 0%**

`tests/coverage/floors.txt`:

```
# Statement coverage floors, cross-package (go test -coverpkg=./...).
# Measured 2026-11-30 on dev@eafff13, darwin/arm64, and set one point below
# what was measured so a different platform's build tags do not trip them.
# Raise a floor when a package's coverage rises; never lower one to pass.
TOTAL                         84.5
internal/cli                  76
internal/mcp                  86
internal/registry             80
internal/policy               90
internal/policy/check         89.5
internal/resolve/infer        88
internal/capability/missed    84
internal/capability/impact    85.5
internal/capability/captest   73
internal/enrich               63.5
internal/lsp                  62
internal/procreg              69
internal/store                78
internal/uihub                86.5
internal/portal               96.5
internal/restapi              94.5
pkg/model                     92
```

Keep the function list for the tasks below (not committed: `.tmp/` is ignored):

```bash
GOARCH=arm64 go tool cover -func=.tmp/coverage/cover.out > .tmp/coverage/func.txt
awk '$NF=="0.0%"' .tmp/coverage/func.txt | wc -l
awk '$NF=="0.0%"' .tmp/coverage/func.txt | sed 's#github.com/satyendrakumarsingh/graphlume/##' | grep -E 'internal/(cli/ui|enrich|lsp|procreg|registry|store|capability/captest)'
```

Expected: `211`, and the list includes `cli/ui.go portInUseGuidance`, `cli/ui.go openInBrowser`, `cli/ui_hub.go spawnHub`, `printProjects`, `humanAge`, `enrich/identity_unix.go Terminate`, `lsp/client.go References`, `registry/invariants.go RejectInvariant`, `registry/infra.go ReplaceFileInfra`, `registry/compact.go FreeSpace`, `captest/captest.go PartialParse`. If a figure differs by more than a point from the table above, write the measured one into `floors.txt` (minus one) and note it in the commit message.

- [ ] **Step 4: Run and pass**

```bash
GRAPHLUME_COVER_PROFILE=$PWD/.tmp/coverage/cover.out GOARCH=arm64 go test ./tests/coverage/ -count=1 -v | tail -25
GOARCH=arm64 go test ./tests/coverage/ -count=1
```

Expected: every floor logged and `PASS`; without the variable, `ok` (the floors test skips).

- [ ] **Step 5: Commit**

```bash
git add tests/coverage/floors_test.go tests/coverage/floors.txt
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/coverage: per-package floors over a cross-package profile, as measured"
```

---

## Task 2: `ui`: the browser opener and the port-in-use guidance

**Files:**
- Modify: `internal/cli/ui.go:488-510` (`openBrowser`, `openInBrowser`)
- Create: `internal/cli/ui_browser_test.go`

`openBrowser` is already a seam the `--open` tests replace (`ui_test.go:321`), so `openInBrowser` itself never runs in a test. One more seam, around the process start, lets a test check the launcher and its arguments without opening a browser.

- [ ] **Step 1: Failing tests**

`internal/cli/ui_browser_test.go`:

```go
package cli

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// The URL reaches the launcher as one argument, never through a shell: on
// Windows `cmd /c start` would cut it at the first &.
func TestOpenInBrowserHandsTheURLToTheLauncherAsOneArgument(t *testing.T) {
	var started [][]string
	was := startBrowser
	startBrowser = func(c *exec.Cmd) error {
		started = append(started, append([]string(nil), c.Args...))
		return nil
	}
	t.Cleanup(func() { startBrowser = was })

	const u = "http://127.0.0.1:7777/p/a%20b/#/s/x?path=a&line=2"
	openInBrowser(u)
	want := map[string][]string{
		"darwin":  {"open", u},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", u},
	}[runtime.GOOS]
	if want == nil {
		want = []string{"xdg-open", u}
	}
	if len(started) != 1 || !slices.Equal(started[0], want) {
		t.Fatalf("started %v; want %v", started, want)
	}
	openInBrowser("")
	if len(started) != 1 {
		t.Errorf("an empty URL started %v", started[1:])
	}
}

func TestPortInUseGuidanceNamesTheHolderAndAnotherPort(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	done, err := procreg.Register(procreg.Entry{Command: "ui", Project: "/work/pay", Addr: "127.0.0.1:7777", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()

	msg := portInUseGuidance("127.0.0.1:7777", 7777, errors.New("address already in use"))
	pid := strconv.Itoa(os.Getpid())
	for _, want := range []string{
		"port 7777 is already in use (127.0.0.1:7777: address already in use)",
		"Running:   graphlume ui (PID " + pid + " · /work/pay)",
		"Stop it:   kill " + pid,
		"New port:  graphlume ui --port 8888",
		"List all:  graphlume ps",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("guidance lacks %q:\n%s", want, msg)
		}
	}
	alt := portInUseGuidance("127.0.0.1:8888", 8888, errors.New("in use"))
	if !strings.Contains(alt, "graphlume ui --port 8889") || strings.Contains(alt, "Running:") {
		t.Errorf("on 8888, with nothing recorded there, offer 8889 and name no holder:\n%s", alt)
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
GOARCH=arm64 go test ./internal/cli/ -run 'TestOpenInBrowser|TestPortInUseGuidance' -count=1
```

Expected: build failure `undefined: startBrowser`.

- [ ] **Step 3: Implement**

`internal/cli/ui.go`, directly above `// openBrowser is how --open opens the portal; a test replaces it.`:

```go
// startBrowser starts the launcher openInBrowser built; a test replaces it,
// so no test opens a browser.
var startBrowser = func(c *exec.Cmd) error { return c.Start() }
```

In `openInBrowser`, the last line `_ = cmd.Start()` becomes `_ = startBrowser(cmd)`.

- [ ] **Step 4: Run and pass**

```bash
GOARCH=arm64 go test ./internal/cli/ -run 'TestOpenInBrowser|TestPortInUseGuidance|TestUIOpen|TestUIWithoutOpen' -count=1
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/ui.go internal/cli/ui_browser_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ui: test the browser launcher's arguments and the port-in-use guidance without opening anything"
```

---

## Task 3: `ui stop`

**Files:**
- Modify: `internal/cli/ui.go:385-424` (`newUIStopCmd`), plus two seams above it
- Create: `internal/cli/ui_stop_test.go`

`ui stop` lists procreg entries and kills every `ui` process but itself; it was 4.5% covered, because a test cannot let it kill real processes. Two seams (the list and the kill) make the decision testable; the kill itself stays `os.FindProcess(pid).Kill()`.

- [ ] **Step 1: Failing tests**

`internal/cli/ui_stop_test.go`:

```go
package cli

import (
	stdctx "context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// stubHubProcesses makes ui stop see entries and record the pids it would
// signal; kill decides whether each signal succeeds.
func stubHubProcesses(t *testing.T, entries []procreg.Entry, listErr error, kill func(int) error) *[]int {
	t.Helper()
	var signalled []int
	wasList, wasStop := hubProcesses, stopProcess
	hubProcesses = func() ([]procreg.Entry, error) { return entries, listErr }
	stopProcess = func(pid int) error {
		signalled = append(signalled, pid)
		return kill(pid)
	}
	t.Cleanup(func() { hubProcesses, stopProcess = wasList, wasStop })
	return &signalled
}

func TestUIStopStopsEveryOtherHubAndSaysWhatItServed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := multirepo.MutateHubState(stdctx.Background(), home, func(s *multirepo.HubState) error {
		s.Attach("alpha")
		s.Attach("beta")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	signalled := stubHubProcesses(t, []procreg.Entry{
		{PID: 101, Command: "ui"}, {PID: 102, Command: "ui"}, {PID: 103, Command: "watch"},
		{PID: os.Getpid(), Command: "ui"}, {PID: 0, Command: "ui"},
	}, nil, func(pid int) error {
		if pid == 102 {
			return errors.New("operation not permitted")
		}
		return nil
	})

	out, err := runUICommand(t, t.TempDir(), "stop")
	if err != nil {
		t.Fatalf("ui stop: %v\n%s", err, out)
	}
	if !slices.Equal(*signalled, []int{101, 102}) {
		t.Errorf("signalled %v; want the two other hubs, never a watcher, itself or pid 0", *signalled)
	}
	if !strings.Contains(out, "Stopped 1 GraphLume portal process(es).") {
		t.Errorf("a kill that failed was counted as a stop:\n%s", out)
	}
	if !strings.Contains(out, "It was serving: alpha, beta.") {
		t.Errorf("ui stop does not say which projects stay attached:\n%s", out)
	}
}

func TestUIStopWithNoHubSaysSoAndSignalsNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	signalled := stubHubProcesses(t, []procreg.Entry{{PID: 7, Command: "serve"}}, nil, func(int) error { return nil })
	out, err := runUICommand(t, t.TempDir(), "stop")
	if err != nil || !strings.Contains(out, "No GraphLume portal hub is running.") || len(*signalled) != 0 {
		t.Errorf("err=%v signalled=%v\n%s", err, *signalled, out)
	}
}

func TestUIStopReportsAProcessListItCannotRead(t *testing.T) {
	stubHubProcesses(t, nil, errors.New("permission denied"), func(int) error { return nil })
	if _, err := runUICommand(t, t.TempDir(), "stop"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("err = %v; want the registry's error", err)
	}
}
```

- [ ] **Step 2: Run and fail**

`GOARCH=arm64 go test ./internal/cli/ -run TestUIStop -count=1` → build failure `undefined: hubProcesses`.

- [ ] **Step 3: Implement**

`internal/cli/ui.go`, above `func newUIStopCmd`:

```go
// hubProcesses and stopProcess are how ui stop finds and ends the hub. A test
// replaces both, so no test signals a real process.
var (
	hubProcesses = procreg.List
	stopProcess  = func(pid int) error {
		p, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		return p.Kill()
	}
)
```

In `newUIStopCmd`'s `RunE`, `entries, err := procreg.List()` becomes `entries, err := hubProcesses()`, and

```go
				if p, err := os.FindProcess(e.PID); err == nil && p.Kill() == nil {
					stopped++
				}
```

becomes

```go
				if stopProcess(e.PID) == nil {
					stopped++
				}
```

- [ ] **Step 4: Run and pass**

`GOARCH=arm64 go test ./internal/cli/ -run 'TestUIStop|TestUI' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/ui.go internal/cli/ui_stop_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ui stop: test which processes it stops and what it reports, through a seam around the kill"
```

---

## Task 4: The hub's start, discovery and project list

**Files:**
- Modify: `internal/cli/ui.go:63-64` (`hubStartWait` moves out of the `const` block)
- Create: `internal/cli/ui_hubstart_test.go`

`spawnHub` starts the hub through `startDetached`, which this package's `TestMain` already replaces with a recorder (`internal/cli/main_test.go:24`), so a test can check the command it would start without starting it, and answer as the hub with an `httptest` server. Plan 2 Task 8 changes `runningHubURL` (it calls `findHub` twice); these tests call `findHub` directly and are unaffected.

- [ ] **Step 1: Failing tests**

`internal/cli/ui_hubstart_test.go`:

```go
package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubAnswering serves /api/v1/hub as a hub would and returns its address.
func hubAnswering(t *testing.T, info map[string]any) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/hub" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return n
}

func globalFor(t *testing.T, root string) *Global {
	t.Helper()
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	return g
}

func lastDetachedStart(t *testing.T) []string {
	t.Helper()
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	if len(detachedStarts.cmds) == 0 {
		t.Fatal("nothing was started detached")
	}
	return detachedStarts.cmds[len(detachedStarts.cmds)-1]
}

func TestSpawnHubStartsTheHubDetachedAndJoinsItOnItsPort(t *testing.T) {
	home := t.TempDir()
	addr := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "version": "test", "pid": 4242})
	g := globalFor(t, t.TempDir())

	info, err := spawnHub(g, home, uiOptions{Host: "127.0.0.1", Port: portOf(t, addr)})
	if err != nil {
		t.Fatalf("spawnHub: %v", err)
	}
	if info.PID != 4242 || info.Address != addr {
		t.Errorf("joined %+v; want pid 4242 at %s", info, addr)
	}
	want := []string{"ui", "--foreground", "--port", strconv.Itoa(portOf(t, addr)), "--host", "127.0.0.1", "--project", g.Config().RepoRoot}
	if got := lastDetachedStart(t); !slices.Equal(got[1:], want) {
		t.Errorf("started %v; want <self> %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log")); err != nil {
		t.Errorf("the hub's output has no log file: %v", err)
	}
}

func TestSpawnHubOnAnyPortFindsTheHubThroughProcreg(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	addr := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": 5151})
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: addr, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	info, err := spawnHub(globalFor(t, t.TempDir()), t.TempDir(), uiOptions{Host: "127.0.0.1", Port: 0})
	if err != nil || info.PID != 5151 {
		t.Fatalf("spawnHub on port 0 = %+v, %v; want the hub procreg names", info, err)
	}
}

func TestSpawnHubSaysWhereTheLogIsWhenNothingAnswers(t *testing.T) {
	was := hubStartWait
	hubStartWait = 300 * time.Millisecond
	t.Cleanup(func() { hubStartWait = was })
	home := t.TempDir()
	_, err := spawnHub(globalFor(t, t.TempDir()), home, uiOptions{Host: "127.0.0.1", Port: freePort(t)})
	if err == nil || !strings.Contains(err.Error(), "did not answer within 300ms") ||
		!strings.Contains(err.Error(), filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log")) {
		t.Errorf("err = %v; want the wait and the log's path", err)
	}
}

func TestFindHubTellsAHubFromAForeignServerAndAFreePort(t *testing.T) {
	hub := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true})
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not a hub</html>"))
	}))
	t.Cleanup(foreign.Close)
	for _, tc := range []struct {
		name string
		port int
		want probeResult
	}{
		{"hub", portOf(t, hub), probeIsHub},
		{"foreign", portOf(t, foreign.Listener.Addr().String()), probeForeign},
		{"free", freePort(t), probeFree},
	} {
		if _, got, _ := findHub("127.0.0.1", tc.port); got != tc.want {
			t.Errorf("%s: findHub = %v, want %v", tc.name, got, tc.want)
		}
	}

	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	if _, res, addr := findHub("127.0.0.1", 0); res != probeFree || addr != "" {
		t.Errorf("port 0 with nothing recorded = %v %q; want free", res, addr)
	}
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: hub, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, res, addr := findHub("127.0.0.1", 0); res != probeIsHub || addr != hub {
		t.Errorf("port 0 with a recorded hub = %v %q; want %s", res, addr, hub)
	}
}

func TestPrintProjectsListsEveryProjectAndTheFixForEachProblem(t *testing.T) {
	var out bytes.Buffer
	now := time.Now().UTC()
	if err := printProjects(&out, "/home/dev", []uihub.Project{
		{ID: "pay", Name: "payments", Path: "/home/dev/src/pay", Status: uihub.StatusIndexed, Attached: true,
			LastIndexedAt: now.Add(-3*time.Hour - time.Minute).Format(time.RFC3339), Languages: []string{"go", "typescript"}},
		{ID: "web", Name: "web", Path: "/srv/web", Status: uihub.StatusNotIndexed},
		{ID: "gone", Name: "gone", Path: "/home/dev/gone", Status: uihub.StatusPathMissing, Attached: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ID", "pay", "attached", "3h ago", "go, typescript", "~/src/pay",
		"available", "/srv/web",
		"web: run 'graphlume index' in /srv/web",
		"gone: its directory is gone; 'graphlume ui detach gone'",
		"Attach: graphlume ui attach <id>",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the list lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := printProjects(&out, "/home/dev", nil); err != nil || !strings.Contains(out.String(), "No projects. Run 'graphlume init'") {
		t.Errorf("an empty registry: %v\n%s", err, out.String())
	}
}

func TestHumanAgeReadsLikeAPerson(t *testing.T) {
	now := time.Now()
	for ts, want := range map[string]string{
		now.Add(-20 * time.Second).Format(time.RFC3339):             "just now",
		now.Add(-5*time.Minute - 10*time.Second).Format(time.RFC3339): "5m ago",
		now.Add(-3*time.Hour - time.Minute).Format(time.RFC3339):      "3h ago",
		now.Add(-72*time.Hour - time.Minute).Format(time.RFC3339):     "3d ago",
		"yesterday": "—",
		"":          "—",
	} {
		if got := humanAge(ts); got != want {
			t.Errorf("humanAge(%q) = %q, want %q", ts, got, want)
		}
	}
}
```

- [ ] **Step 2: Run and fail**

`GOARCH=arm64 go test ./internal/cli/ -run 'TestSpawnHub|TestFindHub|TestPrintProjects|TestHumanAge' -count=1` → build failure: `cannot assign to hubStartWait (neither addressable nor a map index expression)`.

- [ ] **Step 3: Implement**

`internal/cli/ui.go`: delete the two lines

```go
	// hubStartWait bounds how long `ui` waits for a hub it started to answer.
	hubStartWait = 5 * time.Second
```

from the `const (` block, and add after that block:

```go
// hubStartWait bounds how long `ui` waits for a hub it started to answer. A
// variable only so a test can shorten it.
var hubStartWait = 5 * time.Second
```

- [ ] **Step 4: Run and pass**

`GOARCH=arm64 go test ./internal/cli/ -run 'TestSpawnHub|TestFindHub|TestPrintProjects|TestHumanAge|TestUI' -count=1` → `ok`. Then the files' coverage, from this package's tests alone (a lower bound of the cross-package figure):

```bash
GOARCH=arm64 go test ./internal/cli/ -run 'TestUI|TestSpawnHub|TestFindHub|TestPrintProjects|TestHumanAge|TestOpenInBrowser|TestPortInUse' -count=1 -coverprofile=.tmp/coverage/ui.out >/dev/null
GOARCH=arm64 go tool cover -func=.tmp/coverage/ui.out | grep -E 'cli/ui(_hub)?\.go' | grep -E 'newUIStopCmd|spawnHub|findHub|printProjects|portInUseGuidance|openInBrowser|humanAge'
```

Expected: every one of those functions at 70% or more (`openInBrowser`'s other-OS branches stay uncovered on one OS).

- [ ] **Step 5: Commit**

```bash
git add internal/cli/ui.go internal/cli/ui_hubstart_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ui: test starting, finding and listing the hub, and how a project's age reads"
```

---

## Task 5: `impact` from a diff: merging two seeds' claims, and paths back in repository space

**Files:**
- Create: `internal/capability/impact/fromdiff_merge_test.go`

Plan 2 Task 2 changes what `impact --json` prints; these tests check the merge and the path mapping inside `AnalyzeDiff`, not the JSON.

- [ ] **Step 1: Tests**

`internal/capability/impact/fromdiff_merge_test.go`:

```go
package impact

import (
	"context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Two seeds reach the same symbol: the claim kept is the one the traversal
// ranked better (lower cost), then the shallower, then the stronger path, and
// a confidence is never made up.
func TestMergeImpactedKeepsTheBetterEvidencedClaim(t *testing.T) {
	at := func(name string, cost, depth int, c model.Confidence) Impacted {
		return Impacted{Symbol: capability.Symbol{Name: name}, cost: cost, Depth: depth, Confidence: c}
	}
	for _, tc := range []struct {
		name string
		a, b Impacted
		want string
	}{
		{"cheaper wins", at("a", 4, 1, model.ConfidenceHigh), at("b", 2, 3, model.ConfidenceLow), "b"},
		{"cheaper wins from either side", at("a", 2, 3, model.ConfidenceLow), at("b", 4, 1, model.ConfidenceHigh), "a"},
		{"equal cost: shallower wins", at("a", 0, 3, model.ConfidenceExact), at("b", 0, 1, model.ConfidenceLow), "b"},
		{"equal cost: deeper loses", at("a", 0, 1, model.ConfidenceLow), at("b", 0, 2, model.ConfidenceExact), "a"},
		{"equal depth: stronger wins", at("a", 0, 2, model.ConfidenceMedium), at("b", 0, 2, model.ConfidenceHigh), "b"},
		{"a tie keeps the first", at("a", 0, 2, model.ConfidenceHigh), at("b", 0, 2, model.ConfidenceHigh), "a"},
	} {
		if got := mergeImpacted(tc.a, tc.b); got.Name != tc.want {
			t.Errorf("%s: kept %s, want %s", tc.name, got.Name, tc.want)
		}
	}
}

// Indexing a subdirectory puts the index's paths and git's in different
// spaces. A changed file inside the indexed subtree that defines nothing is
// reported unindexed under its repository path, the space every other path
// in the report uses.
func TestAnalyzeDiffReportsAnUnindexedFileInsideTheIndexedSubtreeInRepositorySpace(t *testing.T) {
	t.Parallel()
	deps, runID := captest.Build(t,
		[]captest.Sym{captest.S(1, "changed", "svc/changed.go"), captest.S(2, "caller", "svc/caller.go")},
		[]captest.Edge{captest.E(2, 1)}, realisticRefs)
	src := &fakeRepo{root: "/repo"}
	src.changes = modified("sub/svc/changed.go", "sub/svc/README.md")

	rep, err := AnalyzeDiff(context.Background(), deps, runID, DiffRequest{
		Changes: src, IndexRoot: "/repo/sub", Runs: &fakeRuns{rev: "HEAD"}, BaseRev: "HEAD~1", HeadRev: "HEAD",
	})
	if err != nil {
		t.Fatalf("AnalyzeDiff: %v", err)
	}
	if !slices.Equal(rep.UnindexedFiles, []string{"sub/svc/README.md"}) {
		t.Errorf("UnindexedFiles = %v; want the repository path sub/svc/README.md", rep.UnindexedFiles)
	}
	if rep.SeedsFound != 1 {
		t.Errorf("SeedsFound = %d; the Go file in the subtree is a seed", rep.SeedsFound)
	}
}
```

- [ ] **Step 2: Watch each test fail against a broken function, then pass**

These tests pin behaviour the code already has (the audit's "25%" and "33%" were untested branches, not bugs), so prove they bite before trusting them. In `internal/capability/impact/fromdiff.go`, temporarily change `if b.cost < a.cost {` (in `mergeImpacted`) to `if b.cost > a.cost {`, and in `unrebase` change `out = append(out, prefix+p)` to `out = append(out, p)`. Run:

```bash
GOARCH=arm64 go test ./internal/capability/impact/ -run 'TestMergeImpacted|TestAnalyzeDiffReportsAnUnindexedFile' -count=1
```

Expected: `FAIL ... cheaper wins: kept a, want b` and `FAIL ... UnindexedFiles = [svc/README.md]; want the repository path sub/svc/README.md`. Restore both lines (`git diff internal/capability/impact/fromdiff.go` must print nothing) and rerun: `ok`.

- [ ] **Step 3: Coverage of the two functions**

```bash
GOARCH=arm64 go test ./internal/capability/impact/ -count=1 -coverprofile=.tmp/coverage/impact.out >/dev/null
GOARCH=arm64 go tool cover -func=.tmp/coverage/impact.out | grep -E 'mergeImpacted|unrebase'
```

Expected: `100.0%` for both.

- [ ] **Step 4: Commit**

```bash
git add internal/capability/impact/fromdiff_merge_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "impact: pin how two seeds' claims merge and that unindexed paths stay in repository space"
```

---
## Task 6: The LSP client: references, server errors, configuration requests, cancellation; `lookupEnclosing`; `AvailableServers`

**Files:**
- Create: `internal/lsp/client_script_test.go`

The only session test (`TestMockLSPClientSession`) covers initialize, definition and close. Untested and used by the bridge: `References` (0%), an RPC error reaching the caller (`ResponseError.Error`, 0%), the reply to a server's `workspace/configuration` request (`configurationResult`, 0%: servers index the reply by item, and a one-element answer to a three-item request reads as missing configuration), the `$/cancelRequest` sent when a caller gives up, `lookupEnclosing` (0%: which definition a reference sits in) and `AvailableServers` (0%).

- [ ] **Step 1: Tests**

`internal/lsp/client_script_test.go`:

```go
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// scriptedServer answers the way real servers do: it asks the client for
// configuration before answering references, refuses hover, never answers
// "textDocument/slow", and reports what the client sent back.
type scriptedServer struct {
	configReply chan map[string]json.RawMessage
	cancelled   chan json.RawMessage
}

func (s scriptedServer) run(r io.Reader, w io.Writer) {
	br := bufio.NewReader(r)
	send := func(v any) {
		b, _ := json.Marshal(v)
		_ = WriteMessage(w, b)
	}
	for {
		msg, err := ReadMessage(br)
		if err != nil {
			return
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		var method string
		_ = json.Unmarshal(m["method"], &method)
		switch method {
		case "textDocument/references":
			send(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "workspace/configuration",
				"params": map[string]any{"items": []any{map[string]any{"section": "a"}, map[string]any{"section": "b"}, map[string]any{"section": "c"}}}})
			raw, err := ReadMessage(br)
			if err != nil {
				return
			}
			var reply map[string]json.RawMessage
			_ = json.Unmarshal(raw, &reply)
			s.configReply <- reply
			loc := func(uri string, line int) map[string]any {
				return map[string]any{"uri": uri, "range": map[string]any{
					"start": map[string]any{"line": line, "character": 1}, "end": map[string]any{"line": line, "character": 5}}}
			}
			send(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(m["id"]),
				"result": []any{loc("file:///w/a.go", 3), loc("file:///w/b.go", 9)}})
		case "textDocument/hover":
			send(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(m["id"]),
				"error": map[string]any{"code": -32601, "message": "method not found"}})
		case "$/cancelRequest":
			s.cancelled <- m["params"]
		}
	}
}

func scriptedClient(t *testing.T) (*Client, scriptedServer) {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srv := scriptedServer{configReply: make(chan map[string]json.RawMessage, 1), cancelled: make(chan json.RawMessage, 1)}
	go srv.run(c2sR, s2cW)
	c := &Client{stdin: c2sW, serverName: "scripted", pending: make(map[int64]chan *Response), done: make(chan struct{})}
	go c.readLoop(bufio.NewReader(s2cR))
	t.Cleanup(func() { _ = c2sW.Close(); _ = s2cW.Close() })
	return c, srv
}

func TestReferencesAnswersTheServersConfigurationRequestFirst(t *testing.T) {
	c, srv := scriptedClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	locs, err := c.References(ctx, "/w/a.go", 3, 1, true)
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if len(locs) != 2 || locs[1].URI != "file:///w/b.go" || locs[1].Range.Start.Line != 9 {
		t.Errorf("locations = %+v", locs)
	}
	reply := <-srv.configReply
	var items []map[string]any
	if err := json.Unmarshal(reply["result"], &items); err != nil || len(items) != 3 {
		t.Errorf("configuration reply = %s; want three empty objects, one per item asked for", reply["result"])
	}
	if string(reply["id"]) != "900" {
		t.Errorf("the reply answers id %s, not the server's 900", reply["id"])
	}
	if c.ServerName() != "scripted" {
		t.Errorf("ServerName = %q", c.ServerName())
	}
}

func TestAServerErrorReachesTheCallerAsOne(t *testing.T) {
	c, _ := scriptedClient(t)
	_, err := c.Call(context.Background(), "textDocument/hover", nil)
	var rpc *ResponseError
	if !errors.As(err, &rpc) || rpc.Code != -32601 || err.Error() != "lsp: rpc error -32601: method not found" {
		t.Errorf("err = %v; want the server's -32601 as a *ResponseError", err)
	}
}

func TestACallerThatGivesUpCancelsTheRequestOnTheServer(t *testing.T) {
	c, srv := scriptedClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "textDocument/slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v; want the deadline", err)
	}
	select {
	case params := <-srv.cancelled:
		var p struct {
			ID int64 `json:"id"`
		}
		if json.Unmarshal(params, &p) != nil || p.ID != 1 {
			t.Errorf("$/cancelRequest params = %s; want the request's id 1", params)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server was never told to stop working on the request")
	}
}

func TestLookupEnclosingPicksTheInnermostDefinition(t *testing.T) {
	rng := func(sl, sc, el, ec int) model.Range {
		return model.Range{Start: model.Position{Line: sl, Col: sc}, End: model.Position{Line: el, Col: ec}}
	}
	idx := &symbolIndex{byFile: map[string][]fileSymbol{"a.go": {
		{id: 1, name: "Outer", rng: rng(1, 0, 40, 1)},
		{id: 2, name: "inner", rng: rng(10, 4, 20, 5)},
		{id: 3, name: "sibling", rng: rng(25, 0, 30, 1)},
	}}}
	for _, tc := range []struct {
		line, col int
		want      int64
		ok        bool
	}{
		{12, 8, 2, true},  // inside inner, inside Outer: the innermost
		{10, 3, 1, true},  // inner's first line, before its first column
		{20, 6, 1, true},  // inner's last line, after its last column
		{27, 0, 3, true},  // the sibling
		{50, 0, 0, false}, // past every definition
	} {
		got, ok := idx.lookupEnclosing("a.go", tc.line, tc.col)
		if got != tc.want || ok != tc.ok {
			t.Errorf("lookupEnclosing(%d:%d) = %d %v; want %d %v", tc.line, tc.col, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := idx.lookupEnclosing("missing.go", 1, 1); ok {
		t.Error("a file with no definitions encloses something")
	}
}

func TestAvailableServersFindsAServerOnThePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake server is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "clangd"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil { //nolint:gosec // an executable test fixture
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir()) // no ~/.graphlume/bin
	got := AvailableServers()
	spec, ok := got[indexer.LangCPP]
	if !ok || spec.Name != "clangd" || spec.Binary != filepath.Join(bin, "clangd") {
		t.Errorf("AvailableServers()[cpp] = %+v, %v; want clangd at %s", spec, ok, bin)
	}
	if len(got) != 1 {
		t.Errorf("found %d languages' servers on a PATH holding only clangd: %v", len(got), got)
	}
}
```

- [ ] **Step 2: Run; then prove they bite**

```bash
GOARCH=arm64 go test ./internal/lsp/ -run 'TestReferencesAnswers|TestAServerError|TestACallerThatGivesUp|TestLookupEnclosing|TestAvailableServers' -count=1 -v
```

Expected: all pass: the behaviour exists and was untested. Prove the configuration test bites: in `internal/lsp/client.go` `configurationResult`, temporarily replace `n = min(len(p.Items), 1000)` with `n = 1`; rerun → `FAIL ... configuration reply = [{}]; want three empty objects`. Restore it (`git diff internal/lsp/client.go` prints nothing) and rerun → `ok`.

- [ ] **Step 3: Coverage**

```bash
GOARCH=arm64 go test ./internal/lsp/ -count=1 -coverprofile=.tmp/coverage/lsp.out >/dev/null
GOARCH=arm64 go tool cover -func=.tmp/coverage/lsp.out | tail -1
```

Expected: 75% or more (63.1% before). If lower, the uncovered remainder is in `live_test.go`'s territory (real servers); read `go tool cover -func` for any function this task meant to cover that still shows 0% and fix its test.

- [ ] **Step 4: Commit**

```bash
git add internal/lsp/client_script_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "lsp: test references, server errors, configuration replies, cancellation and the enclosing-definition lookup"
```

---

## Task 7: `enrich`: whose process GraphLume will signal

**Files:**
- Create: `internal/enrich/identity_unix_test.go`

`OwnedCommand` (23.5%) decides whether a pid read from a state file or the process registry is GraphLume running a given command; `ui stop`, `clean --processes` and the enricher act only when it says yes, so a wrong yes signals someone else's process. `Terminate` (0%) sends SIGTERM. `commandLine` is already a variable for tests.

- [ ] **Step 1: Tests**

`internal/enrich/identity_unix_test.go`:

```go
//go:build !windows

package enrich

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOwnedCommandTrustsOnlyGraphLumeRunningThatCommand(t *testing.T) {
	was := commandLine
	t.Cleanup(func() { commandLine = was })
	live := os.Getppid() // a process that exists and is not this one

	for _, tc := range []struct {
		cmd, sub string
		want     bool
	}{
		{"/usr/local/bin/graphlume enrich --project /r", "enrich", true},
		{"/opt/tools/graphlume-dev watch", "watch", true},
		{filepath.Join("/x", selfName()) + " enrich", "enrich", true}, // a renamed GraphLume is this binary
		{"/usr/local/bin/graphlume watch", "enrich", false},           // GraphLume, another command
		{"/usr/bin/vim enrich", "enrich", false},                      // the word, another program
		{"graphlume", "enrich", false},                                // no command at all
		{"", "enrich", false},
	} {
		commandLine = func(int) (string, error) { return tc.cmd, nil }
		if got := OwnedCommand(live, tc.sub); got != tc.want {
			t.Errorf("OwnedCommand(%q, %q) = %v, want %v", tc.cmd, tc.sub, got, tc.want)
		}
	}

	commandLine = func(int) (string, error) { return "graphlume enrich", errors.New("ps failed") }
	if OwnedCommand(live, "enrich") {
		t.Error("a command line that could not be read was trusted")
	}
	commandLine = func(int) (string, error) { return "graphlume enrich", nil }
	if OwnedCommand(os.Getpid(), "enrich") || OwnedCommand(0, "enrich") || OwnedCommand(-1, "enrich") {
		t.Error("this process, pid 0 or a negative pid was owned")
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if OwnedCommand(gone.Process.Pid, "enrich") {
		t.Error("a process that has exited was owned")
	}
}

func TestTerminateSendsSIGTERM(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := Terminate(cmd.Process.Pid); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("sleep exited with %v; want a signal", err)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("sleep ended by %v; want SIGTERM", exit)
	}
	if Alive(cmd.Process.Pid) {
		t.Error("the terminated process is still alive")
	}
}
```

- [ ] **Step 2: Run; then prove they bite**

```bash
GOARCH=arm64 go test ./internal/enrich/ -count=1 -v -run 'TestOwnedCommand|TestTerminate'
```

Expected: pass. Then, in `identity_unix.go`, temporarily delete the line `if !strings.HasPrefix(base, "graphlume") && base != selfName() {` and its `return false` and closing brace; rerun → `FAIL ... OwnedCommand("/usr/bin/vim enrich", "enrich") = true, want false`. Restore (`git diff internal/enrich/` prints nothing) and rerun → `ok`.

- [ ] **Step 3: Coverage**

```bash
GOARCH=arm64 go test ./internal/enrich/ -count=1 -cover
```

Expected: `coverage: 85` percent or more of statements (the package's own tests; 58.1% before).

- [ ] **Step 4: Commit**

```bash
git add internal/enrich/identity_unix_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "enrich: test which processes count as GraphLume's own, and that Terminate sends SIGTERM"
```

---

## Task 8: `procreg`: what `List` skips, and a registry path that is a file

**Files:**
- Create: `internal/procreg/procreg_edges_test.go`

- [ ] **Step 1: Tests**

`internal/procreg/procreg_edges_test.go`:

```go
package procreg

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// List keeps this process's own entry and skips, without deleting, what is
// not an entry: a file it cannot parse, one whose name and pid disagree, one
// too large to be an entry, another extension, a directory. Only an entry for
// a process that is gone is removed (TestADeadOrForeignEntryIsDropped).
func TestListSkipsWhatIsNotAnEntryAndKeepsThisProcess(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	done, err := Register(Entry{Command: "ui", Project: "/r", Version: "t", Started: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	me := strconv.Itoa(os.Getpid())
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("garbage.json", "{not json")
	write("12345.json", `{"pid":54321,"command":"ui"}`)
	write("notes.txt", "x")
	// Named like an entry of a gone process, but too large to be one: it is
	// skipped unread, so it is not removed either.
	write("999998.json", strings.Repeat(" ", 70<<10)+`{"pid":999998,"command":"ui"}`)
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || strconv.Itoa(got[0].PID) != me || got[0].Started != 100 || got[0].Command != "ui" {
		t.Fatalf("listed %+v; want this process's entry alone", got)
	}
	for _, name := range []string{"garbage.json", "12345.json", "notes.txt", "999998.json", "sub.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed; List skips what it cannot trust as an entry and removes only entries of gone processes", name)
		}
	}
}

func TestRegisterRefusesARegistryPathThatIsAFile(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	done, err := Register(Entry{Command: "serve"})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("Register = %v; want a refusal naming the file", err)
	}
	done() // the no-op remover is safe to call
	if _, err := List(); err == nil {
		t.Error("List read a registry that is a file")
	}
}
```

- [ ] **Step 2: Run; then prove they bite**

`GOARCH=arm64 go test ./internal/procreg/ -count=1 -v` → pass. Temporarily delete `|| len(b) > 64<<10` from `List`'s read check in `procreg.go`; rerun → `FAIL ... 999998.json was removed` (read, its process found gone, and deleted). Restore (`git diff internal/procreg/` prints nothing) and rerun → `ok`.

- [ ] **Step 3: Coverage**

`GOARCH=arm64 go test ./internal/procreg/ -count=1 -cover` → 90% or more (67.2% before).

- [ ] **Step 4: Commit**

```bash
git add internal/procreg/procreg_edges_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "procreg: test the files List skips without deleting, and refusing a registry path that is a file"
```

---

## Task 9: A rejected invariant is never delivered; an incremental update replaces a file's deployment units

**Files:**
- Create: `internal/registry/invariants_reject_test.go`, `internal/pipeline/incremental_infra_test.go`

`RejectInvariant` (0%) is what `graphlume invariant reject` calls (`internal/cli/invariant.go`); a rejected invariant still delivered to agents would enforce a rule a human turned down. `ReplaceFileInfra` (0%) is how `watch` and an incremental index keep a changed Compose file's services (`internal/pipeline/incremental.go:969-972`).

- [ ] **Step 1: Tests**

`internal/registry/invariants_reject_test.go`:

```go
package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestARejectedInvariantIsNeverDelivered(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	reg := New(db)

	inv, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetSymbol, TargetKey: "pkg/pay/pack.go::PackMessage",
		Title: "Never log the PIN block", Body: "PCI DSS 3.4.", Severity: "block", ProposedBy: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.ApproveInvariant(ctx, inv.ID, "reviewer", ""); err != nil {
		t.Fatal(err)
	}
	if err := reg.RejectInvariant(ctx, inv.ID); err != nil {
		t.Fatalf("RejectInvariant: %v", err)
	}
	got, err := reg.GetInvariant(ctx, inv.ID)
	if err != nil || got.Status != "rejected" {
		t.Fatalf("after reject: %+v, %v; want status rejected", got, err)
	}
	delivered, err := reg.ApprovedInvariantsForTargets(ctx, "pkg/pay/pack.go", "pkg/pay/pack.go::PackMessage", nil, 5, 1500)
	if err != nil || len(delivered) != 0 {
		t.Errorf("a rejected invariant was delivered: %+v, %v", delivered, err)
	}
	if err := reg.RejectInvariant(ctx, "no-such-id"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rejecting an unknown id = %v; want ErrNotFound", err)
	}
}
```

`internal/pipeline/incremental_infra_test.go`:

```go
package pipeline

import (
	"context"
	"slices"
	"testing"
)

func TestIncrementalUpdateReplacesAFilesDeploymentUnits(t *testing.T) {
	h := newHarness(t, map[string]string{
		"docker-compose.yml": "services:\n  api:\n    image: shop/api:1\n",
		"main.go":            "package main\n\nfunc main() {}\n",
	})
	units := func() []string {
		rows, err := h.db.QueryContext(context.Background(),
			`SELECT name FROM infra_units WHERE index_run_id = ? ORDER BY name`, h.runID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return out
	}
	if got := units(); !slices.Contains(got, "api") {
		t.Fatalf("setup: infra units %v; want the api service", got)
	}

	h.write("docker-compose.yml", "services:\n  worker:\n    image: shop/worker:1\n")
	if stats := h.sync(); stats.Modified != 1 {
		t.Errorf("Modified = %d, want 1 (%+v)", stats.Modified, stats)
	}
	got := units()
	if !slices.Contains(got, "worker") || slices.Contains(got, "api") {
		t.Errorf("after the edit, infra units = %v; want worker and not api", got)
	}
}
```

- [ ] **Step 2: Run; then prove the pipeline test bites**

```bash
GOARCH=arm64 go test ./internal/registry/ -run TestARejectedInvariantIsNeverDelivered -count=1
GOARCH=arm64 go test ./internal/pipeline/ -run TestIncrementalUpdateReplacesAFilesDeploymentUnits -count=1
```

Expected: both pass. In `internal/pipeline/incremental.go`, temporarily replace the `reg.ReplaceFileInfra(ctx, runID, fileID, units, keySets, problems)` call with `error(nil)`; rerun the pipeline test → `FAIL ... after the edit, infra units = []; want worker and not api`. Restore and rerun → `ok`. (If the setup line fails with no `api` unit, the Compose extractor names services differently: print `units()` and use the name it records; the assertion is about replacement, not naming.)

- [ ] **Step 3: Commit**

```bash
git add internal/registry/invariants_reject_test.go internal/pipeline/incremental_infra_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "registry, pipeline: a rejected invariant is never delivered; an incremental update replaces a file's deployment units"
```

---

## Task 10: `store` failure paths, and two helpers nothing calls

**Files:**
- Create: `internal/store/migrate_latest_test.go`
- Modify: `internal/registry/compact.go:17-20` (delete `FreeSpace`), `internal/capability/captest/captest.go:83-85` (delete `PartialParse` and its comment)

`LatestVersion` is the `want` in plan 4's 409 `schema_outdated` answer and in `status`; a malformed migration set must be an error, never a version. `isBusy` decides whether compaction retries. `Registry.FreeSpace` and `captest.Sym.PartialParse` have no caller anywhere (`grep` below); deleting them is the honest fix for their 0%.

- [ ] **Step 1: Tests and the no-caller check**

`internal/store/migrate_latest_test.go`:

```go
package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLatestVersionRefusesAMalformedMigrationSet(t *testing.T) {
	sql := &fstest.MapFile{Data: []byte("SELECT 1;\n")}
	for _, tc := range []struct {
		name    string
		fs      fstest.MapFS
		want    int
		wantErr string
	}{
		{"highest of several", fstest.MapFS{"0002_b.sql": sql, "0010_c.sql": sql, "0001_a.sql": sql}, 10, ""},
		{"none", fstest.MapFS{"README.md": sql}, 0, ""},
		{"duplicate version", fstest.MapFS{"0001_a.sql": sql, "0001_b.sql": sql}, 0, "duplicate migration version 1"},
		{"no version", fstest.MapFS{"init.sql": sql}, 0, "want NNNN_name.sql"},
		{"bad version", fstest.MapFS{"00x1_a.sql": sql}, 0, "bad version"},
	} {
		restore := WithMigrationsForTesting(tc.fs)
		got, err := LatestVersion()
		restore()
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: LatestVersion = %d, %v; want an error naming %q", tc.name, got, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: LatestVersion = %d, %v; want %d", tc.name, got, err, tc.want)
		}
	}
}

type codedErr int

func (e codedErr) Error() string { return fmt.Sprintf("sqlite error %d", int(e)) }
func (e codedErr) Code() int     { return int(e) }

func TestIsBusyKnowsBusyAndLockedWithOrWithoutAnExtendedCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{codedErr(5), true},                          // SQLITE_BUSY
		{codedErr(6), true},                          // SQLITE_LOCKED
		{codedErr(5 | 2<<8), true},                   // SQLITE_BUSY_SNAPSHOT
		{codedErr(6 | 1<<8), true},                   // SQLITE_LOCKED_SHAREDCACHE
		{fmt.Errorf("checkpoint: %w", codedErr(5)), true},
		{codedErr(1), false},                         // SQLITE_ERROR
		{errors.New("database is locked"), false},    // text is not a code
		{nil, false},
	} {
		if got := isBusy(tc.err); got != tc.want {
			t.Errorf("isBusy(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
```

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
grep -rn '\.FreeSpace(\|\.PartialParse()' --include='*.go' . | grep -v '^./.tmp/'
```

Expected from the `grep`: only the two definitions (`internal/registry/compact.go` and `internal/capability/captest/captest.go`), no call.

- [ ] **Step 2: Run**

```bash
GOARCH=arm64 go test ./internal/store/ -run 'TestLatestVersionRefuses|TestIsBusy' -count=1 -v
```

Expected: pass. To see the first bite, temporarily change `if prev, dup := seen[version]; dup {` in `migrate.go` to `if prev, dup := seen[version]; dup && false {`; rerun → `FAIL ... duplicate version: LatestVersion = 1, <nil>; want an error`. Restore and rerun → `ok`.

- [ ] **Step 3: Delete the two unused helpers**

In `internal/registry/compact.go` delete:

```go
// FreeSpace reports the index's auto-vacuum mode and its free pages.
func (r *Registry) FreeSpace(ctx context.Context) (store.FreeSpace, error) {
	return store.ReadFreeSpace(ctx, r.db)
}
```

In `internal/capability/captest/captest.go` delete the `PartialParse` method and the comment lines directly above it. `store.ReadFreeSpace` stays: `store.Compact` uses it.

- [ ] **Step 4: Build and test**

```bash
GOARCH=arm64 go vet ./internal/registry/ ./internal/capability/... ./internal/store/
GOARCH=arm64 go test ./internal/store/ ./internal/registry/ ./internal/capability/... -count=1
```

Expected: no vet output; `ok` for every package (a `declared and not used` import in `compact.go` means `store` is now unused there only if `ReclaimFreeSpace` was removed by mistake: it must stay).

- [ ] **Step 5: Commit**

```bash
git add internal/store/migrate_latest_test.go internal/registry/compact.go internal/capability/captest/captest.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "store: test LatestVersion on malformed migration sets and the busy check; drop two helpers nothing calls"
```

---

## Task 11: Large-index performance smoke: `context` under 10 s and `status` under 2 s at 300k symbols

**Files:**
- Modify: `internal/capability/captest/synthetic.go` (`SyntheticSpec.CallRefsPerFile`, `SyntheticInfo.CallRefs`, `seedCallRefs`)
- Create: `tests/scale/context_scale_test.go`

How `tests/scale` is gated today (`tests/scale/doc.go`): not by a build tag. Every test runs in the default `go test ./...` on a 5,000-symbol fixture; `-scale.symbols` or `GRAPHLUME_SCALE_SYMBOLS` makes it large, and budgets are "fixed + per symbol" (`budget.at`), widened 12x under the race detector, so the same test catches a cost that changed shape at either size. This test follows that rule: small by default, the audit's size on request. Plan 4 Task 5 gives the package a `TestMain` that moves `HOME` to a temp dir (`testhome.Run`), which this test relies on because it runs `status` in-process.

The synthetic fixture puts every reference in one file (`refs.go`), so it cannot show the B-1 cost: unbound calls read per definition across a large `symbol_references` table. `CallRefsPerFile` spreads unresolved call references through the symbol-bearing files, named after real symbols so name lookups find candidates, as library calls sit in function bodies.

- [ ] **Step 1: Failing test**

`tests/scale/context_scale_test.go`:

```go
package scale

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/cli"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// The audit's blocker (B-1): on an index with about a million references the
// MCP context tool ran 60 s and then said the symbol had "no references at
// all"; status took 3.4 s. This builds an index of that shape on disk, at the
// size -scale.symbols asks (5,000 by default, so it runs in every go test),
// with 3.5 unresolved call references per symbol spread through the files,
// and times the two answers a session starts with:
//
//	GRAPHLUME_SCALE_SYMBOLS=300000 go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -v -timeout 50m
//
// At 300,000 symbols that is 1,050,000 symbol_references, and the budgets come
// to 9.9 s for context and 2.0 s for status (plan 2's status target).
func TestContextAndStatusStayWithinBudgetOnALargeIndex(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	ctx := context.Background()
	n := *flagSymbols
	files := max(n/100, 50)
	root := t.TempDir()
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	deps, _, info := captest.BuildSynthetic(t, captest.SyntheticSpec{
		Symbols: n, LocalFan: 4, Hubs: max(n/1_000, 5), HubFan: max(min(n/100, 1_000), 50), TestEvery: 20, Files: files,
		Refs:            captest.Refs{Resolved: n * 4 / 10, Ambiguous: n / 200, Unresolved: n / 20},
		CallRefsPerFile: n * 7 / 2 / files,
		Path:            dbPath,
	})
	t.Logf("%d symbols, %d edges, %d call references inside definitions", info.Symbols, info.Edges, info.CallRefs)

	// A run as graphlume index leaves it, so status reads it as a real one.
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE index_runs SET finished_unix = started_unix + 1, accuracy_mode = 'fast'`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	cfg := config.Defaults()
	cfg.ProjectName, cfg.RepoRoot, cfg.MCPProfile = "scale", root, config.MCPFull
	srv, err := devmcp.New(devmcp.Deps{
		Registry: deps.Registry.(*registry.Registry), Graph: deps.Graph.(*graph.Graph),
		Config: cfg, Judgeable: func(string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := srv.NewInvoker(ctx, "scale")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()

	payload, _ := json.Marshal(map[string]any{"task": "change how " + info.TargetHubName + " validates its input"})
	var text string
	m := measure(func() {
		res, err := inv.Call(ctx, "context", payload)
		if err != nil {
			t.Errorf("context: %v", err)
			return
		}
		text = res.Text
	})
	// Cold: the first call is the one a session makes, and B-1 was a cold 60 s.
	requireWithin(t, "MCP context, cold", m, budget{fixed: 1500 * time.Millisecond, perUnit: 28 * time.Microsecond}, info.Symbols)
	for _, wrong := range []string{"recorded no references at all", "timed out"} {
		if strings.Contains(text, wrong) {
			t.Errorf("context answered %q on a large index:\n%s", wrong, firstLines(text, 12))
		}
	}

	var out bytes.Buffer
	m = measure(func() {
		cmd := cli.NewRoot()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--project", root, "status"})
		if err := cmd.ExecuteContext(ctx); err != nil {
			t.Errorf("status: %v\n%s", err, out.String())
		}
	})
	requireWithin(t, "graphlume status", m, budget{fixed: 500 * time.Millisecond, perUnit: 5 * time.Microsecond}, info.Symbols)
	if !strings.Contains(strings.ToLower(out.String()), "symbols") {
		t.Errorf("status printed no counts:\n%s", out.String())
	}
}
```

- [ ] **Step 2: Run and fail**

```bash
GOARCH=arm64 go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -count=1 -v
```

Expected: build failure `unknown field CallRefsPerFile in struct literal of type captest.SyntheticSpec`.

- [ ] **Step 3: The fixture's references**

`internal/capability/captest/synthetic.go`, in `SyntheticSpec` after `Refs Refs`:

```go
	// CallRefsPerFile writes that many unresolved call references into each
	// symbol-bearing file, spread over its lines and named after symbols the
	// index holds, the way library calls and unbound method calls sit inside
	// function bodies. The per-definition read of unbound calls that made
	// context take 60 s on a 1M-reference index (audit B-1) only costs what it
	// costs with them. Zero writes none.
	CallRefsPerFile int
```

In `SyntheticInfo`, after `Entries, SinkCallers int`:

```go
	// CallRefs is how many references CallRefsPerFile wrote.
	CallRefs int
```

In `BuildSynthetic`, after `seedRefs(tb, db, runID, fileIDs["refs.go"], spec.Refs)`:

```go
	info.CallRefs = seedCallRefs(tb, db, runID, spec, paths, fileIDs)
```

and after `seedEntries`:

```go
// seedCallRefs writes spec.CallRefsPerFile unresolved call references into
// each symbol-bearing file (see SyntheticSpec.CallRefsPerFile) and returns how
// many it wrote.
func seedCallRefs(tb testing.TB, db *store.DB, runID int64, spec SyntheticSpec, paths []string, fileIDs map[string]int64) int {
	tb.Helper()
	if spec.CallRefsPerFile <= 0 {
		return 0
	}
	n := 0
	bulk(tb, db, `
		INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, end_line, resolution)
		VALUES (?,?,?, 'reference.call', ?, ?, 'unresolved')`,
		func(emit func(...any)) {
			for f := 0; f < spec.Files; f++ {
				for j := 0; j < spec.CallRefsPerFile; j++ {
					line := 1 + (j*7)%999
					emit(runID, fileIDs[paths[f]], fmt.Sprintf("sym%d", 1+(f*31+j*17)%spec.Symbols), line, line)
					n++
				}
			}
		})
	return n
}
```

- [ ] **Step 4: Run small, then at the audit's size**

```bash
GOARCH=arm64 go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -count=1 -v
GOARCH=arm64 go test ./tests/scale/ -count=1
GRAPHLUME_SCALE_SYMBOLS=300000 GOARCH=arm64 go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -count=1 -v -timeout 50m
```

Expected: the small run passes in seconds (the log line names `17500 call references`); the whole package still passes. The large run logs `300000 symbols, ... edges, 1050000 call references inside definitions`, and both budget lines are under their limits (`budget 9900ms` and `budget 2000ms`) once plan 1 Tasks 1 to 3 and plan 2 Task 6 are merged. Before them, the large run is expected to fail on `MCP context, cold` and possibly on `status`: that is the regression this guards. If either fails after those plans are in, stop and record the measured times in the task; do not widen the budgets.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/captest/synthetic.go tests/scale/context_scale_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/scale: context under 10 s and status under 2 s on a 300k-symbol, 1M-reference index"
```

---
## Task 12: Portal guard: switching projects shows nothing of the previous one

**Files:**
- Create: `tests/portal/specs/repo-switch.spec.ts`
- Modify: `internal/portal/assets/app.js` (`RECENT_KEY`, `recents`, `remember`)
- Modify: `CHANGELOG.md`

The hub serves every attached project from one origin (`/p/{id}/`). Switching through the header's project select loads the other project's page afresh (`location.href = projectHref(v) + location.hash`), so no in-memory answer survives; what does survive is `localStorage`, shared by every project on the origin. "Pick up where you left off" on Home reads `graphlume.recent`, so one project's symbols appear on another's Home, and their links open pages for names the other project may not define. The guard checks both: the new project's data, and none of the old.

- [ ] **Step 1: Failing spec**

`tests/portal/specs/repo-switch.spec.ts`:

```ts
import { test, expect, open } from '../fixtures/portal';

test.describe('repo switch', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'switching does not depend on width');

  test('switching projects shows the new project\'s data and nothing of the last one', async ({ page, request }) => {
    const hub = new URL(process.env.PORTAL_URL!).origin;
    const members = JSON.parse(process.env.PORTAL_MEMBERS!);
    const { token } = await (await request.get(`${hub}/api/v1/hub`)).json();
    const { projects } = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
    const other = (projects as { id: string; path: string }[]).find((p) => p.path === members['checkout-api'])!;
    const attach = await request.post(`${hub}/api/v1/hub/projects/${encodeURIComponent(other.id)}`, { headers: { 'X-GraphLume-Hub-Token': token } });
    expect(attach.ok()).toBe(true);

    // Leave traces of payments-platform: a symbol only it defines, and its routes.
    await open(page, 's/NewScorer');
    await expect(page.getByRole('heading', { level: 1, name: 'NewScorer' })).toBeVisible();
    await open(page, 'endpoints');
    await expect(page.locator('.page-count')).toHaveText(/^Showing 50 of [\d,]+ routes$/);

    await page.locator('#hub-project').selectOption(other.id);
    await expect(page).toHaveURL(new RegExp(`/p/${other.id}/#/endpoints$`));
    await expect(page.locator('#hub-project')).toHaveValue(other.id);
    const count = page.locator('.page-count');
    await expect(count).toHaveText(/^Showing \d+ of \d+ routes$/);
    const total = Number(/of ([\d,]+)/.exec((await count.textContent()) ?? '')![1].replace(/,/g, ''));
    expect(total).toBeLessThan(260);
    await expect(page.locator('#view table tbody tr').filter({ hasText: '/bulk/' })).toHaveCount(0);

    await page.locator('a.brand').click();
    await expect(page.getByRole('heading', { level: 2, name: 'The state of this index' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'NewScorer', exact: true })).toHaveCount(0);
  });
});
```

(`NewScorer` is in `services/risk-engine`, which the `checkout-api` repository does not contain; the bulk routes exist only in payments-platform.)

- [ ] **Step 2: Run and fail**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npx playwright test specs/repo-switch.spec.ts
```

Expected: `1 failed, 3 skipped`: the last assertion, `getByRole('link', { name: 'NewScorer' })` has count 1 (Home lists payments-platform's recent symbol on checkout-api's Home). Every earlier assertion passes: a switch reloads the page.

- [ ] **Step 3: Recents per project**

`app.js`: after `const RECENT_KEY = 'graphlume.recent';` add:

```js
/* Recents belong to one project. The hub serves every project from one
   origin, so a single key carried one project's symbols onto another's Home,
   where their links name things that project may not define. A page without
   a /p/<id>/ path (an export) keeps the plain key. */
const recentKey = () => (currentProject() ? `${RECENT_KEY}:${currentProject()}` : RECENT_KEY);
```

In `recents()`, `localStorage.getItem(RECENT_KEY)` becomes `localStorage.getItem(recentKey())`; in `remember()`, `localStorage.setItem(RECENT_KEY, ...)` becomes `localStorage.setItem(recentKey(), ...)`. (`currentProject` is a function declaration further down the file; both functions run only after the module has loaded.)

- [ ] **Step 4: Pass**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
cd tests/portal && npx playwright test specs/repo-switch.spec.ts specs/smoke.spec.ts
```

Expected: `ok`; all passed.

- [ ] **Step 5: Changelog and commit**

`CHANGELOG.md`, `## [1.1.0]` → `### Fixed`:

```markdown
- **Portal recents per project:** "Pick up where you left off" lists only the project on screen; before, every project the hub served shared one list.
```

```bash
git add internal/portal/assets/app.js tests/portal/specs/repo-switch.spec.ts CHANGELOG.md
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "portal: recents are kept per project, and a repo-switch spec guards against stale data"
```

---

## Task 13: Portal guard: layout shift of 0.05 or less on a map view switch and a tab switch

**Files:**
- Create: `tests/portal/specs/cls.spec.ts`
- Modify (only if Step 2 fails): `internal/portal/assets/app.css`, `internal/portal/assets/app.js` (`symbolView`)

A click opens a 500 ms window in which the browser marks shifts `hadRecentInput`, and CLS leaves those out; so a switch driven by a click would hide the shift it causes. The spec drives each switch by changing `location.hash` from script, which is not input, so every shift the redraw causes is counted.

- [ ] **Step 1: Spec**

`tests/portal/specs/cls.spec.ts`:

```ts
import { Page } from '@playwright/test';
import { test, expect, open, SYM } from '../fixtures/portal';

async function watchShifts(page: Page): Promise<void> {
  await page.evaluate(() => {
    const w = window as unknown as { __cls: number };
    w.__cls = 0;
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as { value: number; hadRecentInput: boolean }[]) {
        if (!e.hadRecentInput) w.__cls += e.value;
      }
    }).observe({ type: 'layout-shift', buffered: false });
  });
}
const shifted = (page: Page) => page.evaluate(() => (window as unknown as { __cls: number }).__cls);
const go = (page: Page, hash: string) => page.evaluate((h) => { location.hash = h; }, hash);

test('CLS: switching the map\'s view moves nothing around the canvas', async ({ page }) => {
  await open(page, 'map');
  await expect(page.locator('canvas.mp-canvas')).not.toHaveClass(/loading/);
  await watchShifts(page);
  for (const v of ['matrix', 'risk', 'communities', 'map']) {
    await go(page, `#/map?v=${v}`);
    await expect(page.locator('.mp-views [aria-selected="true"]')).toHaveText(new RegExp(v === 'map' ? '^Map$' : v, 'i'));
    await expect(page.locator('canvas.mp-canvas')).not.toHaveClass(/loading/);
  }
  await page.waitForLoadState('networkidle');
  expect(await shifted(page)).toBeLessThanOrEqual(0.05);
});

test('CLS: switching a symbol\'s tab moves nothing above the panel', async ({ page }) => {
  await open(page, `s/${SYM}`);
  await expect(page.locator('#tabpanel table tbody tr').first()).toBeVisible();
  await expect(page.locator('.verdict')).not.toBeEmpty();
  await watchShifts(page);
  for (const tab of ['calls', 'reach', 'tests', 'callers']) {
    await go(page, `#/s/${SYM}${tab === 'callers' ? '' : `?tab=${tab}`}`);
    await expect(page.locator(`#tab-${tab}`)).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#tabpanel .busy')).toHaveCount(0);
  }
  await page.waitForLoadState('networkidle');
  expect(await shifted(page)).toBeLessThanOrEqual(0.05);
});
```

(`page.waitForLoadState('networkidle')` waits for the page to have no request in flight for 500 ms: an event, not a fixed sleep.)

- [ ] **Step 2: Run**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume/tests/portal
npx playwright test specs/cls.spec.ts
```

Expected, one of two outcomes:
- **All pass at the four widths:** the layout is already stable; these are guards. Skip Step 3 and commit the spec.
- **A failure such as `Expected: <= 0.05, Received: 0.12`:** apply the fix in Step 3 for the test that failed.

- [ ] **Step 3: Fix (only for a failing test)**

Map view switch. The crumbs line above the canvas changes height when a view's question or note wraps differently, which moves the whole stage. Give it one line. In `app.css`, after the `.mp-bar` rule:

```css
.mp-crumbs { min-height: 56px; }
.mp-crumbs .mp-q { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
```

Tab switch. The verdict and caveat above the tabs are redrawn empty and refilled when the answers arrive, which moves the tabs. Keep their height across a tab change: in `symbolView`, directly after `const caveat = h('div', { class: 'verdict-note' });`, add:

```js
  // A tab change redraws the page; the verdict above the tabs is the same
  // answer, so hold its height until it is filled again.
  const held = $('#view .verdict');
  if (held && render.last && render.last.startsWith('s/')) verdict.style.minHeight = `${held.offsetHeight}px`;
```

(`render.last` is `head/tail` of the page drawn before; it starts with `s/` only when this redraw is the same kind of page. `style.minHeight` is a property assignment, which the CSP permits and `portal_test.go` allows.) Rerun Step 2 → all passed.

- [ ] **Step 4: Commit**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go test ./internal/portal/ -count=1
git add tests/portal/specs/cls.spec.ts internal/portal/assets/app.css internal/portal/assets/app.js
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/portal: layout shift stays at or under 0.05 on a map view switch and a symbol tab switch"
```

(If Step 3 was not needed, `git add` of the two asset files adds nothing.)

---

## Task 14: Guard: one brand colour across the portal, both favicons and Studio

**Files:**
- Create: `internal/portal/brand_test.go`
- Commit, if still uncommitted: `internal/portal/assets/{app.css,favicon.svg}`, `internal/studio/assets/{base.css,core/icons.js,index.html,tokens.css,favicon.svg}`

The logo change (remediation index, "Logo") gave the portal header, its favicon and Studio one mark in one colour, `#1967d2`, the same in light and dark. Nothing holds the places together; this test does. It passes against the working tree as it is now.

- [ ] **Step 1: Test**

`internal/portal/brand_test.go`:

```go
package portal

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The logo has one mark and one colour everywhere (audit 2026-11-30): the
// portal's --brand, --brand-on and --brand-soft in every theme block, the
// portal favicon drawn in them, Studio's favicon the same file byte for byte,
// Studio's --logo-1 and --logo-2, and Studio's page linking the favicon. A
// value changed in one place and not the others is a second brand.
func TestOneBrandColourEverywhere(t *testing.T) {
	css := asset(t, "app.css")
	token := func(name string) string {
		t.Helper()
		all := regexp.MustCompile(`--`+name+`:\s*(#[0-9a-fA-F]{6})`).FindAllStringSubmatch(css, -1)
		if len(all) != 3 {
			t.Fatalf("app.css defines --%s %d times; want 3 (light and both dark blocks)", name, len(all))
		}
		v := strings.ToLower(all[0][1])
		for _, m := range all[1:] {
			if strings.ToLower(m[1]) != v {
				t.Errorf("--%s is %s in one theme and %s in another; the logo keeps one colour in both", name, v, m[1])
			}
		}
		return v
	}
	brand, on, soft := token("brand"), token("brand-on"), token("brand-soft")

	fav := asset(t, "favicon.svg")
	lower := strings.ToLower(fav)
	for _, want := range []string{`<rect x="1" y="1" width="30" height="30" rx="8" fill="` + brand + `"`, `stroke="` + on + `"`, `fill="` + soft + `"`} {
		if !strings.Contains(lower, strings.ToLower(want)) {
			t.Errorf("internal/portal/assets/favicon.svg lacks %s", want)
		}
	}

	studio := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "studio", "assets", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal([]byte(fav), studio("favicon.svg")) {
		t.Error("internal/studio/assets/favicon.svg differs from the portal's; they are one mark")
	}
	tokens := string(studio("tokens.css"))
	for _, name := range []string{"logo-1", "logo-2"} {
		m := regexp.MustCompile(`--` + name + `:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(tokens)
		if m == nil || strings.ToLower(m[1]) != brand {
			t.Errorf("internal/studio/assets/tokens.css --%s = %v; want %s (--brand in app.css)", name, m, brand)
		}
	}
	if !regexp.MustCompile(`<link rel="icon" href="favicon\.svg"`).Match(studio("index.html")) {
		t.Error("internal/studio/assets/index.html does not link favicon.svg")
	}
}
```

- [ ] **Step 2: Watch it fail when a value drifts, then pass**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
sed -i '' 's/--logo-2: #1967d2/--logo-2: #1a73e8/' internal/studio/assets/tokens.css
GOARCH=arm64 go test ./internal/portal/ -run TestOneBrandColourEverywhere -count=1
sed -i '' 's/--logo-2: #1a73e8/--logo-2: #1967d2/' internal/studio/assets/tokens.css
GOARCH=arm64 go test ./internal/portal/ -run TestOneBrandColourEverywhere -count=1
```

Expected: first `FAIL ... tokens.css --logo-2 = [--logo-2: #1a73e8 #1a73e8]; want #1967d2`, then `ok`. (The edit is undone with the reverse `sed`, not `git checkout`: while the logo change is uncommitted, a checkout would discard it.) Then the same check on the favicon: `sed -i '' 's/fill="#1967d2"/fill="#2563eb"/' internal/studio/assets/favicon.svg`, run → `FAIL ... studio/assets/favicon.svg differs from the portal's`, reverse it with `sed -i '' 's/fill="#2563eb"/fill="#1967d2"/' internal/studio/assets/favicon.svg`, run → `ok`.

- [ ] **Step 3: The rest of both suites**

```bash
GOARCH=arm64 go test ./internal/portal/ ./internal/studio/ ./internal/uihub/ -count=1
git status --short internal/portal/assets internal/studio/assets
```

Expected: three `ok`; the status lists the logo files as `M` (or `??` for `internal/studio/assets/favicon.svg`) when they are still uncommitted.

- [ ] **Step 4: Commit**

```bash
git add internal/portal/brand_test.go internal/portal/assets/app.css internal/portal/assets/favicon.svg \
  internal/studio/assets/base.css internal/studio/assets/core/icons.js internal/studio/assets/index.html \
  internal/studio/assets/tokens.css internal/studio/assets/favicon.svg
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "brand: one logo mark and colour for the portal, both favicons and Studio, held by a test"
```

If plan 3 or 5 already committed `app.css` with the logo hunks inside, `git add` of it adds only what is left; check `git show --stat HEAD` lists `brand_test.go` and the Studio files.

---

## Task 15: README and documentation images in the brand colour

**Files:**
- Modify: `README.md:18` (release badge), `docs/assets/{architecture,demo,hero}-{dark,light}.svg`
- Modify: `internal/portal/brand_test.go` (two more tests)
- Manual: `docs/assets/*.png` (14 images)

What the assets are, checked on 2026-11-30:

- **The README badge** sets `color=0A7468` (teal).
- **The PNGs** the README shows (`hero`, `cli-tour`, `portal`, `how-it-works`, `capabilities`, `interfaces`, `comparison`, each light and dark) use a teal family (`#1e7067`, `#195f56`, `#97d6ce`, ...), not `#2563eb`/`#059669`. No script in the repository makes them: `scripts/` holds release and bench tooling only, nothing in `docs/` or `.github/` names them, and their last change is the v1.0.0 export (`cc9357c`). They are hand-made and are re-exported by hand (Step 5).
- **The SVGs** (`architecture-*`, `demo-*`, `hero-*`) use Tailwind's blue and emerald (`#2563eb`, `#3b82f6`, `#059669`, `#10b981`, ...). The README does not reference them and `scripts/publish-exclude.txt` keeps them out of the public export. They are hand-written SVG, so a scripted recolour is exact (Step 3).

- [ ] **Step 1: Failing tests** (append to `internal/portal/brand_test.go`)

```go
// retiredAccents are the colours the docs used before the brand had one: the
// teal of the v1.0.0 README and Tailwind's blues and emeralds in the SVGs.
var retiredAccents = []string{
	"#0a7468", "#1e3a8a", "#1e40af", "#1d4ed8", "#2563eb", "#3b82f6", "#60a5fa", "#93c5fd", "#bfdbfe",
	"#064e3b", "#065f46", "#047857", "#059669", "#10b981", "#34d399", "#6ee7b7", "#a7f3d0", "#d1fae5",
}

func TestReadmeBadgeAndDocSVGsUseTheBrand(t *testing.T) {
	brand := strings.TrimPrefix(strings.ToLower(regexp.MustCompile(`--brand:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(asset(t, "app.css"))[1]), "#")
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The badges are neutral (111315) except the release badge, which carries
	// the brand; none may carry a retired accent.
	release := regexp.MustCompile(`img\.shields\.io/github/v/release/[^)\s]*color=([0-9A-Fa-f]{6})`).FindStringSubmatch(string(readme))
	if release == nil || strings.ToLower(release[1]) != brand {
		t.Errorf("README.md: the release badge's colour is %v; the brand is %s", release, brand)
	}
	for _, m := range regexp.MustCompile(`img\.shields\.io/[^)\s]*(?:color=|-)([0-9A-Fa-f]{6})\b`).FindAllStringSubmatch(string(readme), -1) {
		for _, c := range retiredAccents {
			if "#"+strings.ToLower(m[1]) == c {
				t.Errorf("README.md: a badge uses the retired accent %s", c)
			}
		}
	}
	svgs, err := filepath.Glob(filepath.Join("..", "..", "docs", "assets", "*.svg"))
	if err != nil || len(svgs) == 0 {
		t.Fatalf("no SVGs under docs/assets: %v", err)
	}
	for _, p := range svgs {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ToLower(string(b))
		for _, c := range retiredAccents {
			if strings.Contains(s, c) {
				t.Errorf("%s uses the retired accent %s", filepath.Base(p), c)
			}
		}
	}
}
```

- [ ] **Step 2: Run and fail**

`GOARCH=arm64 go test ./internal/portal/ -run TestReadmeBadgeAndDocSVGsUseTheBrand -count=1` → `FAIL ... README.md: the release badge's colour is [... 0A7468]; the brand is 1967d2`, `README.md: a badge uses the retired accent #0a7468`, and one line per retired colour per SVG (`hero-light.svg uses the retired accent #2563eb`, ...).

- [ ] **Step 3: Recolour**

`README.md:18`: `color=0A7468` → `color=1967d2`.

The SVGs, mapped onto the portal's own token values (`app.css`): blues onto the brand family (`--brand`/`--accent` `#1967d2`, `--accent-hi` `#174ea6`, `--c-exact` `#1a73e8`, dark `--accent` `#8ab4f8`, `--accent-hi` `#aecbfa`, `--accent-soft` light `#e8f0fe`), emeralds onto the "good" family (`--good` `#137333`, `--c-high` `#188038`, dark `--good` `#81c995`, `--good-soft` `#e6f4ea` and dark `#1e3a2b`). Amber, red, purple and sky stay: they mark states and kinds, as `--caution`, `--bad`, `--c-dir` and `--c-exact` do in the portal.

```bash
perl -pi -e 'BEGIN { %m = qw(1e3a8a 174ea6 1e40af 174ea6 1d4ed8 1967d2 2563eb 1967d2 3b82f6 1a73e8 60a5fa 8ab4f8 93c5fd aecbfa bfdbfe e8f0fe 064e3b 1e3a2b 065f46 1e3a2b 047857 137333 059669 137333 10b981 188038 34d399 81c995 6ee7b7 81c995 a7f3d0 e6f4ea d1fae5 e6f4ea) } s/#([0-9a-fA-F]{6})\b/exists $m{lc $1} ? "#$m{lc $1}" : "#$1"/ge' docs/assets/*.svg
git diff --stat docs/assets/
```

Expected: six SVGs changed. Open `docs/assets/hero-light.svg` and `hero-dark.svg` in a browser and check the gradients and glows read as before in the new hues.

- [ ] **Step 4: Run and pass**

`GOARCH=arm64 go test ./internal/portal/ -count=1` → `ok`.

- [ ] **Step 5: The PNGs (manual checklist)**

There is no generator to rerun. For each of the 14 files, re-export it from its source design with every teal (`#0a7468` and its tints and shades: `#195f56`, `#1e7067`, `#269084`, `#84cec5`, `#97d6ce`) replaced by the brand family above (`#1967d2` for fills on light, `#8ab4f8` on dark, `#e8f0fe`/`#263a5c` for soft fills), same size (`file docs/assets/<name>.png` gives it; `hero-*` is 1920 x 800):

- [ ] `hero-light.png`, `hero-dark.png`
- [ ] `cli-tour-light.png`, `cli-tour-dark.png`
- [ ] `portal-light.png`, `portal-dark.png` (a fresh screenshot of the portal, which now uses the brand blue, at 1920 wide, is the simplest source)
- [ ] `how-it-works-light.png`, `how-it-works-dark.png`
- [ ] `capabilities-light.png`, `capabilities-dark.png`
- [ ] `interfaces-light.png`, `interfaces-dark.png`
- [ ] `comparison-light.png`, `comparison-dark.png`

Check that no teal is left (Pillow, read-only):

```bash
python3 - <<'EOF'
from PIL import Image
import colorsys, glob
for f in sorted(glob.glob('docs/assets/*.png')):
    im = Image.open(f).convert('RGB'); im = im.resize((im.width // 4, im.height // 4))
    px = list(im.getdata()); teal = 0
    for r, g, b in px:
        h, s, v = colorsys.rgb_to_hsv(r / 255, g / 255, b / 255)
        if 160 <= h * 360 <= 190 and s > 0.2 and v > 0.2:
            teal += 1
    print(f"{f}: {100 * teal / len(px):.2f}% teal")
EOF
```

Expected after the re-export: every file under `0.20%`. Before it (2026-11-30) the dark images were well above (for example `comparison-dark.png` and `interfaces-dark.png`). Commit the PNGs with Step 6 once they pass; until then commit only the badge and the SVGs.

- [ ] **Step 6: Commit**

```bash
git add README.md docs/assets/*.svg internal/portal/brand_test.go
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "docs: README badge and documentation SVGs in the brand colour, held by a test"
# after the manual re-export:
git add docs/assets/*.png
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "docs: README images re-exported in the brand colour"
```

---

## Task 16: CI: a weekly workflow for cross-package coverage and the large-index smoke

**Files:**
- Create: `.github/workflows/weekly.yml`

`ci.yml` is manual only and owner only (`on: workflow_dispatch`, `if: github.triggering_actor == 'satyendrakumarsingh'`). A weekly schedule runs on origin without anyone asking, which the owner's rule ("never run CI unless asked") does not allow by default.

- [ ] **Step 1: Ask the owner** whether the weekly `schedule:` trigger may be committed. With a yes, keep the `schedule:` lines below; without one, delete those two lines and commit the workflow with `workflow_dispatch` only. Record the answer in the commit message.

- [ ] **Step 2: The workflow**

`.github/workflows/weekly.yml`:

```yaml
name: Weekly

# Cross-package coverage held to tests/coverage/floors.txt, and the
# large-index performance smoke (300k symbols, about 1M references).
# Owner only, like ci.yml. Neither job gates a pull request.
on:
  schedule:
    - cron: "17 3 * * 1"
  workflow_dispatch:
    inputs:
      perf:
        description: "Also run the large-index perf smoke (300k symbols)"
        type: boolean
        default: true

permissions:
  contents: read

concurrency:
  group: weekly-${{ github.ref }}
  cancel-in-progress: true

env:
  GO_VERSION: "1.26.11"

jobs:
  coverage:
    name: cross-package coverage
    if: github.event_name == 'schedule' || github.triggering_actor == 'satyendrakumarsingh'
    runs-on: ubuntu-latest
    timeout-minutes: 60
    steps:
      - uses: actions/checkout@v7
        with: { fetch-depth: 0 }
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - name: whole suite with -coverpkg=./...
        shell: bash
        run: |
          set -euo pipefail
          export GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" GOPATH="$(go env GOPATH)"
          export HOME="$RUNNER_TEMP/home"; mkdir -p "$HOME"
          go test -count=1 -timeout 50m -coverpkg=./... -coverprofile="$RUNNER_TEMP/cover.out" ./...
      - name: per-package floors
        env: { GRAPHLUME_COVER_PROFILE: "${{ runner.temp }}/cover.out" }
        run: go test -count=1 -v -run TestCoverageMeetsTheFloors ./tests/coverage/
      - name: functions at 0%
        shell: bash
        run: |
          go tool cover -func="$RUNNER_TEMP/cover.out" > "$RUNNER_TEMP/func.txt"
          tail -1 "$RUNNER_TEMP/func.txt"
          awk '$NF=="0.0%"' "$RUNNER_TEMP/func.txt" | sed 's#github.com/satyendrakumarsingh/graphlume/##' > "$RUNNER_TEMP/zero.txt"
          echo "functions at 0%: $(wc -l < "$RUNNER_TEMP/zero.txt")"
      - uses: actions/upload-artifact@v7
        with:
          name: coverage
          path: |
            ${{ runner.temp }}/func.txt
            ${{ runner.temp }}/zero.txt
          retention-days: 30

  perf-smoke:
    name: large-index perf smoke
    if: (github.event_name == 'schedule' || github.triggering_actor == 'satyendrakumarsingh') && (github.event_name == 'schedule' || inputs.perf)
    runs-on: ubuntu-latest
    timeout-minutes: 60
    env:
      GRAPHLUME_SCALE_SYMBOLS: "300000"
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - name: context under 10 s, status under 2 s
        run: go test ./tests/scale/ -run TestContextAndStatusStayWithinBudgetOnALargeIndex -count=1 -v -timeout 50m
```

- [ ] **Step 3: Check it without running it**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
python3 -c "import yaml,sys; d=yaml.safe_load(open('.github/workflows/weekly.yml')); print(sorted(d['jobs']), list(d[True].keys()))"
grep -n "actions/checkout@\|actions/setup-go@\|upload-artifact@" .github/workflows/ci.yml .github/workflows/weekly.yml
```

Expected: `['coverage', 'perf-smoke'] ['schedule', 'workflow_dispatch']` (YAML reads `on` as `True`; with no schedule, only `workflow_dispatch`); the action versions match the ones the repository already pins (`checkout@v7` and `setup-go@v7` in `ci.yml`, `upload-artifact@v7` in `release.yml:194`). If `actionlint` is installed, `actionlint .github/workflows/weekly.yml` prints nothing. Do not push and do not dispatch it.

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/weekly.yml
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "ci: a weekly workflow for cross-package coverage floors and the large-index perf smoke (schedule: <owner's answer>)"
```

---

## Task 17: Raise the floors to the targets

**Files:**
- Modify: `tests/coverage/floors.txt`

- [ ] **Step 1: Raise the floors first (the failing test)**

In `tests/coverage/floors.txt`, set: `internal/enrich 85`, `internal/lsp 75`, `internal/procreg 90`, `internal/capability/impact 88`, `internal/store 80.5`, `internal/registry 81.5`, `internal/cli 77.5`, `internal/capability/captest 74`, and `TOTAL 85.5`. Leave the rest.

- [ ] **Step 2: Measure and check**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
( export GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE) GOPATH=$(go env GOPATH); \
  HOME=$(mktemp -d) GOARCH=arm64 go test -count=1 -coverpkg=./... -coverprofile=.tmp/coverage/cover.out ./... > .tmp/coverage/test.log 2>&1 ); grep -c '^FAIL' .tmp/coverage/test.log
GRAPHLUME_COVER_PROFILE=$PWD/.tmp/coverage/cover.out GOARCH=arm64 go test ./tests/coverage/ -run TestCoverageMeetsTheFloors -count=1 -v | tail -22
```

Expected: `0` failures in the suite, and every floor met. Run this step before Tasks 2 to 11 are done and it fails, naming the packages still below target; that is the red half of this task.

- [ ] **Step 3: A package below its target**

Do not lower the floor. Find the task that owns the package (table at the top of this plan), read `go tool cover -func=.tmp/coverage/cover.out | grep <package path>` for its functions still under 50%, and add the missing behaviour test there. If a target turns out unreachable for a reason outside this plan (for example code only one OS runs), write the measured figure and the reason as a comment beside that floor and say so in the commit message.

- [ ] **Step 4: Commit**

```bash
git add tests/coverage/floors.txt
git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests/coverage: raise the floors to what this plan's tests reach"
git log -20 --format='%an <%ae> | %s' | grep -v 'Satyendra Singh <hi@satyendra.dev>'; git log -20 --format=%B | grep -ci 'co-authored-by'
```

Expected: the first command prints nothing and the count is `0`. Do not push.

---

## Self-review

**Scope (the brief for this plan) → task:**

| Item | Task | Test |
|---|---|---|
| Run `-coverpkg=./...` with HOME in a temp dir; list what is really at 0%; realistic per-package targets | 1, 17 | `TestPackageCoverageMergesBlocksAcrossTestBinaries`, `TestCoverageMeetsTheFloors` |
| `internal/policy` 36%, `resolve/infer` 53.4%, `capability/missed` 56%, `pkg/model` 67.3% | 1 (measured 91.0, 89.0, 85.0, 93.1 cross-package: floors only, no tests needed) | floors |
| `registry` 55.1% (`reresolve.go`, `embeddings.go`, `routemounts.go`) | 1 (81.4% cross-package; those three files 85.1, 80.4, 81.2%), 9 (`RejectInvariant`, `ReplaceFileInfra`), 10 (`FreeSpace` deleted) | `TestARejectedInvariantIsNeverDelivered`, `TestIncrementalUpdateReplacesAFilesDeploymentUnits` |
| `enrich` 58.1% | 7 | `TestOwnedCommandTrustsOnlyGraphLumeRunningThatCommand`, `TestTerminateSendsSIGTERM` |
| `lsp` 63.3% | 6 | five tests in `client_script_test.go` |
| `procreg` 67.2% | 8 | `TestListSkipsWhatIsNotAnEntryAndKeepsThisProcess`, `TestRegisterRefusesARegistryPathThatIsAFile` |
| `capability/captest/captest.go` (18 at 0%) | 1 (81.8% cross-package; one function, `PartialParse`, at 0% and unused), 10 (deleted), 11 (`seedCallRefs` covered by the smoke) | — |
| `store/migrate.go` (6 at 0%) | 1 (80.3% cross-package; only `LatestVersion` partly uncovered), 10 | `TestLatestVersionRefusesAMalformedMigrationSet`, `TestIsBusy...` |
| `ui.go`/`ui_hub.go`: `newUIStopCmd`, `spawnHub`, `findHub`, `printProjects`, `portInUseGuidance`, `openInBrowser` (opener injected; no real browser) | 2, 3, 4 | `ui_browser_test.go`, `ui_stop_test.go`, `ui_hubstart_test.go` |
| `fromdiff.go`: `TotalReached`, `mergeImpacted`, `unrebase` (internals, not the JSON plan 2 changes) | 5 (`TotalReached` is already 100% cross-package) | `TestMergeImpactedKeepsTheBetterEvidencedClaim`, `TestAnalyzeDiffReportsAnUnindexedFileInsideTheIndexedSubtreeInRepositorySpace` |
| Large-index perf smoke, 300k symbols / >1M references, `context` < 10 s, `status` < 2 s, normal `go test` fast | 11 | `TestContextAndStatusStayWithinBudgetOnALargeIndex` (5k by default, `GRAPHLUME_SCALE_SYMBOLS=300000` for the real size, as `tests/scale` gates every test) |
| Portal: repo switch shows no stale data, two attached projects | 12 (found and fixed: recents shared across projects) | `repo-switch.spec.ts` |
| Portal: CLS ≤ 0.05 on map view switch and tab switch | 13 | `cls.spec.ts` |
| Logo consistency guard, TDD with a drift shown failing | 14 | `TestOneBrandColourEverywhere` |
| README and doc brand colours; generator or manual | 15 (SVGs and badge scripted and guarded; PNGs hand-made, manual checklist with a check script) | `TestReadmeBadgeAndDocSVGsUseTheBrand` |
| CI: weekly coverage, large-index smoke (weekly or manual) | 16 (written, not triggered; the schedule needs the owner's yes) | — |

**Not repeated from plans 1 to 4:** plan 1's `context`/`tests` fixes and its registry read tests, plan 2's paging, impact JSON, status and `ui attach` tests (`TestUIAttachFindsAHubOnAnyPort` calls `runningHubURL`; Task 4 calls `findHub` and `spawnHub` directly), plan 4's `testhome`, schema, signature and heading tests. The large-index test is new: plan 1 tests the B-1 query shape; Task 11 times the whole answer at size.

**Placeholder scan:** none. Task 13 Step 3 and Task 15 Step 5 are conditional on what Step 2 shows and on a manual export, and each says exactly what to do in both cases.

**Findings where the code contradicted the brief:** the audit's lowest-coverage list came from a per-package profile; cross-package, `internal/policy` is 91.0% (not 36%), `resolve/infer` 89.0%, `registry` 81.4%, `capability/missed` 85.0%, `pkg/model` 93.1%, and 211 functions are at 0%, not 661. `TotalReached` is covered. The README PNGs are teal, not `#2563eb`/`#059669` (those are in the SVGs, which the README does not use), and nothing in the repository generates the PNGs. `tests/scale` is gated by size, not by a tag, on purpose (`doc.go`). Running the suite with only `HOME` moved re-downloads Go's toolchain; `GOMODCACHE`, `GOCACHE` and `GOPATH` must be pinned.

## Dependencies on plans 1 to 5

- **Plan 4 Task 5 first** for everything: `testhome` and the `TestMain` files keep the suite (and Task 1's whole-suite run) out of `~/.graphlume`, and `tests/scale/main_test.go` isolates the in-process `status` in Task 11.
- **Task 11's large run** passes only after plan 1 Tasks 1 to 3 (the B-1 fix) and plan 2 Task 6 (the `status` walk budget). The small default run passes before and after.
- **Task 4** follows plan 2 Task 8 in the same file area (`ui_hub.go`) without editing what it edits; apply it after plan 2 to avoid a merge.
- **Tasks 12 and 13** need plan 3's `tests/portal` suite; Task 12 also needs plan 5 Task 1 (the second registered project).
- **Task 14** commits the logo files if no earlier plan has; run it before plan 3 if possible, so plan 3's `app.css` commits do not carry the logo hunks.
- **Task 17** comes last.
