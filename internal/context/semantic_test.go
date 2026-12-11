package context

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// The semantic fixture: a task that shares one word ("card") with the code
// it is about and none with its names, plus a decoy that shares nothing.
var semanticTree = map[string]string{
	"pay/gateway.go": `package pay

import "example.com/shop/ledger"

// Gateway talks to the processor.
type Gateway struct{}

// CapturePayment settles an authorised amount on the customer's card.
func (g *Gateway) CapturePayment(amount int) error {
	ledger.Record(amount)
	return nil
}
`,
	"ledger/ledger.go": `package ledger

// Record books an amount.
func Record(amount int) {}
`,
	"marketing/banner.go": `package marketing

// RenderBanner draws the spring campaign artwork.
func RenderBanner() {}
`,
	"go.mod": "module example.com/shop\n\ngo 1.22\n",
}

const semanticTask = "where do we charge the card"

func semanticFixture(t testing.TB) (*registry.Registry, *graph.Graph, int64) {
	t.Helper()
	root := t.TempDir()
	for p, body := range semanticTree {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return indexFixture(t, root)
}

func symbolID(t testing.TB, reg *registry.Registry, runID int64, name string) int64 {
	t.Helper()
	hits, err := reg.FindSymbolsByName(context.Background(), runID, name, "", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("symbol %s: %v (%d hits)", name, err, len(hits))
	}
	return hits[0].ID
}

// fakeSemantic returns fixed hits, best first.
type fakeSemantic struct {
	ids []int64
	err error
}

func (f fakeSemantic) SemanticSearch(_ context.Context, _ int64, _ string, k int) ([]SemanticHit, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []SemanticHit
	for i, id := range f.ids {
		if i == k {
			break
		}
		out = append(out, SemanticHit{SymbolID: id, Rank: i + 1, Score: int64(1000 - i)})
	}
	return out, nil
}

func itemNamed(p Pack, name string) *Item {
	for i := range p.Items {
		if p.Items[i].Name == name {
			return &p.Items[i]
		}
	}
	return nil
}

func TestSemanticSeedIsDiscoveryModeNotConfidence(t *testing.T) {
	reg, g, run := semanticFixture(t)
	ctx := context.Background()

	lexical, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: semanticTask})
	if err != nil {
		t.Fatal(err)
	}
	if itemNamed(lexical, "CapturePayment") != nil {
		t.Fatal("the fixture is wrong: lexical retrieval already admits CapturePayment on one word")
	}

	capture := symbolID(t, reg, run, "CapturePayment")
	pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{
		Task: semanticTask, Semantic: fakeSemantic{ids: []int64{capture}},
	})
	if err != nil {
		t.Fatal(err)
	}
	it := itemNamed(pack, "CapturePayment")
	if it == nil {
		t.Fatalf("a semantic hit corroborated by one task term was not admitted: %+v", pack.Items)
	}
	if it.DiscoveryMode != DiscoveryModeSemanticSeed {
		t.Errorf("discovery_mode = %q, want %q", it.DiscoveryMode, DiscoveryModeSemanticSeed)
	}
	if it.Confidence != "" {
		t.Errorf("a semantic seed claims confidence %q; semantic search is a discovery mode, never a confidence", it.Confidence)
	}
	if !strings.Contains(it.Why, "semantic search") || !strings.Contains(it.Why, `"card"`) {
		t.Errorf("why does not say it was found by meaning and corroborated by the text: %q", it.Why)
	}

	// The walk radiates from the semantic seed exactly as from a lexical one,
	// and what it reaches keeps its own edge confidence, untagged.
	rec := itemNamed(pack, "Record")
	if rec == nil {
		t.Fatalf("the graph walk did not radiate from the semantic seed: %+v", pack.Items)
	}
	if rec.DiscoveryMode != "" {
		t.Errorf("a graph-reached item is tagged %q; it was found through an edge", rec.DiscoveryMode)
	}
	if !strings.Contains(rec.Why, "call graph") {
		t.Errorf("the reached item's why does not name the graph: %q", rec.Why)
	}
}

// TestSemanticAloneNeverAdmits: similarity with no task word at all is one
// signal, and one is not enough.
func TestSemanticAloneNeverAdmits(t *testing.T) {
	reg, g, run := semanticFixture(t)
	banner := symbolID(t, reg, run, "RenderBanner")
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{
		Task: semanticTask, Semantic: fakeSemantic{ids: []int64{banner}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if it := itemNamed(pack, "RenderBanner"); it != nil {
		t.Fatalf("a semantic-only hit sharing no task word was admitted: %+v", it)
	}
}

func TestSemanticNeverClaimsExact(t *testing.T) {
	reg, g, run := paymentFixture(t)
	var all []int64
	for _, name := range []string{"CallbackController", "TransactionService", "TransactionRepository", "NotificationService", "MarketingReport"} {
		all = append(all, symbolID(t, reg, run, name))
	}
	for _, task := range []string{goldenTask, "why does the notification fire twice", "payment"} {
		pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{Task: task, Semantic: fakeSemantic{ids: all}})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range pack.Items {
			if it.DiscoveryMode == DiscoveryModeSemanticSeed && it.Confidence != "" {
				t.Errorf("%q: semantic item %s has confidence %q", task, it.Name, it.Confidence)
			}
			if it.Confidence == "exact" {
				t.Errorf("%q: %s claims exact with no compiler index", task, it.Name)
			}
		}
	}
}

// TestPaymentDecoyStaysOutWithSemanticOn: the marketing decoy matches one
// task word; a semantic hit on it is one more signal, and the controller the
// task is about still ranks above it.
func TestPaymentDecoyStaysOutWithSemanticOn(t *testing.T) {
	reg, g, run := paymentFixture(t)
	decoy := symbolID(t, reg, run, "MarketingReport")
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{
		Task: goldenTask, Semantic: fakeSemantic{ids: []int64{decoy}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctrl, mkt := -1, -1
	for i, it := range pack.Items {
		switch it.Name {
		case "CallbackController":
			ctrl = i
		case "MarketingReport":
			mkt = i
		}
	}
	if ctrl < 0 {
		t.Fatalf("CallbackController left the golden pack with semantic on: %+v", pack.Items)
	}
	if mkt >= 0 && mkt < ctrl {
		t.Fatalf("the decoy outranks the controller with a semantic hit on it (%d < %d)", mkt, ctrl)
	}
}

func TestSemanticOffIsByteIdentical(t *testing.T) {
	reg, g, run := paymentFixture(t)
	ctx := context.Background()
	for _, task := range []string{goldenTask, "refactor TransactionRepository.save to use a batch update"} {
		off, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: task})
		if err != nil {
			t.Fatal(err)
		}
		empty, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: task, Semantic: fakeSemantic{}})
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(off)
		b, _ := json.Marshal(empty)
		if string(a) != string(b) {
			t.Fatalf("%q: a searcher with no hits changed the pack\n off: %s\nwith: %s", task, a, b)
		}
	}
}

func TestSemanticUnavailableIsANoteNotAnError(t *testing.T) {
	reg, g, run := paymentFixture(t)
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{
		Task: goldenTask, Semantic: fakeSemantic{err: errors.New("the vectors are stale")},
	})
	if err != nil {
		t.Fatalf("a failing semantic searcher failed the pack: %v", err)
	}
	notes := strings.Join(pack.Notes, "\n")
	if !strings.Contains(notes, "Semantic search was not used") || !strings.Contains(notes, "the vectors are stale") {
		t.Errorf("no note names the failure: %q", notes)
	}
	if len(pack.Items) == 0 {
		t.Error("the lexical pack is gone")
	}
}

// --- the real index over stored vectors ------------------------------------

func tinyModel(t testing.TB) *semantic.Model {
	t.Helper()
	m, err := semantic.Load(filepath.Join("..", "semantic", "testdata", "tiny.glsm"),
		semantic.Expect{ModelID: "tiny-test-int8", Dim: 16})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func embeddedFixture(t testing.TB) (*registry.Registry, *graph.Graph, int64, *semantic.Model) {
	t.Helper()
	reg, g, run := paymentFixture(t)
	m := tinyModel(t)
	if _, err := pipeline.EmbedRun(context.Background(), reg, run, pipeline.EmbedOptions{Model: m, ModelSHA256: "sha-tiny"}); err != nil {
		t.Fatal(err)
	}
	return reg, g, run, m
}

// shuffledStore returns the stored sign bits in a different order each time.
type shuffledStore struct {
	*registry.Registry
	rng *rand.Rand
}

func (s shuffledStore) EmbeddingSigns(ctx context.Context, runID int64) ([]int64, [][]byte, []string, error) {
	ids, bits, paths, err := s.Registry.EmbeddingSigns(ctx, runID)
	s.rng.Shuffle(len(ids), func(i, j int) {
		ids[i], ids[j] = ids[j], ids[i]
		bits[i], bits[j] = bits[j], bits[i]
		paths[i], paths[j] = paths[j], paths[i]
	})
	return ids, bits, paths, err
}

func TestSemanticIndexSearchesStoredVectors(t *testing.T) {
	reg, _, run, m := embeddedFixture(t)
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	hits, err := idx.SemanticSearch(context.Background(), run, "transaction payment callback", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("no hits over an embedded index")
	}
	for i, h := range hits {
		if h.Rank != i+1 {
			t.Fatalf("hit %d has rank %d", i, h.Rank)
		}
		if i > 0 && (h.Score > hits[i-1].Score || (h.Score == hits[i-1].Score && h.SymbolID < hits[i-1].SymbolID)) {
			t.Fatalf("hits out of order at %d: %+v", i, hits)
		}
	}
	// Only stop words or punctuation: nothing to embed, no hits, no error.
	for _, q := range []string{"the of and", "?!... ---", ""} {
		if hits, err := idx.SemanticSearch(context.Background(), run, q, 10); err != nil || len(hits) != 0 {
			t.Errorf("query %q gave %d hits, %v", q, len(hits), err)
		}
	}
	// A 100 KB query is cut, not refused.
	if _, err := idx.SemanticSearch(context.Background(), run, strings.Repeat("payment ", 13000), 10); err != nil {
		t.Errorf("a 100 KB query failed: %v", err)
	}
	if got := SemanticQueryText(strings.Repeat("é", 5000)); len(got) > maxSemanticQueryBytes {
		t.Errorf("query text is %d bytes after the cap", len(got))
	}
	if got := SemanticQueryText("fix capturePayment in http_server"); got != "fix capture payment in http server" {
		t.Errorf("identifiers not split: %q", got)
	}
}

// TestHybridFusionDeterministicUnderShuffle: the same stored vectors, read in
// 50 different orders, give the same hits and the same pack, byte for byte.
func TestHybridFusionDeterministicUnderShuffle(t *testing.T) {
	reg, g, run, m := embeddedFixture(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(11))
	var wantHits, wantPack string
	for i := 0; i < 50; i++ {
		idx := NewSemanticIndex(shuffledStore{Registry: reg, rng: rng}, m, "sha-tiny")
		hits, err := idx.SemanticSearch(ctx, run, goldenTask, 50)
		if err != nil {
			t.Fatal(err)
		}
		pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: goldenTask, Semantic: idx})
		if err != nil {
			t.Fatal(err)
		}
		h, _ := json.Marshal(hits)
		p, _ := json.Marshal(pack)
		if i == 0 {
			wantHits, wantPack = string(h), string(p)
			continue
		}
		if string(h) != wantHits {
			t.Fatalf("run %d: semantic hits depend on the order vectors were read", i)
		}
		if string(p) != wantPack {
			t.Fatalf("run %d: the fused pack depends on the order vectors were read", i)
		}
	}
}

// otherModel is the tiny model under another id or dimension.
type otherModel struct {
	semantic.Embedder
	id  string
	dim int
}

func (o otherModel) ModelID() string { return o.id }
func (o otherModel) Dim() int        { return o.dim }

func TestDimMismatchBetweenMetaAndModelFallsBack(t *testing.T) {
	reg, g, run, m := embeddedFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		idx  *SemanticIndex
	}{
		{"dimension", NewSemanticIndex(reg, otherModel{Embedder: m, id: m.ModelID(), dim: 32}, "sha-tiny")},
		{"model id", NewSemanticIndex(reg, otherModel{Embedder: m, id: "another-model", dim: 16}, "sha-tiny")},
		{"asset sha", NewSemanticIndex(reg, m, "sha-other")},
	} {
		if _, err := tc.idx.SemanticSearch(ctx, run, goldenTask, 10); !errors.Is(err, ErrSemanticUnavailable) {
			t.Errorf("%s mismatch: err = %v, want ErrSemanticUnavailable", tc.name, err)
		}
		pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: goldenTask, Semantic: tc.idx})
		if err != nil {
			t.Fatalf("%s mismatch failed the pack: %v", tc.name, err)
		}
		if !strings.Contains(strings.Join(pack.Notes, " "), "Semantic search was not used") {
			t.Errorf("%s mismatch: no note", tc.name)
		}
	}
	// No vectors at all.
	reg2, _, run2 := paymentFixture(t)
	if _, err := NewSemanticIndex(reg2, m, "sha-tiny").SemanticSearch(ctx, run2, goldenTask, 10); !errors.Is(err, ErrSemanticUnavailable) {
		t.Errorf("no vectors: err = %v", err)
	}
	var nilIdx *SemanticIndex
	if _, err := nilIdx.SemanticSearch(ctx, run, "x", 1); !errors.Is(err, ErrSemanticUnavailable) {
		t.Errorf("nil index: err = %v", err)
	}
}

func TestSemanticIndexReloadsWhenVectorsChange(t *testing.T) {
	reg, _, run, m := embeddedFixture(t)
	ctx := context.Background()
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	before, err := idx.SemanticSearch(ctx, run, goldenTask, 200)
	if err != nil {
		t.Fatal(err)
	}
	// Drop to one vector; a new pass moves the generation and the index
	// must not answer from the old bits.
	if _, err := pipeline.EmbedRun(ctx, reg, run, pipeline.EmbedOptions{Model: m, ModelSHA256: "sha-tiny", MaxSymbols: 1}); err != nil {
		t.Fatal(err)
	}
	after, err := idx.SemanticSearch(ctx, run, goldenTask, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) <= 1 || len(after) > 1 {
		t.Fatalf("before %d hits, after %d; the index did not reload", len(before), len(after))
	}
}

// TestPromptGroundingUsesSemanticSeeds: grounding builds its pack with the
// same semantic signal, and says which symbol only meaning found.
func TestPromptGroundingUsesSemanticSeeds(t *testing.T) {
	reg, g, run := semanticFixture(t)
	capture := symbolID(t, reg, run, "CapturePayment")
	opts := PromptOptions{RawPrompt: semanticTask, Enabled: true, Mode: PromptModeAlways, Timeout: 10 * time.Second}

	off, err := GroundPrompt(context.Background(), NewAssembler(), reg, g, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range off.Symbols {
		if s.Name == "CapturePayment" {
			t.Fatal("the fixture is wrong: grounding finds CapturePayment without semantic search")
		}
	}

	opts.Semantic = fakeSemantic{ids: []int64{capture}}
	on, err := GroundPrompt(context.Background(), NewAssembler(), reg, g, run, opts)
	if err != nil {
		t.Fatal(err)
	}
	var found *GroundedSymbol
	for i := range on.Symbols {
		if on.Symbols[i].Name == "CapturePayment" {
			found = &on.Symbols[i]
		}
	}
	if found == nil {
		t.Fatalf("grounding with semantic search did not ground CapturePayment: %+v", on.Symbols)
	}
	if found.DiscoveryMode != DiscoveryModeSemanticSeed || found.Confidence != "" {
		t.Errorf("grounded semantic symbol = %+v", *found)
	}
}

// TestSemanticSoloRankLetsTheTopHitSeedAlone: the eval knob. At 0 the
// two-signal rule holds (TestSemanticAloneNeverAdmits); at 1 the best hit
// seeds with no task word, tagged as found by meaning, and the second does
// not.
func TestSemanticSoloRankLetsTheTopHitSeedAlone(t *testing.T) {
	reg, g, run := semanticFixture(t)
	banner, record := symbolID(t, reg, run, "RenderBanner"), symbolID(t, reg, run, "Record")
	tun := DefaultTuning()
	tun.SemanticSoloRank = 1
	solo, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{
		Task: semanticTask, Tuning: &tun, Semantic: fakeSemantic{ids: []int64{banner, record}},
	})
	if err != nil {
		t.Fatal(err)
	}
	it := itemNamed(solo, "RenderBanner")
	if it == nil {
		t.Fatalf("the top semantic hit did not seed alone at SemanticSoloRank 1: %+v", solo.Items)
	}
	if it.DiscoveryMode != DiscoveryModeSemanticSeed || it.Confidence != "" {
		t.Errorf("a solo semantic seed is %q / %q, want semantic_seed and no confidence", it.DiscoveryMode, it.Confidence)
	}
	if itemNamed(solo, "Record") != nil && itemNamed(solo, "Record").DiscoveryMode == DiscoveryModeSemanticSeed {
		t.Errorf("the second hit seeded alone at SemanticSoloRank 1")
	}
}

// TestGroundedSemanticSeedCarriesNoConfidence: prompt grounding passes a
// semantic seed on with its discovery mode and no confidence, in the
// structured symbols and in the text block; it does not map the missing
// confidence to "low".
func TestGroundedSemanticSeedCarriesNoConfidence(t *testing.T) {
	reg, g, run := semanticFixture(t)
	capture := symbolID(t, reg, run, "CapturePayment")
	spec, err := GroundPrompt(context.Background(), NewAssembler(), reg, g, run, PromptOptions{
		RawPrompt: semanticTask, Enabled: true, Mode: PromptModeAuto,
		Semantic: fakeSemantic{ids: []int64{capture}},
		// Not a latency test; see TestPromptInjectionSanitizationAndBudget.
		Timeout: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	var found *GroundedSymbol
	for i := range spec.Symbols {
		if spec.Symbols[i].Name == "CapturePayment" {
			found = &spec.Symbols[i]
		}
	}
	if found == nil {
		t.Fatalf("the semantic seed is not grounded: %+v", spec.Symbols)
	}
	if found.DiscoveryMode != DiscoveryModeSemanticSeed || found.Confidence != "" {
		t.Errorf("grounded semantic seed = %+v, want discovery_mode only", *found)
	}
	line := groundedCandidateLine(*found)
	if strings.Contains(line, "confidence") || !strings.Contains(line, "discovery_mode=semantic_seed") {
		t.Errorf("grounded line %q", line)
	}
	if got := groundedCandidateLine(GroundedSymbol{Name: "A", File: "a.go", StartLine: 3, Confidence: "high"}); got != "candidate: A (a.go:3, confidence=high)" {
		t.Errorf("a related symbol's line changed: %q", got)
	}
}

// TestSemanticSearchLeavesOutTestFilesUnlessAsked: semantic search ranks the
// symbols outside test files, so the shortlist holds code a task can change;
// a query that names tests, or a caller that asks by name (IncludingTests),
// ranks test files' symbols too.
func TestSemanticSearchLeavesOutTestFilesUnlessAsked(t *testing.T) {
	ctx := context.Background()
	reg, _, run, m := embeddedFixture(t)
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	inTests := func(s SemanticSearcher, q string) (tests, code int) {
		t.Helper()
		hits, err := s.SemanticSearch(ctx, run, q, 200)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, len(hits))
		for i, h := range hits {
			ids[i] = h.SymbolID
		}
		syms, err := reg.SymbolsByIDs(ctx, run, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range syms {
			if capability.IsTestPath(s.FilePath) {
				tests++
			} else {
				code++
			}
		}
		return tests, code
	}
	const q = "transaction callback handled successfully"
	if tests, code := inTests(idx, q); tests != 0 || code == 0 {
		t.Errorf("the default search ranked %d test-file symbols and %d others; want none of the first", tests, code)
	}
	if tests, _ := inTests(idx.IncludingTests(), q); tests == 0 {
		t.Error("IncludingTests ranked no test-file symbol")
	}
	if tests, _ := inTests(idx, "test that the "+q); tests == 0 {
		t.Error("a query that asks for tests ranked no test-file symbol")
	}
	if tests, code := inTests(idx, q); tests != 0 || code == 0 {
		t.Errorf("after a query with tests, the default search ranked %d test-file symbols", tests)
	}

	for query, want := range map[string]bool{
		"CallbackControllerTest returnsOk": true, "regression tests for refunds": true,
		"spec for the ledger": true, "testing the retry": true,
		"latest contest results": false, "attest the payment": false, "capture a payment": false,
	} {
		if got := AsksForTests(query); got != want {
			t.Errorf("AsksForTests(%q) = %v, want %v", query, got, want)
		}
	}
}

// scopedFake is a TestInclusiveSearcher that counts which scope was read.
type scopedFake struct{ code, tests *int }

func (s scopedFake) SemanticSearch(context.Context, int64, string, int) ([]SemanticHit, error) {
	*s.code++
	return nil, nil
}

func (s scopedFake) IncludingTests() SemanticSearcher { return countingTests{s.tests} }

type countingTests struct{ n *int }

func (c countingTests) SemanticSearch(context.Context, int64, string, int) ([]SemanticHit, error) {
	*c.n++
	return nil, nil
}

// TestPackReadsTestFilesSemanticHits: a context pack reads the semantic list
// with test files' symbols in it, which the recall harness kept.
func TestPackReadsTestFilesSemanticHits(t *testing.T) {
	reg, g, run := paymentFixture(t)
	var code, tests int
	if _, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{
		Task: goldenTask, Semantic: scopedFake{code: &code, tests: &tests},
	}); err != nil {
		t.Fatal(err)
	}
	if code != 0 || tests != 1 {
		t.Fatalf("the pack read %d code-only and %d test-inclusive semantic lists, want 0 and 1", code, tests)
	}
}
