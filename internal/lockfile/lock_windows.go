//go:build windows

package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Lock represents an exclusive cross-process advisory lock.
type Lock struct {
	file *os.File
	path string
}

// TryLock attempts to acquire an exclusive, non-blocking lock on path on Windows.
//
// LockFileEx and its flags live in golang.org/x/sys/windows, not in the
// standard syscall package: naming them through syscall would not
// compile for Windows at all, which no Unix build can notice. The
// lock covers one byte at offset 0 and, like flock, is released by the OS when
// the process exits.
func TryLock(path string) (*Lock, error) {
	f, err := openShared(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("open lockfile %s: %w", path, err)
	}
	var ol windows.Overlapped
	err = windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &Lock{file: f, path: path}, nil
}

// Unlock releases the lock and closes the lockfile descriptor.
func (l *Lock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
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
func openShared(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
