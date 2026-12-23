// Package boundedread plants unbounded reads of repository files.
package boundedread

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
)

const maxBytes = 1 << 20

func planted(root, rel string) {
	_, _ = os.ReadFile(filepath.Join(root, rel)) // want
	f, _ := os.Open(filepath.Join(root, rel))
	_, _ = io.ReadAll(f) // want
	r, _ := os.OpenRoot(root)
	_, _ = r.ReadFile(rel) // want
}

// boundedOnly limits the read but never asks whether the file is regular.
func boundedOnly(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, maxBytes+1)) // want
	return b
}

// loadConfig is the pattern loadRepoConfig follows.
func loadConfig(path string) []byte {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, maxBytes+1))
	return b
}

func readRegular(root, rel string) ([]byte, error) { return nil, nil }

func clean(root, rel string, data []byte) {
	_, _ = readRegular(root, rel)
	_, _ = io.ReadAll(bytes.NewReader(data))
}
