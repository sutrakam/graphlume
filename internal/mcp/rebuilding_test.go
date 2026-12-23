package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

func TestAnswerOpensUnreliableWhileIndexRebuilding(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	s := &Server{deps: Deps{MetaDir: dir}}
	r := &Response{}
	s.rebuildingClause(r)
	if r.staleClause != "" || strings.HasPrefix(r.lead(), leadUnreliable) {
		t.Fatalf("no record, yet the answer is marked: %q", r.lead())
	}
	body := "timestamp=2026-01-02T03:04:05Z\nbackup=index.db.damaged-x\ndetail=bad page\n"
	if err := os.WriteFile(filepath.Join(dir, store.RebuildingFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r = &Response{}
	s.rebuildingClause(r)
	lead := r.lead()
	if !strings.HasPrefix(lead, "UNRELIABLE") || !strings.Contains(lead, "index rebuilding") {
		t.Fatalf("first line %q", lead)
	}
}
