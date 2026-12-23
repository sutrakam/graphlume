package cli

import (
	"errors"
	"strings"
)

// procEntry is one process of a process snapshot.
type procEntry struct {
	PID   int
	Exe   string // executable file name, without a directory
	Owned bool   // the process belongs to the user running this command
}

// errNoProcessSnapshot is returned where no process snapshot is available
// (everywhere but Windows, which has no pgrep).
var errNoProcessSnapshot = errors.New("no process snapshot on this platform")

// scanProcessSnapshot lists the machine's processes; a test replaces it.
var scanProcessSnapshot = platformProcessSnapshot

// graphlumeSnapshotPIDs picks the graphlume.exe processes of the current user
// from a snapshot, and its gl.exe copy when withShortCopy, leaving out this
// process (self) and any other name.
func graphlumeSnapshotPIDs(entries []procEntry, self int, withShortCopy bool) []int {
	var pids []int
	for _, e := range entries {
		if e.PID <= 1 || e.PID == self || !e.Owned {
			continue
		}
		if strings.EqualFold(e.Exe, "graphlume.exe") || (withShortCopy && strings.EqualFold(e.Exe, "gl.exe")) {
			pids = append(pids, e.PID)
		}
	}
	return pids
}
