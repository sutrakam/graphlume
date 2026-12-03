package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// migrate, doctor --vacuum, scip import, init and setup write the index but
// did not take reindex.lock, so each could run under a live index or resolve
// in another process (README A4).
func TestUnlockedWritersNowTakeTheIndexLock(t *testing.T) {
	root, dbPath := builtProject(t)
	old := indexLockWait
	indexLockWait = 200 * time.Millisecond
	t.Cleanup(func() { indexLockWait = old })

	scipFile := filepath.Join(t.TempDir(), "index.scip")
	if err := os.WriteFile(scipFile, []byte("not empty"), 0o600); err != nil {
		t.Fatal(err)
	}

	lock, err := fs.TryLock(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Unlock() })

	for _, args := range [][]string{
		{"migrate"},
		{"doctor", "--vacuum"},
		{"scip", "import", scipFile},
	} {
		out, err := run(t, root, args...)
		text := out
		if err != nil {
			text += err.Error()
		}
		if !strings.Contains(text, "another index is running") {
			t.Errorf("%v ran while another process held the write lock:\n%s", args, text)
		}
	}

	// init on a fresh project: the lock file sits beside an index that does
	// not exist yet.
	fresh := t.TempDir()
	freshDir := filepath.Join(fresh, ".graphlume")
	if err := os.MkdirAll(freshDir, 0o750); err != nil {
		t.Fatal(err)
	}
	freshLock, err := fs.TryLock(filepath.Join(freshDir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = freshLock.Unlock() })
	out, err := run(t, fresh, "init")
	if err != nil {
		out += err.Error()
	}
	if !strings.Contains(out, "another index is running") {
		t.Errorf("init ran while another process held the write lock:\n%s", out)
	}
}
