package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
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
	checkIndexOnOpen(ctx, g, dbPath, false)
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
	checkIndexOnOpen(context.Background(), g, dbPath, true)
	if m, _ := filepath.Glob(dbPath + ".damaged-*"); len(m) != 1 {
		t.Fatalf("a suspect header was not checked at once: %v", m)
	}
}

// TestOneShotCommandsSkipTheFullCheck: a command that asks one question does
// not read the whole index first (it cost more than the answer), while a
// server still does. Damage a command's own query meets is named as damage,
// and a one-shot open sets nothing aside.
func TestOneShotCommandsSkipTheFullCheck(t *testing.T) {
	root := indexedRepo(t)
	damageTableRoot(t, root, "edges")
	g := testGlobal(t, root)
	dbPath := g.DBPath()
	damaged := func() int {
		m, _ := filepath.Glob(dbPath + ".damaged-*")
		return len(m)
	}
	out, err := run(t, root, "tool", "call", "callers", "name=Save")
	if err == nil || !strings.Contains(out+err.Error(), "index_corrupt") {
		t.Errorf("tool callers over a damaged edges table = %v; want index_corrupt\n%s", err, out)
	}
	if n := damaged(); n != 0 {
		t.Fatalf("a one-off command ran the full check: %d set-aside copies", n)
	}
	checkIndexOnOpen(context.Background(), g, dbPath, false)
	if n := damaged(); n == 0 {
		t.Fatalf("a server did not run the full check: %d set-aside copies", n)
	}
}
