package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/manpages"
)

var manDate = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

// TestEveryVisibleCommandHasAManPage: the release archives carry man/, and
// every command --help lists has a page in it.
func TestEveryVisibleCommandHasAManPage(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	root := NewRoot()
	if err := manpages.Generate(root, dir, "test", manDate); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "graphlume.1")); err != nil {
		t.Errorf("no page for graphlume itself: %v", err)
	}
	cmds := visibleCommands(root)
	for _, path := range sortedKeys(cmds) {
		c := cmds[path]
		if !c.IsAvailableCommand() || c.IsAdditionalHelpTopicCommand() {
			continue // cobra/doc writes no page for these, and --help lists none
		}
		page := filepath.Join(dir, strings.ReplaceAll(c.CommandPath(), " ", "-")+".1")
		data, err := os.ReadFile(page) // #nosec G304 -- a page this test wrote
		if err != nil {
			t.Errorf("`%s` has no man page: %v", path, err)
			continue
		}
		if !bytes.Contains(data, []byte(".TH ")) {
			t.Errorf("%s is not a roff page", page)
		}
	}
}

func TestManPagesAreDeterministic(t *testing.T) {
	parallelTest(t)
	a, b := t.TempDir(), t.TempDir()
	if err := manpages.Generate(NewRoot(), a, "test", manDate); err != nil {
		t.Fatal(err)
	}
	if err := manpages.Generate(NewRoot(), b, "test", manDate); err != nil {
		t.Fatal(err)
	}
	pages, err := filepath.Glob(filepath.Join(a, "*.1"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("no pages: %v", err)
	}
	for _, p := range pages {
		x, _ := os.ReadFile(p)                                    // #nosec G304 -- a page this test wrote
		y, err := os.ReadFile(filepath.Join(b, filepath.Base(p))) // #nosec G304 -- a page this test wrote
		if err != nil || !bytes.Equal(x, y) {
			t.Errorf("%s differs between two runs on one date", filepath.Base(p))
		}
	}
}

// `man gl` opens the graphlume page: gl.1 sources it rather than copying it.
func TestManPageForGL(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	if err := manpages.Generate(NewRoot(), dir, "test", manDate); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "gl.1")) // #nosec G304 -- a page this test wrote
	if err != nil || string(data) != ".so man1/graphlume.1\n" {
		t.Errorf("gl.1 = %q, %v; want a .so to graphlume.1", data, err)
	}
}
