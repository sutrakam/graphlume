package cli

import (
	"bytes"
	stdctx "context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// tinyAsset is the committed 16-dimension test model, pinned the way a real
// model is, so the runtime's whole path (consent, cache, verify, load) runs
// with no download and no multi-megabyte file.
func tinyAsset(t *testing.T) ([]byte, semantic.Pin) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "semantic", "testdata", "tiny.glsm"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, semantic.Pin{
		ModelID: "tiny-test-int8", AssetName: "tiny-test-int8.glsm", Dim: 16,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)),
	}
}

type warnings struct {
	mu   sync.Mutex
	msgs []string
}

func (w *warnings) add(m string) { w.mu.Lock(); w.msgs = append(w.msgs, m); w.mu.Unlock() }
func (w *warnings) all() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.msgs...)
}

// tinyRuntime is a runtime consenting to the tiny model, with the cache dir
// given (the asset is written there when data is not nil).
func tinyRuntime(t *testing.T, data []byte, pin semantic.Pin) (*semanticRuntime, *warnings) {
	t.Helper()
	cache := t.TempDir()
	if data != nil {
		if err := os.WriteFile(filepath.Join(cache, pin.AssetName), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := &warnings{}
	rt := newSemanticRuntime(config.SemanticConsent{
		Enabled: true, Model: pin.ModelID, ConsentedSHA256: pin.SHA256, MaxSymbols: 1000,
	}, cache, w.add)
	rt.lookup = func(id string) (semantic.Pin, bool) { return pin, id == pin.ModelID }
	return rt, w
}

// TestSemanticOffWithABadCapSaysSoOnce: a semantic.max_symbols that is not
// positive turns semantic search off with one diagnostic naming it; it is
// not an error of the command.
func TestSemanticOffWithABadCapSaysSoOnce(t *testing.T) {
	data, pin := tinyAsset(t)
	for _, v := range []int{0, -1} {
		rt, w := tinyRuntime(t, data, pin)
		rt.consent.MaxSymbols = v
		for range 3 {
			if m, _ := rt.Model(); m != nil {
				t.Fatalf("max_symbols %d: a model was loaded", v)
			}
		}
		if got := w.all(); len(got) != 1 || !strings.Contains(got[0], "max_symbols is "+strconv.Itoa(v)) {
			t.Fatalf("max_symbols %d: diagnostics %q", v, got)
		}
		if rt.vectors() != nil || rt.stale(stdctx.Background(), nil, 1) {
			t.Fatalf("max_symbols %d: the runtime would still embed", v)
		}
	}
}

func TestSemanticOffWithoutConsentIsSilent(t *testing.T) {
	parallelTest(t)
	w := &warnings{}
	rt := newSemanticRuntime(config.SemanticConsent{}, t.TempDir(), w.add)
	if m, _ := rt.Model(); m != nil {
		t.Fatal("a model was loaded with no consent")
	}
	if got := w.all(); len(got) != 0 {
		t.Fatalf("no consent produced diagnostics: %q", got)
	}
}

func TestMissingModelFallsBackToLexicalWithOneDiagnostic(t *testing.T) {
	_, pin := tinyAsset(t)
	rt, w := tinyRuntime(t, nil, pin)
	for i := 0; i < 3; i++ {
		if m, _ := rt.Model(); m != nil {
			t.Fatal("a missing model loaded")
		}
	}
	reg, _ := embedFixture(t)
	if _, ok := rt.embed(stdctx.Background(), reg, 1); ok {
		t.Fatal("embed reported vectors written without a model")
	}
	got := w.all()
	if len(got) != 1 {
		t.Fatalf("want exactly one diagnostic, got %d: %q", len(got), got)
	}
	if !strings.Contains(got[0], "lexical only") || !strings.Contains(got[0], "semantic enable") {
		t.Errorf("the diagnostic does not say what happens and how to fix it: %q", got[0])
	}
}

func TestCorruptCachedModelFallsBack(t *testing.T) {
	data, pin := tinyAsset(t)
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	rt, w := tinyRuntime(t, bad, pin)
	if m, _ := rt.Model(); m != nil {
		t.Fatal("a corrupt model loaded")
	}
	rt.Model()
	got := w.all()
	if len(got) != 1 || !strings.Contains(got[0], "lexical only") {
		t.Fatalf("want one lexical-only diagnostic, got %q", got)
	}
}

// embedFixture is an in-memory index with two functions in run 1.
func embedFixture(t *testing.T) (*registry.Registry, *store.DB) {
	t.Helper()
	ctx := stdctx.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(1, 1, 'pay.go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(1, 1, 1, 'function', 'CapturePayment', 'pay.go:CapturePayment', 'high', 'source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(2, 1, 1, 'function', 'refundOrder', 'pay.go:refundOrder', 'high', 'source_code')`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	return registry.New(db), db
}

func TestConsentedModelEmbedsTheRun(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, w := tinyRuntime(t, data, pin)
	reg, _ := embedFixture(t)
	st, ok := rt.embed(stdctx.Background(), reg, 1)
	if !ok || st.Kept != 2 {
		t.Fatalf("embed = %+v, %v; want both functions", st, ok)
	}
	if got := w.all(); len(got) != 0 {
		t.Fatalf("a working model produced diagnostics: %q", got)
	}
	if rt.stale(stdctx.Background(), reg, 1) {
		t.Error("the vectors just written read as stale")
	}
	if !rt.stale(stdctx.Background(), reg, 2) {
		t.Error("vectors written for run 1 read as current for run 2")
	}
}

// runWithRuntime runs one command over a Global whose semantic runtime is rt.
func runWithRuntime(t *testing.T, rt *semanticRuntime, projectRoot string, args ...string) (string, error) {
	t.Helper()
	g := &Global{}
	g.semOnce.Do(func() { g.sem = rt })
	root := newRoot(g)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet"}, args...))
	err := root.ExecuteContext(stdctx.Background())
	return out.String(), err
}

func vectorCount(t *testing.T, root string) (int, map[string]string) {
	t.Helper()
	ctx := stdctx.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_embeddings e JOIN symbols s ON s.id = e.symbol_id
		  JOIN index_runs r ON r.id = s.index_run_id WHERE r.committed = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	meta, err := registry.New(db).SemanticMeta(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var run int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&run); err != nil {
		t.Fatal(err)
	}
	meta["committed"] = strconv.FormatInt(run, 10)
	return n, meta
}

// TestIndexWritesVectorsOnEveryWritePath: the full build embeds the staging
// run before it is published, and an incremental update embeds the replaced
// file's new symbols, both under the index lock the commands already hold.
func TestIndexWritesVectorsOnEveryWritePath(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, w := tinyRuntime(t, data, pin)
	root := isolate(t)
	src := "package main\n\nfunc capturePayment() { refund() }\n\nfunc refund() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := runWithRuntime(t, rt, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	n, meta := vectorCount(t, root)
	if n != 2 || meta["run_id"] != meta["committed"] {
		t.Fatalf("after index: %d vectors, meta run %s, committed %s; want 2 for the published run", n, meta["run_id"], meta["committed"])
	}

	src += "\nfunc settleBatch() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runWithRuntime(t, rt, root, "index"); err != nil {
		t.Fatalf("incremental index: %v\n%s", err, out)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Fatalf("after the incremental update: %d vectors, want 3", n)
	}
	if out, err := runWithRuntime(t, rt, root, "resolve"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Fatalf("after resolve: %d vectors, want 3", n)
	}
	if got := w.all(); len(got) != 0 {
		t.Fatalf("diagnostics on a working model: %q", got)
	}
}

// TestIndexWithMissingModelStillSucceeds: fail open.
func TestIndexWithMissingModelStillSucceeds(t *testing.T) {
	_, pin := tinyAsset(t)
	rt, w := tinyRuntime(t, nil, pin)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc a() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := runWithRuntime(t, rt, root, args...); err != nil {
			t.Fatalf("%v with a missing model failed: %v\n%s", args, err, out)
		}
	}
	if n, _ := vectorCount(t, root); n != 0 {
		t.Fatalf("%d vectors without a model", n)
	}
	if got := w.all(); len(got) != 1 {
		t.Fatalf("want one diagnostic across index and resolve, got %q", got)
	}
}

// TestServeAnswersSearchByMeaningWhenConsented: the tool server is built
// with semantic search when the user consented and the model is cached, and
// without it otherwise; the search tool says which.
func TestServeAnswersSearchByMeaningWhenConsented(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, _ := tinyRuntime(t, data, pin)
	root := isolate(t)
	src := "package main\n\n// capturePayment charges the card.\nfunc capturePayment() { refund() }\n\nfunc refund() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := runWithRuntime(t, rt, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	on, err := runWithRuntime(t, rt, root, "tool", "call", "search", "query=card", "mode=semantic")
	if err != nil {
		t.Fatalf("search by meaning: %v\n%s", err, on)
	}
	if !strings.Contains(on, "discovery_mode=semantic_seed") || strings.Contains(on, "semantic search is not enabled") {
		t.Errorf("the consented server did not search by meaning:\n%s", on)
	}

	off := newSemanticRuntime(config.SemanticConsent{}, t.TempDir(), nil)
	plain, err := runWithRuntime(t, off, root, "tool", "call", "search", "query=card", "mode=semantic")
	if err != nil {
		t.Fatalf("search without consent: %v\n%s", err, plain)
	}
	if strings.Contains(plain, "discovery_mode") || !strings.Contains(plain, "graphlume semantic enable") {
		t.Errorf("a server without consent searched by meaning, or did not say how to enable it:\n%s", plain)
	}
}

// TestContextPacksSeedFromSemanticOnlyWhenExperimental: with semantic search
// on, a context pack or prompt grounding gets a semantic searcher only when
// the user config sets semantic.experimental_context or the command passes
// --experimental-semantic. The recall gate (plan §8) failed for the pack.
func TestContextPacksSeedFromSemanticOnlyWhenExperimental(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, _ := tinyRuntime(t, data, pin)
	g := testGlobal(t, isolate(t))
	g.semOnce.Do(func() { g.sem = rt })
	reg := registry.New(nil)
	if g.semanticRuntime().searcher(reg) == nil {
		t.Fatal("the search tool's searcher is off with the model loaded")
	}
	if g.packSemantic(reg, false) != nil {
		t.Error("a context pack seeds from semantic search without the opt-in")
	}
	if g.packSemantic(reg, true) == nil {
		t.Error("--experimental-semantic did not turn the pack's semantic seeds on")
	}
	g.cfg.Semantic.ExperimentalContext = true
	if g.packSemantic(reg, false) == nil {
		t.Error("semantic.experimental_context did not turn the pack's semantic seeds on")
	}
}

// TestServeHandshakeDoesNotLoadModel: building the server's searcher does
// not read or decode the model; the first semantic query does.
func TestServeHandshakeDoesNotLoadModel(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, _ := tinyRuntime(t, data, pin)
	db, err := store.Open(stdctx.Background(), store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := rt.searcher(registry.New(db))
	if s == nil {
		t.Fatal("no searcher with semantic search consented")
	}
	if rt.model != nil {
		t.Fatal("the model was loaded before any query")
	}
	_, _ = s.SemanticSearch(stdctx.Background(), 1, "card", 5)
	if rt.model == nil {
		t.Fatal("the first query did not load the model")
	}
}

// TestSearcherOffWhenModelCannotLoad: with consent on but the model file
// missing, or not the pinned size, there is no searcher, so the search tool
// stays lexical by default and packs carry no semantic note, as when
// semantic search is off; the model is still not decoded at the handshake.
func TestSearcherOffWhenModelCannotLoad(t *testing.T) {
	data, pin := tinyAsset(t)
	reg := registry.New(nil)
	missing, _ := tinyRuntime(t, nil, pin)
	if s := missing.searcher(reg); s != nil {
		t.Fatal("a searcher with the model file missing")
	}
	short, _ := tinyRuntime(t, data[:len(data)-1], pin)
	if s := short.searcher(reg); s != nil {
		t.Fatal("a searcher with a model file that is not the pinned size")
	}
	ok, _ := tinyRuntime(t, data, pin)
	if ok.searcher(reg) == nil {
		t.Fatal("no searcher with the pinned model cached")
	}
	if ok.model != nil {
		t.Fatal("checking the model decoded it")
	}
}
