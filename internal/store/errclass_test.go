package store

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"
)

func TestClassifyDiskFull(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{codedErr(13), ClassDiskFull},        // SQLITE_FULL
		{codedErr(13 | 1<<8), ClassDiskFull}, // extended SQLITE_FULL
		{fmt.Errorf("write wal: %w", syscall.ENOSPC), ClassDiskFull},
		{&fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}, ClassDiskFull},
		{errors.New("database or disk is full"), ClassDiskFull},
		{errors.New("write x: no space left on device"), ClassDiskFull},
		{codedErr(11), ClassCorrupt},
		{codedErr(5), ClassBusy},
		{errors.New("something else"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Classify(c.err); got != c.want {
			t.Errorf("Classify(%v) = %q, want %q", c.err, got, c.want)
		}
		if got := IsDiskFull(c.err); got != (c.want == ClassDiskFull) {
			t.Errorf("IsDiskFull(%v) = %v", c.err, got)
		}
	}
}
