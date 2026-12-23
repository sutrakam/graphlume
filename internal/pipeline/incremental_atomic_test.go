package pipeline

import (
	"context"
	"errors"
	"testing"
)

// A file whose later rows failed to write must be parsed again by the next
// sync; before, its new content hash was already committed, so Diff trusted
// it and the references and analysis rows were never written (README A1).
func TestFailedFileWriteIsRetriedNextSync(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package a\n\nfunc Old() {}\n",
	})
	h.write("a.go", "package a\n\nfunc New() { Old2() }\n\nfunc Old2() {}\n")

	injected := errors.New("injected failure after the file row")
	afterReplaceFileForTest = func(path string) error {
		if path == "a.go" {
			return injected
		}
		return nil
	}
	t.Cleanup(func() { afterReplaceFileForTest = nil })

	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{}); !errors.Is(err, injected) {
		t.Fatalf("Incremental: %v, want the injected failure", err)
	}
	afterReplaceFileForTest = nil

	var hash string
	if err := h.db.QueryRowContext(ctx,
		`SELECT content_hash FROM files WHERE index_run_id = ? AND path = 'a.go'`, h.runID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == "" {
		t.Fatal("a failed write left a file row with no hash: ApplyFile must roll the whole file back")
	}
	if names := h.symbolNames(); names["Old"] == "" {
		t.Fatalf("after a failed write the old symbols are gone: %v", names)
	}

	changes, err = Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range changes {
		if ch.Path == "a.go" {
			found = true
		}
	}
	if !found {
		t.Fatal("after a failed write, Diff trusted a.go and will never rewrite its rows")
	}
	h.sync()
	var refs int
	if err := h.db.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_references sr JOIN files f ON f.id = sr.file_id
		 WHERE f.index_run_id = ? AND f.path = 'a.go'`, h.runID).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	if refs == 0 {
		t.Fatal("a.go has no references after the retry")
	}
}
