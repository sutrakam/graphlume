// Package fsroot plants path-based opens in files named as the walk's are.
package fsroot

import (
	"os"
	"path/filepath"
)

func walk(root *os.Root, dir string) {
	_, _ = os.ReadDir(dir)                      // want
	_, _ = os.ReadFile(filepath.Join(dir, "a")) // want
	_, _ = os.Stat(dir)                         // want
	_, _ = filepath.EvalSymlinks(dir)           // want
	read := os.Open
	_, _ = read(dir)
	_, _ = root.Open("a")
	r, _ := os.OpenRoot(dir)
	_ = r
}
