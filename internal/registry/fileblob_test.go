package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestSearchSnippetFromBlob: the writer keeps a file's text once, in
// file_blobs, and a search hit's snippet is read from there: files_fts serves
// no text of its own, and changing the blob changes the snippet.
func TestSearchSnippetFromBlob(t *testing.T) {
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
	text := "package pay\n\nfunc handleCallback() {\n\trenderTemplate()\n}\n" + strings.Repeat("// filler line\n", 200)
	id, err := w.AddFile(ctx, &model.File{Path: "pay/pay.go", Language: "go", ContentHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, id, "pay/pay.go", text); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	hits, err := r.SearchFiles(ctx, "callback", 5)
	if err != nil || len(hits) != 1 || hits[0].Path != "pay/pay.go" {
		t.Fatalf("SearchFiles(callback) = %v, %v", hits, err)
	}
	if got, err := r.FileExcerpt(ctx, run.ID, hits[0].Path, 3, 2); err != nil || got != "func handleCallback() {\n\trenderTemplate()" {
		t.Fatalf("snippet = %q, %v", got, err)
	}

	var z, sum []byte
	var rawLen int64
	if err := r.db.QueryRowContext(ctx, `SELECT zstd, raw_len, sha256 FROM file_blobs WHERE file_id = ?`, id).Scan(&z, &rawLen, &sum); err != nil {
		t.Fatalf("file_blobs row: %v", err)
	}
	want := sha256.Sum256([]byte(text))
	if rawLen != int64(len(text)) || !bytes.Equal(sum, want[:]) || len(z) >= len(text) {
		t.Fatalf("file_blobs row: raw_len %d (want %d), %d compressed bytes", rawLen, len(text), len(z))
	}
	var own sql.NullString
	if err := r.db.QueryRowContext(ctx, `SELECT content FROM files_fts`).Scan(&own); err != nil || own.Valid {
		t.Fatalf("files_fts serves text of its own: %q, %v", own.String, err)
	}

	z2, n2, sum2 := store.EncodeFileBlob("package pay\n\nfunc otherName() {\n")
	if _, err := r.db.ExecContext(ctx, `UPDATE file_blobs SET zstd = ?, raw_len = ?, sha256 = ? WHERE file_id = ?`, z2, n2, sum2, id); err != nil {
		t.Fatal(err)
	}
	if got, err := r.FileExcerpt(ctx, run.ID, "pay/pay.go", 3, 1); err != nil || got != "func otherName() {" {
		t.Fatalf("snippet after the blob changed = %q, %v; want it read from file_blobs", got, err)
	}
}
