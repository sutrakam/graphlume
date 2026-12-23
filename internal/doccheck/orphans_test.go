package doccheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryDocsPageIsIndexed: each tracked page under docs/ is listed once in
// docs/README.md, and none is an orphan.
func TestEveryDocsPageIsIndexed(t *testing.T) {
	for _, p := range Orphans(filepath.Join("..", "..")) {
		t.Error(p)
	}
}

func TestOrphansFindsAnUnlinkedPage(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/README.md", "# Docs\n\n| [A](a.md) | x |\n| [B](guides/b.md#top) | y |\n| [B again](guides/b.md) | y |\n")
	write("docs/a.md", "# A\n\nSee [C](c.md).\n")
	write("docs/guides/b.md", "# B\n")
	write("docs/c.md", "# C\n")
	write("docs/lonely.md", "# Lonely\n")
	write("docs/design/note.md", "# Internal\n") // publish: private path
	got := strings.Join(Orphans(root), "\n")
	for _, want := range []string{
		"docs/lonely.md: no page links to it",
		"docs/guides/b.md: listed more than once",
		"docs/c.md: linked from other pages but missing from docs/README.md",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "docs/a.md") || strings.Contains(got, "design") {
		t.Errorf("a listed page or maintainer note was reported:\n%s", got)
	}
}
