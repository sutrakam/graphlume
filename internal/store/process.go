package store

import (
	"runtime"
	"sync/atomic"

	sqlite "modernc.org/sqlite"
)

// ProcessOptions are the SQLite settings that hold for a whole process.
type ProcessOptions struct {
	OFDLocking          bool
	Fdatasync           bool
	CheckpointFullFsync bool
}

// ProcessSettings is what is in effect after ConfigureProcess, and why a
// requested setting is not.
type ProcessSettings struct {
	OFDLocking          bool
	Fdatasync           bool
	CheckpointFullFsync bool
	// Notes name each requested setting this platform refused, one line each.
	Notes []string
}

var (
	// checkpointFullFsync is read by buildDSN for every writable open.
	checkpointFullFsync atomic.Bool
	processSettings     atomic.Pointer[ProcessSettings]
)

// ConfigureProcess applies the process-wide SQLite settings. It must run
// before the first database is opened: OFD locking can no longer be switched
// once SQLite has taken a lock in this process (sqlite.ErrOFDLockingTooLate).
// A setting the platform does not offer is left off and named in Notes; it is
// never an error, because every one of them is an optimisation or a hardening
// of something that already works.
func ConfigureProcess(o ProcessOptions) ProcessSettings {
	var s ProcessSettings
	if o.OFDLocking {
		if _, err := sqlite.OFDLocking(true); err != nil {
			s.Notes = append(s.Notes, "storage.ofd_locking: "+err.Error())
		}
	}
	s.OFDLocking = sqlite.OFDLockingEnabled()
	if o.Fdatasync {
		if _, err := sqlite.Fdatasync(true); err != nil {
			s.Notes = append(s.Notes, "storage.fdatasync: "+err.Error())
		}
	}
	s.Fdatasync = sqlite.FdatasyncEnabled()
	checkpointFullFsync.Store(o.CheckpointFullFsync && runtime.GOOS == "darwin")
	s.CheckpointFullFsync = checkpointFullFsync.Load()
	processSettings.Store(&s)
	return s
}

// CurrentProcessSettings reports the settings in effect.
func CurrentProcessSettings() ProcessSettings {
	if p := processSettings.Load(); p != nil {
		return *p
	}
	return ProcessSettings{OFDLocking: sqlite.OFDLockingEnabled(), Fdatasync: sqlite.FdatasyncEnabled()}
}
