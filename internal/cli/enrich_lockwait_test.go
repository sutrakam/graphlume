package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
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

// The import outwaits an index that holds the lock for longer than four
// waits: it gave up after four and left the compiler proof unimported.
func TestEnrichImportOutwaitsALongIndex(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "index.db")
	held, err := fs.TryLock(filepath.Join(dir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	oldWait := indexLockWait
	indexLockWait = 50 * time.Millisecond
	t.Cleanup(func() { indexLockWait = oldWait })
	if enrichRetries() < 60 {
		t.Fatalf("default retries = %d, want at least 60 (half an hour of 30 s waits)", enrichRetries())
	}

	// Held for ten waits: more than twice what the old bound sat through.
	release := time.AfterFunc(10*indexLockWait, func() { _ = held.Unlock() })
	defer release.Stop()
	began := time.Now()
	unlock, err := lockIndexRetrying(context.Background(), dbPath, false)
	if err != nil {
		t.Fatalf("gave up after %s behind a holder that let go at %s: %v", time.Since(began), 10*indexLockWait, err)
	}
	unlock()

	// A stop still ends the wait at once.
	held, err = fs.TryLock(filepath.Join(dir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(2*indexLockWait, cancel)
	began = time.Now()
	if _, err := lockIndexRetrying(ctx, dbPath, false); err == nil {
		t.Fatal("took a lock another holder has")
	}
	if waited := time.Since(began); waited > 20*indexLockWait {
		t.Fatalf("a cancelled wait went on for %s", waited)
	}
}
