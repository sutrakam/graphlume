package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestEmbeddingLookupsProbeByPrimaryKey: SymbolsByIDs and Embeddings fetch
// at most a few hundred known ids. Once the index has statistics (ANALYZE),
// SQLite preferred an index on `index_run_id = ?` and walked every
// symbol of the run per call: 81 ms a query on a 253k-symbol index, which put
// hybrid search past its 20 ms budget. The run filter must not be indexable,
// so the ids are probed by primary key.
func TestEmbeddingLookupsProbeByPrimaryKey(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0), (2,'ready',0,0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1,1,'a.go','go','h'), (2,2,'b.go','go','h2')`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 20000)
		 INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 SELECT i, CASE WHEN i > 19990 THEN 2 ELSE 1 END, CASE WHEN i > 19990 THEN 2 ELSE 1 END,
		        'function', 'f' || (i % 50), 'p.f' || i, 'high', 'source_code' FROM n`,
		`INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin)
		 SELECT id, zeroblob(32), 1.0, x'01', x'01' FROM symbols`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := New(db).Analyze(ctx); err != nil {
		t.Fatal(err)
	}
	// What hybrid search asks for: a hundred ids, here spread over the run,
	// and one (19999) from another run.
	ids := []int64{5, 1500, 19999}
	for i := int64(0); len(ids) < 100; i++ {
		ids = append(ids, 2000+i*150)
	}
	args := []any{int64(1)}
	for _, id := range ids {
		args = append(args, id)
	}
	for name, q := range map[string]string{
		"SymbolsByIDs": symbolsByIDsSQL(len(ids)),
		"Embeddings":   embeddingsByIDsSQL(len(ids)),
	} {
		plan := strings.Join(queryPlan(t, db, q, args...), "\n")
		if strings.Contains(plan, "index_run_id=?") || !strings.Contains(plan, "INTEGER PRIMARY KEY") {
			t.Errorf("%s does not probe by primary key:\n%s", name, plan)
		}
	}

	reg := New(db)
	syms, err := reg.SymbolsByIDs(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, other := syms[19999]; len(syms) != 99 || other || syms[5].FilePath != "a.go" || syms[1500].Name != "f0" {
		t.Errorf("SymbolsByIDs returned %d symbols (19999 of run 2: %v), want the 99 of run 1", len(syms), other)
	}
	vecs, err := reg.Embeddings(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 99 {
		t.Errorf("Embeddings returned %d rows, want the 99 of run 1", len(vecs))
	}
}
