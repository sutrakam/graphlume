package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/governor"
	"github.com/sutrakam/graphlume/internal/power"
)

// detachedStarts records every command this package's code tried to start
// detached (startDetached). None is started: see TestMain.
var detachedStarts struct {
	sync.Mutex
	cmds [][]string
}

// recordDetached replaces startDetached for the whole test binary.
func recordDetached(c *exec.Cmd) error {
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	detachedStarts.cmds = append(detachedStarts.cmds, append([]string(nil), c.Args...))
	return nil
}

// isDetachedChild reports whether args are those spawnEnricher or
// spawnEmbedder gives the binary it re-runs. When this test binary is that
// binary, it must exit at once: it does not understand them, and would
// otherwise run the whole suite again, detached, outliving the test that
// started it.
func isDetachedChild(args []string) bool {
	return len(args) > 1 && (args[1] == "enrich" || (args[1] == "semantic" && len(args) > 2 && args[2] == "embed"))
}

// spawnedChildrenEnv names the directory where a copy of this test binary
// started as the enricher records that it was started, so the run that
// started it fails (see enricherChildren). Exiting at once stops one such
// child from running the suite again; it does not stop a test from starting
// one.
const spawnedChildrenEnv = "GRAPHLUME_CLI_TEST_SPAWNED_DIR"

// holdEnricherEnv, when set, keeps a copy of this test binary started as the
// enricher running until its stdin closes, so a test can see it running.
const holdEnricherEnv = "GRAPHLUME_CLI_TEST_HOLD_ENRICHER"

// recordSpawnedChild notes, in dir, that this process is the test binary
// started as the enricher.
func recordSpawnedChild(dir string, args []string) error {
	name := filepath.Join(dir, strconv.Itoa(os.Getpid()))
	return os.WriteFile(name, []byte(strings.Join(args, " ")+"\n"), 0o600)
}

// spawnedChildren lists what recordSpawnedChild wrote in dir.
func spawnedChildren(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var got []string
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		got = append(got, "pid "+e.Name()+": "+strings.TrimSpace(string(b)))
	}
	return got, nil
}

// runningEnrichers lists the processes still running exe as the enricher
// (`exe enrich ...`), one "pid command line" each.
func runningEnrichers(exe string) ([]string, error) {
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		out, err = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
			`Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }`).Output()
	} else {
		out, err = exec.Command("ps", "-Ao", "pid=,args=").Output()
	}
	if err != nil {
		return nil, fmt.Errorf("listing processes: %w", err)
	}
	var got []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, `"`, ""))
		if strings.Contains(line, exe+" enrich") {
			got = append(got, "running: "+line)
		}
	}
	return got, nil
}

// enricherChildren reports every copy of exe that this run started as the
// enricher: those still running, then those that recorded themselves in
// spawnedDir before exiting. Listing the running ones first leaves no gap: a
// child that has exited by then wrote its record before it did.
func enricherChildren(exe, spawnedDir string) ([]string, error) {
	running, err := runningEnrichers(exe)
	if err != nil {
		return nil, err
	}
	exited, err := spawnedChildren(spawnedDir)
	if err != nil {
		return nil, err
	}
	return append(running, exited...), nil
}

// TestMain runs this package's tests with a throwaway home directory.
//
// Commands here write to the user's home: `init` registers the project in
// ~/.graphlume/registry.json, `install` and `clean` edit agent configs, and
// the user config is read from it. Run against the developer's real home,
// the suite left test temp directories in their project registry and read
// their personal configuration. Go's own caches are pinned first, because
// they default to locations under HOME and the type-checking tests need them.
//
// No test may start a detached child of the test binary. Every detached start
// is recorded instead of made (recordDetached), and a test binary re-run as
// `cli.test enrich ...` (by a test built before that, or by hand) exits at
// once (isDetachedChild). If a test starts one anyway, by a path that
// bypasses startDetached, the run fails naming it (enricherChildren).
func TestMain(m *testing.M) {
	if runTestRelayChild() {
		return
	}
	if isDetachedChild(os.Args) {
		if dir := os.Getenv(spawnedChildrenEnv); dir != "" {
			_ = recordSpawnedChild(dir, os.Args)
		}
		if os.Getenv(holdEnricherEnv) != "" {
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
		os.Exit(0)
	}
	startDetached = recordDetached
	// A relay run in-process must not replace the test binary.
	execSlimRelay = func() {}
	// Commands run in-process here: one that lowered its priority or set a
	// memory limit would do it to the whole test binary.
	lowerPriority = func() {}
	machineBudget = func() (governor.Budget, error) { return governor.Budget{}, nil }
	historyWalkBudget = testHistoryWalkBudget
	// A refresher's check runs inside the call, to its end: the tests read
	// the outcome of the check they started, however slow the machine is.
	// editrefresh_wait_test.go sets the wait it judges.
	refreshAnswerWait = 0
	// Mains power and no thermal pressure, whatever the machine running the
	// tests reports; watch_power_test.go supplies its own readings.
	systemPower = func() power.Source {
		return power.SourceFunc(func() power.Status { return power.Status{Percent: -1} })
	}
	spawned, err := os.MkdirTemp("", "graphlume-cli-spawned-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv(spawnedChildrenEnv, spawned)
	if out, err := exec.Command("go", "env", "GOPATH", "GOMODCACHE", "GOCACHE").Output(); err == nil {
		vals := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
			if i < len(vals) && os.Getenv(k) == "" && vals[i] != "" {
				_ = os.Setenv(k, vals[i])
			}
		}
	}
	home, err := os.MkdirTemp("", "graphlume-cli-home-*")
	if err != nil {
		panic(err)
	}
	// Every variable that points a command at a config outside HOME goes too:
	// with CODEX_HOME set in the developer's shell, the suite wrote a test
	// directory into their real ~/.codex/config.toml.
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "CODEX_HOME", "KIMI_CODE_HOME",
		"APPDATA", "LOCALAPPDATA", "GRAPHLUME_CONFIG_HOME", "GRAPHLUME_AUDIT_LOG", "GRAPHLUME_MCP_TOKEN"} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	// The go/types admission reserves from the machine-wide budget: keep it
	// under the throwaway home, apart from any GraphLume on the machine.
	governor.SetDefaultBudgetDir(filepath.Join(home, ".graphlume", "governor"))
	started := time.Now()
	code := m.Run()
	if err := checkRunBudget(currentRunShape(), time.Since(started)); err != nil && code == 0 {
		fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
		code = 1
	}
	removeSharedBinaries()
	_ = os.RemoveAll(home)
	if exe, err := os.Executable(); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL: cannot check for enricher children of this test binary: %v\n", err)
		code = 1
	} else if children, err := enricherChildren(exe, spawned); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL: cannot check for enricher children of this test binary: %v\n", err)
		code = 1
	} else if len(children) > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: a test started this test binary as the enricher, outside startDetached; "+
			"the child would have run the suite again and outlived the test:\n  %s\n", strings.Join(children, "\n  "))
		code = 1
	}
	_ = os.RemoveAll(spawned)
	os.Exit(code)
}
