package cli

import (
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// ensureUserDir makes home/.graphlume private to its owner (0700), creating
// it when missing and tightening a mode an earlier build left open to the
// group (0750). It holds the index-trust key, the project registry, the
// network ledger and provisioned indexers.
func ensureUserDir(home string) (string, error) {
	dir := filepath.Join(home, IndexDir)
	return dir, safefile.MkdirPrivate(dir)
}

// tightenUserDir makes an existing ~/.graphlume private. It creates nothing:
// the commands that keep state there create it themselves, 0700.
func tightenUserDir() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	if fi, err := os.Stat(filepath.Join(home, IndexDir)); err == nil && fi.IsDir() {
		_, _ = ensureUserDir(home)
	}
}
