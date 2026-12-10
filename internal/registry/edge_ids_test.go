package registry

import (
	"context"
	"io/fs"
	"slices"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestReindexDeletesEdgesEvidencedBeforeTheirFile: an edge whose evidence file
// was not in the run when it was written is stored by path (migration 0031,
// edges.evidence_path). When that file is then added and re-indexed, its old
// edges go, as they went by path before 0031; a survivor would keep a call the
// new text no longer makes.
func TestReindexDeletesEdgesEvidencedBeforeTheirFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fileFirst writes pkg/c.go with the writer after the edge, so the
		// re-index finds an existing file row (the in-place path).
		fileFirst bool
		opts      []ReplaceOption
	}{
		{name: "new file, delete and insert"},
		{name: "existing file, delete and insert", fileFirst: true},
		{name: "existing file, in place", fileFirst: true, opts: []ReplaceOption{WithStableIdentity()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r, db := newTestRegistry(t)
			files, edges := sampleContent()
			edges = append(edges, edgeSpec{
				srcFQN: "pkg/a.go#helper", dstFQN: "pkg/a.go#handleCallback",
				kind: model.EdgeCalls, conf: model.ConfidenceMedium, source: model.SourceSourceCode,
				evFile: "pkg/c.go", evLine: 3,
			})
			run, err := r.BeginRun(ctx, "auto", "rev")
			if err != nil {
				t.Fatal(err)
			}
			writeContent(t, r, run.ID, files, edges)
			if n := mustCount(t, db, `SELECT count(*) FROM edges WHERE evidence_path = 'pkg/c.go'`); n != 1 {
				t.Fatalf("setup: %d edges stored by the path pkg/c.go, want 1", n)
			}
			if tc.fileFirst {
				writeContent(t, r, run.ID, []fileSpec{{path: "pkg/c.go", lang: "go", hash: "hash-c"}}, nil)
			}

			c := &model.File{Path: "pkg/c.go", Language: "go", ContentHash: "hash-c-v2", ParseStatus: "ok"}
			if err := r.ReplaceFile(ctx, run.ID, c, nil, nil, tc.opts...); err != nil {
				t.Fatalf("re-index pkg/c.go: %v", err)
			}
			if n := mustCount(t, db, `SELECT count(*) FROM edges_v WHERE index_run_id = ? AND evidence_file = 'pkg/c.go'`, run.ID); n != 0 {
				t.Errorf("%d edges evidenced in pkg/c.go survived its re-index, want 0", n)
			}
			if n := mustCount(t, db, `SELECT count(*) FROM edges_v WHERE index_run_id = ? AND evidence_file = 'pkg/a.go'`, run.ID); n != 2 {
				t.Errorf("%d edges evidenced in pkg/a.go after re-indexing pkg/c.go, want 2", n)
			}
		})
	}
}

// migrationsUpTo is the embedded migrations up to and including version max.
func migrationsUpTo(t *testing.T, max int) fs.FS {
	t.Helper()
	embedded := store.EmbeddedMigrations()
	entries, err := fs.ReadDir(embedded, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		// The file name starts with the four-digit version; a .down.sql file
		// goes with its version.
		if v, err := strconv.Atoi(e.Name()[:4]); err != nil || v > max {
			continue
		}
		body, err := fs.ReadFile(embedded, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: body}
	}
	return out
}

// TestEdgeIDsMigrationKeepsAnswers: an index written at schema 30, before
// edges held ids (0031), answers symbol and callers through the registry
// exactly as it was written once this build migrates it: kind, confidence,
// source, evidence path and line, for evidence in a file of the run and for
// evidence the run holds no file of.
func TestEdgeIDsMigrationKeepsAnswers(t *testing.T) {
	ctx := context.Background()
	clock := func() int64 { return 1_700_000_000 }
	t.Cleanup(store.WithMigrationsForTesting(migrationsUpTo(t, 30)))
	db, err := store.Open(ctx, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, clock); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1, 'ready', 1, 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'pkg/a.go', 'go', 'h1')`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(2, 1, 'pkg/b.go', 'go', 'h2')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, end_line, confidence, source, exported)
		 VALUES(1, 1, 1, 'function', 'Handle', 'pkg.Handle', 3, 9, 'high', 'source_code', 1)`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, end_line, confidence, source, exported)
		 VALUES(2, 1, 2, 'function', 'Store', 'pkg.Store', 5, 12, 'exact', 'compiler', 1)`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, end_line, confidence, source, exported)
		 VALUES(3, 1, 2, 'function', 'Retry', 'pkg.Retry', 20, 30, 'medium', 'source_code', 0)`,
		`INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source, detail)
		 VALUES(1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 4, 2, 'compiler', 'proved')`,
		`INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		 VALUES(1, 3, 2, 'REFERENCES', 'medium', 'pkg/b.go', 22, 1, 'source_code')`,
		`INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		 VALUES(1, 3, 2, 'CONFIGURED_BY', 'low', 'deploy/app.yaml', 7, 0, 'config')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	_ = store.WithMigrationsForTesting(store.EmbeddedMigrations())
	if _, err := store.Migrate(ctx, db.DB, clock); err != nil {
		t.Fatal(err)
	}
	r := New(db)

	syms, err := r.FindSymbolsByName(ctx, 1, "Store", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	wantSym := SymbolHit{ID: 2, Name: "Store", FQN: "pkg.Store", Kind: "function", FilePath: "pkg/b.go",
		StartLine: 5, EndLine: 12, Confidence: "exact", Source: "compiler", Exported: true}
	if len(syms) != 1 || syms[0] != wantSym {
		t.Errorf("symbol Store after the migration\n got: %+v\nwant: [%+v]", syms, wantSym)
	}

	callers, err := r.IncomingEdges(ctx, 1, 2, 10, EdgeFilter{})
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		src, kind, conf, source, detail, file string
		line, col                             int
	}
	var got []answer
	for _, e := range callers {
		got = append(got, answer{e.SrcName, e.Kind, e.Confidence, e.Source, e.Detail, e.EvidenceFile, e.EvidenceLine, e.EvidenceCol})
	}
	want := []answer{
		{"Handle", "CALLS", "exact", "compiler", "proved", "pkg/a.go", 4, 2},
		{"Retry", "REFERENCES", "medium", "source_code", "", "pkg/b.go", 22, 1},
		{"Retry", "CONFIGURED_BY", "low", "config", "", "deploy/app.yaml", 7, 0},
	}
	if !slices.Equal(got, want) {
		t.Errorf("callers of Store after the migration\n got: %+v\nwant: %+v", got, want)
	}

	// A kind filter reads the ids and still finds the same rows.
	calls, err := r.IncomingEdges(ctx, 1, 2, 10, EdgeFilter{Kinds: []string{"CALLS"}, MinConfidence: model.ConfidenceHigh})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].SrcName != "Handle" || calls[0].EvidenceFile != "pkg/a.go" {
		t.Errorf("CALLS callers of Store at high or above: %+v, want Handle at pkg/a.go", calls)
	}
}
