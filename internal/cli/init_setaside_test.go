package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// An index init cannot open for a reason other than damage (here, no read
// permission) is reported, not moved aside as if it were corrupt.
func TestInitDoesNotSetAsideOnPermissionError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	ctx := context.Background()
	dir := t.TempDir()
	primary := filepath.Join(dir, "index.db")
	db, err := store.Open(ctx, store.Options{Path: primary})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE t(x)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(primary, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(primary, 0o600) })

	moved, err := setAsideIfCorrupt(ctx, primary)
	if err == nil {
		t.Fatalf("setAsideIfCorrupt = %q, nil; want the open failure reported", moved)
	}
	if moved != "" {
		t.Fatalf("moved to %q; an unreadable index is not a damaged one", moved)
	}
	if _, err := os.Lstat(primary); err != nil {
		t.Fatalf("the index was moved: %v", err)
	}
	if left := listSetAside(primary); len(left) != 0 {
		t.Fatalf("set-aside copies %+v; want none", left)
	}

	// A damaged file is still moved aside.
	_ = os.Chmod(primary, 0o600)
	if err := os.WriteFile(primary, []byte("this is not a database, but it is long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}
	moved, err = setAsideIfCorrupt(ctx, primary)
	if err != nil || moved == "" {
		t.Fatalf("damaged index: moved %q, err %v; want it moved aside", moved, err)
	}
}
