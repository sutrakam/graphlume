package watch

import (
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// DefaultProbeWait is how long start-up waits for the event of its own probe
// file before concluding the file system does not report events.
const DefaultProbeWait = 2 * time.Second

// probeName is the file written under .graphlume/ to find out whether the
// kernel reports changes here at all. .graphlume is never watched by the
// tree walk, so the probe watches that one directory itself.
const probeName = ".watchprobe"

// pollNotice is said once when the probe fails and polling takes over.
const pollNotice = "no file events here (network or VM filesystem); polling every 2 s"

// probeEvents reports whether b delivers an event for a file created in
// root/.graphlume within wait. It runs before the watcher's drain and event
// loop exist, so it may read b.Events() itself; events for other paths seen in
// the window are discarded, which is harmless because nothing is watched yet.
// Any failure to set the probe up counts as "events work": a read-only or
// odd tree must not be sent to polling by a problem the probe itself caused.
func probeEvents(b backend, root string, wait time.Duration) bool {
	dir := filepath.Join(root, ".graphlume")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return true
	}
	if err := b.Add(dir); err != nil {
		return true
	}
	defer func() { _ = b.Remove(dir) }()
	path := filepath.Join(dir, probeName)
	if err := safefile.WriteNoFollow(path, []byte("probe\n"), 0o600); err != nil {
		return true
	}
	defer func() { _ = os.Remove(path) }()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-b.Events():
			if !ok {
				return false
			}
			if filepath.Clean(ev.Name) == filepath.Clean(path) {
				return true
			}
		case <-b.Errors(): //nolint:errcheck // a backend error is not the probe's event; keep waiting
		case <-timer.C:
			return false
		}
	}
}
