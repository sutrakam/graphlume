package instrfile

import (
	"io/fs"
	"os"
	"syscall"
)

// multiLinked reports whether the file has more than one name. Windows keeps
// the count on the file, not in what Lstat returns, so it is read from a handle.
// rel has already been checked not to be a link.
func multiLinked(root *os.Root, rel string, _ fs.FileInfo) (bool, error) {
	f, err := root.Open(rel)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return false, err
	}
	return d.NumberOfLinks > 1, nil
}
