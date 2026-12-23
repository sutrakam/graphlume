package claudeconfig

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// MaxBytes is the largest settings file read.
const MaxBytes = 4 << 20

// ReadFile reads a settings file. Anything but a regular file of a sane size
// is an error: a checkout can hold a link to a device or a pipe where the file
// goes, and reading one never ends. A missing file is fs.ErrNotExist.
func ReadFile(path string) ([]byte, error) {
	path = filepath.Clean(path)
	// Before the open, which a pipe with no writer would not return from.
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, errors.New(path + ": larger than any settings file")
	}
	return data, nil
}
