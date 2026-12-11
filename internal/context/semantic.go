package context

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// Semantic search: symbols whose embedded text is close to the task's.
//
// A semantic hit is a DISCOVERY MODE. It says "the words of this symbol are
// near the words of the task", which is a reason to look and never a fact
// about the code: it carries no confidence, raises none, and a pack item
// found only this way is tagged discovery_mode=semantic_seed.

// DiscoveryModeSemanticSeed tags an item found only by semantic search.
const DiscoveryModeSemanticSeed = "semantic_seed"

// Shortlist bounds: the Hamming scan keeps at least shortlistMin and at most
// shortlistMax vectors for the int8 re-rank.
const (
	shortlistMin = 200
	shortlistMax = 1000
	// shortlistPerSymbols grows the shortlist by one per this many symbols, so
	// 300k symbols reach the cap.
	shortlistPerSymbols = 300
)

// shortlistSize is how many vectors the Hamming scan keeps for the int8
// re-rank: it scales with the corpus size n and with k (at least 8k), clamped
// to 200..1000. It depends only on n and k, so it is deterministic.
func shortlistSize(n, k int) int {
	s := n / shortlistPerSymbols
	if k > 0 && 8*k > s {
		s = 8 * k
	}
	return min(max(s, shortlistMin), shortlistMax)
}

// maxSemanticQueryBytes caps the query text before it is embedded. The model
// reads at most a few hundred tokens; a 100 KB query is cut, not refused.
const maxSemanticQueryBytes = 4096

// ErrSemanticUnavailable wraps every reason semantic search cannot answer:
// no vectors, vectors from another model, a store error. Callers fail open on
// it: lexical results, and one note.
var ErrSemanticUnavailable = errors.New("semantic search unavailable")

// ErrNoVectorsYet is the ErrSemanticUnavailable reason when the index holds
// no vector at all: never embedded, or an embedding job still pending.
var ErrNoVectorsYet = errors.New("the index holds no vectors yet; run `graphlume index`")

// SemanticHit is one semantic match, best first. Score is the integer
// re-rank score: comparable within one query only.
type SemanticHit struct {
	SymbolID int64
	Rank     int
	Score    int64
}

// SemanticSearcher is the port the engine reads semantic hits through.
// Nil means semantic search is off.
type SemanticSearcher interface {
	SemanticSearch(ctx context.Context, runID int64, query string, k int) ([]SemanticHit, error)
}

// TestInclusiveSearcher is a SemanticSearcher whose SemanticSearch leaves out
// the symbols of test files, and which can rank them too when a caller asks
// for that by name (the search tool's mode semantic).
type TestInclusiveSearcher interface {
	SemanticSearcher
	// IncludingTests is the same searcher over every embedded symbol.
	IncludingTests() SemanticSearcher
}

// VectorStore is what SemanticIndex reads; *registry.Registry implements it.
type VectorStore interface {
	SemanticMeta(ctx context.Context) (map[string]string, error)
	EmbeddingSigns(ctx context.Context, runID int64) ([]int64, [][]byte, []string, error)
	Embeddings(ctx context.Context, runID int64, ids []int64) (map[int64]registry.StoredEmbedding, error)
}

var _ VectorStore = (*registry.Registry)(nil)

// SemanticIndex answers semantic queries over one index's stored vectors with
// one loaded model. It holds the sign bits of the run in memory (dim/8 bytes
// a symbol) and reads the int8 vectors of the shortlist only, so a 300,000
// symbol index costs about 10 MB, not 90.
//
// SemanticSearch ranks the symbols outside test files (capability.IsTestPath),
// unless the query asks for tests (AsksForTests), so the shortlist holds code
// a task can change rather than the tests that call it. In the recall harness
// that raised hybrid search's recall@5 on GraphLume (52.5 to 57.5) and on
// the private corpus (39.0 to 47.5) and left the payment fixture's at 87.5.
// IncludingTests ranks every embedded symbol: the search tool's mode
// semantic, and context packs, which lost one answer without them.
//
// It is safe for concurrent use; the bits are reloaded when the run or the
// vectors' generation changes.
type SemanticIndex struct {
	store VectorStore
	model semantic.Embedder
	sha   string

	mu    sync.Mutex
	run   int64
	gen   string
	ready bool
	// code holds the sign bits of the symbols outside test files, all those
	// of every embedded symbol.
	code, all *semantic.BitMatrix
}

var _ TestInclusiveSearcher = (*SemanticIndex)(nil)

// IncludingTests is x over every embedded symbol, test files' included.
func (x *SemanticIndex) IncludingTests() SemanticSearcher { return withTests{x} }

type withTests struct{ x *SemanticIndex }

func (w withTests) SemanticSearch(ctx context.Context, runID int64, query string, k int) ([]SemanticHit, error) {
	return w.x.search(ctx, runID, query, k, true)
}

// NewSemanticIndex returns an index over store answering with model, whose
// asset has the given SHA-256.
func NewSemanticIndex(store VectorStore, model semantic.Embedder, modelSHA256 string) *SemanticIndex {
	return &SemanticIndex{store: store, model: model, sha: modelSHA256}
}

// SemanticSearch returns up to k symbols of runID nearest to query.
//
//  1. Embed the query, with identifiers split into words as symbol text is.
//  2. Shortlist the shortlistSize nearest by Hamming distance on the sign
//     bits, ties by ascending symbol id.
//  3. Re-rank the shortlist by the int8 dot product, accumulated as an
//     integer and scaled by each row's fixed-point norm, ties by ascending
//     symbol id.
//
// An empty query (stop words, punctuation) has no hits and no error.
// Symbols in test files are left out unless the query asks for tests
// (AsksForTests); see IncludingTests.
func (x *SemanticIndex) SemanticSearch(ctx context.Context, runID int64, query string, k int) ([]SemanticHit, error) {
	return x.search(ctx, runID, query, k, false)
}

func (x *SemanticIndex) search(ctx context.Context, runID int64, query string, k int, tests bool) ([]SemanticHit, error) {
	if x == nil || x.model == nil || x.store == nil {
		return nil, fmt.Errorf("%w: no model is loaded", ErrSemanticUnavailable)
	}
	text := SemanticQueryText(query)
	tests = tests || AsksForTests(text)
	if k <= 0 || ParseTask(text).Empty() {
		// Stop words or punctuation only: nothing a symbol could be near.
		return nil, nil
	}
	bits, err := x.signs(ctx, runID, tests)
	if err != nil {
		return nil, err
	}
	q := x.model.Embed(text)
	if q.Tokens == 0 || bits.Len() == 0 {
		return nil, nil
	}
	short := bits.Shortlist(q.Bits, shortlistSize(bits.Len(), k))
	ids := make([]int64, len(short))
	for i, c := range short {
		ids[i] = c.ID
	}
	rows, err := x.store.Embeddings(ctx, runID, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
	}
	hits := make([]SemanticHit, 0, len(short))
	qv := q.Q
	row := make([]int8, len(qv))
	for _, c := range short {
		e, ok := rows[c.ID]
		if !ok || len(e.Q) != len(qv) {
			continue // deleted since the bits were read, or not this model's shape
		}
		for i, b := range e.Q {
			row[i] = int8(b) // #nosec G115 -- reinterpreting the stored two's-complement byte
		}
		dot := int64(semantic.DotInt8(qv, row))
		hits = append(hits, SemanticHit{SymbolID: c.ID, Score: dot * fixedScale(e.Scale)})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].SymbolID < hits[j].SymbolID
	})
	if len(hits) > k {
		hits = hits[:k]
	}
	for i := range hits {
		hits[i].Rank = i + 1
	}
	return hits, nil
}

// fixedScale is a row's dequantisation factor as an integer (scale · 2^30,
// rounded), so the re-rank compares integers. A float score would be the
// same on every machine only if no compiler fused its arithmetic; this is.
func fixedScale(s float64) int64 {
	if s <= 0 || math.IsNaN(s) || math.IsInf(s, 0) {
		return 0
	}
	return int64(math.Round(s * (1 << 30)))
}

// signs returns the run's sign-bit matrix, of every embedded symbol with
// tests and of those outside test files without, reloading it when the
// stored vectors changed. It also checks that they came from this model.
func (x *SemanticIndex) signs(ctx context.Context, runID int64, tests bool) (*semantic.BitMatrix, error) {
	meta, err := x.store.SemanticMeta(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
	}
	if len(meta) == 0 {
		return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, ErrNoVectorsYet)
	}
	if meta["model_id"] != x.model.ModelID() || meta["model_sha256"] != x.sha || meta["dim"] != strconv.Itoa(x.model.Dim()) {
		return nil, fmt.Errorf("%w: the index's vectors were made by %s (dim %s), not the loaded %s (dim %d); "+
			"run `graphlume index` to re-embed", ErrSemanticUnavailable,
			orUnknown(meta["model_id"]), orUnknown(meta["dim"]), x.model.ModelID(), x.model.Dim())
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.ready || x.run != runID || x.gen != meta["generation"] {
		x.code, x.all, x.ready = nil, nil, false
	}
	if (tests && x.all == nil) || (!tests && x.code == nil) {
		if err := x.load(ctx, runID, tests); err != nil {
			return nil, err
		}
		x.run, x.gen, x.ready = runID, meta["generation"], true
	}
	if tests {
		return x.all, nil
	}
	return x.code, nil
}

// load reads the run's sign bits into the matrix of symbols outside test
// files, or with tests into the one of every embedded symbol. Only the one a
// query asks for is built, so an index that is never asked for test files'
// symbols holds one matrix.
func (x *SemanticIndex) load(ctx context.Context, runID int64, tests bool) error {
	ids, signs, paths, err := x.store.EmbeddingSigns(ctx, runID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
	}
	m := semantic.NewBitMatrix(x.model.Dim())
	want := (x.model.Dim() + 7) / 8
	testPath := map[string]bool{}
	for i, id := range ids {
		if len(signs[i]) != want {
			continue
		}
		if !tests {
			isTest, ok := testPath[paths[i]]
			if !ok {
				isTest = capability.IsTestPath(paths[i])
				testPath[paths[i]] = isTest
			}
			if isTest {
				continue
			}
		}
		m.Add(id, signs[i])
	}
	if tests {
		x.all = m
	} else {
		x.code = m
	}
	return nil
}

func orUnknown(s string) string {
	if s == "" {
		return "an unknown model"
	}
	return s
}

// SemanticQueryText is the text a query is embedded as: cut to
// maxSemanticQueryBytes on a character boundary, with every identifier
// (camelCase, snake_case, pkg.Func) split into words the way symbol text is,
// so "capturePayment" and "capture payment" embed alike.
func SemanticQueryText(q string) string {
	if len(q) > maxSemanticQueryBytes {
		cut := maxSemanticQueryBytes
		for cut > 0 && !utf8.RuneStart(q[cut]) {
			cut--
		}
		q = q[:cut]
	}
	q = strings.ToValidUTF8(q, " ")
	fields := strings.Fields(q)
	for i, f := range fields {
		if parts := search.SplitIdentifier(f); len(parts) > 1 {
			fields[i] = strings.Join(parts, " ")
		}
	}
	return strings.Join(fields, " ")
}

// testWords are the words by which a query asks for tests.
var testWords = map[string]bool{"test": true, "tests": true, "testing": true, "spec": true, "specs": true}

// AsksForTests reports whether a query names tests: one of its words, with
// identifiers split as SemanticQueryText splits them (so
// "CallbackControllerTest" counts), is test, tests, testing, spec or specs.
// Such a query is answered over test files' symbols too.
func AsksForTests(query string) bool {
	for _, f := range strings.FieldsFunc(strings.ToLower(SemanticQueryText(query)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if testWords[f] {
			return true
		}
	}
	return false
}

// semanticSimilarity maps a hit's rank to (0,1]: 1 for the top hit, falling
// as reciprocal rank does (k = search.RRFK), so it weighs like the other
// normalised signals and is the same on every machine.
func semanticSimilarity(rank int) float64 {
	if rank < 1 {
		return 0
	}
	return float64(search.RRFK) / float64(search.RRFK+rank-1)
}

// addSemanticSeeds lets corroborated semantic hits root the graph walk.
//
// A semantic hit becomes a seed only with ONE task term in its own
// definition's text or its file's: the semantic signal is one corroborating
// signal, and two are needed, exactly as two distinct terms are for a
// lexical seed. That keeps the payment fixture's single-word decoy out with
// semantic search on, and it means a task sharing no word at all with the
// code still gets its semantic leads from `search`, not from a context pack
// that would be built on similarity alone.
//
// The caller's expand terms corroborate too, each as half a task term
// (TextAdmits): a hit with two of them in its file is a seed, one with one is
// not.
//
// The corroborated hits are ordered by weighted RRF of their semantic rank,
// their file's lexical rank and its expansion rank, each scaled by its
// structural multiplier (structure, from symbolStructures; a hit missing from
// it is judged by its path alone), and at most th.SemanticSeeds of them, one per
// unit, are added on top of MaxSeeds. Name and lexical seeds keep every slot
// they had, so with no hits the seed set is unchanged.
func addSemanticSeeds(cat *catalogue, task string, seeds []seed, hits []SemanticHit,
	lexical map[int64]*lexicalHit, expansion map[int64]*ExpansionMatch, ev map[int64]unitEvidence,
	structure map[int64]search.Structure, th Thresholds) []seed {
	if th.SemanticSeeds <= 0 || len(hits) == 0 {
		return seeds
	}
	seen := make(map[int64]bool, len(seeds))
	units := make(map[int64]bool, len(seeds))
	for _, s := range seeds {
		seen[s.symbolID] = true
		units[cat.unit(s.symbolID)] = true
	}

	// Each file's lexical rank: most of the task's intent first, then id.
	files := make([]*lexicalHit, 0, len(lexical))
	for _, h := range lexical {
		files = append(files, h)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].weight != files[j].weight {
			return files[i].weight > files[j].weight
		}
		return files[i].fileID < files[j].fileID
	})
	fileRank := make(map[int64]int, len(files))
	for i, h := range files {
		fileRank[h.fileID] = i + 1
	}

	terms := map[int64][]string{}
	var cands []search.Candidate
	for _, h := range hits {
		sym, ok := cat.symbols[h.SymbolID]
		if !ok || seen[h.SymbolID] {
			continue
		}
		unit := cat.unit(h.SymbolID)
		if cat.isDocUnit(h.SymbolID) || cat.isTestUnit(unit) {
			continue
		}
		var corroborating []string
		if lh := lexical[sym.FileID]; lh != nil {
			corroborating = lh.terms
		}
		if e, ok := ev[unit]; ok && len(e.hit.terms) > len(corroborating) {
			corroborating = e.hit.terms
		}
		exp := expansion[sym.FileID]
		var guessed int
		if exp != nil {
			guessed = len(exp.Terms)
		}
		if !TextAdmits(len(corroborating), guessed, true, th.MinLexicalTerms) && h.Rank > th.SemanticSoloRank {
			continue
		}
		ranks := map[search.Signal]int{search.SignalSemantic: h.Rank}
		if r := fileRank[sym.FileID]; r > 0 {
			ranks[search.SignalLexical] = r
		}
		if exp != nil {
			ranks[search.SignalAgentExpansion] = exp.Rank
		}
		p := cat.path(h.SymbolID)
		st, ok := structure[h.SymbolID]
		if !ok {
			st = search.PathStructure(p)
		}
		cands = append(cands, search.Candidate{
			ID: h.SymbolID, Ranks: ranks, Exported: sym.Exported, Path: p, Line: sym.Range.Start.Line,
			ExactName: search.ExactName(task, sym.Name),
			Beta:      search.StructuralMultiplier(st),
		})
		terms[h.SymbolID] = corroborating
	}
	added := 0
	for _, f := range search.Fuse(cands, search.WeightsFor(search.QueryShape(task), true)) {
		if added >= th.SemanticSeeds {
			break
		}
		unit := cat.unit(f.ID)
		if units[unit] {
			continue
		}
		units[unit] = true
		seeds = append(seeds, seed{symbolID: f.ID, score: th.SeedName, matched: terms[f.ID], fromSemantic: true})
		added++
	}
	return seeds
}

// fromSemantic records each hit's similarity on the unit that holds it. It
// only annotates units another stage already found (a seed, the walk, the
// unit's text or its file's): semantic similarity alone never makes a
// candidate, so it can neither admit nor crowd the exclusion list on its
// own.
func (b *builder) fromSemantic(hits []SemanticHit) {
	for _, h := range hits {
		sym, ok := b.cat.symbols[h.SymbolID]
		if !ok || b.cat.isDocUnit(h.SymbolID) {
			continue
		}
		c := b.units[b.cat.unit(h.SymbolID)]
		if c == nil || c.kind == "test" {
			continue
		}
		if s := semanticSimilarity(h.Rank); s > c.semantic {
			c.semantic, c.semanticMember, c.semanticRank = s, sym.Name, h.Rank
		}
	}
}
