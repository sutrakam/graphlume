package graph

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// patchFixture is a committed run spread over several files, written with
// direct SQL like the other fixtures of this package.
type patchFixture struct {
	db     *store.DB
	run    int64
	files  []int64
	nextID int64
	r      *rand.Rand
}

var (
	patchKinds = []model.EdgeKind{model.EdgeCalls, model.EdgeReferences, model.EdgeImports}
	patchConfs = []model.Confidence{model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
)

func newPatchFixture(tb testing.TB, seed uint64, nFiles, nSyms, nEdges int) *patchFixture {
	tb.Helper()
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
	return fillPatchFixture(tb, db, seed, nFiles, nSyms, nEdges)
}

// newDiskPatchFixture is newPatchFixture in a database file, where a full
// reload pays for reading the pages, as it does in a real index.
func newDiskPatchFixture(tb testing.TB, seed uint64, nFiles, nSyms, nEdges int) *patchFixture {
	tb.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(tb.TempDir(), "index.db")})
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		_ = db.Close()
		tb.Fatalf("migrate: %v", err)
	}
	return fillPatchFixture(tb, db, seed, nFiles, nSyms, nEdges)
}

func fillPatchFixture(tb testing.TB, db *store.DB, seed uint64, nFiles, nSyms, nEdges int) *patchFixture {
	tb.Helper()
	ctx := context.Background()
	tb.Cleanup(func() { _ = db.Close() })
	f := &patchFixture{db: db, r: rand.New(rand.NewPCG(seed, seed^0x9e3779b9)), nextID: 1}
	// Written as a staging run and then published, as a full index is: its
	// first rows are not in the change log.
	res, err := db.Writer().ExecContext(ctx, `INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 0, 0)`)
	if err != nil {
		tb.Fatal(err)
	}
	f.run, _ = res.LastInsertId()
	for i := 0; i < nFiles; i++ {
		res, err := db.Writer().ExecContext(ctx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, ?, 'go', 'h')`,
			f.run, fmt.Sprintf("f%d.go", i))
		if err != nil {
			tb.Fatal(err)
		}
		id, _ := res.LastInsertId()
		f.files = append(f.files, id)
	}
	writeTx(tb, db, func(tx *sql.Tx) error {
		for i := 0; i < nSyms; i++ {
			if err := f.addSymbol(tx, f.files[i%nFiles]); err != nil {
				return err
			}
		}
		for i := 0; i < nEdges; i++ {
			if err := f.addEdge(tx, f.randomSymbol(tx), f.randomSymbol(tx)); err != nil {
				return err
			}
		}
		return nil
	})
	if _, err := db.Writer().ExecContext(ctx, `UPDATE index_runs SET committed = 1 WHERE id = ?`, f.run); err != nil {
		tb.Fatal(err)
	}
	return f
}

func (f *patchFixture) addSymbol(tx *sql.Tx, file int64) error {
	id := f.nextID
	f.nextID++
	name := fmt.Sprintf("s%d", id)
	_, err := tx.Exec(`INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		VALUES (?,?,?,'function',?,?,1,'high','source_code')`, id, f.run, file, name, name)
	return err
}

// randomSymbol returns the first live symbol at or after a random id.
func (f *patchFixture) randomSymbol(tx *sql.Tx) int64 {
	var id int64
	err := tx.QueryRow(`SELECT id FROM symbols WHERE id >= ? ORDER BY id LIMIT 1`, 1+f.r.Int64N(f.nextID)).Scan(&id)
	if err == sql.ErrNoRows {
		err = tx.QueryRow(`SELECT min(id) FROM symbols`).Scan(&id)
	}
	if err != nil {
		panic(err)
	}
	return id
}

func (f *patchFixture) addEdge(tx *sql.Tx, src, dst int64) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		VALUES (?,?,?,?,?,'x.go',?,0,'source_code')`,
		f.run, src, dst, string(patchKinds[f.r.IntN(len(patchKinds))]), string(patchConfs[f.r.IntN(len(patchConfs))]), f.r.IntN(1<<20))
	return err
}

// fileSymbol returns a random symbol of file, or 0 when it has none.
func (f *patchFixture) fileSymbol(tx *sql.Tx, file int64) int64 {
	var id int64
	err := tx.QueryRow(`SELECT id FROM symbols WHERE file_id = ? ORDER BY random() LIMIT 1`, file).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// edit makes one random change of the kind an update pass makes to one file:
// its symbols and edges replaced, re-resolved or moved, and edges from other
// files into it written again.
func (f *patchFixture) edit(tb testing.TB) {
	tb.Helper()
	file := f.files[f.r.IntN(len(f.files))]
	writeTx(tb, f.db, func(tx *sql.Tx) error {
		switch f.r.IntN(7) {
		case 0: // delete a symbol (its edges go by cascade)
			if id := f.fileSymbol(tx, file); id != 0 {
				_, err := tx.Exec(`DELETE FROM symbols WHERE id = ?`, id)
				return err
			}
		case 1: // add a symbol with edges both ways
			if err := f.addSymbol(tx, file); err != nil {
				return err
			}
			id := f.nextID - 1
			for i := 0; i < 3; i++ {
				if err := f.addEdge(tx, id, f.randomSymbol(tx)); err != nil {
					return err
				}
				if err := f.addEdge(tx, f.randomSymbol(tx), id); err != nil {
					return err
				}
			}
		case 2: // delete one edge out of the file
			if id := f.fileSymbol(tx, file); id != 0 {
				_, err := tx.Exec(`DELETE FROM edges WHERE id = (SELECT id FROM edges WHERE src_id = ? LIMIT 1)`, id)
				return err
			}
		case 3: // re-resolve: change the confidence of edges into the file
			if id := f.fileSymbol(tx, file); id != 0 {
				_, err := tx.Exec(`UPDATE edges SET confidence = ? WHERE dst_id = ?`,
					string(patchConfs[f.r.IntN(len(patchConfs))]), id)
				return err
			}
		case 4: // re-point an edge at a symbol of the file
			if id := f.fileSymbol(tx, file); id != 0 {
				_, err := tx.Exec(`UPDATE OR IGNORE edges SET dst_id = ? WHERE id = (SELECT id FROM edges WHERE index_run_id = ? ORDER BY random() LIMIT 1)`, id, f.run)
				return err
			}
		case 5: // move a symbol to another file
			if id := f.fileSymbol(tx, file); id != 0 {
				_, err := tx.Exec(`UPDATE symbols SET file_id = ? WHERE id = ?`, f.files[f.r.IntN(len(f.files))], id)
				return err
			}
		case 6: // delete the whole file and write it again
			if _, err := tx.Exec(`DELETE FROM files WHERE id = ?`, file); err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, ?, 'go', 'h2')`,
				f.run, fmt.Sprintf("f%d-%d.go", file, f.nextID))
			if err != nil {
				return err
			}
			nf, _ := res.LastInsertId()
			for i, id := range f.files {
				if id == file {
					f.files[i] = nf
				}
			}
			for i := 0; i < 4; i++ {
				if err := f.addSymbol(tx, nf); err != nil {
					return err
				}
				if err := f.addEdge(tx, f.nextID-1, f.randomSymbol(tx)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// bump moves the run's mutation sequence, as registry.MarkMutated does at
// the end of a pass.
func (f *patchFixture) bump(tb testing.TB) {
	tb.Helper()
	if _, err := f.db.Writer().ExecContext(context.Background(),
		`UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, f.run); err != nil {
		tb.Fatal(err)
	}
}

// writeTx runs fn in a transaction on the writer connection, which a
// database file needs (the in-memory one shares it).
func writeTx(tb testing.TB, db *store.DB, fn func(*sql.Tx) error) {
	tb.Helper()
	tx, err := db.Writer().BeginTx(context.Background(), nil)
	if err != nil {
		tb.Fatalf("begin: %v", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		tb.Fatalf("tx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit: %v", err)
	}
}

// canonEdges lists a snapshot's edges by symbol id, sorted, with its node set.
func canonEdges(c *CSRGraph) []string {
	var out []string
	for n, id := range c.nodeToID {
		for _, e := range c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]] {
			out = append(out, fmt.Sprintf("out %d %d %s %s", id, c.nodeToID[e.Target], c.Kind(e), c.Confidence(e)))
		}
		for _, e := range c.inEdges[c.inOffsets[n]:c.inOffsets[n+1]] {
			out = append(out, fmt.Sprintf("in %d %d %s %s", id, c.nodeToID[e.Target], c.Kind(e), c.Confidence(e)))
		}
	}
	slices.Sort(out)
	nodes := slices.Clone(c.nodeToID)
	slices.Sort(nodes)
	return append(out, fmt.Sprint(nodes))
}

// TestSnapshotPatchEqualsRebuild: after each of 50 random one-file edits the
// patched snapshot holds what a full reload of the run holds, and it was
// patched, not reloaded.
func TestSnapshotPatchEqualsRebuild(t *testing.T) {
	ctx := context.Background()
	for _, seed := range []uint64{1, 2, 3} {
		f := newPatchFixture(t, seed, 12, 240, 900)
		g := New(f.db, WithCSR())
		if _, err := g.csrFor(ctx, f.run); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 50; i++ {
			f.edit(t)
			f.bump(t)
			scans := csrEdgeScans.Load()
			got, err := g.csrFor(ctx, f.run)
			if err != nil {
				t.Fatalf("seed %d edit %d: %v", seed, i, err)
			}
			if csrEdgeScans.Load() != scans {
				t.Fatalf("seed %d edit %d: the snapshot was reloaded, not patched", seed, i)
			}
			want, err := g.LoadCSR(ctx, f.run)
			if err != nil {
				t.Fatal(err)
			}
			if a, b := canonEdges(got), canonEdges(want); !slices.Equal(a, b) {
				t.Fatalf("seed %d edit %d: patched snapshot differs from a reload\n got %d lines\nwant %d lines", seed, i, len(a), len(b))
			}
		}
	}
}

// TestSnapshotReloadsWhenChangesUnknown: a run marked as changed everywhere
// (file 0) is loaded whole.
func TestSnapshotReloadsWhenChangesUnknown(t *testing.T) {
	ctx := context.Background()
	f := newPatchFixture(t, 9, 4, 40, 100)
	g := New(f.db, WithCSR())
	if _, err := g.csrFor(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Writer().ExecContext(ctx, `INSERT INTO graph_change_log (index_run_id, seq, file_id) VALUES (?, 0, 0)`, f.run); err != nil {
		t.Fatal(err)
	}
	f.bump(t)
	scans := csrEdgeScans.Load()
	if _, err := g.csrFor(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if csrEdgeScans.Load() == scans {
		t.Fatal("a run changed everywhere was patched instead of reloaded")
	}
}

// BenchmarkFirstAnswerAfterEdit measures the first traversal after a one-file
// edit of a run: the snapshot is patched (patch) or read again whole (reload).
func BenchmarkFirstAnswerAfterEdit(b *testing.B) {
	ctx := context.Background()
	f := newDiskPatchFixture(b, 42, 400, 30000, 120000)
	q := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 2}
	for _, mode := range []string{"patch", "reload"} {
		b.Run(mode, func(b *testing.B) {
			g := New(f.db, WithCSR())
			if _, err := g.csrFor(ctx, f.run); err != nil {
				b.Fatal(err)
			}
			var total time.Duration
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				f.edit(b)
				f.bump(b)
				if mode == "reload" {
					if _, err := f.db.Writer().ExecContext(ctx, `INSERT OR IGNORE INTO graph_change_log (index_run_id, seq, file_id)
						SELECT id, mutation_seq, 0 FROM index_runs WHERE id = ?`, f.run); err != nil {
						b.Fatal(err)
					}
				}
				b.StartTimer()
				start := time.Now()
				if _, err := g.Traverse(ctx, q); err != nil {
					b.Fatal(err)
				}
				total += time.Since(start)
			}
			b.ReportMetric(float64(total.Microseconds())/float64(b.N)/1000, "ms/answer")
		})
	}
}
