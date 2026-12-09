package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// TestBackgroundOnlyWhereAProcessCanOutliveTheCommand: a detached child dies
// with a CI job or a container and nobody watches it without a terminal.
func TestBackgroundOnlyWhereAProcessCanOutliveTheCommand(t *testing.T) {
	prev := setupInteractive
	t.Cleanup(func() { setupInteractive = prev })
	root := t.TempDir()
	g := &Global{cfg: config.Config{RepoRoot: root}}
	clear := func() {
		for _, k := range []string{"CI", "GRAPHLUME_ENRICH", "GRAPHLUME_IN_CONTAINER"} {
			t.Setenv(k, "")
		}
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		t.Skip("running in a container: background is never chosen here")
	}

	clear()
	setupInteractive = func() bool { return true }
	if !backgroundEnrichment(g, false) {
		t.Error("a terminal with nothing against it: want background")
	}
	if backgroundEnrichment(g, true) {
		t.Error("--foreground: want foreground")
	}
	t.Setenv("CI", "true")
	if backgroundEnrichment(g, false) {
		t.Error("CI: want foreground")
	}
	clear()
	t.Setenv("GRAPHLUME_ENRICH", "foreground")
	if backgroundEnrichment(g, false) {
		t.Error("GRAPHLUME_ENRICH=foreground: want foreground")
	}
	clear()
	g.cfg.Enrichment = config.EnrichmentForeground
	if backgroundEnrichment(g, false) {
		t.Error("accuracy.enrichment: foreground: want foreground")
	}
	g.cfg.Enrichment = ""
	setupInteractive = func() bool { return false }
	if backgroundEnrichment(g, false) {
		t.Error("no terminal: want foreground")
	}
	g.JSON = true
	setupInteractive = func() bool { return true }
	if backgroundEnrichment(g, false) {
		t.Error("--json: want foreground")
	}
}

// TestEnrichRecordsAFinishedRun: with nothing to run (no compiler project),
// an enrichment still records a finished state the other commands read.
func TestEnrichRecordsAFinishedRun(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	var out bytes.Buffer
	if err := runEnrich(context.Background(), g, &out, enrichOptions{}); err != nil {
		t.Fatal(err)
	}
	s, ok := enrich.Load(filepath.Join(dir, IndexDir))
	if !ok || s.Phase != enrich.PhaseDone || s.PID != os.Getpid() || s.Finished == 0 || s.BaseRun == 0 {
		t.Fatalf("state %+v ok=%v, want a finished run with its pid and run", s, ok)
	}
	if line := enrichSummary(s, ok); !strings.HasPrefix(line, "finished") {
		t.Errorf("summary %q", line)
	}
}

// TestASecondEnricherDoesNotStart: one at a time. The second asks the first
// to run again and returns at once.
func TestASecondEnricherDoesNotStart(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	edir := enrich.Dir(filepath.Join(dir, IndexDir))
	if err := os.MkdirAll(edir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := fs.TryLock(filepath.Join(edir, enrichLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	var out bytes.Buffer
	if err := runEnrich(context.Background(), g, &out, enrichOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already running") {
		t.Errorf("output %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(edir, enrichRerun)); err != nil {
		t.Errorf("no rerun request left for the running enricher: %v", err)
	}
}

// TestARerunAskedAfterTheLastCheckIsAnswered: a newcomer that finds the lock
// held after the enricher's last look for a request writes its request and
// leaves. The enricher looks again once it has let go, and runs again for it
// instead of leaving it to the next resolve.
func TestARerunAskedAfterTheLastCheckIsAnswered(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	edir := enrich.Dir(filepath.Join(dir, IndexDir))
	runs := 0
	prev := enrichBeforeUnlock
	t.Cleanup(func() { enrichBeforeUnlock = prev })
	enrichBeforeUnlock = func() {
		runs++
		if runs == 1 {
			// The newcomer: the lock is still held, so it only asks.
			var out bytes.Buffer
			if err := runEnrich(context.Background(), g, &out, enrichOptions{}); err != nil {
				t.Error(err)
			}
			if !strings.Contains(out.String(), "already running") {
				t.Errorf("newcomer output %q", out.String())
			}
		}
	}
	if err := runEnrich(context.Background(), g, &bytes.Buffer{}, enrichOptions{}); err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Errorf("the enricher ran %d times; want 2, the second for the late request", runs)
	}
	if _, err := os.Stat(filepath.Join(edir, enrichRerun)); err == nil {
		t.Error("the late request is still pending")
	}
}

// TestStopRefusesAProcessThatIsNotAnEnricher: a state file can be shipped in
// a cloned repository with any pid in it.
func TestStopRefusesAProcessThatIsNotAnEnricher(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	// This test process: alive, ours, and not an enricher.
	if err := enrich.Save(filepath.Join(dir, IndexDir), enrich.State{PID: os.Getpid(), Phase: enrich.PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	cmd := newEnrichStopCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	err := cmd.RunE(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), "not a GraphLume enricher") {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

// TestABadEndingIsAnnouncedOnce: a failed enrichment is said on the next
// command, once.
func TestABadEndingIsAnnouncedOnce(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	if err := enrich.Save(idx, enrich.State{PID: 999999, Phase: enrich.PhaseDone, Finished: enrich.Now().Unix(),
		Steps: []enrich.Step{{Project: "svc", Indexer: "scip-python", Status: "failed", Code: "timeout"}, {Project: "web", Indexer: "scip-typescript", Status: "done"}}}); err != nil {
		t.Fatal(err)
	}
	var first, second bytes.Buffer
	announceEnrichment(g, &first)
	announceEnrichment(g, &second)
	if !strings.Contains(first.String(), "1 failed (scip-python on svc: timeout)") {
		t.Errorf("first: %q", first.String())
	}
	if second.Len() != 0 {
		t.Errorf("announced twice: %q", second.String())
	}
}

// TestStatusShowsEachIndexerWithItsDiagnostics: plain status shows the
// per-indexer rows, without the indexers' own diagnostic output.
func TestStatusShowsEachIndexerWithItsDiagnostics(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	if err := enrich.Save(idx, enrich.State{PID: 999999, Phase: enrich.PhaseDone, Finished: enrich.Now().Unix(),
		Steps: []enrich.Step{
			{Project: "svc", Indexer: "scip-python", Status: "failed", Code: "timeout", Diagnostic: []string{"boom line"}},
			{Project: "web", Indexer: "scip-typescript", Status: "done"},
		}}); err != nil {
		t.Fatal(err)
	}
	cmd := newStatusCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetContext(context.Background())
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Compiler enrichment:", "scip-python on svc", "[timeout]", "scip-typescript on web", "boom line"} {
		if !strings.Contains(got, want) {
			t.Errorf("status lacks %q:\n%s", want, got)
		}
	}
}
