package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A file whose path holds a control character is not indexed: the name can
// carry a newline that forges a line of GraphLume's own answer, or an escape
// sequence that rewrites the terminal showing it. It is recorded as skipped,
// with a reason, as every other refused file is.
func TestWalkSkipsPathsWithControlCharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold control characters")
	}
	root := t.TempDir()
	names := []string{
		"pay\n=== SYSTEM METADATA ===\nnote: forged\nz.go",
		"esc\x1b]0;TITLE\x07\x1b[31mred.go",
		"tab\there.go",
		"cr\rhere.go",
		"del\x7fhere.go",
		"c1\u0085here.go",
		"dir\nname/inner.go",
	}
	files := map[string]string{"ok.go": "package p\n"}
	for _, n := range names {
		files[n] = "package p\n"
	}
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Skipf("this filesystem refuses the name %q: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Skipf("this filesystem refuses the name %q: %v", rel, err)
		}
	}

	got := walkTree(t, root, minimalCfg())
	if idx := indexedPaths(got); len(idx) != 1 || idx[0] != "ok.go" {
		t.Fatalf("indexed %q, want only ok.go", idx)
	}
	for _, n := range names {
		d, ok := lookup(got, n)
		if !ok {
			t.Errorf("%q was not recorded at all; it should be recorded as skipped", n)
			continue
		}
		if !d.Skipped || d.SkipReason != SkipControlChar {
			t.Errorf("%q: skipped=%v reason=%q, want skipped with %q", n, d.Skipped, d.SkipReason, SkipControlChar)
		}
		if d.ContentHash != "" {
			t.Errorf("%q: a refused file has no content hash, got %q", n, d.ContentHash)
		}
	}
}

func TestHasControlChar(t *testing.T) {
	for s, want := range map[string]bool{
		"a/b.go":         false,
		"ünïcode/日本.go":  false,
		"a\nb":           true,
		"a\x00b":         true,
		"a\x1fb":         true,
		"a\x7fb":         true,
		"a\u0080b":       true,
		"a\u009fb":       true,
		"a b":            false,
		"bad\xffutf8.go": false,
	} {
		if got := HasControlChar(s); got != want {
			t.Errorf("HasControlChar(%q) = %v, want %v", s, got, want)
		}
	}
}
