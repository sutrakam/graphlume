package fs

import "github.com/satyendrakumarsingh/graphlume/internal/lockfile"

// ErrLocked is returned by TryLock when the file lock is held by another process.
var ErrLocked = lockfile.ErrLocked

// FileLock is an exclusive cross-process advisory lock; see internal/lockfile.
type FileLock = lockfile.Lock

// TryLock takes the lock at path without waiting; see lockfile.TryLock.
func TryLock(path string) (*FileLock, error) { return lockfile.TryLock(path) }
