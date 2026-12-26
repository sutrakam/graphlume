package cli

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// detachedSince returns the detached starts recorded after the first n.
func detachedSince(n int) [][]string {
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	return append([][]string(nil), detachedStarts.cmds[n:]...)
}

func detachedCount() int {
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	return len(detachedStarts.cmds)
}

// TestInitAtATerminalStartsNoDetachedChild: `init --all` at a terminal asks
// for the background enricher, which re-runs os.Executable(). In this package
// that is the test binary, so the start must be recorded and never made: a
// real `cli.test enrich --detached --project <dir>` ignored its arguments,
// ran the whole suite again and outlived the test by hours.
func TestInitAtATerminalStartsNoDetachedChild(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	// In CI or a container init enriches in the foreground and starts
	// nothing; this test is about the start init asks for at a person's
	// terminal, so it takes that path wherever it runs.
	inCI := inCIOrContainer
	inCIOrContainer = func() bool { return false }
	t.Cleanup(func() { inCIOrContainer = inCI })
	root := f.project()
	before := detachedCount()
	out, errOut, err := runHook(t, root, strings.NewReader("n\n"), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	started := detachedSince(before)
	for _, args := range started {
		if len(args) < 2 || args[1] != "enrich" {
			t.Errorf("init asked to start an unexpected detached command: %q", args)
		}
	}
	// init at a terminal asks for the enricher; if that start did not go
	// through startDetached, a real child of the test binary was started.
	if len(started) == 0 {
		t.Fatalf("init asked for no detached start through startDetached (a real one was made, or init no longer "+
			"starts the enricher and this test must change):\n%s", out)
	}
	t.Logf("init asked for %d detached start(s), none made: %q", len(started), started)
}

// TestTestBinaryReRunAsTheEnricherExitsAtOnce: if this test binary is ever
// started as the enricher (`cli.test enrich --detached --project <dir>`), it
// exits at once without running a test, instead of running the suite again,
// and records that it was started, which is how TestMain fails a run whose
// tests started one.
func TestTestBinaryReRunAsTheEnricherExitsAtOnce(t *testing.T) {
	parallelTest(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// This start is deliberate, so it is recorded here rather than in the
	// directory TestMain checks.
	spawned := t.TempDir()
	c := exec.CommandContext(ctx, exe, "enrich", "--detached", "--project", t.TempDir()) //nolint:gosec // G204: this test binary
	c.Env = append(os.Environ(), spawnedChildrenEnv+"="+spawned)
	began := time.Now()
	out, err := c.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the test binary run as the enricher was still running after %s (it runs the suite again):\n%.2000s",
			time.Since(began).Round(time.Millisecond), out)
	}
	if err != nil {
		t.Fatalf("the test binary run as the enricher failed: %v\n%.2000s", err, out)
	}
	if len(out) != 0 {
		t.Fatalf("the test binary run as the enricher printed (it ran tests):\n%.2000s", out)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the test binary run as the enricher took %s to exit", took.Round(time.Millisecond))
	}
	children, err := spawnedChildren(spawned)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || !strings.Contains(children[0], "enrich --detached") {
		t.Errorf("the test binary run as the enricher recorded %q, want its one start", children)
	}
}

// TestIsDetachedChildReadsItsArguments: TestMain knows the enricher and the
// embedder starts from their arguments, and a test run from neither. It runs
// alone because isDetachedChild names the semantic command, which the
// parallel-test guard counts as touching the shared home.
func TestIsDetachedChildReadsItsArguments(t *testing.T) {
	exe := "cli.test"
	if !isDetachedChild([]string{exe, "enrich", "--detached"}) || isDetachedChild([]string{exe, "-test.run=X"}) {
		t.Error("isDetachedChild misreads its arguments")
	}
}

// TestSpawnEnricherGoesThroughTheHook: spawnEnricher's only way to start a
// process is startDetached, which TestMain replaced.
func TestSpawnEnricherGoesThroughTheHook(t *testing.T) {
	g := testGlobal(t, isolate(t))
	before := detachedCount()
	if err := spawnEnricher(g, false, 0); err != nil {
		t.Fatal(err)
	}
	got := detachedSince(before)
	if err := spawnEnricher(g, false, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	// resolve --timeout goes with the indexers it leaves to the background.
	if timed := strings.Join(detachedSince(before)[len(got)], " "); !strings.HasSuffix(timed, "--timeout 3m0s") || strings.Contains(strings.Join(got[0], " "), "--timeout") {
		t.Errorf("without a timeout %q, with one %q", got[0], timed)
	}
	if len(got) != 1 || len(got[0]) < 5 || got[0][1] != "enrich" || got[0][2] != "--detached" {
		t.Fatalf("spawnEnricher recorded %q", got)
	}
}

// TestARunningEnricherChildIsSeen: the check TestMain runs after the suite
// finds a copy of this test binary still running as the enricher, so a test
// that leaves one behind fails the run on every platform it runs on.
func TestARunningEnricherChildIsSeen(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	spawned := t.TempDir()
	c := exec.CommandContext(ctx, exe, "enrich", "--detached", "--project", t.TempDir()) //nolint:gosec // G204: this test binary
	c.Env = append(os.Environ(), spawnedChildrenEnv+"="+spawned, holdEnricherEnv+"=1")
	stdin, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(c.Process.Pid)
	children, listErr := enricherChildren(exe, spawned)
	_ = stdin.Close()
	if err := c.Wait(); err != nil {
		t.Fatalf("the held enricher child: %v", err)
	}
	if listErr != nil {
		t.Fatal(listErr)
	}
	found := false
	for _, line := range children {
		found = found || strings.HasPrefix(line, "running: "+pid+" ")
	}
	if !found {
		t.Fatalf("pid %s, running as the enricher, was not listed as running: %q", pid, children)
	}
}
