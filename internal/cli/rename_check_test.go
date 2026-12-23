package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/edit"
)

func goModule(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.22\n"
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestRenameThatBreaksTheBuildIsUndone: the rename rewrote the definition but
// missed a use; the build after the write fails, and both files are as before.
func TestRenameThatBreaksTheBuildIsUndone(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	root := goModule(t, map[string]string{
		"p/a.go": "package p\n\nfunc Old() {}\n",
		"p/b.go": "package p\n\nvar _ = Old\n",
	})
	ed := edit.New(root)
	p, probs, err := ed.PrepareDirect(ctx, "p/a.go", afs.HashBytes([]byte("package p\n\nfunc Old() {}\n")), []byte("package p\n\nfunc New() {}\n"))
	if err != nil || len(probs) > 0 {
		t.Fatalf("prepare: %v %v", err, probs)
	}
	check, note := renameBuildCheck(ctx, root, []edit.Prepared{p})
	if check == nil {
		t.Fatalf("no build check for a Go rename: %s", note)
	}
	err = ed.CommitChecked(ctx, []edit.Prepared{p}, check)
	if !errors.Is(err, edit.ErrCheckFailed) {
		t.Fatalf("err = %v, want ErrCheckFailed", err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "p", "a.go"))
	if string(b) != "package p\n\nfunc Old() {}\n" {
		t.Fatalf("a.go was not restored: %q", b)
	}
	if applied, code, _ := commitOutcome(err); applied || code != renameExitRefused {
		t.Fatalf("commitOutcome: applied=%v code=%d, want refused", applied, code)
	}
}

func TestRenameOfABrokenPackageIsNotBlockedByIt(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	root := goModule(t, map[string]string{
		"p/a.go": "package p\n\nfunc Old() {}\n",
		"p/c.go": "package p\n\nvar _ = missing\n",
	})
	ed := edit.New(root)
	p, _, err := ed.PrepareDirect(ctx, "p/a.go", afs.HashBytes([]byte("package p\n\nfunc Old() {}\n")), []byte("package p\n\nfunc New() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	check, note := renameBuildCheck(ctx, root, []edit.Prepared{p})
	if check != nil {
		t.Fatal("a package that did not build before the rename was given a build check")
	}
	if note == "" {
		t.Fatal("the report does not say why the build was not checked")
	}
}
