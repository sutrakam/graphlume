package registry

import (
	"context"
	"strconv"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedVectors gives each named symbol a vector whose text hash ends in its own byte,
// and records semantic_meta for the run (plus the model identity, when given).
func seedVectors(t *testing.T, r *Registry, runID int64, ids map[string]int64, names []string, ident ...string) {
	t.Helper()
	ctx := context.Background()
	for i, n := range names {
		hash := make([]byte, 32)
		hash[31] = byte(i + 1)
		if _, err := r.db.ExecContext(ctx,
			`INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin) VALUES(?, ?, 1.0, x'01', x'01')`,
			ids[n], hash); err != nil {
			t.Fatal(err)
		}
	}
	kv := map[string]string{"run_id": strconv.FormatInt(runID, 10), "embedded": strconv.Itoa(len(names)), "generation": "1"}
	if len(ident) == 3 {
		kv["model_id"], kv["model_sha256"], kv["dim"] = ident[0], ident[1], ident[2]
	}
	for k, v := range kv {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO semantic_meta(k, v) VALUES(?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
}

func vectorHash(t *testing.T, r *Registry, id int64) []byte {
	t.Helper()
	var h []byte
	err := r.db.QueryRowContext(context.Background(), `SELECT text_hash FROM symbol_embeddings WHERE symbol_id = ?`, id).Scan(&h)
	if err != nil {
		return nil
	}
	return h
}

func metaValue(t *testing.T, r *Registry, k string) string {
	t.Helper()
	var v string
	if err := r.db.QueryRowContext(context.Background(), `SELECT v FROM semantic_meta WHERE k = ?`, k).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// editedA: Save moves down 10 lines (same text), Keep gains a doc, Load goes, Fresh arrives.
func editedA() []model.Symbol {
	keep := inplaceSym(-2, model.KindFunction, "Keep", 21, 23, 0)
	keep.Doc = "Keep keeps."
	return []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1),
		keep,
		inplaceSym(-3, model.KindFunction, "Fresh", 25, 27, 0),
	}
}

func TestReplaceFileInPlaceKeepsVectorsOfUnchangedSymbols(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	seedVectors(t, r, runID, ids, []string{"Save", "Load", "Keep"})
	saveHash := vectorHash(t, r, ids["Save"])

	edited := editedA()
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if got := vectorHash(t, r, ids["Save"]); string(got) != string(saveHash) {
		t.Errorf("Save's vector: hash %x, want the kept %x (only its lines moved)", got, saveHash)
	}
	if got := vectorHash(t, r, ids["Keep"]); got != nil {
		t.Error("Keep's vector survived a change to its doc, which it embeds")
	}
	if got := vectorHash(t, r, ids["Load"]); got != nil {
		t.Error("Load's vector survived Load's removal")
	}
	if got := metaValue(t, r, "embedded"); got != "1" {
		t.Errorf("semantic_meta embedded = %s, want 1 (3 held, Keep's and Load's deleted)", got)
	}
	if got := metaValue(t, r, "generation"); got != "2" {
		t.Errorf("semantic_meta generation = %s, want 2", got)
	}
}

type askedVectors struct{ asked []int64 }

func (w *askedVectors) Identity() (string, string, string) { return "m", "s", "4" }
func (w *askedVectors) Vectors(sources []EmbeddingSource, _ []PriorVector) []StoredEmbedding {
	out := make([]StoredEmbedding, 0, len(sources))
	for _, s := range sources {
		w.asked = append(w.asked, s.SymbolID)
		out = append(out, StoredEmbedding{SymbolID: s.SymbolID, TextHash: make([]byte, 32), Scale: 1, Q: []byte{1}, Bits: []byte{1}})
	}
	return out
}

func TestReplaceFileInPlaceAsksTheVectorWriterOnlyForChangedSymbols(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	seedVectors(t, r, runID, ids, []string{"Save", "Load", "Keep"}, "m", "s", "4")
	w := &askedVectors{}
	edited := editedA()
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithVectors(w)); err != nil {
		t.Fatal(err)
	}
	for _, id := range w.asked {
		if id == ids["Save"] {
			t.Error("the vector writer was asked for Save, whose vector stayed in place")
		}
	}
	if len(w.asked) != 2 {
		t.Errorf("asked for %d symbols, want 2 (Keep and Fresh)", len(w.asked))
	}
	if got := metaValue(t, r, "embedded"); got != "3" {
		t.Errorf("semantic_meta embedded = %s, want 3 (3 - 2 deleted + 2 written)", got)
	}
}

// An unchanged symbol that never got a vector (an interrupted embedding) has
// nothing to keep: the in-place rewrite fills it in, as the rewrite that
// deleted every row and wrote them again did.
func TestReplaceFileInPlaceFillsTheVectorOfAnUnchangedSymbolThatHadNone(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	seedVectors(t, r, runID, ids, []string{"Load", "Keep"}, "m", "s", "4")
	w := &askedVectors{}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, editedA(), nil,
		WithStableIdentity(), WithVectors(w)); err != nil {
		t.Fatal(err)
	}
	asked := false
	for _, id := range w.asked {
		asked = asked || id == ids["Save"]
	}
	if !asked {
		t.Errorf("the vector writer was not asked for Save, which had no vector to keep (asked %v)", w.asked)
	}
	if vectorHash(t, r, ids["Save"]) == nil {
		t.Error("Save still has no vector after the rewrite of its file")
	}
}
