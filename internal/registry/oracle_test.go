package registry

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// oracleRun writes richContent into a fresh run, files in the given order.
func oracleRun(t *testing.T, r *Registry, order []int) (int64, map[string]int64) {
	t.Helper()
	files, edges := richContent()
	run, err := r.BeginRun(context.Background(), "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, permute(files, order), edges)
	return run.ID, ids
}

// addRef inserts one reference row; target 0 means unbound.
func addRef(t *testing.T, r *Registry, runID int64, path, name string, line int, resolution string, target int64) {
	t.Helper()
	ctx := context.Background()
	var fileID int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT id FROM files WHERE index_run_id = ? AND path = ?`, runID, path).Scan(&fileID); err != nil {
		t.Fatalf("file %s: %v", path, err)
	}
	var tgt any
	if target != 0 {
		tgt = target
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution, resolved_symbol_id)
		VALUES (?, ?, ?, 'reference.call', ?, ?, ?)`, runID, fileID, name, line, resolution, tgt); err != nil {
		t.Fatalf("insert reference: %v", err)
	}
}

func oracleOf(t *testing.T, r *Registry, runID int64, opts OracleOptions) OracleResult {
	t.Helper()
	res, err := r.OracleDigest(context.Background(), runID, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestOracleDigestIgnoresOrderAndIDs: two runs in one database hold the same
// content written in a different order, so every row id differs.
func TestOracleDigestIgnoresOrderAndIDs(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
	addRef(t, r, a, "web/c.ts", "missing", 9, "unresolved", 0)

	b, ib := oracleRun(t, r, []int{2, 0, 1})
	addRef(t, r, b, "web/c.ts", "missing", 9, "unresolved", 0)
	addRef(t, r, b, "internal/a.go", "updateStatus", 11, "resolved", ib["internal/b.go#updateStatus"])

	da, db := oracleOf(t, r, a, OracleOptions{}), oracleOf(t, r, b, OracleOptions{})
	if da.Digest != db.Digest {
		t.Fatalf("same content, different digests; sections differing: %v", da.Diff(db))
	}
	if da.Rows["references"] != 2 || da.Rows["edges"] != 4 || da.Rows["files"] != 3 {
		t.Fatalf("rows = %v, want 2 references, 4 edges, 3 files", da.Rows)
	}
}

// TestOracleDigestCoversReferenceOutcomes: the v1 digest cannot see a
// reference's outcome; the oracle must, and must name the section.
func TestOracleDigestCoversReferenceOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, r *Registry, run int64, ids map[string]int64)
	}{
		{"unresolved instead of resolved", func(t *testing.T, r *Registry, run int64, ids map[string]int64) {
			addRef(t, r, run, "internal/a.go", "updateStatus", 11, "unresolved", 0)
		}},
		{"bound to another definition", func(t *testing.T, r *Registry, run int64, ids map[string]int64) {
			addRef(t, r, run, "internal/a.go", "updateStatus", 11, "resolved", ids["internal/a.go#helper"])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newTestRegistry(t)
			a, ia := oracleRun(t, r, []int{0, 1, 2})
			addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
			b, ib := oracleRun(t, r, []int{0, 1, 2})
			tc.mutate(t, r, b, ib)
			da, db := oracleOf(t, r, a, OracleOptions{}), oracleOf(t, r, b, OracleOptions{})
			if got := da.Diff(db); !slices.Equal(got, []string{"references"}) {
				t.Fatalf("sections differing = %v, want exactly [references]", got)
			}
			if rd, _ := r.RegistryDigest(context.Background(), a); rd == "" {
				t.Fatal("registry digest empty")
			}
		})
	}
}

// TestOracleDigestCoversSymbolFieldsTheRegistryDigestOmits pins correction C2:
// RegistryDigest v1 does not hash param_count; the oracle does.
func TestOracleDigestCoversSymbolFieldsTheRegistryDigestOmits(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	a, _ := oracleRun(t, r, []int{0, 1, 2})
	b, _ := oracleRun(t, r, []int{0, 1, 2})
	if _, err := r.db.ExecContext(ctx,
		`UPDATE symbols SET param_count = 3 WHERE index_run_id = ? AND fqn = 'internal/a.go#helper'`, b); err != nil {
		t.Fatal(err)
	}
	if got := oracleOf(t, r, a, OracleOptions{}).Diff(oracleOf(t, r, b, OracleOptions{})); !slices.Contains(got, "symbols") {
		t.Fatalf("oracle sections differing = %v, want symbols among them", got)
	}
	ra, _ := r.RegistryDigest(ctx, a)
	rb, _ := r.RegistryDigest(ctx, b)
	if ra != rb {
		t.Fatal("RegistryDigest v1 now covers param_count: update correction C2 and this test")
	}
}

// TestOracleExcludeFilesDropsEverythingAFileOwns: with internal/a.go excluded,
// a change to one of its references is invisible, and so are its edges.
func TestOracleExcludeFilesDropsEverythingAFileOwns(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
	b, _ := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, b, "internal/a.go", "updateStatus", 11, "unresolved", 0)
	opts := OracleOptions{ExcludeFiles: map[string]bool{"internal/a.go": true}}
	da, db := oracleOf(t, r, a, opts), oracleOf(t, r, b, opts)
	if da.Digest != db.Digest {
		t.Fatalf("excluded file still visible in %v", da.Diff(db))
	}
	if da.Rows["references"] != 0 || da.Rows["edges"] != 1 {
		t.Fatalf("rows = %v: want a.go's reference and its three evidenced edges left out", da.Rows)
	}
}

func TestOracleSkipSections(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, _ := oracleRun(t, r, []int{0, 1, 2})
	res := oracleOf(t, r, a, OracleOptions{SkipSections: map[string]bool{"files_fts": true}})
	if _, ok := res.Sections["files_fts"]; ok {
		t.Fatal("skipped section still reported")
	}
	if _, ok := res.Sections["files"]; !ok {
		t.Fatal("files section missing")
	}
}

// TestOracleCoversEveryTable is the guard for future migrations: a table or a
// column that no section hashes and no list excuses fails here, so whoever adds
// one decides whether it is a fact, a derived table, or bookkeeping.
func TestOracleCoversEveryTable(t *testing.T) {
	_, db := newTestRegistry(t)
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	_ = rows.Close()

	covered := map[string]bool{}
	hashed := map[string]map[string]bool{} // table -> columns some section hashes
	for _, s := range oracleSections {
		for _, c := range s.covers {
			covered[c] = true
		}
		if s.table == "" {
			continue
		}
		covered[s.table] = true
		if hashed[s.table] == nil {
			hashed[s.table] = map[string]bool{}
		}
		for _, c := range s.cols {
			hashed[s.table][c.name] = true
		}
	}
	for _, name := range tables {
		if covered[name] || oracleIgnoredTables[name] != "" ||
			strings.HasPrefix(name, "files_fts_") || strings.HasPrefix(name, "defs_fts_") ||
			strings.HasPrefix(name, "agent_notes_fts_") {
			continue
		}
		t.Errorf("table %s is in the schema but in no oracle section and not in oracleIgnoredTables: classify it", name)
	}
	for table, cols := range hashed {
		if !slices.Contains(tables, table) {
			t.Errorf("oracle section reads table %s, which the schema does not have", table)
			continue
		}
		info, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for info.Next() {
			var col string
			if err := info.Scan(&col); err != nil {
				t.Fatal(err)
			}
			if cols[col] || slices.Contains(oracleIgnoredColumns["*"], col) || slices.Contains(oracleIgnoredColumns[table], col) {
				continue
			}
			t.Errorf("column %s.%s is hashed by no oracle section and not in oracleIgnoredColumns", table, col)
		}
		_ = info.Close()
	}
}
