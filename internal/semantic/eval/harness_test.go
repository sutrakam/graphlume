package eval

import (
	stdctx "context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// The recall harness. It runs only when its environment names a built index
// and a model asset:
//
//	GRAPHLUME_EVAL_DB       a writable copy of a built .graphlume/index.db
//	GRAPHLUME_EVAL_MODEL    a glsm/1 asset; its vectors are written into the copy
//	GRAPHLUME_EVAL_QUERIES  a query set (testdata/*.json)
//	GRAPHLUME_EVAL_OUT      where the per-query results are written (JSON)
//
// It answers every query in three arms on two surfaces:
//
//	context  the context pack's items, in order (units: a class, a function)
//	         lexical  Request.Semantic nil
//	         hybrid   Request.Semantic set
//	         semantic the semantic hits alone, as symbols
//	search   the MCP search tool's files, in order
//	         lexical, hybrid, semantic  (mode)
//
// Semantic search leaves test files' symbols out of the shortlist unless
// asked (SemanticIndex.IncludingTests); each arm that reads it is measured a
// second time with them in, as <arm>+tests, which is what decided that.
//
// and records each query's recall@K and reciprocal rank. TestRecallReport
// turns a directory of these files into the gate table.

// K is the depth recall is measured at.
const K = 5

// Arm is one retrieval configuration's answers to a query set.
type Arm struct {
	Surface string           `json:"surface"`
	Arm     string           `json:"arm"`
	Scores  map[string]Score `json:"scores"`
	// Ranked keeps the top results of each query, for reading a miss.
	Ranked map[string][]string `json:"ranked,omitempty"`
}

// Run is one corpus measured with one model.
type Run struct {
	Corpus   string        `json:"corpus"`
	Model    string        `json:"model"`
	ModelSHA string        `json:"model_sha256"`
	Stats    any           `json:"embed_stats"`
	EmbedMS  int64         `json:"embed_ms"`
	Queries  []Query       `json:"queries"`
	Arms     []Arm         `json:"arms"`
	Latency  []LatencyStat `json:"latency,omitempty"`
}

// LatencyStat is one arm's per-query wall time, in microseconds.
type LatencyStat struct {
	Name string `json:"name"`
	N    int    `json:"n"`
	P50  int64  `json:"p50_us"`
	P95  int64  `json:"p95_us"`
	Max  int64  `json:"max_us"`
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path) // #nosec G304 -- the operator names the model
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// harness is an opened index with vectors from one model.
type harness struct {
	db  *store.DB
	reg *registry.Registry
	g   *graph.Graph
	run int64
	idx *devctx.SemanticIndex
	inv *mcp.Invoker
	// invTests is the search tool with test files' symbols in its hybrid
	// mode's semantic list too (mode semantic always has them).
	invTests *mcp.Invoker
	asm      *devctx.Assembler
	model    *semantic.Model
}

func openHarness(t *testing.T, ctx stdctx.Context, dbPath, modelPath string, out *Run) *harness {
	t.Helper()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	h := &harness{db: db, reg: registry.New(db)}
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&h.run); err != nil {
		t.Fatal(err)
	}
	h.model, err = semantic.Load(modelPath, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	sha := fileSHA256(t, modelPath)
	start := time.Now()
	st, err := pipeline.EmbedRun(ctx, h.reg, h.run, pipeline.EmbedOptions{
		Model: h.model, ModelSHA256: sha, MaxSymbols: config.DefaultSemanticMaxSymbols,
	})
	if err != nil {
		t.Fatal(err)
	}
	out.Model, out.ModelSHA, out.Stats, out.EmbedMS = h.model.ModelID(), sha, st, time.Since(start).Milliseconds()
	t.Logf("%s: %+v in %s", h.model.ModelID(), st, time.Since(start).Round(time.Millisecond))

	h.g = graph.New(db, graph.WithCSR())
	h.idx = devctx.NewSemanticIndex(h.reg, h.model, sha)
	h.asm = devctx.NewAssembler()
	srv, err := mcp.New(mcp.Deps{Registry: h.reg, Graph: h.g, Config: config.Defaults(), Semantic: h.idx})
	if err != nil {
		t.Fatal(err)
	}
	h.inv, err = srv.NewInvoker(ctx, "eval")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.inv.Close() })
	srvTests, err := mcp.New(mcp.Deps{Registry: h.reg, Graph: h.g, Config: config.Defaults(), Semantic: h.idx.IncludingTests()})
	if err != nil {
		t.Fatal(err)
	}
	h.invTests, err = srvTests.NewInvoker(ctx, "eval-tests")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.invTests.Close() })
	return h
}

func (h *harness) pack(t *testing.T, ctx stdctx.Context, task string, sem devctx.SemanticSearcher, tun *devctx.Tuning) []Hit {
	t.Helper()
	p, err := h.asm.Assemble(ctx, h.reg, h.g, h.run, devctx.Request{Task: task, Tuning: tun, Semantic: sem})
	if err != nil {
		t.Fatalf("context %q: %v", task, err)
	}
	out := make([]Hit, 0, len(p.Items))
	for _, it := range p.Items {
		out = append(out, Hit{Kind: it.Kind, Name: it.Name, FQN: it.FQN, Path: it.Path})
	}
	return out
}

func (h *harness) semantic(t *testing.T, ctx stdctx.Context, sem devctx.SemanticSearcher, q string, k int) []Hit {
	t.Helper()
	hits, err := sem.SemanticSearch(ctx, h.run, q, k)
	if err != nil {
		t.Fatalf("semantic %q: %v", q, err)
	}
	ids := make([]int64, len(hits))
	for i, x := range hits {
		ids[i] = x.SymbolID
	}
	syms, err := h.reg.SymbolsByIDs(ctx, h.run, ids)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]Hit, 0, len(hits))
	for _, x := range hits {
		if s, ok := syms[x.SymbolID]; ok {
			out = append(out, Hit{Kind: s.Kind, Name: s.Name, FQN: s.FQN, Path: s.FilePath})
		}
	}
	return out
}

func (h *harness) search(t *testing.T, ctx stdctx.Context, inv *mcp.Invoker, q, mode string) []string {
	t.Helper()
	args, _ := json.Marshal(map[string]any{"query": q, "mode": mode, "limit": 20})
	res, err := inv.Call(ctx, "search", args)
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	var resp struct {
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
		Notes []string `json:"notes"`
	}
	if err := json.Unmarshal(res.Structured, &resp); err != nil {
		t.Fatalf("search %q: %v (%s)", q, err, res.Text)
	}
	for _, n := range resp.Notes {
		if mode != "lexical" && strings.Contains(n, "could not answer") {
			t.Fatalf("search %q mode %s fell back: %s", q, mode, n)
		}
	}
	var seen = map[string]bool{}
	var out []string
	for _, it := range resp.Items {
		if !seen[it.Path] {
			seen[it.Path] = true
			out = append(out, it.Path)
		}
	}
	return out
}

func hitStrings(hs []Hit) []string {
	n := min(len(hs), 10)
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = hs[i].Path + "#" + hs[i].Name
	}
	return out
}

func TestRecallHarness(t *testing.T) {
	dbPath, modelPath := os.Getenv("GRAPHLUME_EVAL_DB"), os.Getenv("GRAPHLUME_EVAL_MODEL")
	setPath, outPath := os.Getenv("GRAPHLUME_EVAL_QUERIES"), os.Getenv("GRAPHLUME_EVAL_OUT")
	if dbPath == "" || modelPath == "" || setPath == "" || outPath == "" {
		t.Skip("set GRAPHLUME_EVAL_DB, GRAPHLUME_EVAL_MODEL, GRAPHLUME_EVAL_QUERIES and GRAPHLUME_EVAL_OUT to run the recall harness")
	}
	ctx := stdctx.Background()
	set, err := LoadSet(setPath)
	if err != nil {
		t.Fatal(err)
	}
	run := Run{Corpus: set.Corpus, Queries: set.Queries}
	h := openHarness(t, ctx, dbPath, modelPath, &run)

	variants := tuningVariants(os.Getenv("GRAPHLUME_EVAL_VARIANTS"))
	arms := map[string]*Arm{}
	order := []string{}
	arm := func(surface, name string) *Arm {
		key := surface + "/" + name
		if a := arms[key]; a != nil {
			return a
		}
		a := &Arm{Surface: surface, Arm: name, Scores: map[string]Score{}, Ranked: map[string][]string{}}
		arms[key] = a
		order = append(order, key)
		return a
	}
	lat := map[string][]time.Duration{}
	timed := func(name string, f func()) {
		s := time.Now()
		f()
		lat[name] = append(lat[name], time.Since(s))
	}
	withTests := h.idx.IncludingTests()
	for _, q := range set.Queries {
		var lex, hyb, sem []Hit
		timed("context/lexical", func() { lex = h.pack(t, ctx, q.Query, nil, nil) })
		timed("context/hybrid", func() { hyb = h.pack(t, ctx, q.Query, h.idx, nil) })
		timed("semantic/top50", func() { sem = h.semantic(t, ctx, h.idx, q.Query, 50) })
		hybTests := h.pack(t, ctx, q.Query, withTests, nil)
		semTests := h.semantic(t, ctx, withTests, q.Query, 50)
		for name, hs := range map[string][]Hit{"lexical": lex, "hybrid": hyb, "semantic": sem,
			"hybrid+tests": hybTests, "semantic+tests": semTests} {
			a := arm("context", name)
			a.Scores[q.ID] = ScoreSymbols(q, hs, K)
			a.Ranked[q.ID] = hitStrings(hs)
		}
		// Post-hoc fusion of a pack's order with the semantic list: what a
		// rank-level hybrid would give, measured without changing the engine.
		shape := search.QueryShape(q.Query)
		for _, f := range []struct {
			name string
			pack []Hit
			w    search.Weights
		}{
			{"fuse:lexical+semantic:shape", lex, search.WeightsFor(shape, true)},
			{"fuse:lexical+semantic:equal", lex, search.Weights{search.SignalLexical: 1000, search.SignalSemantic: 1000}},
			{"fuse:lexical+semantic:lex2x", lex, search.Weights{search.SignalLexical: 1000, search.SignalSemantic: 500}},
			{"fuse:lexical+semantic:lex4x", lex, search.Weights{search.SignalLexical: 1000, search.SignalSemantic: 250}},
			{"fuse:hybrid+semantic:lex2x", hyb, search.Weights{search.SignalLexical: 1000, search.SignalSemantic: 500}},
		} {
			hs := fuseLists(f.pack, sem, f.w)
			a := arm("context", f.name)
			a.Scores[q.ID] = ScoreSymbols(q, hs, K)
			a.Ranked[q.ID] = hitStrings(hs)
		}
		for _, v := range variants {
			tun := v.tuning
			hs := h.pack(t, ctx, q.Query, h.idx, &tun)
			a := arm("context", "hybrid:"+v.name)
			a.Scores[q.ID] = ScoreSymbols(q, hs, K)
			a.Ranked[q.ID] = hitStrings(hs)
		}
		for _, mode := range []string{"lexical", "hybrid", "semantic"} {
			var files []string
			timed("search/"+mode, func() { files = h.search(t, ctx, h.inv, q.Query, mode) })
			a := arm("search", mode)
			a.Scores[q.ID] = ScoreFiles(q, files, K)
			a.Ranked[q.ID] = files[:min(len(files), 10)]
		}
		files := h.search(t, ctx, h.invTests, q.Query, "hybrid")
		a := arm("search", "hybrid+tests")
		a.Scores[q.ID] = ScoreFiles(q, files, K)
		a.Ranked[q.ID] = files[:min(len(files), 10)]
	}
	for _, key := range order {
		run.Arms = append(run.Arms, *arms[key])
	}
	names := make([]string, 0, len(lat))
	for n := range lat {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		run.Latency = append(run.Latency, latencyOf(n, lat[n]))
	}
	for _, a := range run.Arms {
		var all []Score
		for _, q := range set.Queries {
			all = append(all, a.Scores[q.ID])
		}
		s := Summarise(all)
		t.Logf("%-8s %-24s R@%d %5.1f  MRR %5.1f", a.Surface, a.Arm, K, s.RecallAt, s.MRR)
	}
	data, err := json.MarshalIndent(run, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func latencyOf(name string, ds []time.Duration) LatencyStat {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	st := LatencyStat{Name: name, N: len(s)}
	if len(s) == 0 {
		return st
	}
	st.P50 = s[len(s)/2].Microseconds()
	st.P95 = s[min(len(s)-1, (len(s)*95+99)/100-1)].Microseconds()
	st.Max = s[len(s)-1].Microseconds()
	return st
}

type variant struct {
	name   string
	tuning devctx.Tuning
}

// tuningVariants are the context-side variants the harness can measure
// besides the shipped tuning, named in GRAPHLUME_EVAL_VARIANTS (comma
// separated, "all" for every one).
func tuningVariants(spec string) []variant {
	if spec == "" {
		return nil
	}
	all := []variant{}
	mk := func(name string, f func(*devctx.Tuning)) {
		t := devctx.DefaultTuning()
		f(&t)
		all = append(all, variant{name, t})
	}
	mk("seeds0", func(t *devctx.Tuning) { t.SemanticSeeds = 0 })
	mk("seeds2", func(t *devctx.Tuning) { t.SemanticSeeds = 2 })
	mk("seeds8", func(t *devctx.Tuning) { t.SemanticSeeds = 8 })
	mk("weight0", func(t *devctx.Tuning) { t.Semantic = 0 })
	mk("weight2x", func(t *devctx.Tuning) { t.Semantic *= 2 })
	mk("weightHalf", func(t *devctx.Tuning) { t.Semantic /= 2 })
	mk("solo1", func(t *devctx.Tuning) { t.SemanticSoloRank = 1 })
	mk("solo3", func(t *devctx.Tuning) { t.SemanticSoloRank = 3 })
	mk("solo5", func(t *devctx.Tuning) { t.SemanticSoloRank = 5 })
	mk("solo3seeds8", func(t *devctx.Tuning) { t.SemanticSoloRank, t.SemanticSeeds = 3, 8 })
	if spec == "all" {
		return all
	}
	var out []variant
	for _, n := range strings.Split(spec, ",") {
		for _, v := range all {
			if v.name == strings.TrimSpace(n) {
				out = append(out, v)
			}
		}
	}
	return out
}

// fuseLists merges a pack's ranked units with ranked semantic hits by
// weighted RRF (search.Fuse). A hit that is a member of a pack unit (same
// file, the unit's name a segment of the hit's qualified name) or names the
// same symbol counts as that unit.
func fuseLists(pack, sem []Hit, w search.Weights) []Hit {
	var hits []Hit
	var cands []search.Candidate
	key := map[string]int{}
	add := func(h Hit) int {
		k := h.Path + "#" + h.Name
		if i, ok := key[k]; ok {
			return i
		}
		key[k] = len(hits)
		hits = append(hits, h)
		cands = append(cands, search.Candidate{ID: int64(len(hits)), Ranks: map[search.Signal]int{}, Path: h.Path})
		return len(hits) - 1
	}
	for i, h := range pack {
		cands[add(h)].Ranks[search.SignalLexical] = i + 1
	}
	for i, h := range sem {
		at := -1
		for j, p := range pack {
			if p.Path == h.Path && (p.Name == h.Name || hasSegment(h.FQN, p.Name)) {
				at = j
				break
			}
		}
		var idx int
		if at >= 0 {
			idx = key[pack[at].Path+"#"+pack[at].Name]
		} else {
			idx = add(h)
		}
		if _, ok := cands[idx].Ranks[search.SignalSemantic]; !ok {
			cands[idx].Ranks[search.SignalSemantic] = i + 1
		}
	}
	out := make([]Hit, 0, len(hits))
	for _, f := range search.Fuse(cands, w) {
		out = append(out, hits[f.ID-1])
	}
	return out
}

// TestQueryLatency times GRAPHLUME_EVAL_LATENCY_N (default 200) queries,
// cycled from the query sets named in GRAPHLUME_EVAL_LATENCY_QUERIES (comma
// separated), against GRAPHLUME_EVAL_DB with GRAPHLUME_EVAL_MODEL: the
// semantic query alone (as context reads it), the search tool in hybrid
// and lexical mode, and the context pack with and without semantic search.
// The first query of each arm loads what later ones reuse, and is counted.
func TestQueryLatency(t *testing.T) {
	dbPath, modelPath, sets := os.Getenv("GRAPHLUME_EVAL_DB"), os.Getenv("GRAPHLUME_EVAL_MODEL"), os.Getenv("GRAPHLUME_EVAL_LATENCY_QUERIES")
	if dbPath == "" || modelPath == "" || sets == "" {
		t.Skip("set GRAPHLUME_EVAL_DB, GRAPHLUME_EVAL_MODEL and GRAPHLUME_EVAL_LATENCY_QUERIES")
	}
	n := 200
	if v := os.Getenv("GRAPHLUME_EVAL_LATENCY_N"); v != "" {
		if _, err := fmt.Sscan(v, &n); err != nil {
			t.Fatal(err)
		}
	}
	var texts []string
	for _, p := range strings.Split(sets, ",") {
		set, err := LoadSet(strings.TrimSpace(p))
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range set.Queries {
			texts = append(texts, q.Query)
		}
	}
	ctx := stdctx.Background()
	var run Run
	h := openHarness(t, ctx, dbPath, modelPath, &run)
	lat := map[string][]time.Duration{}
	timed := func(name string, f func()) {
		s := time.Now()
		f()
		lat[name] = append(lat[name], time.Since(s))
	}
	for i := 0; i < n; i++ {
		q := texts[i%len(texts)]
		timed("semantic/k50", func() { h.semantic(t, ctx, h.idx, q, devctx.DefaultTuning().SemanticLimit) })
		timed("search/hybrid", func() { h.search(t, ctx, h.inv, q, "hybrid") })
		timed("search/semantic", func() { h.search(t, ctx, h.inv, q, "semantic") })
		timed("search/lexical", func() { h.search(t, ctx, h.inv, q, "lexical") })
		timed("context/hybrid", func() { h.pack(t, ctx, q, h.idx, nil) })
		timed("context/lexical", func() { h.pack(t, ctx, q, nil, nil) })
	}
	names := make([]string, 0, len(lat))
	for k := range lat {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		s := latencyOf(k, lat[k])
		t.Logf("%-16s n=%d p50 %.2f ms  p95 %.2f ms  max %.2f ms", k, s.N, float64(s.P50)/1000, float64(s.P95)/1000, float64(s.Max)/1000)
	}
}
