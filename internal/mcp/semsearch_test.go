package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/semantic"
	"github.com/sutrakam/graphlume/pkg/model"
)

// semanticSeeded holds the symbol ids the seed wrote, by name, so a fake
// searcher can answer with them.
type semanticSeeded struct{ ids map[string]int64 }

func (s *semanticSeeded) seed(ctx context.Context, reg *registry.Registry, runID int64) {
	s.ids = map[string]int64{}
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path, text, sym string, line int) {
		f := model.File{Path: path, Language: "go", ContentHash: "h-" + path, ParseStatus: "ok"}
		id, err := w.AddFile(ctx, &f)
		if err != nil {
			panic(err)
		}
		if err := w.IndexFileText(ctx, id, path, text); err != nil {
			panic(err)
		}
		if sym == "" {
			return
		}
		sid, err := w.AddSymbol(ctx, &model.Symbol{
			FileID: id, Kind: model.KindFunction, Name: sym, FQN: path + ":" + sym,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		if err != nil {
			panic(err)
		}
		s.ids[sym] = sid
	}
	add("pay/gateway.go", "package pay\n// CapturePayment settles the amount on the card.\nfunc CapturePayment() {}\n", "CapturePayment", 3)
	add("web/banner.go", "package web\n// RenderBanner draws the spring artwork.\nfunc RenderBanner() {}\n", "RenderBanner", 3)
	add("docs/cards.md", "Notes about the card on file.\n", "", 0)
	_ = w.Flush(ctx)
	_ = w.Close()
}

// namedSemantic answers with fixed symbols, best first.
type namedSemantic struct {
	seeded *semanticSeeded
	names  []string
	err    error
	calls  *int
}

func (n namedSemantic) SemanticSearch(_ context.Context, _ int64, _ string, k int) ([]devctx.SemanticHit, error) {
	if n.calls != nil {
		*n.calls++
	}
	if n.err != nil {
		return nil, n.err
	}
	var out []devctx.SemanticHit
	for i, name := range n.names {
		if i == k {
			break
		}
		out = append(out, devctx.SemanticHit{SymbolID: n.seeded.ids[name], Rank: i + 1, Score: int64(100 - i)})
	}
	return out, nil
}

func withSemantic(s devctx.SemanticSearcher) fullOption { return func(d *Deps) { d.Semantic = s } }

func TestSearchModeWithoutSemanticIsLexical(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seeded.seed)
	for _, mode := range []string{"", "lexical", "hybrid", "semantic"} {
		text, res := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": mode})
		if res.IsError {
			t.Fatalf("mode %q failed:\n%s", mode, text)
		}
		if !strings.Contains(text, "- file  pay/gateway.go") || strings.Contains(text, "discovery_mode") {
			t.Errorf("mode %q without semantic search is not the lexical answer:\n%s", mode, text)
		}
		asked := mode == "hybrid" || mode == "semantic"
		if got := strings.Contains(text, "graphlume semantic enable"); got != asked {
			t.Errorf("mode %q: note naming the human step present=%v, want %v:\n%s", mode, got, asked, text)
		}
	}
	text, res := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": "vector"})
	if !res.IsError || !strings.Contains(text, "invalid_argument") {
		t.Errorf("an unknown mode was accepted:\n%s", text)
	}
}

func TestSearchSemanticModeIsDiscoveryNotConfidence(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seeded.seed, withSemantic(namedSemantic{seeded: seeded, names: []string{"RenderBanner", "CapturePayment"}}))
	text, res := answer(t, fs.sess, "search", map[string]any{"query": "draw the campaign art", "mode": "semantic"})
	if res.IsError {
		t.Fatalf("semantic search failed:\n%s", text)
	}
	banner := strings.Index(text, "- function RenderBanner  web/banner.go:3  [discovery_mode=semantic_seed]")
	capture := strings.Index(text, "- function CapturePayment  pay/gateway.go:3  [discovery_mode=semantic_seed]")
	if banner < 0 || capture < 0 || banner > capture {
		t.Fatalf("semantic results are not the symbols in rank order, tagged:\n%s", text)
	}
	if strings.Contains(text, "confidence=") {
		t.Errorf("a semantic result carries a confidence:\n%s", text)
	}
	var structured struct {
		Items []Item `json:"items"`
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &structured); err != nil {
		t.Fatal(err)
	}
	for _, it := range structured.Items {
		if it.Confidence != "" || it.DiscoveryMode != devctx.DiscoveryModeSemanticSeed {
			t.Errorf("structured item %+v: want discovery_mode only", it)
		}
	}
}

func TestSearchHybridFusesTextAndMeaning(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seeded.seed, withSemantic(namedSemantic{seeded: seeded, names: []string{"RenderBanner", "CapturePayment"}}))
	// Hybrid is the default with semantic search on.
	text, res := answer(t, fs.sess, "search", map[string]any{"query": "card"})
	if res.IsError {
		t.Fatalf("hybrid search failed:\n%s", text)
	}
	rows := regexp.MustCompile(`(?m)^- file .*$`).FindAllString(text, -1)
	if len(rows) != 3 {
		t.Fatalf("want 3 files (two by text, one by meaning only), got %d:\n%s", len(rows), text)
	}
	if !strings.Contains(rows[0], "pay/gateway.go") || !strings.Contains(rows[0], "also near the query by meaning") {
		t.Errorf("the file found by text and by meaning is not first: %q", rows[0])
	}
	for _, r := range rows {
		semOnly := strings.Contains(r, "web/banner.go")
		if got := strings.Contains(r, "[discovery_mode=semantic_seed]"); got != semOnly {
			t.Errorf("row %q: tagged=%v, want %v (only a file found by meaning alone is tagged)", r, got, semOnly)
		}
	}
	if strings.Contains(text, "confidence=") {
		t.Errorf("hybrid results carry a confidence:\n%s", text)
	}
	// Forced lexical with semantic on is the plain answer.
	lex, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": "lexical"})
	if strings.Contains(lex, "banner.go") || strings.Contains(lex, "discovery_mode") {
		t.Errorf("mode lexical used the semantic list:\n%s", lex)
	}
}

func TestSearchFallsBackToLexicalWhenSemanticCannotAnswer(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	failing := namedSemantic{seeded: seeded, err: fmt.Errorf("%w: the vectors were made by another model", devctx.ErrSemanticUnavailable)}
	fs := newFullServer(t, seeded.seed, withSemantic(failing))
	for _, mode := range []string{"", "semantic"} {
		text, res := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": mode})
		if res.IsError {
			t.Fatalf("mode %q: a semantic failure failed the search:\n%s", mode, text)
		}
		if !strings.Contains(text, "- file  pay/gateway.go") || !strings.Contains(text, "another model") {
			t.Errorf("mode %q: not the lexical answer with one note:\n%s", mode, text)
		}
		if n := strings.Count(text, "Semantic search could not answer"); n != 1 {
			t.Errorf("mode %q: %d diagnostics, want 1", mode, n)
		}
	}
}

func TestSearchHybridDeterministicUnderRepeats(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seeded.seed, withSemantic(namedSemantic{seeded: seeded, names: []string{"CapturePayment", "RenderBanner"}}))
	first, _ := answer(t, fs.sess, "search", map[string]any{"query": "card artwork"})
	for i := 0; i < 50; i++ {
		again, _ := answer(t, fs.sess, "search", map[string]any{"query": "card artwork"})
		if withoutStanding(again) != withoutStanding(first) {
			t.Fatalf("run %d differs:\n%s\n---\n%s", i, first, again)
		}
	}
}

// TestNoMCPToolCanEnableSemantic walks every registered tool on every
// profile: none is named for enabling, consenting or downloading, and none
// takes an argument that could.
func TestNoMCPToolCanEnableSemantic(t *testing.T) {
	parallelTest(t)
	forbidden := regexp.MustCompile(`(?i)enable|consent|download|fetch|install|model|semantic`)
	fs := newFullServer(t, seedChain, withEstate(newFakeEstate()), withReports(&fakeReports{}))
	res, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) == 0 {
		t.Fatal("no tools registered")
	}
	for _, tool := range res.Tools {
		if forbidden.MatchString(tool.Name) {
			t.Errorf("tool %q is named for enabling or fetching semantic search", tool.Name)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for arg := range schema.Properties {
			if forbidden.MatchString(arg) {
				t.Errorf("tool %q takes argument %q", tool.Name, arg)
			}
		}
	}
	if fs.srv.deps.Semantic != nil {
		t.Fatal("a server built without semantic search has it")
	}
}

// TestSearchCapsTheQueryInEveryMode: a 100 KB query is cut to
// maxSearchQueryBytes before it reaches the full-text engine, in lexical and
// hybrid mode as in semantic, and the answer says so. Uncapped, the
// engine's cost grew faster than the query: 100 KB took about a second, and
// 34 s under -race.
func TestSearchCapsTheQueryInEveryMode(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	fs := newFullServer(t, seeded.seed, withSemantic(namedSemantic{seeded: seeded, names: []string{"CapturePayment"}}))
	var b strings.Builder
	b.WriteString("card ")
	for i := 0; b.Len() < 100<<10; i++ {
		fmt.Fprintf(&b, "filler%d ", i)
	}
	q := b.String()
	for _, mode := range []string{"lexical", "hybrid", "semantic"} {
		var text string
		var res *sdk.CallToolResult
		var took time.Duration
		// A busy machine makes one call slow, not every one.
		for range 3 {
			began := time.Now()
			text, res = answer(t, fs.sess, "search", map[string]any{"query": q, "mode": mode})
			if took = time.Since(began); took <= 10*time.Second {
				break
			}
		}
		if res.IsError {
			t.Fatalf("mode %s: a 100 KB query failed:\n%.500s", mode, text)
		}
		// Every term must match for a full-text hit, so only meaning finds
		// a file for this query.
		if mode != "lexical" && !strings.Contains(text, "pay/gateway.go") {
			t.Errorf("mode %s: the semantic list is missing:\n%.800s", mode, text)
		}
		if !strings.Contains(text, "only its first") {
			t.Errorf("mode %s: the answer does not say the query was cut:\n%.800s", mode, text)
		}
		if len(text) > 32<<10 {
			t.Errorf("mode %s: the answer is %d bytes; it echoes the whole query", mode, len(text))
		}
		if took > 10*time.Second {
			t.Errorf("mode %s: a 100 KB query took %s", mode, took.Round(time.Millisecond))
		}
	}
}

func withPackSemantic(s devctx.SemanticSearcher) fullOption {
	return func(d *Deps) { d.PackSemantic = s }
}

// TestContextPacksAreLexicalUnlessOptedIn: with semantic search on, the
// search tool uses it, but context packs and prompt grounding do not ask it
// anything unless PackSemantic is set (the user config's
// semantic.experimental_context). The recall gate (plan §8) failed for the
// context pack, so that surface stays experimental.
func TestContextPacksAreLexicalUnlessOptedIn(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	var searchCalls, packCalls int
	search := namedSemantic{seeded: seeded, names: []string{"RenderBanner"}, calls: &searchCalls}
	fs := newFullServer(t, seeded.seed, withSemantic(search))
	if text, res := answer(t, fs.sess, "context", map[string]any{"task": "draw the spring campaign art"}); res.IsError {
		t.Fatalf("context failed:\n%s", text)
	} else if strings.Contains(text, "semantic_seed") {
		t.Errorf("a context pack used semantic hits without the opt-in:\n%s", text)
	}
	if searchCalls != 0 {
		t.Errorf("the context tool asked the search tool's semantic searcher %d time(s)", searchCalls)
	}

	seeded2 := &semanticSeeded{}
	pack := namedSemantic{seeded: seeded2, names: []string{"RenderBanner"}, calls: &packCalls}
	fs2 := newFullServer(t, seeded2.seed, withSemantic(pack), withPackSemantic(pack))
	if text, res := answer(t, fs2.sess, "context", map[string]any{"task": "draw the spring campaign art"}); res.IsError {
		t.Fatalf("context with the opt-in failed:\n%s", text)
	}
	if packCalls == 0 {
		t.Error("with PackSemantic set, the context tool never asked it")
	}
}

// scopedSemantic is a TestInclusiveSearcher: code answers SemanticSearch,
// tests answers IncludingTests.
type scopedSemantic struct{ code, tests namedSemantic }

func (s scopedSemantic) SemanticSearch(ctx context.Context, runID int64, q string, k int) ([]devctx.SemanticHit, error) {
	return s.code.SemanticSearch(ctx, runID, q, k)
}

func (s scopedSemantic) IncludingTests() devctx.SemanticSearcher { return s.tests }

// TestSearchSemanticModeIncludesTestFiles: hybrid search, the default, reads
// the semantic list without test files' symbols; mode semantic, which a
// caller asks for by name, reads the one with them.
func TestSearchSemanticModeIncludesTestFiles(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	var code, tests int
	sem := scopedSemantic{
		code:  namedSemantic{seeded: seeded, names: []string{"CapturePayment"}, calls: &code},
		tests: namedSemantic{seeded: seeded, names: []string{"CapturePayment"}, calls: &tests},
	}
	fs := newFullServer(t, seeded.seed, withSemantic(sem))
	for _, c := range []struct {
		mode        string
		code, tests int
	}{{"hybrid", 1, 0}, {"", 2, 0}, {"semantic", 2, 1}} {
		if text, res := answer(t, fs.sess, "search", map[string]any{"query": "settle the card", "mode": c.mode}); res.IsError {
			t.Fatalf("mode %q failed:\n%s", c.mode, text)
		}
		if code != c.code || tests != c.tests {
			t.Errorf("after mode %q: %d code-only and %d test-inclusive searches, want %d and %d",
				c.mode, code, tests, c.code, c.tests)
		}
	}
}

// TestSearchSaysDegradedWhileEmbeddingRuns: while the embedding job has not
// finished, a search answered by meaning says how far it is; once it is
// done, or for a lexical search, nothing is said. When semantic search
// could not answer because no vector is written yet and the job for this
// revision is unfinished, the lexical fallback says how far the job is and
// does not tell the caller to run `graphlume index`; when it is off, or the
// job file is of another revision, the fallback says nothing of the job.
func TestSearchSaysDegradedWhileEmbeddingRuns(t *testing.T) {
	parallelTest(t)
	seeded := &semanticSeeded{}
	meta := t.TempDir()
	job := filepath.Join(meta, semantic.JobFile)
	if err := semantic.WriteJob(job, semantic.JobProgress{RunID: 1, Total: 200, Done: 50, State: semantic.JobRunning}); err != nil {
		t.Fatal(err)
	}
	fs := newFullServer(t, seeded.seed, func(d *Deps) { d.MetaDir = meta },
		withSemantic(namedSemantic{seeded: seeded, names: []string{"CapturePayment"}}))
	for _, mode := range []string{"semantic", "hybrid"} {
		text, res := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": mode})
		if res.IsError || !strings.Contains(text, "degraded: embeddings 25% done") {
			t.Errorf("mode %s while embedding: no degraded note:\n%s", mode, text)
		}
	}
	if text, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": "lexical"}); strings.Contains(text, "degraded") {
		t.Errorf("a lexical search spoke of the embedding job:\n%s", text)
	}

	off := fmt.Errorf("%w: no model is loaded", devctx.ErrSemanticUnavailable)
	noVectors := fmt.Errorf("%w: %w", devctx.ErrSemanticUnavailable, devctx.ErrNoVectorsYet)
	fallback := func(err error) string {
		fs2 := newFullServer(t, seeded.seed, func(d *Deps) { d.MetaDir = meta },
			withSemantic(namedSemantic{seeded: seeded, err: err}))
		text, _ := answer(t, fs2.sess, "search", map[string]any{"query": "card", "mode": "semantic"})
		return text
	}
	if text := fallback(off); strings.Contains(text, "degraded") || !strings.Contains(text, "Semantic search could not answer") {
		t.Errorf("the lexical fallback (off) spoke of the embedding job or does not say why:\n%s", text)
	}
	if err := semantic.WriteJob(job, semantic.JobProgress{RunID: 1, Total: 200, State: semantic.JobPending}); err != nil {
		t.Fatal(err)
	}
	text := fallback(noVectors)
	if !strings.Contains(text, "degraded: embeddings 0% done") {
		t.Errorf("the lexical fallback while the job is pending has no degraded note:\n%s", text)
	}
	if strings.Contains(text, "graphlume index") {
		t.Errorf("the lexical fallback while the job is pending tells the caller to re-index:\n%s", text)
	}
	if err := semantic.WriteJob(job, semantic.JobProgress{RunID: 99, Total: 200, State: semantic.JobPending}); err != nil {
		t.Fatal(err)
	}
	if text := fallback(noVectors); strings.Contains(text, "degraded") || !strings.Contains(text, "graphlume index") {
		t.Errorf("a job file of another revision changed the no-vectors fallback:\n%s", text)
	}
	if err := semantic.WriteJob(job, semantic.JobProgress{RunID: 99, Total: 200, Done: 50, State: semantic.JobRunning}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"semantic", "hybrid"} {
		if text, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": mode}); strings.Contains(text, "degraded") {
			t.Errorf("mode %s: a job file of another revision reads as degraded:\n%s", mode, text)
		}
	}

	if err := semantic.WriteJob(job, semantic.JobProgress{RunID: 1, Total: 200, Done: 200, State: semantic.JobDone}); err != nil {
		t.Fatal(err)
	}
	if text, _ := answer(t, fs.sess, "search", map[string]any{"query": "card", "mode": "semantic"}); strings.Contains(text, "degraded") {
		t.Errorf("a finished job still reads as degraded:\n%s", text)
	}
}
