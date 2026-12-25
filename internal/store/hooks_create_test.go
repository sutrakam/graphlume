package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHooksDBAppearsWithItsSchema: a creator that runs out of time before the
// schema is written leaves nothing at the ledger's path, so no reader finds a
// ledger it cannot read, and the next open creates it.
func TestHooksDBAppearsWithItsSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.db")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reached := false
	afterHooksVersionRead = func() {
		reached = true
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the ledger is there before its schema: %v", err)
		}
		cancel()
	}
	t.Cleanup(func() { afterHooksVersionRead = nil })
	if db, err := OpenHooksDB(ctx, path, 5*time.Millisecond); err == nil {
		_ = db.Close()
		t.Fatal("opened a ledger whose creation was cut short")
	}
	if !reached {
		t.Fatal("creation never came to the schema, so nothing was cut short")
	}
	afterHooksVersionRead = nil
	names := func() []string {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	if left := names(); len(left) != 0 {
		t.Errorf("the creator that stopped left %q", left)
	}

	// One that was killed could not clean up after itself.
	stale := path + newHooksSuffix + "1-dead"
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	db, err := OpenHooksDB(context.Background(), path, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if left := names(); len(left) != 1 || left[0] != "hooks.db" {
		t.Errorf("after creating the ledger the directory holds %q", left)
	}
	ro, err := OpenHooksDBReadOnly(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	_ = ro.Close()
}
