package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// An in-place replace of a file whose bytes are unchanged (an event-edge
// reread) keeps the file's stored text row instead of deleting and
// re-tokenising it, and the search answers are the same as after a rewrite;
// its definition rows are still rebuilt. A changed hash rewrites the text,
// and a replace without text removes it, both as before.
func TestReplaceInPlaceKeepsTheTextOfUnchangedBytes(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	const v1 = "func alphaFn() {\n\tzebraword()\n}\n"
	const v2 = "func alphaFn() {\n\tyakword()\n}\n"
	syms := func() []model.Symbol {
		return []model.Symbol{inplaceSym(-1, model.KindFunction, "alphaFn", 1, 3, 0)}
	}
	replace := func(hash string, content *string) {
		t.Helper()
		opts := []ReplaceOption{WithStableIdentity()}
		if content != nil {
			opts = append(opts, WithContent(*content))
		}
		if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: hash},
			syms(), nil, opts...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := r.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ftsRowid := func() int {
		return count(`SELECT COALESCE(MAX(m.fts_rowid), 0) FROM files_fts_map m JOIN files f ON f.id = m.file_id
		               WHERE f.index_run_id = ? AND f.path = 'a.go'`, run.ID)
	}
	matches := func(table, word string) int {
		return count(`SELECT count(*) FROM `+table+` WHERE `+table+` MATCH ?`, `"`+word+`"`)
	}
	integrity := func() {
		t.Helper()
		for _, tbl := range []string{"files_fts", "defs_fts"} {
			if _, err := r.db.ExecContext(ctx, `INSERT INTO `+tbl+`(`+tbl+`) VALUES ('integrity-check')`); err != nil {
				t.Fatalf("%s integrity-check: %v", tbl, err)
			}
		}
	}

	text := v1
	replace("h1", &text)
	first := ftsRowid()
	if first == 0 || matches("files_fts", "zebraword") != 1 || matches("defs_fts", "zebraword") != 1 {
		t.Fatal("the first write stored no text")
	}

	// The same bytes again: the text row stays, the answers do not change.
	replace("h1", &text)
	if got := ftsRowid(); got != first {
		t.Errorf("unchanged bytes: text row %d replaced by %d", first, got)
	}
	if n := count(`SELECT count(*) FROM files_fts_map m JOIN files f ON f.id = m.file_id WHERE f.path = 'a.go'`); n != 1 {
		t.Errorf("unchanged bytes: %d text rows for the file, want 1", n)
	}
	if matches("files_fts", "zebraword") != 1 || matches("defs_fts", "zebraword") != 1 {
		t.Error("unchanged bytes: the file or its definition is no longer found by its text")
	}
	integrity()

	// New bytes: the text is rewritten. Another file's text row is written
	// first, so a rewritten row cannot take the old row's rowid again (FTS5,
	// like any rowid table, hands out one past the largest).
	other := "func betaFn() {}\n"
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "b.go", Language: "go", ContentHash: "hb"},
		[]model.Symbol{inplaceSym(-1, model.KindFunction, "betaFn", 1, 1, 0)}, nil,
		WithStableIdentity(), WithContent(other)); err != nil {
		t.Fatal(err)
	}
	text = v2
	replace("h2", &text)
	if ftsRowid() == first {
		t.Error("changed bytes kept the old text row")
	}
	if matches("files_fts", "zebraword") != 0 || matches("defs_fts", "zebraword") != 0 {
		t.Error("changed bytes: the old text still matches")
	}
	if matches("files_fts", "yakword") != 1 || matches("defs_fts", "yakword") != 1 {
		t.Error("changed bytes: the new text is not found")
	}
	integrity()

	// No text supplied: the stored text goes, as it always did.
	replace("h2", nil)
	if ftsRowid() != 0 || matches("files_fts", "yakword") != 0 {
		t.Error("a replace without text kept the stored text")
	}
	integrity()
}
