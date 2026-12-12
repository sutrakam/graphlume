package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// pendingSetup indexes a small Go project and returns an edit refresher over
// it, as serve makes one.
func pendingSetup(t *testing.T) (root, dbPath string, r *editRefresher) {
	t.Helper()
	root = isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/edit\n\ngo 1.22\n",
		"a.go":   "package edit\n\nfunc Alpha() int { return 1 }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	dbPath = filepath.Join(root, IndexDir, IndexFile)
	r = newEditRefresher(g, dbPath)
	t.Cleanup(func() { r.Close() })
	return root, dbPath, r
}

// pendingPaths reads the current run's pending set through a store of its own.
func pendingPaths(t *testing.T, dbPath string, write []registry.PendingChange) []string {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if write != nil {
		if err := reg.SetPendingChanges(ctx, run.ID, write); err != nil {
			t.Fatal(err)
		}
	}
	got, err := reg.PendingChanges(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(got))
	for _, c := range got {
		out = append(out, c.Path)
	}
	return out
}

// A pass killed between applying a step and dropping its files from the
// pending set leaves rows that name files as mid-update. A check that finds
// the tree matching the index clears them: no file is mid-update.
func TestACheckClearsPendingChangesLeftByAKilledPass(t *testing.T) {
	parallelTest(t)
	_, dbPath, r := pendingSetup(t)
	if left := pendingPaths(t, dbPath, []registry.PendingChange{{Path: "a.go", Kind: "modified"}}); len(left) != 1 {
		t.Fatalf("seeded pending set: %v", left)
	}
	out := r.Refresh(context.Background())
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if left := pendingPaths(t, dbPath, nil); len(left) != 0 {
		t.Errorf("pending set after a check of an unchanged tree: %v, want none", left)
	}
}

// The background pass a large edit hands over records the files it has not
// applied yet, as a sliced refresh does, and leaves none once it finishes.
func TestABackgroundPassRecordsItsPendingFiles(t *testing.T) {
	parallelTest(t)
	root, dbPath, r := pendingSetup(t)
	r.maxFiles, r.chunk, r.syncBudget = 2, 2, 0
	gate := make(chan struct{})
	r.beforeChunk = func() { <-gate }

	more := map[string]string{}
	for _, n := range []string{"b", "c", "d", "e", "f", "g"} {
		more[n+".go"] = "package edit\n\nfunc " + strings.ToUpper(n) + "() int { return 1 }\n"
	}
	writeFiles(t, root, more)
	// Rows a killed pass left, for a file this pass does not touch.
	pendingPaths(t, dbPath, []registry.PendingChange{{Path: "stale.go", Kind: "added"}})

	ctx := context.Background()
	first := r.Refresh(ctx)
	if first.Err != nil {
		t.Fatal(first.Err)
	}
	if first.Pending != 4 {
		t.Fatalf("first call: pending %d, want 4", first.Pending)
	}
	if mid := pendingPaths(t, dbPath, nil); len(mid) != 4 {
		t.Errorf("pending set while the background pass waits: %v, want the 4 files not applied", mid)
	}

	close(gate)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r.Refresh(ctx).Pending == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var left []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if left = pendingPaths(t, dbPath, nil); len(left) == 0 {
			break
		}
	}
	if len(left) != 0 {
		t.Errorf("pending set after the background pass: %v, want none", left)
	}
}
