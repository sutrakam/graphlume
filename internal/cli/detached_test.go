package cli

import (
	"context"
	"os"
	"os/exec"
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
// exits at once without running a test, instead of running the suite again.
func TestTestBinaryReRunAsTheEnricherExitsAtOnce(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, exe, "enrich", "--detached", "--project", t.TempDir()) //nolint:gosec // G204: this test binary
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
	if !isDetachedChild([]string{exe, "enrich", "--detached"}) || isDetachedChild([]string{exe, "-test.run=X"}) {
		t.Error("isDetachedChild misreads its arguments")
	}
}

// TestSpawnEnricherGoesThroughTheHook: spawnEnricher's only way to start a
// process is startDetached, which TestMain replaced.
func TestSpawnEnricherGoesThroughTheHook(t *testing.T) {
	g := testGlobal(t, isolate(t))
	before := detachedCount()
	if err := spawnEnricher(g, false); err != nil {
		t.Fatal(err)
	}
	got := detachedSince(before)
	if len(got) != 1 || len(got[0]) < 5 || got[0][1] != "enrich" || got[0][2] != "--detached" {
		t.Fatalf("spawnEnricher recorded %q", got)
	}
}
