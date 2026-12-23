package store

import (
	"errors"
	"strings"
	"syscall"
)

// Error classes a writer acts on. Each names what is wrong with the place
// the index lives, not with the query that met it.
const (
	// ClassDiskFull: the volume holding the index has no room for the write
	// (SQLITE_FULL, or ENOSPC from the operating system). Retrying at once
	// fails the same way; writers pause until space is freed.
	ClassDiskFull = "disk_full"
	// ClassCorrupt: the file is not a readable database (see IsCorrupt).
	ClassCorrupt = "corrupt"
	// ClassBusy: another connection holds the database (SQLITE_BUSY or
	// SQLITE_LOCKED); retrying later succeeds.
	ClassBusy = "busy"
)

// sqliteFull is SQLITE_FULL, the primary result code of a write that found
// no room on the disk.
const sqliteFull = 13

// Classify returns the class of err: ClassDiskFull, ClassCorrupt, ClassBusy,
// or "" for any other error and for nil.
func Classify(err error) string {
	switch {
	case err == nil:
		return ""
	case IsDiskFull(err):
		return ClassDiskFull
	case IsCorrupt(err):
		return ClassCorrupt
	case isBusy(err):
		return ClassBusy
	}
	return ""
}

// IsDiskFull reports whether err is a write that found the disk full:
// SQLITE_FULL, with or without an extended code, or ENOSPC from the
// operating system. The driver's own text is matched too, for an error that
// reaches here as a message only.
func IsDiskFull(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) && coded.Code()&0xff == sqliteFull {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "database or disk is full") ||
		strings.Contains(msg, "no space left on device")
}
