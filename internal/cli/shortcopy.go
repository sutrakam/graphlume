package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/sutrakam/graphlume/internal/binname"
)

// shortCopyMarker sits beside gl.exe when install.ps1 -ShortName wrote it, a
// copy of graphlume.exe (Windows has no unprivileged links). Without it, a
// gl.exe is someone else's.
const shortCopyMarker = "gl.exe.graphlume"

// hasShortCopy reports whether dir holds GraphLume's gl.exe copy.
func hasShortCopy(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, shortCopyMarker)) //nolint:gosec // G703: dir is the folder of an installed binary and the name is a constant
	return err == nil
}

// refreshShortCopy brings the gl.exe copy beside exe, the graphlume binary
// just replaced, to exe's bytes, so gl never runs an older version. With no
// marker there is no copy of ours, and nothing is written.
func refreshShortCopy(exe string) error {
	dir := filepath.Dir(exe)
	if !hasShortCopy(dir) {
		return nil
	}
	gl := filepath.Join(dir, binname.Short+".exe")
	staged, err := os.CreateTemp(dir, ".gl-upgrade-*")
	if err != nil {
		return fmt.Errorf("refresh %s: %w", gl, err)
	}
	name := staged.Name()
	defer func() { _ = os.Remove(name) }()
	src, err := os.Open(exe) //nolint:gosec // this binary, just installed
	if err == nil {
		_, err = io.Copy(staged, src)
		_ = src.Close()
	}
	if cerr := staged.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o755) //nolint:gosec // an executable
	}
	if err == nil {
		err = swapBinary(gl, name, runtime.GOOS)
	}
	if err != nil {
		return fmt.Errorf("refresh %s: %w", gl, err)
	}
	return nil
}
