package registry

import (
	"context"
	"slices"
	"testing"
)

// TestChangeLogNamesSymbolAndEmbeddingWrites: the change log that patches
// the CSR also names the files of the writes the symbol index and the
// context catalogue are built from (migration 0044): a symbol inserted or
// edited in place, a files row changed. A vector written is named apart
// (ChangedVectorFilesSince) and counted apart (VectorWrites), so the views
// that never read vectors do no work for it. A write the views do not read
// (a rollup digest) is not recorded. Every recorded write also moves the
// fingerprint's write count, so a writer that forgets MarkMutated still
// changes the fingerprint.
func TestChangeLogNamesSymbolAndEmbeddingWrites(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	if err := r.CommitRun(ctx, runID); err != nil {
		t.Fatal(err)
	}
	fileOf := func(sym int64) int64 {
		t.Helper()
		var f int64
		if err := r.db.QueryRowContext(ctx, `SELECT file_id FROM symbols WHERE id = ?`, sym).Scan(&f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	aFile, bFile := fileOf(ids["Save"]), fileOf(ids["Caller"])

	// step runs one write at a fresh sequence and returns the files the
	// graph log names for it, those the vector log names, whether the
	// fingerprint moved and whether its graph write count did.
	step := func(name, query string, args ...any) (files, vfiles []int64, moved, graphMoved bool) {
		t.Helper()
		r.MarkMutated(ctx, runID)
		before, err := r.CatalogueFingerprint(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files, ok, err := r.ChangedFilesSince(ctx, runID, before.MutationSeq)
		if err != nil || !ok {
			t.Fatalf("%s: changed files: ok=%v err=%v", name, ok, err)
		}
		vfiles, ok, err = r.ChangedVectorFilesSince(ctx, runID, before.VectorWrites)
		if err != nil || !ok {
			t.Fatalf("%s: changed vector files: ok=%v err=%v", name, ok, err)
		}
		after, err := r.CatalogueFingerprint(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		return files, vfiles, after != before, after.Writes != before.Writes
	}

	cases := []struct {
		name, query string
		args        []any
		want        int64 // 0: nothing recorded, fingerprint unchanged
		vector      bool  // recorded in the vector log, not the graph log
	}{
		{"symbol renamed", `UPDATE symbols SET name = 'Saved' WHERE id = ?`, []any{ids["Save"]}, aFile, false},
		{"symbol doc", `UPDATE symbols SET doc = 'now documented' WHERE id = ?`, []any{ids["Keep"]}, aFile, false},
		{"symbol inserted", `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
			VALUES (?, ?, 'function', 'Added', 'b.go:Added', 9, 'high', 'source_code')`, []any{runID, bFile}, bFile, false},
		{"file row", `UPDATE files SET content_hash = 'b9' WHERE id = ?`, []any{bFile}, bFile, false},
		{"file inserted", `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'c.go', 'go', 'c1')`, []any{runID}, -1, false},
		{"vector written", `INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin)
			VALUES(?, zeroblob(32), 1.0, x'01', x'01')`, []any{ids["Caller"]}, bFile, true},
		{"vector rewritten", `UPDATE symbol_embeddings SET vec_bin = x'02' WHERE symbol_id = ?`, []any{ids["Caller"]}, bFile, true},
		{"vector deleted", `DELETE FROM symbol_embeddings WHERE symbol_id = ?`, []any{ids["Caller"]}, bFile, true},
		{"rollup digest", `UPDATE files SET file_row_digest = x'00' WHERE id = ?`, []any{aFile}, 0, false},
		{"stable key", `UPDATE symbols SET stable_key = 'k' WHERE id = ?`, []any{ids["Keep"]}, 0, false},
	}
	for _, c := range cases {
		files, vfiles, moved, graphMoved := step(c.name, c.query, c.args...)
		if c.vector {
			if !slices.Contains(vfiles, c.want) || len(files) != 0 || !moved || graphMoved {
				t.Errorf("%s: vector log %v, graph log %v (fingerprint moved %v, graph count moved %v); "+
					"want file %d in the vector log only, and only the vector count moved", c.name, vfiles, files, moved, graphMoved, c.want)
			}
			continue
		}
		if len(vfiles) != 0 {
			t.Errorf("%s: the vector log names %v for a write that is not a vector", c.name, vfiles)
		}
		switch {
		case c.want == 0:
			if len(files) != 0 || moved {
				t.Errorf("%s: recorded %v (fingerprint moved %v); a write no view reads must not be", c.name, files, moved)
			}
		case c.want < 0:
			if len(files) != 1 || !moved {
				t.Errorf("%s: recorded %v (fingerprint moved %v), want the new file and a moved fingerprint", c.name, files, moved)
			}
		default:
			if !slices.Contains(files, c.want) || !moved {
				t.Errorf("%s: recorded %v (fingerprint moved %v), want file %d and a moved fingerprint", c.name, files, moved, c.want)
			}
		}
	}

	// A second write to an already recorded file at the same sequence still
	// moves the fingerprint: the change log dedupes by file, the count does not.
	before, _ := r.CatalogueFingerprint(ctx, runID)
	if _, err := r.db.ExecContext(ctx, `UPDATE symbols SET name = 'Saved2' WHERE id = ?`, ids["Save"]); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE symbols SET name = 'Saved3' WHERE id = ?`, ids["Save"]); err != nil {
		t.Fatal(err)
	}
	after, _ := r.CatalogueFingerprint(ctx, runID)
	if after.Writes < before.Writes+2 {
		t.Errorf("two writes moved the write count from %d to %d", before.Writes, after.Writes)
	}
}
