package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// enrichRetries is enrichLockRetries, or GRAPHLUME_ENRICH_LOCK_RETRIES when
// that is a positive integer (for measuring what an unbounded wait recovers).
func enrichRetries() int {
	if v := os.Getenv("GRAPHLUME_ENRICH_LOCK_RETRIES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return enrichLockRetries
}

// logLockWait appends one attempt to .graphlume/logs/enrich.log. A log that
// cannot be written is skipped: a diagnostic must not fail the import.
func logLockWait(dbPath string, attempt int, waited time.Duration, outcome string) {
	logPath, err := enrichLogPath(filepath.Dir(dbPath))
	if err != nil {
		return
	}
	f, err := openLogFile(logPath)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	holder := ""
	if outcome != "acquired" {
		holder = lockHolder(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	}
	_, _ = fmt.Fprintf(f, "graphlume-lock-wait attempt=%d wait_ms=%d outcome=%s holder=%q\n",
		attempt, waited.Milliseconds(), outcome, holder)
}
