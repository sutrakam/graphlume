//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestExportHonoursUmask checks that an exported file gets the mode a shell
// redirection would give it under the user's umask, not a fixed 0644.
func TestExportHonoursUmask(t *testing.T) {
	parallelTest(t)
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	target := filepath.Join(t.TempDir(), "graph.dot")
	if err := writeAtomic(target, []byte("digraph {}\n")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %v, want 0600 under umask 077", got)
	}

	syscall.Umask(0o022)
	if err := writeAtomic(target, []byte("digraph { a }\n")); err != nil {
		t.Fatal(err)
	}
	if fi, err = os.Stat(target); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v (err %v), want 0644 under umask 022", fi.Mode().Perm(), err)
	}
}
