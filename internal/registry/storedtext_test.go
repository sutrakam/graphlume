package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// StoredFileTextChanges and RewriteStoredFileText replace a file's stored
// text in place, as the index writer would have stored it: the FTS rows stay
// consistent (FTS5 integrity-check), the old words stop matching, file_blobs
// serves the new text, the definition rows follow it, and a second scan finds
// nothing left to change.
func TestRewriteStoredFileText(t *testing.T) {
	const secret = "zqxsecretwordzq"
	redact := func(_, text string) string { return strings.ReplaceAll(text, secret, "[REDACTED:test]") }
	src := "package a\n\nfunc HandlePayment() {\n\tkey := \"" + secret + "\"\n\t_ = key\n}\n"
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	writeContent(t, r, run.ID, []fileSpec{
		{path: "a.go", lang: "go", hash: "ha", content: src, syms: []symSpec{
			{fqn: "a.HandlePayment", name: "HandlePayment", line: 3, kind: model.KindFunction},
		}},
		{path: "b.go", lang: "go", hash: "hb", content: "package a\n\nfunc Other() {}\n"},
	}, nil)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := r.BackfillDefinitionText(ctx, run.ID); err != nil || n == 0 {
		t.Fatalf("backfill definitions: %d, %v", n, err)
	}
	count := func(table, phrase string) int {
		t.Helper()
		var n int
		if err := r.db.QueryRowContext(ctx,
			`SELECT count(*) FROM `+table+` WHERE `+table+` MATCH ?`, `"`+phrase+`"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("files_fts", secret) != 1 || count("defs_fts", secret) != 1 {
		t.Fatal("the fixture's secret is not indexed")
	}

	changes, err := r.StoredFileTextChanges(ctx, redact)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Path != "a.go" || strings.Contains(changes[0].Text, secret) {
		t.Fatalf("changes = %+v, want a.go alone, redacted", changes)
	}
	if err := r.RewriteStoredFileText(ctx, changes); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"files_fts", "defs_fts"} {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO `+table+`(`+table+`) VALUES ('integrity-check')`); err != nil {
			t.Errorf("%s integrity-check after the rewrite: %v", table, err)
		}
	}
	if n := count("files_fts", secret); n != 0 {
		t.Errorf("files_fts still matches the secret: %d rows", n)
	}
	if n := count("defs_fts", secret); n != 0 {
		t.Errorf("defs_fts still matches the secret: %d rows", n)
	}
	if count("files_fts", "redacted") != 1 || count("defs_fts", "payment") != 1 || count("files_fts", "other") != 1 {
		t.Error("the rewritten rows do not index the new text")
	}
	var text string
	var rawLen int
	if err := r.db.QueryRowContext(ctx, `
		SELECT gl_file_blob(fb.zstd, fb.raw_len), fb.raw_len
		  FROM files f JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE f.path = 'a.go'`).Scan(&text, &rawLen); err != nil {
		t.Fatal(err)
	}
	if want := redact("a.go", src); text != want || rawLen != len(want) {
		t.Errorf("a.go reads back %q (raw_len %d)", text, rawLen)
	}
	if again, err := r.StoredFileTextChanges(ctx, redact); err != nil || len(again) != 0 {
		t.Errorf("a second scan found %+v, %v", again, err)
	}
}
