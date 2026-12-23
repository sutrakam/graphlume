// Package safefile opens and writes files without following a symbolic link
// in the file's own place. A repository can commit any name under
// .graphlume/ as a link to a file the user can write (a shell profile, say);
// the pid files, logs and locks GraphLume writes there must never reach it.
//
// It imports only the standard library and golang.org/x/sys.
package safefile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrLink is the refusal to open a path that is a symbolic link.
type ErrLink struct{ Path string }

func (e *ErrLink) Error() string { return "refusing to write through a link: " + e.Path }

// OpenNoFollow opens path with flag and perm, refusing it when it is a
// symbolic link, a dangling one included. It Lstats first on every OS, which
// is the only guard on Windows (NoFollow is 0 there); on Unix NoFollow is
// added to flag too, so a link put in place between the Lstat and the open is
// refused as well.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	path = filepath.Clean(path)
	fi, err := os.Lstat(path)
	switch {
	case err == nil && fi.Mode()&os.ModeSymlink != 0:
		return nil, &ErrLink{Path: path}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	f, err := os.OpenFile(path, flag|NoFollow, perm) //nolint:gosec // G304: the caller's own fixed path; a link in its place is refused
	if err != nil {
		if isLinkErr(err) {
			return nil, &ErrLink{Path: path}
		}
		return nil, err
	}
	return f, nil
}

// WriteNoFollow creates or truncates path and writes data to it, refusing a
// link in its place (see OpenNoFollow).
func WriteNoFollow(path string, data []byte, perm os.FileMode) error {
	f, err := OpenNoFollow(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
