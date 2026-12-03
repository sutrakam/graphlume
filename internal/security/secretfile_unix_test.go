//go:build unix

package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckSecretFileUnix(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "token")
	if err := os.WriteFile(good, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(good); err != nil {
		t.Fatalf("a 0600 file of mine was refused: %v", err)
	}

	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(loose); err == nil || !strings.Contains(err.Error(), "0644") {
		t.Fatalf("a group/world-readable token was accepted: %v", err)
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckSecretFile(link); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("a symbolic link was accepted: %v", err)
	}

	if err := CheckSecretFile(dir); err == nil {
		t.Fatal("a directory was accepted")
	}
}
