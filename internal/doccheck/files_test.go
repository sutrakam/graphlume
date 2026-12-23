package doccheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVisibleFilesLeavesOutIgnoredFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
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
	write(".gitignore", "/docs/notes/\n")
	write("docs/page.md", "# Page\n")
	write("docs/notes/internal.md", "see https://github.com/someone-else/graphlume and [x](gone.md)\n")
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	got := strings.Join(VisibleFiles(root), ",")
	if got != ".gitignore,docs/page.md" {
		t.Fatalf("VisibleFiles = %s; an ignored file must not be listed", got)
	}
}
