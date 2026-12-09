//go:build windows

package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestWriteNoFollowRefusesLinkWindows: Windows has no O_NOFOLLOW, so the
// Lstat before the open is what refuses the link.
func TestWriteNoFollowRefusesLinkWindows(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "reindex.lock.pid")
	if err := os.Symlink(victim, link); err != nil {
		t.Skip(err) // creating a link needs developer mode or privilege
	}
	err := WriteNoFollow(link, []byte("123\n"), 0o600)
	var el *ErrLink
	if !errors.As(err, &el) {
		t.Fatalf("want *ErrLink, got %v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim rewritten: %q", b)
	}
}
