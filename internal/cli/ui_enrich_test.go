package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// TestHubEnricherStartsEnrichInTheProject: the page's Raise accuracy starts
// the same detached `graphlume enrich` resolve starts, in the named project.
// (startDetached records instead of starting in this package: main_test.go.)
func TestHubEnricherStartsEnrichInTheProject(t *testing.T) {
	root := t.TempDir()
	indexDir := filepath.Join(root, IndexDir)
	if err := os.MkdirAll(indexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	n := detachedCount()
	already, err := hubEnricher{}.Start(root, filepath.Join(indexDir, "index.db"))
	if err != nil || already {
		t.Fatalf("Start = %v, %v; want a fresh start", already, err)
	}
	got := detachedSince(n)
	if len(got) != 1 {
		t.Fatalf("detached starts: %v, want one", got)
	}
	if args := strings.Join(got[0][1:], " "); args != "enrich --detached --project "+root {
		t.Errorf("args %q", args)
	}
	if _, err := os.Stat(filepath.Join(indexDir, "logs", "enrich.log")); err != nil {
		t.Errorf("no enrich log: %v", err)
	}
}

// TestHubEnricherAsksARunningEnricherAgain: a second click while one runs
// starts nothing; the running one is asked to run again.
func TestHubEnricherAsksARunningEnricherAgain(t *testing.T) {
	root := t.TempDir()
	indexDir := filepath.Join(root, IndexDir)
	if err := enrich.Save(indexDir, enrich.State{PID: os.Getpid(), Phase: enrich.PhaseRunning, Started: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	n := detachedCount()
	already, err := hubEnricher{}.Start(root, filepath.Join(indexDir, "index.db"))
	if err != nil || !already {
		t.Fatalf("Start = %v, %v; want already running", already, err)
	}
	if got := detachedSince(n); len(got) != 0 {
		t.Errorf("a second enricher was started: %v", got)
	}
	if _, err := os.Stat(filepath.Join(enrich.Dir(indexDir), enrichRerun)); err != nil {
		t.Errorf("the running enricher was not asked to run again: %v", err)
	}
}
