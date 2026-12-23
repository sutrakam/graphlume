// Package atomicwrite plants in-place writes of a file.
package atomicwrite

import (
	"os"
	"path/filepath"
)

func planted(root string, data []byte) {
	_ = os.WriteFile(filepath.Join(root, "AGENTS.md"), data, 0o600)              // want
	_, _ = os.Create(filepath.Join(root, "x"))                                   // want
	_, _ = os.OpenFile(filepath.Join(root, "y"), os.O_WRONLY|os.O_TRUNC, 0o600)  // want
	_, _ = os.OpenFile(filepath.Join(root, "z"), os.O_CREATE|os.O_WRONLY, 0o600) // want
	_, _ = os.OpenFile(filepath.Join(root, "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = os.OpenFile(filepath.Join(root, "new"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	_, _ = os.OpenFile(filepath.Join(root, "r"), os.O_RDONLY, 0)
}

func atomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
