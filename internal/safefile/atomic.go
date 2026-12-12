package safefile

import (
	"os"
	"path/filepath"
	"runtime"
)

// syncHook, when set, is told the name of every file and directory Sync and
// SyncDir flush. It is a test seam only.
var syncHook func(name string)

// setSyncHookForTest makes hook observe every sync until restore is called.
func setSyncHookForTest(hook func(name string)) (restore func()) {
	prev := syncHook
	syncHook = hook
	return func() { syncHook = prev }
}

// SetSyncHookForTest is setSyncHookForTest for the tests of the packages that
// call Sync and SyncDir. It is not for production code.
func SetSyncHookForTest(hook func(name string)) (restore func()) {
	return setSyncHookForTest(hook)
}

// Sync flushes f's data to the disk. An atomic write calls it on its
// temporary file before the rename: a rename orders the directory entry, not
// the data, so without it a power loss can leave the new name on an empty
// file.
func Sync(f *os.File) error {
	if syncHook != nil {
		syncHook(f.Name())
	}
	return f.Sync()
}

// SyncDir flushes dir's entries to the disk, so a rename into it survives a
// power loss. It is a no-op returning nil on Windows, where a directory cannot
// be opened for a sync.
func SyncDir(dir string) error {
	if syncHook != nil {
		syncHook(dir)
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir) //nolint:gosec // G304: the directory of the caller's own file
	if err != nil {
		return err
	}
	serr := d.Sync()
	if cerr := d.Close(); serr == nil {
		serr = cerr
	}
	return serr
}

// WriteAtomic replaces path with data, or leaves it as it was: it writes a
// temporary file in path's directory, syncs it, gives it perm, renames it
// over path and then syncs the directory.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := Sync(f); err != nil {
		return fail(err)
	}
	if err := f.Chmod(perm); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return SyncDir(dir)
}
