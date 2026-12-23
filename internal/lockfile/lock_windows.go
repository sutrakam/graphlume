//go:build windows

package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// Lock represents an exclusive cross-process advisory lock.
type Lock struct {
	file *os.File
	path string
	held bool // recorded for Held until Unlock
}

// TryLock attempts to acquire an exclusive, non-blocking lock on path on Windows.
//
// LockFileEx and its flags live in golang.org/x/sys/windows, not in the
// standard syscall package: naming them through syscall would not
// compile for Windows at all, which no Unix build can notice. The
// lock covers one byte at offset 0 and, like flock, is released by the OS when
// the process exits.
func TryLock(path string) (*Lock, error) {
	// CreateFile follows a link, so a link the repository put in its place
	// is refused before the open.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("open lockfile %s: %w", path, &safefile.ErrLink{Path: filepath.Clean(path)})
	}
	f, err := openShared(filepath.Clean(path), windows.OPEN_ALWAYS)
	if err != nil {
		return nil, fmt.Errorf("open lockfile %s: %w", path, err)
	}
	return lockOpened(f, path)
}

// errorDeletePending is ERROR_DELETE_PENDING: the file was deleted while a
// handle to it was still open.
const errorDeletePending = windows.Errno(303)

// TryLockExisting is TryLock for a lock file that must already exist: it
// never creates path, and a missing file is an error that matches
// os.ErrNotExist. A probe of another process's lock file uses it, so it
// cannot recreate a file its owner has just removed. A file its owner has
// deleted while still holding it open (delete pending) refuses to open
// with ERROR_ACCESS_DENIED or ERROR_DELETE_PENDING; it is gone too.
func TryLockExisting(path string) (*Lock, error) {
	f, err := openShared(filepath.Clean(path), windows.OPEN_EXISTING)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, errorDeletePending) {
			err = fmt.Errorf("%w (delete pending): %w", os.ErrNotExist, err)
		}
		return nil, fmt.Errorf("open lockfile %s: %w", path, err)
	}
	return lockOpened(f, path)
}

func lockOpened(f *os.File, path string) (*Lock, error) {
	var ol windows.Overlapped
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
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
	var ol windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &ol)
}

// openShared opens (creating if absent) path for read and write with
// FILE_SHARE_DELETE, which os.OpenFile does not set: without it Windows
// refuses to rename or delete a file while any handle is open
// (ERROR_SHARING_VIOLATION), so a held lockfile could not be renamed into
// place (internal/ticket) or removed by its holder.
func openShared(path string, disposition uint32) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, disposition, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
