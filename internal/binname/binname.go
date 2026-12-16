// Package binname knows the names the GraphLume binary answers to: the
// canonical "graphlume" and the short "gl", which installers add as a link to
// the same file.
package binname

import (
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// Canonical is the name GraphLume writes into every config and hook.
	Canonical = "graphlume"
	// Short is the second name an installer may link to the same binary.
	Short = "gl"
)

// IsOurs reports whether base, a file name with or without ".exe", names the
// GraphLume binary. Windows file names compare without case.
func IsOurs(base string) bool {
	name := trim(base)
	return name == Canonical || name == Short
}

// Invoked returns the name the user ran the binary as: Short when argv0's base
// name is "gl", Canonical otherwise.
func Invoked(argv0 string) string {
	if argv0 == "" {
		return Canonical
	}
	if trim(filepath.Base(argv0)) == Short {
		return Short
	}
	return Canonical
}

func trim(base string) string {
	if runtime.GOOS == "windows" {
		base = strings.ToLower(base)
	}
	return strings.TrimSuffix(base, ".exe")
}
