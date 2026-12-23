package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteNoFollowRefusesLink: a repository can commit reindex.lock.pid as
// a link to a file in the user's home; writing the pid must not rewrite it.
func TestWriteNoFollowRefusesLink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "reindex.lock.pid")
	if err := os.Symlink(victim, link); err != nil {
		t.Skip(err)
	}
	err := WriteNoFollow(link, []byte("123\n"), 0o600)
	var el *ErrLink
	if !errors.As(err, &el) {
		t.Fatalf("want *ErrLink, got %v", err)
	}
	if want := "refusing to write through a link: " + link; err.Error() != want {
		t.Errorf("Error() = %q; want %q", err.Error(), want)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim rewritten: %q", b)
	}
}

// TestWriteNoFollowRefusesDanglingLink: a link to a file that does not exist
// yet would otherwise be created at its target.
func TestWriteNoFollowRefusesDanglingLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "planted")
	link := filepath.Join(dir, "reindex.pending")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	var el *ErrLink
	if err := WriteNoFollow(link, []byte("1\n"), 0o600); !errors.As(err, &el) {
		t.Fatalf("want *ErrLink, got %v", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("link target created: %v", err)
	}
}

func TestOpenNoFollowRefusesLinkForAppend(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "audit.jsonl")
	if err := os.Symlink(victim, link); err != nil {
		t.Skip(err)
	}
	f, err := OpenNoFollow(link, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_ = f.Close()
	}
	var el *ErrLink
	if !errors.As(err, &el) {
		t.Fatalf("want *ErrLink, got %v", err)
	}
}

func TestWriteNoFollowWritesPlainFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := WriteNoFollow(p, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteNoFollow(p, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "b" {
		t.Fatalf("got %q", b)
	}
}

func TestOpenNoFollowMissingDirIsNotALink(t *testing.T) {
	p := filepath.Join(t.TempDir(), "absent", "f")
	_, err := OpenNoFollow(p, os.O_WRONLY|os.O_CREATE, 0o600)
	var el *ErrLink
	if err == nil || errors.As(err, &el) || !strings.Contains(err.Error(), "absent") {
		t.Fatalf("want a plain not-exist error, got %v", err)
	}
}
