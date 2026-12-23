package security

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// MachineKeyBytes is the size of a machine key.
const MachineKeyBytes = 32

// LoadMachineKey reads the machine key at path, creating it when there is
// none: MachineKeyBytes random bytes in a file of mode 0600, in a directory
// created 0700. created reports that this call made it.
//
// The key never leaves the machine and is never printed. It is a secret only
// against what is outside the user's account (a repository, a downloaded
// file); anyone who can read the user's files can read it.
//
// The file is refused, not repaired, when it is a symbolic link, not a
// regular file, or not exactly MachineKeyBytes long: something other than
// GraphLume made it.
//
// Creation is safe against another process creating it at the same time:
// the key is written to a temporary file and linked into place, which fails
// when the name exists, and the loser reads the winner's key.
func LoadMachineKey(path string) (key []byte, created bool, err error) {
	key, err = readMachineKey(path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return key, false, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create %s: %w", dir, err)
	}
	fresh := make([]byte, MachineKeyBytes)
	if _, err := rand.Read(fresh); err != nil {
		return nil, false, err
	}
	tmp, err := os.CreateTemp(dir, ".key-*")
	if err != nil {
		return nil, false, fmt.Errorf("create the machine key: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, false, err
	}
	if _, err := tmp.Write(fresh); err != nil {
		_ = tmp.Close()
		return nil, false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, false, err
	}
	if err := tmp.Close(); err != nil {
		return nil, false, err
	}
	if err := os.Link(name, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			key, err := readMachineKey(path)
			return key, false, err
		}
		// A file system without hard links: create it in place instead.
		f, oerr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the caller's fixed key path
		if errors.Is(oerr, fs.ErrExist) {
			key, err := readMachineKey(path)
			return key, false, err
		}
		if oerr != nil {
			return nil, false, fmt.Errorf("create the machine key: %w", errors.Join(err, oerr))
		}
		_, werr := f.Write(fresh)
		if werr = errors.Join(werr, f.Sync(), f.Close()); werr != nil {
			_ = os.Remove(path)
			return nil, false, werr
		}
	}
	return fresh, true, nil
}

func readMachineKey(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the machine key %s is not a regular file; remove it and GraphLume makes a new one "+
			"(every index on this machine is then checked or rebuilt once)", path)
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the caller's fixed key path
	if err != nil {
		return nil, err
	}
	if len(b) != MachineKeyBytes {
		return nil, fmt.Errorf("the machine key %s is %d bytes, not %d; remove it and GraphLume makes a new one "+
			"(every index on this machine is then checked or rebuilt once)", path, len(b), MachineKeyBytes)
	}
	return b, nil
}
