package store

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"
)

// ErrAccess is an index this user may not read or write: the file, or the
// folder it is in. SQLite says only "unable to open database file" or
// "attempt to write a readonly database", which send a reader to rebuild an
// index that is fine.
type ErrAccess struct {
	Path  string // what may not be used: the index file or its folder
	Write bool   // it may be read, and must be written
	Cause error
}

func (e *ErrAccess) Error() string {
	verb := "read"
	if e.Write {
		verb = "written"
	}
	return fmt.Sprintf("%s cannot be %s: %v. The index itself may be fine: check the owner and permissions of this path, and that its volume is not mounted read-only",
		e.Path, verb, e.Cause)
}

func (e *ErrAccess) Unwrap() error { return e.Cause }

// What access is asked for.
const (
	accessRead   = 4
	accessWrite  = 2
	accessSearch = 1
)

// explainAccess turns the error of opening the index at path into ErrAccess
// when it is one of permission, naming what may not be used. It asks the
// system without opening the file: closing a descriptor of it would drop the
// locks this process holds on the same file. An error it cannot place is
// returned as it is.
func explainAccess(path string, write bool, err error) error {
	var known *ErrAccess
	if path == "" || errors.As(err, &known) || !mayBeAccess(err) {
		return err
	}
	dir := filepath.Dir(path)
	for _, c := range []struct {
		path string
		mode uint32
		only bool // checked only for a store opened to write
	}{
		{dir, accessSearch, false},
		{path, accessRead, false},
		{path, accessWrite, true},
		{dir, accessWrite, true},
	} {
		if c.only && !write {
			continue
		}
		cause := access(c.path, c.mode)
		if errors.Is(cause, fs.ErrPermission) || errors.Is(cause, syscall.EROFS) {
			return &ErrAccess{Path: c.path, Write: c.mode == accessWrite, Cause: cause}
		}
	}
	return err
}

// mayBeAccess reports whether err could come from permissions: the operating
// system said so, or SQLite could not open the file (14) or write it (8).
func mayBeAccess(err error) bool {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return true
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		c := coded.Code() & 0xff
		return c == 8 || c == 14
	}
	return false
}
