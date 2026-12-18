package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// committedRevision is the id of the revision queries read.
func committedRevision(t *testing.T, root string) int64 {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// A change too large to apply in place is rebuilt by the watcher. A rebuild
// leaves every reference unbound, so the watcher must follow it with the
// resolve pass `graphlume index` runs after its own rebuild; without it the
// revision the watcher publishes has no compiler-proven edge at all, and no
// later one-file update brings them back for the files it does not touch.
func TestWatchBulkRebuildKeepsExactEdges(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	const files = bulkRebuildMin + 20
	write := func(i int, tail string) {
		t.Helper()
		body := fmt.Sprintf("package chain\n\nfunc F%03d() int { return F%03d() + 1 }\n%s", i, (i+1)%files, tail)
		if err := os.WriteFile(filepath.Join(root, "chain", fmt.Sprintf("f%03d.go", i)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "chain"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/bulk\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		write(i, "")
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	before, revision := exactEdges(t, root), committedRevision(t, root)
	if before < files {
		t.Fatalf("the resolved fixture has %d exact edges, want at least %d (one call per file)", before, files)
	}

	// Every file changes, in a way that changes no call: the watcher's
	// catch-up pass sees a bulk change and rebuilds.
	for i := range files {
		write(i, "\n// touched\n")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &lockedBuffer{}
	cmd := NewRoot()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", root, "watch", "--debounce", "20ms"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	deadline := time.Now().Add(5 * time.Minute)
	for !strings.Contains(out.String(), "Watching ") {
		if time.Now().After(deadline) {
			t.Fatalf("the watcher did not start within 5 min:\n%s", out.String())
		}
		select {
		case err := <-done:
			t.Fatalf("watch ended before it began watching: %v\n%s", err, out.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("watch did not stop within 60 s of cancellation")
	}
	// An update in place keeps the revision; a rebuild publishes a new one.
	if committedRevision(t, root) == revision {
		t.Fatalf("the change was applied in place, so this test did not exercise a rebuild:\n%s", out.String())
	}
	if after := exactEdges(t, root); after != before {
		t.Errorf("exact edges after the watcher's rebuild = %d, want %d: the rebuild dropped what the compiler proved", after, before)
	}
}
