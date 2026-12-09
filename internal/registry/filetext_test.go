package registry

import (
	"fmt"

	"context"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
	"strings"
	"testing"
)

// TestFileBlobsServeEveryRead writes an index and reads it every way a reader
// can: every read is served from file_blobs, files_fts holds no text of its
// own, and publishing a new revision takes the old one's blobs with it.
func TestFileBlobsServeEveryRead(t *testing.T) {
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
	got := snapshot()
	for _, want := range []string{
		`a/pay.go|"package a\n\n` + "func handleCallback()",
		`b/tiny.go|"package b\n"|<nil>`,
		`empty.go|""|<nil>`,
		"gomod [{go.mod module example.com/m",
		"pay.go",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("reads lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "error") {
		t.Fatalf("a read failed:\n%s", got)
	}
	var shadow, rows int
	if err := r.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM sqlite_master WHERE name='files_fts_content'), (SELECT count(*) FROM file_blobs)`).Scan(&shadow, &rows); err != nil {
		t.Fatal(err)
	}
	if shadow != 0 || rows != len(texts) {
		t.Fatalf("files_fts_content tables %d (want 0), file_blobs rows %d (want %d)", shadow, rows, len(texts))
	}

	// A new revision writes its text to file_blobs.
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
		t.Fatalf("FileContent of the new revision = %q, %v", got, err)
	}
	hits, err := r.SearchFiles(ctx, "newtoken", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("SearchFiles(newtoken) = %v, %v", hits, err)
	}
	// Publishing run2 removed run 1: its text and index rows go with it.
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM file_blobs`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("file_blobs rows after the old revision went = %d, %v; want 1", rows, err)
	}
	var fts int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts`).Scan(&fts); err != nil || fts != 1 {
		t.Fatalf("files_fts rows after the old revision went = %d, %v; want 1", fts, err)
	}
}

// TestReplaceFileRewritesFileBlob: an incremental edit, by delete and in
// place, replaces the file's text in file_blobs and leaves one row.
func TestReplaceFileRewritesFileBlob(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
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
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM file_blobs`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("edit %d: file_blobs rows = %d, %v; want 1", i, n, err)
		}
	}
}
