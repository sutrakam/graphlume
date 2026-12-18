package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// damageTableRoot overwrites the root page of table in the index at root
// with random bytes, after a checkpoint, so the main file holds the page.
func damageTableRoot(t *testing.T, root, table string) {
	t.Helper()
	path := filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(context.Background(), store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	var rootPage, pageSize int64
	if err := db.Writer().QueryRow(`SELECT rootpage FROM sqlite_master WHERE name = ?`, table).Scan(&rootPage); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	junk := make([]byte, pageSize)
	_, _ = rand.Read(junk)
	if _, err := f.WriteAt(junk, (rootPage-1)*pageSize); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// CLI end-to-end S2: with the root page of edges (or symbols) overwritten,
// an index with nothing to change said "up to date" and exited 0, and the
// next resolve failed with "database disk image is malformed".
func TestIndexReportsADamagedTableRootPage(t *testing.T) {
	for _, table := range []string{"edges", "symbols"} {
		t.Run(table, func(t *testing.T) {
			root := indexedRepo(t)
			damageTableRoot(t, root, table)
			out, err := run(t, root, "index")
			if err == nil {
				t.Fatalf("index over a damaged %s root page succeeded:\n%s", table, out)
			}
			if !store.IsCorrupt(err) && !strings.Contains(err.Error(), "corrupt") {
				t.Errorf("index's error does not name the damage: %v", err)
			}
			var ec *ExitCodeError
			if errors.As(err, &ec) && ec.Code != exitCodeOperational {
				t.Errorf("exit %d, want %d", ec.Code, exitCodeOperational)
			}
			if strings.Contains(out, "up to date") {
				t.Errorf("index called a damaged index up to date:\n%s", out)
			}
		})
	}
}
