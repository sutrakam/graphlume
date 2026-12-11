package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolvedRootIsAbsolute: the index root handed to the diff analysis is
// located inside the git root with filepath.Rel, which cannot relate a
// relative path to an absolute one. A relative project root, the default "."
// included, must come back absolute and symlink-free.
func TestResolvedRootIsAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for in, exp := range map[string]string{".": want, "sub": filepath.Join(want, "sub"), dir: want} {
		got := resolvedRoot(in)
		if !filepath.IsAbs(got) || got != exp {
			t.Errorf("resolvedRoot(%q) = %q, want %q", in, got, exp)
		}
	}
}
