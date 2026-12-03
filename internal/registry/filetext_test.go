package registry

import (
	"fmt"

	"context"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
	"strings"
	"testing"
)

func TestFileTextRoundTrip(t *testing.T) {
	for _, s := range []string{"", "x", strings.Repeat("package p\nfunc F() {}\n", 500), "token=[REDACTED]\n", "héllo wörld \x00 end"} {
		c, z, err := encodeFileText(s)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeFileText(c, z)
		if err != nil || got != s {
			t.Fatalf("round trip of %d bytes: %v", len(s), err)
		}
	}
}

func TestFileTextSQLFunction(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	cases := []string{"", "short", strings.Repeat("func F() {}\n", 300)}
	for _, s := range cases {
		c, z, _ := encodeFileText(s)
		var got string
		if err := reg.db.QueryRowContext(ctx, `SELECT gl_file_text('fallback', ?, ?)`, c, z).Scan(&got); err != nil || got != s {
			t.Fatalf("%q...: got %q err %v", s[:min(len(s), 8)], got, err)
		}
	}
	var got string
	if err := reg.db.QueryRowContext(ctx, `SELECT gl_file_text('fallback', NULL, NULL)`).Scan(&got); err != nil || got != "fallback" {
		t.Fatalf("no file_text row must fall back to files_fts content: %q %v", got, err)
	}
}

// TestCompressFileTextKeepsEveryReadAndSearch builds an index the old way,
// reads it every way a reader can, converts it, and reads it again: nothing
// may differ, writes after the conversion must land in file_text, and the
// converted table must hold no text of its own.
func TestCompressFileTextKeepsEveryReadAndSearch(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("func handleCallback() { renderTemplate() }\n", 200)
	texts := map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.26\n",
		"a/pay.go":  "package a\n\n" + long,
		"b/tiny.go": "package b\n",
		"empty.go":  "",
	}
	for path, text := range texts {
		id, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.IndexFileText(ctx, id, path, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	snapshot := func() string {
		var b strings.Builder
		for _, path := range []string{"go.mod", "a/pay.go", "b/tiny.go", "empty.go"} {
			c, err := r.FileContent(ctx, run.ID, path)
			x, err2 := r.FileExcerpt(ctx, run.ID, path, 2, 3)
			ft, ok, err3 := r.FileText(ctx, run.ID, path)
			fmt.Fprintf(&b, "%s|%q|%v|%q|%v|%q|%v|%v\n", path, c, err, x, err2, ft, ok, err3)
		}
		gm, err := r.GoModFiles(ctx, run.ID)
		fmt.Fprintf(&b, "gomod %v %v\n", gm, err)
		hits, err := r.SearchFiles(ctx, "callback", 10)
		fmt.Fprintf(&b, "search %v %v\n", hits, err)
		hits, err = r.SearchFiles(ctx, "content : package", 10)
		fmt.Fprintf(&b, "search2 %v %v\n", hits, err)
		return b.String()
	}
	before := snapshot()
	if !strings.Contains(before, "handleCallback") {
		t.Fatalf("fixture is wrong:\n%s", before)
	}
	n, err := r.CompressFileText(ctx)
	if err != nil || n != len(texts) {
		t.Fatalf("CompressFileText = %d, %v; want %d files", n, err, len(texts))
	}
	if after := snapshot(); after != before {
		t.Fatalf("reads changed after compressing\nbefore:\n%s\nafter:\n%s", before, after)
	}
	var shadow, rows int
	if err := r.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM sqlite_master WHERE name='files_fts_content'), (SELECT count(*) FROM file_text)`).Scan(&shadow, &rows); err != nil {
		t.Fatal(err)
	}
	if shadow != 0 || rows != len(texts) {
		t.Fatalf("files_fts_content tables %d (want 0), file_text rows %d (want %d)", shadow, rows, len(texts))
	}
	if n, err := r.CompressFileText(ctx); err != nil || n != 0 {
		t.Fatalf("second CompressFileText = %d, %v; want a no-op", n, err)
	}

	// A new revision after the conversion writes its text to file_text.
	run2, err := r.BeginRun(ctx, "auto", "rev2")
	if err != nil {
		t.Fatal(err)
	}
	w2, err := r.NewWriter(ctx, run2.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := w2.AddFile(ctx, &model.File{Path: "c.go", Language: "go", ContentHash: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w2.IndexFileText(ctx, id, "c.go", "package c // newtoken\n"); err != nil {
		t.Fatal(err)
	}
	_ = w2.Flush(ctx)
	_ = w2.Close()
	if err := r.CommitRun(ctx, run2.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := r.FileContent(ctx, run2.ID, "c.go"); err != nil || got != "package c // newtoken\n" {
		t.Fatalf("FileContent after conversion = %q, %v", got, err)
	}
	hits, err := r.SearchFiles(ctx, "newtoken", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("SearchFiles(newtoken) = %v, %v", hits, err)
	}
	// Publishing run2 removed run 1: its text and index rows go with it.
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM file_text`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("file_text rows after the old revision went = %d, %v; want 1", rows, err)
	}
	var fts int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts`).Scan(&fts); err != nil || fts != 1 {
		t.Fatalf("files_fts rows after the old revision went = %d, %v; want 1", fts, err)
	}
}

// TestReplaceFileOnCompressedIndex: an incremental edit, by delete and in
// place, replaces the file's text in file_text and leaves one row.
func TestReplaceFileOnCompressedIndex(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	if _, err := r.CompressFileText(ctx); err != nil {
		t.Fatal(err)
	}
	for i, opts := range [][]ReplaceOption{{WithContent("package a // one\n")}, {WithStableIdentity(), WithContent("package a // two\n")}} {
		syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1)}
		if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: fmt.Sprint("a", i+2)}, syms, nil,
			append(opts, AllowCommittedRun())...); err != nil {
			t.Fatal(err)
		}
		want := []string{"package a // one\n", "package a // two\n"}[i]
		if got, err := r.FileContent(ctx, runID, "a.go"); err != nil || got != want {
			t.Fatalf("edit %d: FileContent = %q, %v; want %q", i, got, err, want)
		}
		var n int
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM file_text`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("edit %d: file_text rows = %d, %v; want 1", i, n, err)
		}
	}
}
