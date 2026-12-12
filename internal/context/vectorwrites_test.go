package context

import (
	stdctx "context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// TestVectorWritesLeaveTheCatalogue: the embedder writing vectors into the
// committed run moves neither its mutation sequence nor the fingerprint's
// graph write count, so the context catalogue keeps its generation and the
// views keyed on them (the CSR, the symbol index) have nothing to read
// again; the semantic matrix still patches the new vectors in.
func TestVectorWritesLeaveTheCatalogue(t *testing.T) {
	ctx := stdctx.Background()
	reg, _, run, m := embeddedFixture(t)
	cache := &catalogueCache{}
	cat, err := cache.get(ctx, reg, run)
	if err != nil {
		t.Fatal(err)
	}
	_, misses := cache.stats()
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	if _, err := idx.signs(ctx, run, false); err != nil {
		t.Fatal(err)
	}
	before, err := reg.CatalogueFingerprint(ctx, run)
	if err != nil {
		t.Fatal(err)
	}

	ids, _, _, err := reg.EmbeddingSigns(ctx, run)
	if err != nil || len(ids) == 0 {
		t.Fatalf("no vectors to drop: %v", err)
	}
	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Delete(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	st, err := pipeline.EmbedRun(ctx, reg, run, pipeline.EmbedOptions{Model: m, ModelSHA256: "sha-tiny"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Embedded == 0 {
		t.Fatalf("the pass embedded nothing: %+v", st)
	}

	after, err := reg.CatalogueFingerprint(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if after.MutationSeq != before.MutationSeq || after.Writes != before.Writes {
		t.Errorf("vector writes moved the graph position: seq %d->%d, writes %d->%d",
			before.MutationSeq, after.MutationSeq, before.Writes, after.Writes)
	}
	if after.VectorWrites == before.VectorWrites {
		t.Errorf("vector writes left the vector count at %d", after.VectorWrites)
	}

	got, err := cache.get(ctx, reg, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, m2 := cache.stats(); got != cat || m2 != misses {
		t.Errorf("vector writes rebuilt the catalogue (same %v, misses %d->%d)", got == cat, misses, m2)
	}

	bits, err := idx.signs(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewSemanticIndex(reg, m, "sha-tiny").signs(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(matrixRows(bits), matrixRows(want)) {
		t.Error("the sign bits after the vector writes differ from a fresh read")
	}
	if g := idx.current(); g == nil || !g.Patched {
		t.Error("the semantic matrix was read whole, not patched with the new vectors")
	}
}
