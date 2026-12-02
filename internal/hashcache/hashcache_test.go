package hashcache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHitOnlyWhenOldEnoughAndUnchanged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(p, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(16)
	now := time.Now()
	c.now = func() time.Time { return now }
	calls := 0
	hash := func([]byte) string { calls++; return "h" }
	read := func() ([]byte, error) { return os.ReadFile(p) }

	if _, err := c.Hash(p, read, hash); err != nil {
		t.Fatal(err)
	}
	// The file is younger than the racy window: no reuse.
	if _, _ = c.Hash(p, read, hash); calls != 2 {
		t.Fatalf("reused a hash taken within the racy window (calls %d)", calls)
	}
	// Taken well after the file's last change: reused.
	now = now.Add(5 * time.Second)
	_, _ = c.Hash(p, read, hash)
	_, _ = c.Hash(p, read, hash)
	if calls != 3 {
		t.Fatalf("calls %d, want 3 (one fresh, then a hit)", calls)
	}
	// Changed: miss.
	if err := os.WriteFile(p, []byte("two!"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = c.Hash(p, read, hash)
	if calls != 4 {
		t.Fatalf("calls %d after a change, want 4", calls)
	}
}

func TestBoundedSize(t *testing.T) {
	c := New(2)
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		p := filepath.Join(dir, n)
		_ = os.WriteFile(p, []byte(n), 0o600)
		_, _ = c.Hash(p, func() ([]byte, error) { return os.ReadFile(p) }, func(b []byte) string { return string(b) })
	}
	if c.Len() > 2 {
		t.Errorf("len %d, want <= 2", c.Len())
	}
}
