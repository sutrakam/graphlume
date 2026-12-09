package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestStatusReportsTheResolveQueue(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, ".graphlume", "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	var runID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if err := reg.ReplaceResolveQueue(ctx, runID, []string{"a.go"}, registry.ResolveOwed{GoTypes: true}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	var st struct {
		Backlog *backlogStatus `json:"backlog"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st.Backlog == nil || st.Backlog.QueuedFiles != 1 || !st.Backlog.OwesGoTypes {
		t.Errorf("backlog = %+v", st.Backlog)
	}
	text, err := run(t, root, "status")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "1 file still to re-resolve") {
		t.Errorf("status text lacks the queue line:\n%s", text)
	}
}
