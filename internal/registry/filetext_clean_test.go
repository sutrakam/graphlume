package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Text stored for search and snippets never holds a NUL byte or invalid
// UTF-8: the walker reads only a file's head to decide it is text, so either
// can sit further in. Each bad byte becomes one byte, so every offset the
// parsers recorded still points at the same place.
func TestStoredTextHasNoNULOrInvalidUTF8(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := w.AddFile(ctx, &model.File{Path: "a.txt", Language: "text", ContentHash: "h", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	const raw = "alpha\x00beta\xffgamma é"
	if err := w.IndexFileText(ctx, id, "a.txt", raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	const want = "alpha beta?gamma é"
	got, ok, err := r.FileText(ctx, run.ID, "a.txt")
	if err != nil || !ok {
		t.Fatalf("FileText = %q, %v, %v", got, ok, err)
	}
	if got != want {
		t.Errorf("file_text = %q, want %q", got, want)
	}
	// files_fts keeps no text (it is contentless); what it indexed is the
	// cleaned text, word for word.
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts WHERE files_fts MATCH '"alpha beta gamma"'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("files_fts does not index the cleaned text: %d rows", n)
	}
}

func TestSearchableTextKeepsLengthAndValidText(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "",
		"plain ascii":      "plain ascii",
		"naïve 日本":         "naïve 日本",
		"\x00":             " ",
		"a\xc3":            "a?",
		"\xe6\x97":         "??",
		"ok\x00\xff\xfeok": "ok ??ok",
	} {
		got := searchableText(in)
		if got != want || len(got) != len(in) {
			t.Errorf("searchableText(%q) = %q, want %q (same length)", in, got, want)
		}
	}
}
