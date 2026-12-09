package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Every index keeps its file text once, compressed, in file_blobs, and
// files_fts keeps none. storage.file_text is still accepted and changes
// nothing: a search answers the same with it set, and the layout is the same.
func TestFileTextSettingChangesNothing(t *testing.T) {
	root := crossFileRepo(t)
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	before, err := run(t, root, "search", "Gamma")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  file_text: compressed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index", "--full"); err != nil {
		t.Fatalf("index --full: %v\n%s", err, out)
	}
	after, err := run(t, root, "search", "Gamma")
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("search changed\nbefore:\n%s\nafter:\n%s", before, after)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var shadow, texts int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'),
		(SELECT count(*) FROM file_blobs)`).Scan(&shadow, &texts); err != nil {
		t.Fatal(err)
	}
	if shadow != 0 || texts != 3 {
		t.Fatalf("files_fts_content tables %d (want 0), file_blobs rows %d (want 3)", shadow, texts)
	}
}
