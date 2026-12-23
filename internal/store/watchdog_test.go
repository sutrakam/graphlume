package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReaderWatchdogLogsALongReader(t *testing.T) {
	setObserveConfigForTesting(t, observeConfig{watchdog: 50 * time.Millisecond})
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, Options{Path: filepath.Join(dir, "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`CREATE TABLE t (x INTEGER)`, `INSERT INTO t VALUES (1), (2)`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	// A quick read is not reported.
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := db.LongReaders(); got != 0 {
		t.Fatalf("a closed read was reported: LongReaders = %d", got)
	}

	// A read left open is.
	rows, err := db.QueryContext(ctx, `SELECT x FROM t`)
	if err != nil {
		t.Fatal(err)
	}
	rows.Next()
	deadline := time.Now().Add(5 * time.Second)
	for db.LongReaders() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if db.LongReaders() != 1 {
		t.Fatalf("LongReaders = %d, want 1", db.LongReaders())
	}
	_ = rows.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(dir, "logs", "reader-watchdog.log")) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, want := range []string{"read open", "store.TestReaderWatchdogLogsALongReader", "watchdog_test.go", "closed after"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

func TestReaderWatchdogConfig(t *testing.T) {
	for in, want := range map[string]time.Duration{"1": 30 * time.Second, "5s": 5 * time.Second, "": 0, "nonsense": 0} {
		c := observeConfigFromEnv(func(k string) string {
			if k == EnvReaderWatchdog {
				return in
			}
			return ""
		})
		if c.watchdog != want {
			t.Errorf("%s=%q: watchdog %v, want %v", EnvReaderWatchdog, in, c.watchdog, want)
		}
	}
}
