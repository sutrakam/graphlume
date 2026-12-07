package security

import (
	"fmt"
	"io"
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

// ReadRegularFile reads name whole when it is a regular file of at most
// maxBytes bytes. It opens like OpenRegular, so a FIFO or device is refused
// with ErrNotRegular without blocking, and a larger file is refused with
// ErrTooLarge rather than read. maxBytes <= 0 means no cap.
//
// It is the read for a file the repository controls but that is found by a
// fixed name rather than by a walk (go.mod, pyproject.toml, a build file):
// such a name can still be a FIFO, a device or a very large file.
func ReadRegularFile(name string, maxBytes int64) ([]byte, error) {
	f, err := OpenRegular(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if maxBytes <= 0 {
		return io.ReadAll(f)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("%s: %w (%d bytes)", name, ErrTooLarge, maxBytes)
	}
	return b, nil
}

// Caps for ReadRegularFile on files the repository controls.
const (
	// MaxManifestBytes bounds a project manifest or build file read by a
	// fixed name (go.mod, go.work, pyproject.toml, Cargo.toml, pom.xml).
	MaxManifestBytes = 8 << 20
	// MaxSourceBytes bounds a source file read whole for a compiler pass.
	MaxSourceBytes = 64 << 20
)
