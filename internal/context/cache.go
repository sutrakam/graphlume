package context

import (
	stdctx "context"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/snapshot"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// catalogueCache reuses a built catalogue across Assemble calls.
//
// WHY THIS EXISTS. Measured on a synthetic run:
//
//	10,000 symbols   catalogue 55.6 ms of 93.7 ms total   (59%)
//	94,000 symbols   catalogue dominates 1.34 s total
//
// The catalogue is derived data — two table scans plus enclosure resolution and
// index building — and it is identical for every query against the same run
// content. Rebuilding it per request means an agent asking three questions in a
// session pays for it three times, and the cost grows with the repository
// rather than with the question.
//
// WHY IT IS SAFE TO SHARE. A catalogue is immutable once built: nothing outside
// loadCatalogue writes to it, and every consumer only reads its maps. Go maps
// are safe for concurrent reads, so one instance can serve many in-flight MCP
// requests.
//
// WHY IT IS KEYED ON A FINGERPRINT AND NOT A RUN ID. A committed run is NOT
// immutable — incremental indexing updates it in place, so the same id can mean
// different content minute to minute while a developer edits. Keying on the id
// alone would serve pre-edit answers forever, which is the precise staleness
// this product exists to remove. registry.CatalogueFingerprint is checked on
// every call (its aggregates are read again only when the run's write
// position moved). Its mutation_seq and its write count (migration 0044)
// together make the generation's sequence: the count moves with every write
// to the run's symbols and files, so a writer that forgets MarkMutated still
// invalidates the catalogue. The vector write count is left out of the key:
// the catalogue reads no vectors.
//
// GENERATIONS. The catalogue is a snapshot.Store generation. After an edit
// the next one is patched from the published one with the files the change
// log names (registry.ChangedFilesSince): their rows are read again, every
// other file's are taken from the published catalogue, and the result is
// built exactly as a clean load builds it. When the log cannot name the
// changes (pruned, a bulk load, counts that moved with no write counted) the
// run is loaded whole. A reader that arrives while the next generation is
// built is answered from the published one; builds run detached from the
// request that started them.
//
// WHY THE REGISTRY IDENTITY IS PART OF THE KEY. A fingerprint describes CONTENT
// within one database; it does not identify the database. Two registries opened
// on different projects can hold runs with the same id and the same counts, and
// therefore the same fingerprint, while containing entirely different code. A
// content-only key would serve one project's catalogue for another project's
// query.
//
// This was not hypothetical: keying on content alone broke two tests
// immediately, because every test in this package builds its own in-memory
// database and several use fixtures of identical shape. The same collision
// would hit any process holding two projects open.
//
// A single store is deliberate. One server serves one index; an LRU would
// add eviction policy and bookkeeping to solve a problem nobody has.
// Switching registries simply starts a new store and loads, which is correct
// if not optimal.
type catalogueCache struct {
	// view holds the store of generations; its owner is the Registry the
	// generations came from, compared by identity: two Registry values are
	// the same store only if they are the same object.
	view fpView[*catGen]

	mu sync.Mutex
	// hits and misses are for the benchmark and for `doctor`, so the cache's
	// effectiveness is observable rather than assumed. A miss is a build,
	// patched or whole.
	hits, misses int64
}

// catGen is one generation's catalogue with the key read before its rows
// were: the change log since key.fp.MutationSeq names every file written
// after it.
type catGen struct {
	cat *catalogue
	key viewKey
}

func catKeyOf(g *catGen) viewKey { return g.key }

// catKey is the catalogue's key of a fingerprint: it reads no vectors.
func catKey(fp registry.Fingerprint) viewKey { return viewKey{fp: fp.WithoutVectors()} }

// changeSource names the files written since a mutation sequence; the
// registry's change log (registry.ChangedFilesSince). Optional: a Registry
// without it is loaded whole after every change.
type changeSource interface {
	ChangedFilesSince(ctx stdctx.Context, runID, since int64) ([]int64, bool, error)
}

// patchSource reads some files' rows, for patching.
type patchSource interface {
	FilesByIDs(ctx stdctx.Context, runID int64, ids []int64) ([]model.File, error)
	SymbolsInFiles(ctx stdctx.Context, runID int64, fileIDs []int64) ([]model.Symbol, error)
}

// current returns the published generation, or nil.
func (c *catalogueCache) current() *snapshot.Generation[*catGen] { return c.view.current() }

// get returns a catalogue for runID, building one only when the run's content
// has actually changed.
func (c *catalogueCache) get(
	ctx stdctx.Context,
	reg Registry,
	runID int64,
) (*catalogue, error) {
	fp, err := reg.CatalogueFingerprint(ctx, runID)
	if err != nil {
		// A fingerprint failure must not fail the request: fall back to
		// building fresh, which is always correct, merely slower.
		return loadCatalogue(ctx, reg, runID)
	}
	k := catKey(fp)
	st := c.view.storeFor(reg, runID, k, catKeyOf, func() snapshot.Source[*catGen] {
		return &catSource{reg: reg, c: c}
	})
	seq := k.seq()
	if g := st.Current(); g != nil && g.Run == runID && g.Seq >= seq {
		c.mu.Lock()
		c.hits++
		c.mu.Unlock()
		return g.Value.cat, nil
	}
	g, err := st.AtDetached(ctx, runID, seq)
	if err != nil {
		return nil, err
	}
	if g.Run != runID {
		// A newer run's generation: this older run is read on its own.
		return loadCatalogue(ctx, reg, runID)
	}
	return g.Value.cat, nil
}

// stats reports hit/miss counts.
func (c *catalogueCache) stats() (hits, misses int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses
}

func (c *catalogueCache) miss() {
	c.mu.Lock()
	c.misses++
	c.mu.Unlock()
}

// catSource builds the catalogue generations of one registry.
type catSource struct {
	baseChanges
	reg Registry
	c   *catalogueCache
}

var _ snapshot.BaseChanger[*catGen] = (*catSource)(nil)

// read reads the catalogue's key of run, when no reader read one.
func (s *catSource) read(ctx stdctx.Context, run int64) (viewKey, error) {
	fp, err := s.reg.CatalogueFingerprint(ctx, run)
	return catKey(fp), err
}

func (s *catSource) Load(ctx stdctx.Context, run, _ int64) (*catGen, error) {
	k, err := s.c.view.position(ctx, run, s.read)
	if err != nil {
		return nil, err
	}
	cat, err := loadCatalogue(ctx, s.reg, run)
	if err != nil {
		return nil, err
	}
	s.c.miss()
	return &catGen{cat: cat, key: k}, nil
}

// ChangedSince names the files written since base's rows were read, when the
// registry keeps a change log and can read some files' rows. Vector writes
// are not in that log: the catalogue reads no vectors.
func (s *catSource) ChangedSince(ctx stdctx.Context, base *catGen, run int64) ([]int64, bool, error) {
	cs, ok := s.reg.(changeSource)
	if _, canPatch := s.reg.(patchSource); !ok || !canPatch {
		return nil, false, nil
	}
	return s.c.view.changedSince(ctx, run, s.read, func(viewKey) ([]int64, bool, error) {
		return cs.ChangedFilesSince(ctx, run, base.key.fp.MutationSeq)
	})
}

func (s *catSource) Patch(ctx stdctx.Context, base *catGen, run int64, files []int64) (*catGen, error) {
	k := s.c.view.next
	if len(files) == 0 {
		// The sequence moved and nothing the catalogue reads changed.
		return &catGen{cat: base.cat, key: k}, nil
	}
	cat, err := patchCatalogue(ctx, s.reg, s.reg.(patchSource), base.cat, run, files)
	if err != nil {
		return nil, err
	}
	s.c.miss()
	return &catGen{cat: cat, key: k}, nil
}
