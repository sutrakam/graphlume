package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// With storage.publish: flip a second full index leaves exactly one run on
// disk: the flip publishes, and the removal of the previous revision runs
// before the command returns.
func TestPublishFlipLeavesOneRunAndTheSameGraph(t *testing.T) {
	root := crossFileRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  publish: flip\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var runs, files, committed int
	for q, dst := range map[string]*int{
		`SELECT count(*) FROM index_runs`:                     &runs,
		`SELECT count(DISTINCT index_run_id) FROM files`:      &files,
		`SELECT count(*) FROM index_runs WHERE committed = 1`: &committed,
	} {
		if err := db.QueryRowContext(ctx, q).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	if runs != 1 || files != 1 || committed != 1 {
		t.Fatalf("runs=%d runs-with-files=%d committed=%d, want 1 1 1", runs, files, committed)
	}
}

func TestPublishRejectsUnknownValue(t *testing.T) {
	root := crossFileRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  publish: sometimes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init"); err == nil {
		if _, err = run(t, root, "index"); err == nil {
			t.Fatalf("an unknown storage.publish was accepted\n%s", out)
		}
	}
}
