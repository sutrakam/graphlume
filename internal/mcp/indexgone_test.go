package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An index file deleted under a running server makes its answers open
// UNRELIABLE instead of "ready" and "current" from the unlinked copy (E2E D8).
func TestAnswerOpensUnreliableWhileTheIndexFileIsGone(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	s := &Server{deps: Deps{MetaDir: dir}}
	r0 := &Response{IndexRevision: 1}
	s.indexGoneClause(r0)
	if r0.staleClause != "" {
		t.Fatalf("an index file never seen is not one that was deleted: %q", r0.lead())
	}
	if err := os.WriteFile(filepath.Join(dir, "index.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Response{IndexRevision: 1}
	s.indexGoneClause(r)
	if r.staleClause != "" {
		t.Fatalf("the file is there, yet the answer is marked: %q", r.lead())
	}
	if err := os.Remove(filepath.Join(dir, "index.db")); err != nil {
		t.Fatal(err)
	}
	r = &Response{IndexRevision: 1}
	s.indexGoneClause(r)
	if lead := r.lead(); !strings.HasPrefix(lead, "UNRELIABLE") || !strings.Contains(lead, "deleted from disk") {
		t.Fatalf("first line %q", lead)
	}
}
