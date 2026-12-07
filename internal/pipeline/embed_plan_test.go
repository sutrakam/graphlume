package pipeline

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// embedUnderLock is EmbedRun as it was before its vectors were planned
// outside the write lock: the same pass, every vector embedded inside the
// write transaction. The oracle the planned form must agree with.
func embedUnderLock(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions) (EmbedStats, error) {
	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		return EmbedStats{}, err
	}
	defer tx.Rollback()
	return embedPass(ctx, tx, runID, o, false, func(s registry.EmbeddingSource, text string, sum [sha256.Size]byte) registry.StoredEmbedding {
		return embedOne(o.Model, s.SymbolID, text, sum)
	})
}

// vectorRows is every stored vector and the meta, by symbol name, so two
// databases built alike compare by content.
func vectorRows(t *testing.T, db *store.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT s.fqn, hex(e.text_hash), e.scale, hex(e.vec_int8), hex(e.vec_bin)
		  FROM symbol_embeddings e JOIN symbols s ON s.id = e.symbol_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var fqn, h, q, b string
		var scale float64
		if err := rows.Scan(&fqn, &h, &scale, &q, &b); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %s %v %s %s", fqn, h, scale, q, b))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	meta, err := registry.New(db).SemanticMeta(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range meta {
		out = append(out, "meta "+k+"="+v)
	}
	slices.Sort(out)
	return out
}

// TestEmbedPlannedOutsideTheLockMatchesUnderIt: EmbedRun computes its
// vectors before the write lock and writes them under it. Through a first
// enable, an unchanged pass, a changed doc, a cap that leaves symbols out, a
// cap that lets them back, and a model change, it stores the same vectors,
// reports the same statistics, and calls the model once per embedded symbol,
// exactly as the pass that embedded everything under the lock.
func TestEmbedPlannedOutsideTheLockMatchesUnderIt(t *testing.T) {
	ctx := context.Background()
	syms := append(paymentSymbols(), symSeed{path: "pay/extra.go", kind: "function", name: "Extra",
		fqn: "pay/extra.go:Extra", doc: "Extra settles the charge.", exported: true, line: 2})
	regA, dbA, runA := seedSymbols(t, syms)
	regB, dbB, runB := seedSymbols(t, syms)
	embA := &countingEmbedder{Embedder: tinyModel(t)}
	embB := &countingEmbedder{Embedder: tinyModel(t)}

	steps := []struct {
		name   string
		before func(reg *registry.Registry, db *store.DB)
		cap    int
		sha    string
	}{
		{name: "first enable", sha: "sha-1"},
		{name: "unchanged", sha: "sha-1"},
		{name: "changed doc", sha: "sha-1", before: func(reg *registry.Registry, db *store.DB) {
			if err := reg.SetEndpointDocs(ctx, map[int64]string{
				symbolID(t, db, "web/routes.go:POST /charge"): "Captures an authorised charge.",
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "capped", sha: "sha-1", cap: 2},
		{name: "uncapped", sha: "sha-1"},
		{name: "model change", sha: "sha-2"},
	}
	for _, s := range steps {
		if s.before != nil {
			s.before(regA, dbA)
			s.before(regB, dbB)
		}
		embA.calls.Store(0)
		embB.calls.Store(0)
		want, err := embedUnderLock(ctx, regA, runA, EmbedOptions{Model: embA, ModelSHA256: s.sha, MaxSymbols: s.cap})
		if err != nil {
			t.Fatal(err)
		}
		got, err := EmbedRun(ctx, regB, runB, EmbedOptions{Model: embB, ModelSHA256: s.sha, MaxSymbols: s.cap})
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: stats %+v, under the lock %+v", s.name, got, want)
		}
		if a, b := embA.calls.Load(), embB.calls.Load(); a != b {
			t.Errorf("%s: the model was called %d times, under the lock %d", s.name, b, a)
		}
		if g, w := vectorRows(t, dbB), vectorRows(t, dbA); !slices.Equal(g, w) {
			t.Errorf("%s: stored vectors differ from the pass under the lock:\n got %v\nwant %v", s.name, g, w)
		}
	}
}
