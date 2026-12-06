package security

import (
	"fmt"
	"os"
)

// OpenRegular opens name for reading only when it is a regular file. The open
// is non-blocking on Unix, so a FIFO with no writer returns at once instead
// of hanging the caller in open(2), and the type is judged on the opened
// handle rather than on a name that could be swapped after a stat. A
// directory, FIFO, socket or device is refused with ErrNotRegular.
//
// It is for a file the local user named on the command line (a log, a
// trace); it applies no containment. A path from an index or from an agent
// goes through ReadFileContained.
func OpenRegular(name string) (*os.File, error) {
	f, err := openNonBlocking(name)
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
		return nil, fmt.Errorf("%s: %w (%s)", name, ErrNotRegular, fi.Mode().Type())
	}
	return f, nil
}
