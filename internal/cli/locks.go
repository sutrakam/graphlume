package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// lockReport is what `doctor --locks` prints: for each lock, whether it is
// held and by whom, the background enrichment, and the write-ahead log.
type lockReport struct {
	Index      lockInfo `json:"index"`
	Enrichment lockInfo `json:"enrichment"`
	EnrichNote string   `json:"enrichment_state,omitempty"`
	WALBytes   int64    `json:"wal_bytes"`
}

type lockInfo struct {
	Path   string `json:"path"`
	Held   bool   `json:"held"`
	Holder string `json:"holder,omitempty"`
}

// probeLock reports whether path is held, by taking it and letting go at
// once when it is free. It never waits.
func probeLock(path string) lockInfo {
	li := lockInfo{Path: path}
	if _, err := os.Stat(path); err != nil { //nolint:gosec // a lock file beside the index the command resolved
		return li
	}
	l, err := fs.TryLock(path)
	switch {
	case err == nil:
		_ = l.Unlock()
	case errors.Is(err, fs.ErrLocked):
		li.Held = true
		li.Holder = lockHolder(path)
	}
	return li
}

func inspectLocks(dbPath string) lockReport {
	dir := filepath.Dir(dbPath)
	r := lockReport{
		Index:      probeLock(filepath.Join(dir, "reindex.lock")),
		Enrichment: probeLock(filepath.Join(enrich.Dir(dir), enrichLockName)),
	}
	if s, ok := enrich.Load(dir); ok {
		r.EnrichNote = enrichSummary(s, ok)
		if r.Enrichment.Held && r.Enrichment.Holder == "holder unknown" {
			r.Enrichment.Holder = fmt.Sprintf("pid %d", s.PID)
		}
	}
	if fi, err := os.Stat(dbPath + "-wal"); err == nil {
		r.WALBytes = fi.Size()
	}
	return r
}

func writeLocks(w io.Writer, r lockReport) {
	line := func(name string, li lockInfo) {
		if li.Held {
			_, _ = fmt.Fprintf(w, "%-12s held by %s (%s)\n", name+":", li.Holder, li.Path)
		} else {
			_, _ = fmt.Fprintf(w, "%-12s free\n", name+":")
		}
	}
	line("Index lock", r.Index)
	line("Enrichment", r.Enrichment)
	if r.EnrichNote != "" {
		_, _ = fmt.Fprintf(w, "%-12s %s\n", "", r.EnrichNote)
	}
	_, _ = fmt.Fprintf(w, "%-12s %s\n", "Write-ahead:", humanBytes(r.WALBytes))
	if r.Index.Held {
		_, _ = fmt.Fprintln(w, "\nA held lock is released when its process ends; locks are never left behind by a crash.")
	}
}
