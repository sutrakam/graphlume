package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// digestFixture opens a fresh in-memory store (OpenMemory migrates it) and fills it through fill.
func digestFixture(t *testing.T, fill func(tx *sql.Tx)) *DB {
	t.Helper()
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fill(tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

func mustExec(t *testing.T, tx *sql.Tx, q string, args ...any) int64 {
	t.Helper()
	res, err := tx.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

// digestTree writes one run of two files, a symbol in each and a call edge
// between them. skew > 0 burns ids first and moves every time, so the same
// content lands under different row ids, run ids and timestamps.
func digestTree(t *testing.T, skew int64, callee string) func(tx *sql.Tx) {
	return func(tx *sql.Tx) {
		for i := int64(0); i < skew; i++ {
			r := mustExec(t, tx, `INSERT INTO index_runs (status, started_unix) VALUES ('failed', ?)`, 100+i)
			f := mustExec(t, tx, `INSERT INTO files (index_run_id, path, content_hash) VALUES (?, 'burn.go', 'x')`, r)
			mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, confidence, source) VALUES (?, ?, 'function', 'burn', 'burn', 'high', 'parse')`, r, f)
			mustExec(t, tx, `DELETE FROM index_runs WHERE id = ?`, r)
		}
		run := mustExec(t, tx, `INSERT INTO index_runs (status, committed, started_unix, finished_unix, mutation_seq) VALUES ('ready', 1, ?, ?, ?)`, 1000+skew, 2000+skew, 7+skew)
		a := mustExec(t, tx, `INSERT INTO files (index_run_id, path, content_hash, mod_time_unix) VALUES (?, 'a.go', 'ha', ?)`, run, 50+skew)
		b := mustExec(t, tx, `INSERT INTO files (index_run_id, path, content_hash, mod_time_unix) VALUES (?, 'b.go', 'hb', ?)`, run, 60+skew)
		// b's symbol first when skewed, so insertion order differs too.
		var sb, sa int64
		if skew > 0 {
			sb = mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, confidence, source) VALUES (?, ?, 'function', ?, ?, 3, 'high', 'parse')`, run, b, callee, "pkg."+callee)
			sa = mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, confidence, source) VALUES (?, ?, 'function', 'Caller', 'pkg.Caller', 1, 'high', 'parse')`, run, a)
		} else {
			sa = mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, confidence, source) VALUES (?, ?, 'function', 'Caller', 'pkg.Caller', 1, 'high', 'parse')`, run, a)
			sb = mustExec(t, tx, `INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, confidence, source) VALUES (?, ?, 'function', ?, ?, 3, 'high', 'parse')`, run, b, callee, "pkg."+callee)
		}
		mustExec(t, tx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source) VALUES (?, ?, ?, 'calls', 'high', 'a.go', 2, 'resolve')`, run, sa, sb)
		// dep_file_dirs.file_id names a file without a declared foreign key.
		mustExec(t, tx, `INSERT INTO dep_file_dirs (file_id, index_run_id, dir, is_test) VALUES (?, ?, '.', 0)`, a, run)
		mustExec(t, tx, `INSERT INTO dep_file_dirs (file_id, index_run_id, dir, is_test) VALUES (?, ?, '.', 0)`, b, run)
	}
}

func TestContentDigestIgnoresRowIDs(t *testing.T) {
	ctx := context.Background()
	plain := digestFixture(t, digestTree(t, 0, "Callee"))
	skewed := digestFixture(t, digestTree(t, 5, "Callee"))
	other := digestFixture(t, digestTree(t, 5, "Other"))

	p, err := ContentDigest(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ContentDigest(ctx, skewed)
	if err != nil {
		t.Fatal(err)
	}
	o, err := ContentDigest(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if p.Digest != s.Digest {
		t.Fatalf("same content under other row ids, run ids and times digests differently; tables %v", p.Diff(s))
	}
	if p.Rows["edges"] != 1 || p.Rows["symbols"] != 2 || p.Rows["files"] != 2 {
		t.Fatalf("rows counted: %v", p.Rows)
	}
	if _, ok := p.Tables["index_runs"]; ok {
		t.Fatal("index_runs is a generation table and must not be digested")
	}
	d := p.Diff(o)
	if p.Digest == o.Digest || len(d) == 0 {
		t.Fatal("a renamed callee did not change the digest")
	}
	// The rename reaches the edge through its foreign key, not only the symbol row.
	want := map[string]bool{"symbols": false, "edges": false}
	for _, tb := range d {
		if _, ok := want[tb]; ok {
			want[tb] = true
		}
	}
	if !want["symbols"] || !want["edges"] {
		t.Fatalf("differing tables %v, want symbols and edges among them", d)
	}
	rows, err := ContentRows(ctx, skewed, "edges")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("edge rows: %v", rows)
	}
	dirs, err := ContentRows(ctx, skewed, "dep_file_dirs")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range dirs {
		if !strings.Contains(r, "file_id=r:files:") {
			t.Fatalf("an undeclared file reference was not mapped to its file: %q", r)
		}
	}
}
