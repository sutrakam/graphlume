//go:build windows

package security

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// currentOwnerCheck accepts any file: the Windows access-list rule is checked
// by TestPolicyFileWithLooseOwnershipRefused and below.
func currentOwnerCheck(string, os.FileInfo) error { return nil }

// TestPolicyFileWithLooseOwnershipRefusedOnWindows: a file this test creates
// is owned by, and writable by, the user running it, which is exactly the
// file the loader must refuse.
func TestPolicyFileWithLooseOwnershipRefusedOnWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte(`{"allow_network_downloads": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pf := LoadPolicyFile(path)
	if pf.Err == nil || !errors.Is(pf.Err, ErrPolicyRefused) || pf.Active() {
		t.Errorf("a user-owned, user-writable policy = %+v, want it refused", pf)
	}
}
