package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func TestLockIndexRetryingLogsEveryAttempt(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "index.db")
	held, err := fs.TryLock(filepath.Join(dir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	oldWait, oldRetries := indexLockWait, enrichLockRetries
	indexLockWait, enrichLockRetries = 50*time.Millisecond, 2
	t.Cleanup(func() { indexLockWait, enrichLockRetries = oldWait, oldRetries })

	if _, err := lockIndexRetrying(context.Background(), dbPath, false); err == nil {
		t.Fatal("took a lock another holder has")
	}
	_ = held.Unlock()
	unlock, err := lockIndexRetrying(context.Background(), dbPath, false)
	if err != nil {
		t.Fatal(err)
	}
	unlock()

	b, err := os.ReadFile(filepath.Join(dir, "logs", "enrich.log")) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	var waits []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, "graphlume-lock-wait ") {
			waits = append(waits, l)
		}
	}
	if len(waits) != 3 {
		t.Fatalf("lock-wait lines = %q, want two busy attempts, then one acquired", waits)
	}
	for i, want := range []string{"attempt=1 ", "attempt=2 ", "attempt=1 "} {
		if !strings.Contains(waits[i], want) {
			t.Errorf("line %d = %q, want %q", i, waits[i], want)
		}
	}
	if !strings.Contains(waits[1], "outcome=gave-up") || !strings.Contains(waits[2], "outcome=acquired") {
		t.Errorf("outcomes wrong: %q", waits)
	}
}

func TestEnrichLockRetriesOverride(t *testing.T) {
	t.Setenv("GRAPHLUME_ENRICH_LOCK_RETRIES", "40")
	if got := enrichRetries(); got != 40 {
		t.Fatalf("retries = %d, want 40", got)
	}
	t.Setenv("GRAPHLUME_ENRICH_LOCK_RETRIES", "x")
	if got := enrichRetries(); got != enrichLockRetries {
		t.Fatalf("an invalid override changed the retries to %d", got)
	}
}
