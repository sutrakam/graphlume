package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// tinyModel is the committed 16-dimension test model, so no test needs the
// real asset or the network.
func tinyModel(t testing.TB) *semantic.Model {
	t.Helper()
	m, err := semantic.Load(filepath.Join("..", "semantic", "testdata", "tiny.glsm"),
		semantic.Expect{ModelID: "tiny-test-int8", Dim: 16})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// countingEmbedder counts what was embedded.
type countingEmbedder struct {
	semantic.Embedder
	calls atomic.Int64
	texts []string
}

func (c *countingEmbedder) Embed(text string) semantic.Vector {
	c.calls.Add(1)
	c.texts = append(c.texts, text)
	return c.Embedder.Embed(text)
}

type symSeed struct {
	path, kind, name, fqn, doc, sig string
	exported                        bool
	line                            int
}

// seedSymbols writes a committed run holding syms, one file per path.
func seedSymbols(t *testing.T, syms []symSeed) (*registry.Registry, *store.DB, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run := stageRun(t, reg, syms)
	if err := reg.CommitRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	return reg, db, run
}

// stageRun writes a new, uncommitted run holding syms, one file per path: a
// full rebuild before it is published.
func stageRun(t *testing.T, reg *registry.Registry, syms []symSeed) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]int64{}
	for _, s := range syms {
		fid, ok := files[s.path]
		if !ok {
			fid, err = w.AddFile(ctx, &model.File{Path: s.path, Language: "go", ContentHash: "h-" + s.path, ParseStatus: "ok"})
			if err != nil {
				t.Fatal(err)
			}
			files[s.path] = fid
		}
		if _, err := w.AddSymbol(ctx, &model.Symbol{
			FileID: fid, Kind: model.EntityKind(s.kind), Name: s.name, FQN: s.fqn,
			Doc: s.doc, Signature: s.sig, Exported: s.exported,
			Range:      model.Range{Start: model.Position{Line: s.line}, End: model.Position{Line: s.line + 2}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func paymentSymbols() []symSeed {
	return []symSeed{
		{path: "pay/capture.go", kind: "function", name: "CapturePayment", fqn: "pay/capture.go:CapturePayment",
			doc: "CapturePayment charges the customer's card.\nIt retries once.", exported: true, line: 3},
		{path: "pay/capture.go", kind: "method", name: "refund", fqn: "pay/capture.go:Gateway.refund", line: 20},
		{path: "pay/capture.go", kind: "class", name: "Gateway", fqn: "pay/capture.go:Gateway", exported: true, line: 15},
		{path: "pay/capture.go", kind: "field", name: "apiKey", fqn: "pay/capture.go:Gateway.apiKey", line: 16},
		{path: "web/routes.go", kind: "endpoint", name: "POST /charge", fqn: "web/routes.go:POST /charge", line: 5},
		{path: "web/routes.go", kind: "variable", name: "router", fqn: "web/routes.go:router", line: 1},
		{path: "web/routes_test.go", kind: "test", name: "TestCharge", fqn: "web/routes_test.go:TestCharge", line: 1},
	}
}

func embeddingRows(t *testing.T, db *store.DB) map[string][]byte {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT s.fqn, e.text_hash, e.scale, e.vec_int8, e.vec_bin
		  FROM symbol_embeddings e JOIN symbols s ON s.id = e.symbol_id ORDER BY s.fqn`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var fqn string
		var h, q, b []byte
		var scale float64
		if err := rows.Scan(&fqn, &h, &scale, &q, &b); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "%x|%v|%x|%x", h, scale, q, b)
		out[fqn] = buf.Bytes()
	}
	return out
}

func TestEmbedRunEmbedsOnlyEligibleKinds(t *testing.T) {
	reg, db, run := seedSymbols(t, paymentSymbols())
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	st, err := EmbedRun(context.Background(), reg, run, EmbedOptions{Model: emb, ModelSHA256: "sha-tiny"})
	if err != nil {
		t.Fatal(err)
	}
	got := embeddingRows(t, db)
	for _, fqn := range []string{"pay/capture.go:CapturePayment", "pay/capture.go:Gateway.refund",
		"pay/capture.go:Gateway", "web/routes.go:POST /charge"} {
		if _, ok := got[fqn]; !ok {
			t.Errorf("%s was not embedded", fqn)
		}
	}
	for _, fqn := range []string{"pay/capture.go:Gateway.apiKey", "web/routes.go:router", "web/routes_test.go:TestCharge"} {
		if _, ok := got[fqn]; ok {
			t.Errorf("%s is not an eligible kind and was embedded", fqn)
		}
	}
	if st.Eligible != 4 || st.Embedded != 4 || st.Kept != 4 || st.Capped != 0 {
		t.Errorf("stats = %+v, want 4 eligible, 4 embedded, 4 kept, none capped", st)
	}
	meta, err := reg.SemanticMeta(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"model_id": "tiny-test-int8", "model_sha256": "sha-tiny", "dim": "16",
		"run_id": fmt.Sprint(run), "eligible": "4", "embedded": "4", "capped": "0",
	} {
		if meta[k] != want {
			t.Errorf("semantic_meta[%s] = %q, want %q", k, meta[k], want)
		}
	}
}

func TestEmbeddingTextIsSplitNameContainerSignatureAndFirstDocLine(t *testing.T) {
	got := EmbeddingText(registry.EmbeddingSource{
		Kind: "method", Name: "capturePayment", FQN: "pay/gateway.go:StripeGateway.capturePayment",
		Signature: "func (g *StripeGateway) capturePayment(amount int) error\n  // trailing",
		Doc:       "\n  Charges the card once.  \nSecond line is not embedded.",
		Path:      "pay/gateway.go",
	})
	want := "capture payment stripe gateway func (g *StripeGateway) capturePayment(amount int) error Charges the card once."
	if got != want {
		t.Fatalf("EmbeddingText =\n %q\nwant\n %q", got, want)
	}
	// With no container in the fully-qualified name, the file's stem stands in.
	got = EmbeddingText(registry.EmbeddingSource{Kind: "function", Name: "settle_batch", FQN: "ledger/settlement.py:settle_batch", Path: "ledger/settlement.py"})
	if got != "settle batch settlement" {
		t.Fatalf("EmbeddingText without container = %q", got)
	}
}

// TestEmbeddingBytesIdenticalAcrossRuns: the same symbols and model give the
// same stored bytes in two independent indexes.
func TestEmbeddingBytesIdenticalAcrossRuns(t *testing.T) {
	m := tinyModel(t)
	var first map[string][]byte
	for i := 0; i < 3; i++ {
		reg, db, run := seedSymbols(t, paymentSymbols())
		if _, err := EmbedRun(context.Background(), reg, run, EmbedOptions{Model: m, ModelSHA256: "sha-tiny"}); err != nil {
			t.Fatal(err)
		}
		got := embeddingRows(t, db)
		if first == nil {
			first = got
			continue
		}
		if len(got) != len(first) {
			t.Fatalf("run %d stored %d vectors, first stored %d", i, len(got), len(first))
		}
		for k, v := range first {
			if !bytes.Equal(got[k], v) {
				t.Fatalf("run %d: vector for %s differs", i, k)
			}
		}
	}
}

func TestIncrementalReembedsOnlyChangedText(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	opts := EmbedOptions{Model: emb, ModelSHA256: "sha-tiny"}
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}
	gen1, _ := reg.SemanticMeta(ctx)

	emb.calls.Store(0)
	st, err := EmbedRun(ctx, reg, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if n := emb.calls.Load(); n != 0 || st.Embedded != 0 || st.Unchanged != 4 {
		t.Fatalf("an unchanged index re-embedded %d symbols (stats %+v)", n, st)
	}
	gen2, _ := reg.SemanticMeta(ctx)
	if gen1["generation"] != gen2["generation"] {
		t.Errorf("a pass that changed nothing moved the generation %s -> %s", gen1["generation"], gen2["generation"])
	}

	// One symbol's text changes in place (resolve sets an endpoint's doc):
	// only it is embedded again.
	if err := reg.SetEndpointDocs(ctx, map[int64]string{
		symbolID(t, db, "web/routes.go:POST /charge"): "Captures an authorised charge.",
	}); err != nil {
		t.Fatal(err)
	}
	emb.calls.Store(0)
	emb.texts = nil
	st, err = EmbedRun(ctx, reg, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if n := emb.calls.Load(); n != 1 || st.Embedded != 1 || st.Unchanged != 3 {
		t.Fatalf("one changed symbol re-embedded %d (stats %+v)", n, st)
	}
	if !strings.Contains(emb.texts[0], "authorised charge") {
		t.Errorf("re-embedded %q, want the changed symbol", emb.texts[0])
	}
	gen3, _ := reg.SemanticMeta(ctx)
	if gen3["generation"] == gen2["generation"] {
		t.Error("a pass that wrote a vector did not move the generation")
	}

	// A replaced file (an incremental update) takes its vectors with it and
	// only its new symbols are embedded.
	file := &model.File{Path: "pay/capture.go", Language: "go", ContentHash: "h2", ParseStatus: "ok"}
	if err := reg.ReplaceFile(ctx, run, file, []model.Symbol{{
		ID: -1, Kind: model.KindFunction, Name: "CapturePayment", FQN: "pay/capture.go:CapturePayment",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	}}, nil, registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	emb.calls.Store(0)
	st, err = EmbedRun(ctx, reg, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if n := emb.calls.Load(); n != 1 || st.Kept != 2 {
		t.Fatalf("after replacing one file: %d embedded, stats %+v; want 1 embedded of 2", n, st)
	}
	if got := embeddingRows(t, db); len(got) != 2 {
		t.Fatalf("%d vectors after the replace, want 2 (the replaced file's old ones cascade away)", len(got))
	}
}

func TestModelChangeInvalidatesAllVectors(t *testing.T) {
	ctx := context.Background()
	reg, _, run := seedSymbols(t, paymentSymbols())
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	if _, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: emb, ModelSHA256: "sha-one"}); err != nil {
		t.Fatal(err)
	}
	emb.calls.Store(0)
	st, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: emb, ModelSHA256: "sha-two"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Invalidated != 4 || st.Embedded != 4 || emb.calls.Load() != 4 {
		t.Fatalf("a new model SHA-256 invalidated %d and embedded %d (stats %+v); want all 4 again", st.Invalidated, emb.calls.Load(), st)
	}
	meta, _ := reg.SemanticMeta(ctx)
	if meta["model_sha256"] != "sha-two" {
		t.Errorf("meta still names %q", meta["model_sha256"])
	}
}

func TestMaxSymbolsCapPrefersExportedAndIsReported(t *testing.T) {
	ctx := context.Background()
	syms := []symSeed{
		{path: "a.go", kind: "method", name: "zeta", fqn: "a.go:T.zeta", line: 1},
		{path: "a.go", kind: "function", name: "helper", fqn: "a.go:helper", line: 5},
		{path: "b.go", kind: "method", name: "Exported", fqn: "b.go:T.Exported", exported: true, line: 1},
		{path: "c.go", kind: "function", name: "Top", fqn: "c.go:Top", exported: true, line: 1},
		{path: "a.go", kind: "function", name: "Also", fqn: "a.go:Also", exported: true, line: 9},
	}
	reg, db, run := seedSymbols(t, syms)
	st, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s", MaxSymbols: 3})
	if err != nil {
		t.Fatal(err)
	}
	got := embeddingRows(t, db)
	// Exported first; among exported, top-level before members; then by path.
	for _, want := range []string{"a.go:Also", "c.go:Top", "b.go:T.Exported"} {
		if _, ok := got[want]; !ok {
			t.Errorf("%s was capped; exported symbols come first", want)
		}
	}
	if len(got) != 3 || st.Capped != 2 || st.Cap != 3 || st.Eligible != 5 {
		t.Fatalf("stats %+v with %d vectors; want 3 kept, 2 capped, cap 3", st, len(got))
	}
	meta, _ := reg.SemanticMeta(ctx)
	if meta["capped"] != "2" || meta["max_symbols"] != "3" {
		t.Errorf("meta does not report the cap: capped=%q max_symbols=%q", meta["capped"], meta["max_symbols"])
	}

	// Raising the cap embeds the rest; lowering it removes the extra vectors.
	if st, err = EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s", MaxSymbols: 10}); err != nil || st.Embedded != 2 {
		t.Fatalf("raise the cap: %+v %v", st, err)
	}
	if st, err = EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s", MaxSymbols: 1}); err != nil || st.Removed != 4 {
		t.Fatalf("lower the cap: %+v %v", st, err)
	}
	if got := embeddingRows(t, db); len(got) != 1 {
		t.Fatalf("%d vectors under a cap of 1", len(got))
	}
}

func TestEmbedRunEdgeCases(t *testing.T) {
	ctx := context.Background()
	t.Run("empty repository", func(t *testing.T) {
		reg, _, run := seedSymbols(t, nil)
		st, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s"})
		if err != nil || st.Eligible != 0 || st.Embedded != 0 {
			t.Fatalf("%+v %v", st, err)
		}
	})
	t.Run("no eligible symbols", func(t *testing.T) {
		reg, _, run := seedSymbols(t, []symSeed{{path: "a.go", kind: "variable", name: "x", fqn: "a.go:x"}})
		st, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s"})
		if err != nil || st.Eligible != 0 {
			t.Fatalf("%+v %v", st, err)
		}
	})
	t.Run("non-UTF-8 names and huge doc lines", func(t *testing.T) {
		reg, db, run := seedSymbols(t, []symSeed{
			{path: "a.go", kind: "function", name: "caf\xe9\xff", fqn: "a.go:caf\xe9\xff"},
			{path: "a.go", kind: "function", name: "Long", fqn: "a.go:Long", doc: strings.Repeat("payment ", 2000)},
		})
		st, err := EmbedRun(ctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s"})
		if err != nil || st.Embedded != 2 {
			t.Fatalf("%+v %v", st, err)
		}
		if n := len(embeddingRows(t, db)); n != 2 {
			t.Fatalf("%d vectors", n)
		}
	})
	t.Run("a nil model is a caller bug", func(t *testing.T) {
		reg, _, run := seedSymbols(t, nil)
		if _, err := EmbedRun(ctx, reg, run, EmbedOptions{}); err == nil {
			t.Fatal("EmbedRun without a model succeeded")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		reg, db, run := seedSymbols(t, paymentSymbols())
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := EmbedRun(cctx, reg, run, EmbedOptions{Model: tinyModel(t), ModelSHA256: "s"}); err == nil {
			t.Fatal("a cancelled pass reported success")
		}
		if n := len(embeddingRows(t, db)); n != 0 {
			t.Fatalf("a cancelled pass left %d vectors; it must write all or nothing", n)
		}
	})
}

// symbolID is the id of the symbol of run named fqn.
func symbolID(t *testing.T, db *store.DB, fqn string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRowContext(context.Background(), `SELECT id FROM symbols WHERE fqn = ?`, fqn).Scan(&id); err != nil {
		t.Fatalf("symbol %s: %v", fqn, err)
	}
	return id
}

// TestInPlaceTextChangeDropsTheVector: resolve renames endpoints and sets
// their docs in place. A vector must never outlive the text it was made
// from, so the write that changes the text drops the vector in its own
// transaction, and semantic_meta follows; a write that changes nothing keeps
// it.
func TestInPlaceTextChangeDropsTheVector(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	opts := EmbedOptions{Model: tinyModel(t), ModelSHA256: "sha-tiny"}
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}
	ep := symbolID(t, db, "web/routes.go:POST /charge")
	vectors := func() int { return len(embeddingRows(t, db)) }
	gen := func() string { m, _ := reg.SemanticMeta(ctx); return m["generation"] }

	g0 := gen()
	if err := reg.RenameEndpoints(ctx, map[int64]string{ep: "POST /charge"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetEndpointDocs(ctx, map[int64]string{ep: ""}); err != nil {
		t.Fatal(err)
	}
	if n := vectors(); n != 4 || gen() != g0 {
		t.Fatalf("writes that changed no text left %d vectors (want 4) and moved the generation %s -> %s", n, g0, gen())
	}

	if err := reg.RenameEndpoints(ctx, map[int64]string{ep: "POST /v1/charge"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := embeddingRows(t, db)["web/routes.go:POST /charge"]; ok {
		t.Fatal("renaming the endpoint kept the vector of its old name")
	}
	meta, _ := reg.SemanticMeta(ctx)
	if meta["embedded"] != "3" || meta["generation"] == g0 {
		t.Errorf("after the rename semantic_meta says embedded=%s generation=%s; want 3 and a new generation", meta["embedded"], meta["generation"])
	}
	if st, err := EmbedRun(ctx, reg, run, opts); err != nil || st.Embedded != 1 {
		t.Fatalf("the pass after the rename: %+v %v; want the endpoint embedded again", st, err)
	}

	if err := reg.SetEndpointDocs(ctx, map[int64]string{ep: "Charges a card."}); err != nil {
		t.Fatal(err)
	}
	if n := vectors(); n != 3 {
		t.Fatalf("setting the endpoint's doc left %d vectors, want 3", n)
	}
}

// TestEmbeddingReusedWhenTextUnchanged: a symbol keeps its vector when its
// file path, qualified name and embedded text are unchanged, even though a
// rebuild or an incremental update gave it a new id. Only symbols whose text
// changed reach the model, and a reused vector is byte for byte the one the
// model would make.
func TestEmbeddingReusedWhenTextUnchanged(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	opts := EmbedOptions{Model: emb, ModelSHA256: "sha-tiny"}
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}

	// A full rebuild: every symbol gets a new id. CapturePayment's doc
	// changed and refund moved to another file; the endpoint and Gateway did
	// not change.
	next := paymentSymbols()
	next[0].doc = "CapturePayment captures an authorised charge."
	next[1].path, next[1].fqn = "pay/refund.go", "pay/refund.go:Gateway.refund"
	rebuilt := stageRun(t, reg, next)
	emb.calls.Store(0)
	emb.texts = nil
	st, err := EmbedRun(ctx, reg, rebuilt, opts)
	if err != nil {
		t.Fatal(err)
	}
	if n := emb.calls.Load(); n != 2 || st.Embedded != 2 || st.Reused != 2 || st.Kept != 4 {
		t.Fatalf("the rebuild embedded %d (stats %+v); want the 2 changed embedded and the 2 unchanged reused", n, st)
	}
	for _, text := range emb.texts {
		if !strings.Contains(text, "authorised charge") && !strings.Contains(text, "refund") {
			t.Errorf("the rebuild embedded %q, which did not change", text)
		}
	}
	if err := reg.CommitRun(ctx, rebuilt); err != nil {
		t.Fatal(err)
	}
	fresh, freshDB, freshRun := seedSymbols(t, next)
	if _, err := EmbedRun(ctx, fresh, freshRun, EmbedOptions{Model: tinyModel(t), ModelSHA256: "sha-tiny"}); err != nil {
		t.Fatal(err)
	}
	got, want := embeddingRows(t, db), embeddingRows(t, freshDB)
	if len(got) != len(want) {
		t.Fatalf("%d vectors after the rebuild, %d from scratch", len(got), len(want))
	}
	for fqn, v := range want {
		if !bytes.Equal(got[fqn], v) {
			t.Errorf("%s: the reused vector differs from the one embedded from scratch", fqn)
		}
	}

	// An incremental update rewrites pay/capture.go: its symbols get new ids,
	// Gateway's text is unchanged and CapturePayment's doc changes again.
	file := &model.File{Path: "pay/capture.go", Language: "go", ContentHash: "h3", ParseStatus: "ok"}
	syms := []model.Symbol{
		{ID: -1, Kind: model.KindFunction, Name: "CapturePayment", FQN: "pay/capture.go:CapturePayment",
			Doc: "CapturePayment settles the charge.", Exported: true, Range: model.Range{Start: model.Position{Line: 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
		{ID: -2, Kind: model.KindClass, Name: "Gateway", FQN: "pay/capture.go:Gateway", Exported: true,
			Range: model.Range{Start: model.Position{Line: 15}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
	}
	before := symbolID(t, db, "pay/capture.go:Gateway")
	emb.calls.Store(0)
	emb.texts = nil
	if err := reg.ReplaceFile(ctx, rebuilt, file, syms, nil, registry.AllowCommittedRun(),
		registry.WithVectors(VectorWriter(opts))); err != nil {
		t.Fatal(err)
	}
	if after := symbolID(t, db, "pay/capture.go:Gateway"); after == before {
		t.Fatal("the update kept Gateway's id; the test needs a new one")
	}
	if n := emb.calls.Load(); n != 1 || !strings.Contains(emb.texts[0], "settles the charge") {
		t.Fatalf("the update embedded %d texts %q; want only CapturePayment's new one", n, emb.texts)
	}
	got = embeddingRows(t, db)
	if len(got) != 4 || !bytes.Equal(got["pay/capture.go:Gateway"], want["pay/capture.go:Gateway"]) {
		t.Fatalf("after the update: %d vectors, Gateway's reused intact: %v",
			len(got), bytes.Equal(got["pay/capture.go:Gateway"], want["pay/capture.go:Gateway"]))
	}
	if st, err := EmbedRun(ctx, reg, rebuilt, opts); err != nil || st.Embedded != 0 || st.Unchanged != 4 {
		t.Fatalf("the pass after the update: %+v %v; want every vector current", st, err)
	}
}

// TestEmbedOnlyMissingFastPath: when the stored vectors already describe the
// run, its model, its cap and the embedding text, a pass reads and hashes
// only the eligible symbols that have no vector, which after a one-file
// update is that file's, instead of every eligible symbol of the run. The
// result is the one the full pass gives. Any other state takes the full
// pass.
func TestEmbedOnlyMissingFastPath(t *testing.T) {
	ctx := context.Background()
	syms := paymentSymbols()
	for i := 0; i < 40; i++ {
		syms = append(syms, symSeed{path: fmt.Sprintf("svc/s%02d.go", i), kind: "function",
			name: fmt.Sprintf("Handle%02d", i), fqn: fmt.Sprintf("svc/s%02d.go:Handle%02d", i, i), exported: true, line: 1})
	}
	reg, db, run := seedSymbols(t, syms)
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	opts := EmbedOptions{Model: emb, ModelSHA256: "sha-tiny"}
	st, err := EmbedRun(ctx, reg, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Read != 44 || st.Embedded != 44 {
		t.Fatalf("the first pass read %d and embedded %d (stats %+v); want all 44", st.Read, st.Embedded, st)
	}

	// Nothing changed: nothing is read.
	if st, err = EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 0 || st.Unchanged != 44 || st.Kept != 44 {
		t.Fatalf("a pass over an unchanged run: %+v %v; want nothing read and 44 unchanged", st, err)
	}

	// One file is replaced without its vectors (a pass that could not
	// embed): the next pass reads that file's two symbols only.
	file := &model.File{Path: "svc/s07.go", Language: "go", ContentHash: "h2", ParseStatus: "ok"}
	if err := reg.ReplaceFile(ctx, run, file, []model.Symbol{
		{ID: -1, Kind: model.KindFunction, Name: "Handle07", FQN: "svc/s07.go:Handle07", Exported: true,
			Doc: "Handle07 answers the seventh service.", Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
		{ID: -2, Kind: model.KindFunction, Name: "retry07", FQN: "svc/s07.go:retry07",
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
	}, nil, registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	emb.calls.Store(0)
	st, err = EmbedRun(ctx, reg, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Read != 2 || st.Embedded != 2 || emb.calls.Load() != 2 || st.Unchanged != 43 || st.Kept != 45 || st.Eligible != 45 {
		t.Fatalf("after a one-file update: %+v, %d embedded; want 2 read and embedded, 43 unchanged of 45", st, emb.calls.Load())
	}
	meta, _ := reg.SemanticMeta(ctx)
	if meta["eligible"] != "45" || meta["embedded"] != "45" {
		t.Errorf("semantic_meta says eligible=%s embedded=%s; want 45 and 45", meta["eligible"], meta["embedded"])
	}
	if ok, err := VectorsCurrent(ctx, reg, run, opts); err != nil || !ok {
		t.Fatalf("the vectors are not current after the fast pass: %v %v", ok, err)
	}
	var now []symSeed
	for _, x := range syms {
		if x.path != "svc/s07.go" {
			now = append(now, x)
		}
	}
	now = append(now,
		symSeed{path: "svc/s07.go", kind: "function", name: "Handle07", fqn: "svc/s07.go:Handle07", exported: true,
			doc: "Handle07 answers the seventh service."},
		symSeed{path: "svc/s07.go", kind: "function", name: "retry07", fqn: "svc/s07.go:retry07"})
	fresh, freshDB, freshRun := seedSymbols(t, now)
	if _, err := EmbedRun(ctx, fresh, freshRun, EmbedOptions{Model: tinyModel(t), ModelSHA256: "sha-tiny"}); err != nil {
		t.Fatal(err)
	}
	got, want := embeddingRows(t, db), embeddingRows(t, freshDB)
	if len(got) != len(want) {
		t.Fatalf("%d vectors after the fast pass, %d from scratch", len(got), len(want))
	}
	for fqn, v := range want {
		if !bytes.Equal(got[fqn], v) {
			t.Errorf("%s: the fast pass's vector differs from the one a full pass makes", fqn)
		}
	}

	// The same result as a full pass: a lower cap than the run's eligible
	// count takes the full pass (the cap chooses which symbols keep a
	// vector), and so does a pass whose recorded text recipe is not this
	// build's.
	if st, err = EmbedRun(ctx, reg, run, EmbedOptions{Model: emb, ModelSHA256: "sha-tiny", MaxSymbols: 10}); err != nil || st.Read != 45 || st.Kept != 10 {
		t.Fatalf("a capped pass: %+v %v; want the full pass, 45 read and 10 kept", st, err)
	}
	if st, err = EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 45 || st.Embedded != 35 {
		t.Fatalf("raising the cap again: %+v %v; want the full pass", st, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE semantic_meta SET v = 'an older recipe' WHERE k = 'text_recipe'`); err != nil {
		t.Fatal(err)
	}
	if ok, _ := VectorsCurrent(ctx, reg, run, opts); ok {
		t.Error("vectors made with another text recipe are reported current")
	}
	if st, err = EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 45 || st.Unchanged != 45 {
		t.Fatalf("a pass after a recipe change: %+v %v; want the full pass, every text read and hashed", st, err)
	}
	if st, err = EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 0 {
		t.Fatalf("the pass after that: %+v %v; want the fast pass again", st, err)
	}
}

// TestEmbeddingTextIncludesRoute: an endpoint's text carries its method and
// path as written, so a question that names the route finds it.
func TestEmbeddingTextIncludesRoute(t *testing.T) {
	got := EmbeddingText(registry.EmbeddingSource{
		Kind: "endpoint", Name: "POST /v1/charge", FQN: "web/routes.go:POST /v1/charge", Path: "web/routes.go",
	})
	if !strings.Contains(got, "route POST /v1/charge") {
		t.Fatalf("EmbeddingText = %q, want the route method and path", got)
	}
	if fn := EmbeddingText(registry.EmbeddingSource{Kind: "function", Name: "Charge", FQN: "a.go:Charge", Path: "a.go"}); strings.Contains(fn, "route") {
		t.Errorf("a function's text mentions a route: %q", fn)
	}
}

// TestEmbeddingTextCalleesSortedAndCapped: at most three callee names, the
// first three by name, whatever order the source lists them in.
func TestEmbeddingTextCalleesSortedAndCapped(t *testing.T) {
	src := registry.EmbeddingSource{Kind: "function", Name: "settle", FQN: "a.go:settle", Path: "a.go",
		Callees: []string{"zeta", "chargeCard", "alpha", "beta", "omega"}}
	got := EmbeddingText(src)
	want := "settle calls alpha beta charge card"
	if got != want {
		t.Fatalf("EmbeddingText =\n %q\nwant\n %q", got, want)
	}
	src.Callees = []string{"omega", "beta", "alpha", "chargeCard", "zeta"}
	if EmbeddingText(src) != got {
		t.Error("the text depends on the order the callees were listed in")
	}
}

// TestRecipeBumpReembedsOnce: vectors recorded under the previous recipe are
// read and re-hashed by one full pass; the pass after that is the fast one.
func TestRecipeBumpReembedsOnce(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	opts := EmbedOptions{Model: tinyModel(t), ModelSHA256: "sha-tiny"}
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}
	kinds := embeddableKindNames()
	sort.Strings(kinds)
	if _, err := db.ExecContext(ctx, `UPDATE semantic_meta SET v = ? WHERE k = 'text_recipe'`, "1:"+strings.Join(kinds, ",")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := VectorsCurrent(ctx, reg, run, opts); ok {
		t.Error("vectors made under recipe 1 are reported current")
	}
	if st, err := EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 4 {
		t.Fatalf("the pass after the bump: %+v %v; want the full pass", st, err)
	}
	if st, err := EmbedRun(ctx, reg, run, opts); err != nil || st.Read != 0 {
		t.Fatalf("the pass after that: %+v %v; want the fast pass", st, err)
	}
}

// TestCalleeRenameReembedsCaller: renaming a function in one file changes
// the text of its callers in other files, so the file's replacement drops
// their vectors and the next pass embeds them again.
func TestCalleeRenameReembedsCaller(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, []symSeed{
		{path: "a/caller.go", kind: "function", name: "Settle", fqn: "a/caller.go:Settle", line: 3},
		{path: "b/callee.go", kind: "function", name: "ChargeCard", fqn: "b/callee.go:ChargeCard", line: 3},
		{path: "b/other.go", kind: "function", name: "Unrelated", fqn: "b/other.go:Unrelated", line: 3},
	})
	if _, err := db.ExecContext(ctx, `
		INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, source)
		VALUES (?, ?, ?, ?, ?, 'compiler')`,
		run, symbolID(t, db, "a/caller.go:Settle"), symbolID(t, db, "b/callee.go:ChargeCard"),
		string(model.EdgeCalls), string(model.ConfidenceExact)); err != nil {
		t.Fatal(err)
	}
	emb := &countingEmbedder{Embedder: tinyModel(t)}
	opts := EmbedOptions{Model: emb, ModelSHA256: "sha-tiny"}
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}
	var withCallee bool
	for _, txt := range emb.texts {
		if strings.HasPrefix(txt, "settle") && strings.Contains(txt, "calls charge card") {
			withCallee = true
		}
	}
	if !withCallee {
		t.Fatalf("the caller was embedded without its callee: %q", emb.texts)
	}

	file := &model.File{Path: "b/callee.go", Language: "go", ContentHash: "h2", ParseStatus: "ok"}
	if err := reg.ReplaceFile(ctx, run, file, []model.Symbol{{
		ID: -1, Kind: model.KindFunction, Name: "TakePayment", FQN: "b/callee.go:TakePayment",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	}}, nil, registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	emb.texts = nil
	if _, err := EmbedRun(ctx, reg, run, opts); err != nil {
		t.Fatal(err)
	}
	var caller, unrelated bool
	for _, txt := range emb.texts {
		caller = caller || strings.HasPrefix(txt, "settle")
		unrelated = unrelated || strings.HasPrefix(txt, "unrelated")
	}
	if !caller || unrelated {
		t.Fatalf("after the rename the pass embedded %q; want the caller (and the new symbol) but not the unrelated function", emb.texts)
	}
}
