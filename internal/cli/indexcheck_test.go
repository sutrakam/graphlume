package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestOpenSetsAsideCorruptIndexAndReportsRebuilding(t *testing.T) {
	root := isolate(t)
	g := testGlobal(t, root)
	ctx := context.Background()
	dbPath := g.DBPath()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, []byte("not a sqlite file, only text that is long enough to be a page of junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkIndexOnOpen(ctx, g, dbPath)
	matches, _ := filepath.Glob(dbPath + ".damaged-*")
	if len(matches) != 1 {
		t.Fatalf("set-aside copies: %v", matches)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("a new index should stand in place: %v", err)
	}
	if store.ReadRebuilding(filepath.Dir(dbPath)) == nil {
		t.Fatal("no rebuilding record")
	}
	var out strings.Builder
	cmd := newStatusCmd(g)
	cmd.SetContext(ctx)
	cmd.SetOut(&out)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "UNRELIABLE: index rebuilding") {
		t.Fatalf("status does not report the rebuild:\n%s", out.String())
	}
}

// TestCheckIndexOnOpenGatesTheFullCheck pins the gate on the O(index size)
// quick check at session start: only small indexes are checked in full there,
// and a suspect header is always checked at once, whatever the size.
func TestCheckIndexOnOpenGatesTheFullCheck(t *testing.T) {
	if syncCheckMaxBytes < 16<<20 {
		t.Fatalf("syncCheckMaxBytes = %d: small indexes only should be checked in full at start", syncCheckMaxBytes)
	}
	root := isolate(t)
	g := testGlobal(t, root)
	dbPath := g.DBPath()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	// Junk header: suspect, so checked and set aside at once whatever the size.
	if err := os.WriteFile(dbPath, []byte(strings.Repeat("junk", 64)), 0o600); err != nil {
		t.Fatal(err)
	}
	checkIndexOnOpen(context.Background(), g, dbPath)
	if m, _ := filepath.Glob(dbPath + ".damaged-*"); len(m) != 1 {
		t.Fatalf("a suspect header was not checked at once: %v", m)
	}
}
