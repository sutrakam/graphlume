package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cleanHome gives a clean test its own HOME, so the global registry and the
// compiler cache it touches are the test's.
func cleanHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("GRAPHLUME_SCIP_CACHE_DIR", "")
}

func writeLessons(t *testing.T, root string, n int) {
	t.Helper()
	line := `{"text":"run the migration before the seed"}` + "\n"
	if err := os.WriteFile(filepath.Join(root, IndexDir, lessonsFile), []byte(strings.Repeat(line, n)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHumanDataInCountsInvariantsAndLessons(t *testing.T) {
	cleanHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addInvariant(t, root, "no-db-in-handlers")
	writeLessons(t, root, 2)
	inv, les := humanDataIn(filepath.Join(root, IndexDir))
	if inv != 1 || les != 2 {
		t.Fatalf("humanDataIn = %d invariant(s), %d lesson(s); want 1 and 2", inv, les)
	}
	if inv, les := humanDataIn(filepath.Join(t.TempDir(), IndexDir)); inv != 0 || les != 0 {
		t.Fatalf("humanDataIn of a missing directory = %d, %d; want 0, 0", inv, les)
	}
}

func TestCleanRefusesNonInteractiveWithHumanData(t *testing.T) {
	cleanHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addInvariant(t, root, "no-db-in-handlers")
	writeLessons(t, root, 1)
	out, err := run(t, root, "clean")
	if err == nil {
		t.Fatalf("clean with invariants and no terminal ran:\n%s", out)
	}
	msg := out + err.Error()
	for _, want := range []string{"--force", "invariant export", "1 invariant(s)", "1 lesson(s)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not mention %q: %s", want, msg)
		}
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err != nil {
		t.Fatalf("the refused clean removed the index: %v", err)
	}

	// --force goes ahead.
	if out, err := run(t, root, "clean", "--force"); err != nil {
		t.Fatalf("clean --force: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Fatalf("clean --force left %s: %v", IndexDir, err)
	}
}

func TestCleanProceedsWithoutHumanData(t *testing.T) {
	cleanHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "clean"); err != nil {
		t.Fatalf("clean of an index with nothing human in it: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Fatalf("clean left %s: %v", IndexDir, err)
	}
}

func TestCleanKeepIndex(t *testing.T) {
	cleanHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addInvariant(t, root, "no-db-in-handlers")
	writeLessons(t, root, 1)
	if out, err := run(t, root, "clean", "--keep", "index"); err != nil {
		t.Fatalf("clean --keep index: %v\n%s", err, out)
	}
	for _, f := range []string{IndexFile, lessonsFile} {
		if _, err := os.Stat(filepath.Join(root, IndexDir, f)); err != nil {
			t.Errorf("clean --keep index removed %s: %v", f, err)
		}
	}
}
