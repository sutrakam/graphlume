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
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/snapshot"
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
// It is safe for concurrent use. The bits are a snapshot.Store generation:
// when the stored vectors change, the next generation is patched from the
// published one with the files the change log names (their rows are read
// again, every other row is kept), or read whole when the log cannot name
// them. Readers arriving meanwhile are answered from the published one.
type SemanticIndex struct {
	store VectorStore
	model semantic.Embedder
	sha   string

	mu   sync.Mutex
	snap *snapshot.Store[*semGen]
	// wantCode and wantAll record which matrices queries have asked for, so
	// a generation is built with them before it is published.
	wantCode, wantAll atomic.Bool
}

// semGen is one generation of the sign bits. code holds those of the symbols
// outside test files, all those of every embedded symbol. A generation is
// published with every matrix a query has asked for already built (patched
// from its base's, or read whole), so an index never asked for test files'
// symbols holds one matrix; a matrix first asked for after its generation
// was published is built then, off the caller's request.
type semGen struct {
	// fp is the fingerprint read before the rows were, when the store has
	// one; meta is semantic_meta's generation then.
	fp   registry.Fingerprint
	meta string

	mu        sync.Mutex
	code, all *signMatrix
	// building holds the first build of a matrix asked for after the
	// generation was published: [0] code's, [1] all's.
	building [2]*matrixBuild
}

// matrixBuild is one build of a generation's matrix; done closes when m or
// err is set.
type matrixBuild struct {
	done chan struct{}
	m    *signMatrix
	err  error
}

// signMatrix is a sign-bit matrix with each row's file (nil when the store
// cannot say), so a patch can drop the rows of the files it reads again.
// Rows are in ascending id order, as a fresh read returns them.
type signMatrix struct {
	m    *semantic.BitMatrix
	file []int64
}

// fileSigns reads sign bits with each row's file, for all files (nil) or
// some; *registry.Registry implements it. A VectorStore without it, or
// without changeSource and a fingerprint, is read whole on every change.
type fileSigns interface {
	EmbeddingSignsInFiles(ctx context.Context, runID int64, fileIDs []int64) ([]registry.SignRow, error)
}

// fingerprinter reads the run's fingerprint, whose mutation sequence and
// write count key the generations.
type fingerprinter interface {
	CatalogueFingerprint(ctx context.Context, runID int64) (registry.Fingerprint, error)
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
// tests and of those outside test files without, from the generation of the
// stored vectors as they are now. It also checks that they came from this
// model.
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
	var fp registry.Fingerprint
	if f, ok := x.store.(fingerprinter); ok {
		if fp, err = f.CatalogueFingerprint(ctx, runID); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
		}
	}
	if tests {
		x.wantAll.Store(true)
	} else {
		x.wantCode.Store(true)
	}
	st := x.storeFor(runID, fp, meta["generation"])
	seq := viewSeq(fp)
	g := st.Current()
	if g == nil || g.Run != runID || g.Seq < seq {
		if g, err = st.AtDetached(ctx, runID, seq); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
		}
	}
	if g.Run != runID {
		// A newer run's generation: read this older run's bits on their own.
		g = &snapshot.Generation[*semGen]{Run: runID, Value: &semGen{fp: fp, meta: meta["generation"]}}
	}
	m, err := x.matrix(ctx, runID, g.Value, tests)
	if err != nil {
		return nil, err
	}
	return m.m, nil
}

// storeFor returns the store of the generations, starting a new one when the
// run differs from the published generation's, or when what the vectors
// are moved while the sequence did not (semantic_meta's generation or the
// fingerprint's counts): a change nothing can name, read whole.
func (x *SemanticIndex) storeFor(runID int64, fp registry.Fingerprint, meta string) *snapshot.Store[*semGen] {
	x.mu.Lock()
	defer x.mu.Unlock()
	reset := x.snap == nil
	if !reset {
		if g := x.snap.Current(); g != nil && (g.Run != runID ||
			(viewSeq(g.Value.fp) == viewSeq(fp) && (g.Value.fp != fp || g.Value.meta != meta))) {
			reset = true
		}
	}
	if reset {
		x.snap = snapshot.New[*semGen](&semSource{x: x})
	}
	return x.snap
}

// current returns the published generation, or nil.
func (x *SemanticIndex) current() *snapshot.Generation[*semGen] {
	x.mu.Lock()
	st := x.snap
	x.mu.Unlock()
	if st == nil {
		return nil
	}
	return st.Current()
}

// matrix returns g's matrix. One not built yet (first asked for after g was
// published) is read under a context the caller's cancellation does not
// reach, as snapshot.Store.AtDetached builds generations: readers asking
// meanwhile wait for that one read, a reader that gives up returns and
// leaves it running, and a failed read is tried again by the next reader.
func (x *SemanticIndex) matrix(ctx context.Context, runID int64, g *semGen, tests bool) (*signMatrix, error) {
	slot, i := &g.code, 0
	if tests {
		slot, i = &g.all, 1
	}
	g.mu.Lock()
	if m := *slot; m != nil {
		g.mu.Unlock()
		return m, nil
	}
	b := g.building[i]
	if b == nil {
		b = &matrixBuild{done: make(chan struct{})}
		g.building[i] = b
		bctx := context.WithoutCancel(ctx)
		go func() {
			defer close(b.done)
			defer func() {
				if p := recover(); p != nil {
					b.err = fmt.Errorf("%w: building the sign bits panicked: %v", ErrSemanticUnavailable, p)
				}
				g.mu.Lock()
				if b.err == nil {
					*slot = b.m
				}
				g.building[i] = nil
				g.mu.Unlock()
			}()
			b.m, b.err = x.load(bctx, runID, tests)
		}()
	}
	g.mu.Unlock()
	select {
	case <-b.done:
		return b.m, b.err
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, ctx.Err())
	}
}

// fill reads whole every matrix queries have asked for that g lacks. It runs
// inside a generation's build, before g is published.
func (s *semSource) fill(ctx context.Context, run int64, g *semGen) error {
	if g.code == nil && s.x.wantCode.Load() {
		m, err := s.x.load(ctx, run, false)
		if err != nil {
			return err
		}
		g.code = m
	}
	if g.all == nil && s.x.wantAll.Load() {
		m, err := s.x.load(ctx, run, true)
		if err != nil {
			return err
		}
		g.all = m
	}
	return nil
}

// load reads the run's sign bits into the matrix of symbols outside test
// files, or with tests into the one of every embedded symbol.
func (x *SemanticIndex) load(ctx context.Context, runID int64, tests bool) (*signMatrix, error) {
	if fs, ok := x.store.(fileSigns); ok {
		rows, err := fs.EmbeddingSignsInFiles(ctx, runID, nil)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
		}
		out := &signMatrix{m: semantic.NewBitMatrix(x.model.Dim()), file: make([]int64, 0, len(rows))}
		x.addRows(out, rows, tests, map[string]bool{})
		return out, nil
	}
	ids, signs, paths, err := x.store.EmbeddingSigns(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSemanticUnavailable, err)
	}
	out := &signMatrix{m: semantic.NewBitMatrix(x.model.Dim())}
	want := (x.model.Dim() + 7) / 8
	testPath := map[string]bool{}
	for i, id := range ids {
		if len(signs[i]) != want || (!tests && isTestPath(testPath, paths[i])) {
			continue
		}
		out.m.Add(id, signs[i])
	}
	return out, nil
}

// addRows adds the rows a matrix holds (of this model's width, and outside
// test files unless tests) to m, in the given order.
func (x *SemanticIndex) addRows(m *signMatrix, rows []registry.SignRow, tests bool, testPath map[string]bool) {
	want := (x.model.Dim() + 7) / 8
	for _, r := range rows {
		if len(r.Bits) != want || (!tests && isTestPath(testPath, r.Path)) {
			continue
		}
		m.m.Add(r.SymbolID, r.Bits)
		m.file = append(m.file, r.FileID)
	}
}

// isTestPath is capability.IsTestPath, decided once per path.
func isTestPath(seen map[string]bool, path string) bool {
	isTest, ok := seen[path]
	if !ok {
		isTest = capability.IsTestPath(path)
		seen[path] = isTest
	}
	return isTest
}

// patch returns base with the rows of the changed files replaced by fresh,
// the rows those files hold now (in id order), keeping id order.
func (x *SemanticIndex) patch(base *signMatrix, changed map[int64]bool, fresh []registry.SignRow, tests bool) *signMatrix {
	add := &signMatrix{m: semantic.NewBitMatrix(x.model.Dim())}
	x.addRows(add, fresh, tests, map[string]bool{})
	out := &signMatrix{m: semantic.NewBitMatrix(x.model.Dim()), file: make([]int64, 0, base.m.Len()+add.m.Len())}
	i, j := 0, 0
	for i < base.m.Len() || j < add.m.Len() {
		if i < base.m.Len() && changed[base.file[i]] {
			i++
			continue
		}
		if j >= add.m.Len() || (i < base.m.Len() && base.m.ID(i) < add.m.ID(j)) {
			out.m.AddRow(base.m.ID(i), base.m.Row(i))
			out.file = append(out.file, base.file[i])
			i++
			continue
		}
		out.m.AddRow(add.m.ID(j), add.m.Row(j))
		out.file = append(out.file, add.file[j])
		j++
	}
	return out
}

// semSource builds the generations of one SemanticIndex.
type semSource struct {
	x *SemanticIndex
	// next is the fingerprint and meta ChangedSince read before the change
	// log, for the generation Patch builds; builds are serialised.
	next     registry.Fingerprint
	nextMeta string
}

var _ snapshot.BaseChanger[*semGen] = (*semSource)(nil)

// position reads the fingerprint and meta generation a new generation is
// stamped with, before any of its rows are read.
func (s *semSource) position(ctx context.Context, run int64) (registry.Fingerprint, string, error) {
	var fp registry.Fingerprint
	if f, ok := s.x.store.(fingerprinter); ok {
		var err error
		if fp, err = f.CatalogueFingerprint(ctx, run); err != nil {
			return fp, "", err
		}
	}
	meta, err := s.x.store.SemanticMeta(ctx)
	if err != nil {
		return fp, "", err
	}
	return fp, meta["generation"], nil
}

// Load reads a generation whole, with every matrix queries have asked for
// built before it is published.
func (s *semSource) Load(ctx context.Context, run, _ int64) (*semGen, error) {
	fp, meta, err := s.position(ctx, run)
	if err != nil {
		return nil, err
	}
	g := &semGen{fp: fp, meta: meta}
	if err := s.fill(ctx, run, g); err != nil {
		return nil, err
	}
	return g, nil
}

// Changed is not used: ChangedSince names the changes from the base value.
func (s *semSource) Changed(context.Context, int64, int64) ([]int64, bool, error) {
	return nil, false, nil
}

// ChangedSince names the files whose vectors or symbols were written since
// base's rows were read, when the store keeps a change log and reads sign
// bits by file.
func (s *semSource) ChangedSince(ctx context.Context, base *semGen, run int64) ([]int64, bool, error) {
	cs, ok := s.x.store.(changeSource)
	_, byFile := s.x.store.(fileSigns)
	_, hasFP := s.x.store.(fingerprinter)
	if !ok || !byFile || !hasFP {
		return nil, false, nil
	}
	fp, meta, err := s.position(ctx, run)
	if err != nil {
		return nil, false, err
	}
	s.next, s.nextMeta = fp, meta
	return cs.ChangedFilesSince(ctx, run, base.fp.MutationSeq)
}

// Patch carries base's built matrices forward with the changed files' rows
// read again; a matrix asked for that base lacks, or whose rows have no
// files, is read whole. The generation is complete when it is returned.
func (s *semSource) Patch(ctx context.Context, base *semGen, run int64, files []int64) (*semGen, error) {
	next, err := s.patched(ctx, base, run, files)
	if err != nil {
		return nil, err
	}
	if err := s.fill(ctx, run, next); err != nil {
		return nil, err
	}
	return next, nil
}

// patched is base's built matrices patched with files, leaving to fill those
// base lacks or cannot patch.
func (s *semSource) patched(ctx context.Context, base *semGen, run int64, files []int64) (*semGen, error) {
	next := &semGen{fp: s.next, meta: s.nextMeta}
	base.mu.Lock()
	code, all := base.code, base.all
	base.mu.Unlock()
	if code == nil && all == nil {
		return next, nil
	}
	if len(files) == 0 {
		// The sequence moved and no vector or symbol the matrices read did.
		next.code, next.all = code, all
		return next, nil
	}
	if (code != nil && code.file == nil) || (all != nil && all.file == nil) {
		// Rows without their files cannot be patched: read whole by fill.
		return next, nil
	}
	fresh, err := s.x.store.(fileSigns).EmbeddingSignsInFiles(ctx, run, files)
	if err != nil {
		return nil, err
	}
	changed := make(map[int64]bool, len(files))
	for _, f := range files {
		changed[f] = true
	}
	if code != nil {
		next.code = s.x.patch(code, changed, fresh, false)
	}
	if all != nil {
		next.all = s.x.patch(all, changed, fresh, true)
	}
	return next, nil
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
