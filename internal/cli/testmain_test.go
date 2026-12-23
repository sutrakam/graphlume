package cli

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// skipUnlessSlow marks an end-to-end test (it builds or drives a binary, walks
// the demo workspace, or runs a script matrix) that takes longer than
// defaultTestBudgetSeconds. A default `go test ./internal/cli` skips it, as
// does -short; the release gate runs it with -tags slow.
func skipUnlessSlow(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test: skipped by -short")
	}
	if !slowSuite {
		t.Skip("end-to-end test: runs with -tags slow (the release gate)")
	}
}

// minParallelTests is how many tests must run in parallel: below it, a
// default run no longer fits defaultRunBudget.
const minParallelTests = 600

// parallelTests names the tests marked by parallelTest.
var parallelTests sync.Map

// parallelTest runs the test in parallel with the other parallel tests. It is
// the test's first statement (TestParallelTestsTouchNoProcessGlobalState),
// and isolate, called after it, gives the test a project root without a
// per-test config home: the test must not read or write the user config,
// which TestMain's throwaway home holds for every parallel test at once.
func parallelTest(t *testing.T) {
	t.Helper()
	t.Parallel()
	parallelTests.Store(t.Name(), true)
}

// inParallelTest reports whether t, or the test it is a subtest of, was
// marked by parallelTest.
func inParallelTest(t testing.TB) bool {
	name := t.Name()
	for {
		if _, ok := parallelTests.Load(name); ok {
			return true
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

// sharedBinaries holds the graphlume binary built for this test run: built
// once, by the first test that asks, and removed by TestMain.
var sharedBinaries struct {
	once sync.Once
	dir  string
	bin  string
	err  error
	out  []byte
}

// graphlumeBinary returns the graphlume binary built from this tree, building
// it the first time any test of this run asks.
func graphlumeBinary(t *testing.T) string {
	t.Helper()
	sharedBinaries.once.Do(func() {
		dir, err := os.MkdirTemp("", "graphlume-cli-bin-*")
		if err != nil {
			sharedBinaries.err = err
			return
		}
		sharedBinaries.dir = dir
		name := "graphlume"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := filepath.Join(dir, name)
		sharedBinaries.out, sharedBinaries.err = exec.Command("go", "build", "-o", bin, "../../cmd/graphlume").CombinedOutput()
		sharedBinaries.bin = bin
	})
	if sharedBinaries.err != nil {
		t.Fatalf("building graphlume: %v\n%s", sharedBinaries.err, sharedBinaries.out)
	}
	return sharedBinaries.bin
}

// removeSharedBinaries deletes what graphlumeBinary built; TestMain calls it
// after the run.
func removeSharedBinaries() {
	if sharedBinaries.dir != "" {
		_ = os.RemoveAll(sharedBinaries.dir)
	}
}

// testHistoryWalkBudget is the history walk's wall-clock budget for the whole
// run, set by TestMain. Tests that read a short history assert what the commits
// say, not how fast git answers, so a slow or loaded machine (a CI runner under
// -race, the parallel tests side by side) must not cut the walk short. The
// TestHistoryWalk* tests cover the budget itself and restore this value.
const testHistoryWalkBudget = 2 * time.Minute

// defaultRunBudget is what a default `go test ./internal/cli` may take, wall
// clock. TestMain fails a default run that takes longer. Measured alone on
// 2026-12-12 after the test-speed fixes: 13m14s at load average 13-15; the
// budget is about 1.5x that, so a busy machine does not fail it. The aim is
// to bring it down as the remaining sequential tests become parallel.
const defaultRunBudget = 20 * time.Minute

// runShape says how this test binary was asked to run. Only a default run, the
// whole package once without race, coverage or the slow tag, is held to
// defaultRunBudget.
type runShape struct {
	filtered bool // -run or -skip
	repeated bool // -count above 1
	race     bool
	cover    bool
	slow     bool
}

// currentRunShape reads the shape of this run from its flags and build tags.
// TestMain calls it after m.Run, which parsed the flags.
func currentRunShape() runShape {
	value := func(name string) string {
		if f := flag.Lookup(name); f != nil {
			return f.Value.String()
		}
		return ""
	}
	count := value("test.count")
	return runShape{
		filtered: value("test.run") != "" || value("test.skip") != "",
		repeated: count != "" && count != "1",
		race:     raceEnabled,
		cover:    testing.CoverMode() != "",
		slow:     slowSuite,
	}
}

// checkRunBudget fails a default run that took longer than defaultRunBudget.
func checkRunBudget(shape runShape, elapsed time.Duration) error {
	if shape != (runShape{}) || elapsed <= defaultRunBudget {
		return nil
	}
	return fmt.Errorf("a default `go test ./internal/cli` took %s, over its %s budget: "+
		"run the new slow tests in parallel (parallelTest) or behind skipUnlessSlow",
		elapsed.Round(time.Second), defaultRunBudget)
}
