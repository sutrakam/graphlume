package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestBindDeclaredBadEntryDoesNotFailTheRun: a committed links.yml with an
// entry that cannot be applied (an unknown kind, a link with no reason) never
// stops a resolve or an update; the entry is named in a note instead.
func TestBindDeclaredBadEntryDoesNotFailTheRun(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "links:\n  - {from: a, to: b, kind: NOPE, reason: r}\n  - {from: a, to: b, kind: CALLS}\n"
	if err := os.WriteFile(filepath.Join(root, declared.Path), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := BindDeclared(ctx, reg, run.ID, root)
	if err != nil {
		t.Fatalf("a bad links.yml entry failed the run: %v", err)
	}
	notes := strings.Join(st.Notes(), "\n")
	if len(st.Invalid) != 2 || !strings.Contains(notes, "NOPE") || !strings.Contains(notes, "not applied") {
		t.Fatalf("invalid entries not reported: %+v", st)
	}
}
