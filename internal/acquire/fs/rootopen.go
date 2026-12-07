package fs

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	iofs "io/fs"
)

// errNotRegular: the entry is a FIFO, socket, device or directory where a
// regular file was expected. The walk records such a file as irregular.
var errNotRegular = errors.New("not a regular file")

// osRel turns a repo-relative slash path into the name an os.Root takes. The
// root itself is ".".
func osRel(rel string) string {
	if rel == "" {
		return "."
	}
	return filepath.FromSlash(rel)
}

// openRegular opens rel, relative to root, for reading, and only when it is a
// regular file.
//
// The open goes through root, so no component (a swapped-in symbolic link
// included) can lead outside the repository. It is non-blocking on Unix
// (openReadFlag), so a FIFO or device that replaced a file after the directory
// was listed returns at once instead of waiting for a writer, and the type is
// judged on the opened handle, not on the listing.
func openRegular(root *os.Root, rel string) (*os.File, error) {
	f, err := root.OpenFile(rel, openReadFlag, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, errNotRegular
	}
	return f, nil
}

// readDirIn lists rel, relative to root, sorted by name as os.ReadDir sorts.
// The open is contained and non-blocking as openRegular's is.
func readDirIn(root *os.Root, rel string) ([]iofs.DirEntry, error) {
	f, err := root.OpenFile(rel, openReadFlag, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("not a directory")
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b iofs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}
