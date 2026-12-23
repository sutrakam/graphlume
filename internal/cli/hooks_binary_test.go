package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// CLI end-to-end M4: hooks install --binary /no/such/program said
// "Installed", and the hooks then did nothing on every commit.
func TestHooksInstallRefusesAMissingBinary(t *testing.T) {
	dir := t.TempDir()
	initGitRepoForGuard(t, dir, map[string]string{"a.go": "package a\n"})
	for _, bin := range []string{filepath.Join(dir, "no-such-program"), "graphlume-no-such-program-xyz", dir} {
		out, err := runRoot(t, "--project", dir, "hooks", "install", "--binary", bin)
		if err == nil {
			t.Errorf("--binary %s was accepted:\n%s", bin, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "post-commit")); err == nil {
		t.Errorf("a hook was written for a missing binary")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runRoot(t, "--project", dir, "hooks", "install", "--binary", exe); err != nil {
		t.Errorf("--binary %s (an executable) was refused: %v\n%s", exe, err, out)
	}
}
