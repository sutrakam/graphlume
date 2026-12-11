package observe

// Local (non-team) mode has no /metrics endpoint to scrape: the MCP server and
// the watcher are separate processes from `graphlume status`. A process that
// records into Serve() therefore also keeps a snapshot of the same exposition
// next to the index, and `status --metrics` prints it. The text is identical to
// what /metrics serves, so the same fields (calls, latency, errors, watch lag
// and update count) are available either way.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// SnapshotFile is the name of the snapshot inside the index directory.
const SnapshotFile = "metrics.prom"

// snapshotEvery bounds how often the snapshot is rewritten. A flush is also
// scheduled after the last record of a burst, so the file never stays behind.
const snapshotEvery = 2 * time.Second

type snapshotState struct {
	mu      sync.Mutex
	dir     string
	last    time.Time
	pending bool
	// wmu is held for the whole of each write, so StopSnapshot returns only
	// once no write into the directory it stops is under way.
	wmu sync.Mutex
}

// SnapshotInto makes the set keep a snapshot in dir (the index directory).
// An empty dir turns snapshots off.
func (m *ServeMetrics) SnapshotInto(dir string) {
	if m == nil {
		return
	}
	m.snap.mu.Lock()
	m.snap.dir = dir
	m.snap.mu.Unlock()
}

// FlushSnapshot writes the snapshot now. It is a no-op without SnapshotInto.
func (m *ServeMetrics) FlushSnapshot() error {
	if m == nil {
		return nil
	}
	m.snap.wmu.Lock()
	defer m.snap.wmu.Unlock()
	m.snap.mu.Lock()
	dir := m.snap.dir
	m.snap.last = time.Now()
	m.snap.mu.Unlock()
	if dir == "" {
		return nil
	}
	return m.writeSnapshot(dir)
}

func (m *ServeMetrics) writeSnapshot(dir string) error {
	var buf bytes.Buffer
	m.write(&buf)
	return safefile.WriteAtomic(filepath.Join(dir, SnapshotFile), buf.Bytes(), 0o600)
}

// StopSnapshot ends the snapshots SnapshotInto(dir) started, when dir is
// still where they go: it writes the last one, and nothing is written into
// dir after it returns, not even a trailing flush already scheduled. A
// process that stops watching or serving an index calls it, so the index
// directory is not written to by a watcher or server that has ended.
func (m *ServeMetrics) StopSnapshot(dir string) {
	if m == nil || dir == "" {
		return
	}
	m.snap.wmu.Lock()
	defer m.snap.wmu.Unlock()
	m.snap.mu.Lock()
	if m.snap.dir != dir {
		m.snap.mu.Unlock()
		return
	}
	m.snap.dir = ""
	m.snap.mu.Unlock()
	_ = m.writeSnapshot(dir)
}

// snapshotSoon flushes at most once per snapshotEvery and schedules one
// trailing flush for what a throttled call left unwritten.
func (m *ServeMetrics) snapshotSoon() {
	m.snap.mu.Lock()
	if m.snap.dir == "" {
		m.snap.mu.Unlock()
		return
	}
	wait := snapshotEvery - time.Since(m.snap.last)
	if wait <= 0 {
		m.snap.mu.Unlock()
		_ = m.FlushSnapshot()
		return
	}
	if !m.snap.pending {
		m.snap.pending = true
		time.AfterFunc(wait, func() {
			m.snap.mu.Lock()
			m.snap.pending = false
			m.snap.mu.Unlock()
			_ = m.FlushSnapshot()
		})
	}
	m.snap.mu.Unlock()
}

// maxSnapshotBytes bounds the snapshot read; the exposition is a few KiB.
const maxSnapshotBytes = 4 << 20

// ReadSnapshot returns the snapshot a local process left in dir. The bool is
// false when none was written yet.
func ReadSnapshot(dir string) ([]byte, bool, error) {
	f, err := os.Open(filepath.Join(dir, SnapshotFile)) //nolint:gosec // G304: a fixed name in the observer's own directory
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes))
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}
