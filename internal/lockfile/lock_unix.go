//go:build unix

package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// Lock represents an exclusive cross-process advisory lock.
type Lock struct {
	file *os.File
	path string
	held bool // recorded for Held until Unlock
}

// TryLock attempts to acquire an exclusive, non-blocking lock on path.
// If another process holds the lock, it returns ErrLocked.
func TryLock(path string) (*Lock, error) {
	// Never through a link the repository put in its place.
	f, err := safefile.OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lockfile %s: %w", path, err)
	}
	return lockOpened(f, path)
}

// TryLockExisting is TryLock for a lock file that must already exist: it
// never creates path, and a missing file is an error that matches
// os.ErrNotExist. A probe of another process's lock file uses it, so it
// cannot recreate a file its owner has just removed.
func TryLockExisting(path string) (*Lock, error) {
	//nolint:gosec // path is the lockfile path explicitly requested by caller
	f, err := os.OpenFile(filepath.Clean(path), os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open lockfile %s: %w", path, err)
	}
	return lockOpened(f, path)
}

func lockOpened(f *os.File, path string) (*Lock, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("flock %s: %w", path, err)
	}
	noteHeld(path)
	return &Lock{file: f, path: path, held: true}, nil
}

// Unlock releases the lock and closes the lockfile descriptor.
func (l *Lock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	if l.held {
		l.held = false
		noteReleased(l.path)
	}
	defer func() { _ = l.file.Close() }()
	return syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
}
