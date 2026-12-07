package registry

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// defsVocabulary is every token of every definition row, by row and offset:
// the whole content of the contentless defs_fts, read back through fts5vocab.
func defsVocabulary(t *testing.T, r *Registry) []string {
	t.Helper()
	ctx := context.Background()
	if _, err := r.db.ExecContext(ctx,
		`CREATE VIRTUAL TABLE IF NOT EXISTS temp.defs_vocab USING fts5vocab(main, defs_fts, instance)`); err != nil {
		t.Fatal(err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT term, doc, col, offset FROM temp.defs_vocab ORDER BY doc, col, offset, term`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var term, col string
		var doc, off int64
		if err := rows.Scan(&term, &doc, &col, &off); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d/%s/%d/%s", doc, col, off, term))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// The backfill commits in slices of files. Cut into slices of two and
// interrupted after the first, then resumed, it stores exactly the rows the
// single-transaction backfill stores, token for token; while it is unfinished
// the definition index reports itself absent so the next refresh resumes it,
// and once finished it reports present and a further backfill writes nothing.
// Not parallel: it sets the package's slice size.
func TestDefinitionBackfillInSlicesEqualsTheWholeBackfill(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	var files []fileSpec
	for i := range 7 {
		src := fmt.Sprintf("package p\n\nfunc Alpha%d() {\n\tcallBeta%d(gammaValue)\n\treturn\n}\n\nfunc Delta%d() {\n\tepsilonZeta%d()\n}\n", i, i, i, i)
		files = append(files, fileSpec{path: fmt.Sprintf("p/f%d.go", i), lang: "go", hash: fmt.Sprintf("h%d", i), content: src,
			syms: []symSpec{
				{fqn: fmt.Sprintf("p.Alpha%d", i), name: fmt.Sprintf("Alpha%d", i), line: 3, kind: model.KindFunction},
				{fqn: fmt.Sprintf("p.Delta%d", i), name: fmt.Sprintf("Delta%d", i), line: 8, kind: model.KindMethod},
			}})
	}
	// A file with no stored text, and one with no function: neither gets rows.
	files = append(files,
		fileSpec{path: "p/notext.go", lang: "go", hash: "hn", syms: []symSpec{{fqn: "p.NoText", name: "NoText", line: 1, kind: model.KindFunction}}},
		fileSpec{path: "p/types.go", lang: "go", hash: "ht", content: "package p\n\ntype T struct{}\n",
			syms: []symSpec{{fqn: "p.T", name: "T", line: 3, kind: model.KindClass}}})
	writeContent(t, r, run.ID, files, nil)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	has := func() bool {
		t.Helper()
		ok, err := r.HasDefinitionIndex(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if has() {
		t.Fatal("definition index reported present before any backfill")
	}

	// The whole backfill, in one slice.
	wholeN, err := r.BackfillDefinitionText(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wholeN != 14 {
		t.Fatalf("whole backfill wrote %d definitions, want 14", wholeN)
	}
	whole := defsVocabulary(t, r)
	if len(whole) == 0 || !has() {
		t.Fatal("the whole backfill stored nothing")
	}

	if _, err := r.db.ExecContext(ctx, `DELETE FROM defs_fts`); err != nil {
		t.Fatal(err)
	}
	old := definitionBackfillSlice
	definitionBackfillSlice = 2
	t.Cleanup(func() { definitionBackfillSlice = old })

	// One slice commits, then the backfill is interrupted.
	first, last, done, err := r.backfillDefinitionSlice(ctx, run.ID, 0)
	if err != nil || done || first != 4 {
		t.Fatalf("first slice: wrote %d, done %v, err %v; want 4 definitions, not done", first, done, err)
	}
	if last == 0 {
		t.Fatal("first slice reported no last file")
	}
	if has() {
		t.Fatal("an interrupted backfill reported the definition index present")
	}

	// The next refresh resumes it and skips the files already filled.
	rest, err := r.BackfillDefinitionText(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first+rest != wholeN {
		t.Fatalf("resumed backfill wrote %d after %d, want %d in all", rest, first, wholeN)
	}
	if !has() {
		t.Fatal("a finished backfill reported the definition index absent")
	}
	if got := defsVocabulary(t, r); !reflect.DeepEqual(got, whole) {
		t.Fatalf("sliced backfill stored different rows:\n got  %v\n want %v", got, whole)
	}
	var marker int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM defs_fts WHERE rowid = ?`, definitionBackfillMarker).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != 0 {
		t.Fatal("the unfinished-backfill marker outlived the backfill")
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO defs_fts(defs_fts) VALUES ('integrity-check')`); err != nil {
		t.Fatalf("defs_fts integrity-check: %v", err)
	}
	if n, err := r.BackfillDefinitionText(ctx, run.ID); err != nil || n != 0 {
		t.Fatalf("a backfill of a complete index wrote %d, err %v; want 0", n, err)
	}
}
