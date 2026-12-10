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
