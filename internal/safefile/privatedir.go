package safefile

import (
	"fmt"
	"os"
	"runtime"
)

// MkdirPrivate creates dir, and any missing parents, so that only its owner
// can list or enter it (0700). An existing dir whose mode lets its group or
// others in is tightened to 0700; one that is already private is left as it
// is. Windows has no such mode bits, so there it only creates.
func MkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("safefile: %s is a symlink", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, 0o700) //nolint:gosec // G302: a directory, which needs its search bit; 0700 is private
	}
	return nil
}
