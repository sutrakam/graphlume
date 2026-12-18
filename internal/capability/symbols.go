package capability

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/symarena"
)

// Symbol is the hydrated view of a symbol a capability report needs.
//
// Same fields as registry.SymbolIndexEntry, restated here so the capability
// layer's public types do not leak the registry's resolution-time vocabulary
// into MCP output. It is deliberately narrow for the same reason the registry's
// is: the whole table is held in memory, so every field costs ~100 kB per
// 1,000 symbols and a 100k-symbol repository is the design point.
type Symbol struct {
	ID       int64  `json:"symbol_id"`
	Name     string `json:"name"`
	FQN      string `json:"fqn"`
	Kind     string `json:"kind"`
	FilePath string `json:"file_path"`
	Exported bool   `json:"exported"`
}

// Dir returns the symbol's directory, used for the co-location signal.
func (s Symbol) Dir() string { return path.Dir(s.FilePath) }

// SymbolIndex is the whole symbol table, indexed for the four lookups the
// capabilities perform.
//
// Why hold it all: an impact report that returns bare symbol ids is unusable,
// and hydrating a bounded result set one id at a time is one query per row.
// The registry already loads exactly this shape during resolution and measured
// it at roughly 10 MB per 100,000 symbols, so the memory is known, not hoped.
//
// A SymbolIndex is immutable once built and safe for concurrent readers.
type SymbolIndex struct {
	runID int64

	byID   map[int64]Symbol
	byFQN  map[string]int64
	byName map[string][]int64
	byDir  map[string][]int64

	// definitions is how many symbols are definitions. byID also holds the
	// synthetic per-file callers (registry.FileCallerKind), which an edge can
	// start at and a caller list must be able to name, but which are not
	// definitions: they are in no name, qualified-name or directory lookup and
	// not in this count.
	definitions int

	// names is the sorted, de-duplicated key set of byName. Prefix queries
	// ("everything called TestUpdateStatus*") binary-search it instead of
	// scanning 100k map keys per query — the naming signal issues several
	// prefix probes per call, so a linear scan would be the dominant cost of
	// test discovery.
	names []string

	// byFile is every symbol of a file, synthetic callers included: what a
	// patch takes out when the file changed (patchSymbolIndex).
	byFile map[int64][]int64

	// seq is the run's mutation sequence read before the index's rows were,
	// and patchable whether one was read: the change log since seq then
	// names every file written after (registry.ChangedFilesSince).
	seq       int64
	patchable bool
}

func buildSymbolIndex(runID int64, byName map[string][]registry.SymbolIndexEntry) *SymbolIndex {
	idx := &SymbolIndex{
		runID:  runID,
		byID:   make(map[int64]Symbol, len(byName)*2),
		byFQN:  make(map[string]int64, len(byName)*2),
		byName: make(map[string][]int64, len(byName)),
		byDir:  make(map[string][]int64, 256),
		names:  make([]string, 0, len(byName)),
		byFile: make(map[int64][]int64, 1024),
	}
	// The context catalogue builds its own view of the same symbols; both
	// intern through the run's arena so a name, qualified name or path they
	// share is held once.
	arena := symarena.ForRun(runID)
	for name, entries := range byName {
		name = arena.Intern(name)
		ids := make([]int64, 0, len(entries))
		for _, e := range entries {
			s := Symbol{
				ID: e.ID, Name: arena.Intern(e.Name), FQN: arena.Intern(e.FQN), Kind: arena.Intern(e.Kind),
				FilePath: arena.Intern(e.FilePath), Exported: e.Exported,
			}
			idx.byID[s.ID] = s
			idx.byFile[e.FileID] = append(idx.byFile[e.FileID], s.ID)
			if e.Kind == registry.FileCallerKind {
				continue
			}
			idx.definitions++
			// The lowest id wins. FQN is unique per repository by contract,
			// but the schema only enforces uniqueness per (run, fqn, file,
			// line), so a duplicate is possible and must not panic, and the
			// one chosen must not depend on the order rows were read in: a
			// patched index has to choose as a fresh load does.
			if owner, seen := idx.byFQN[s.FQN]; !seen || s.ID < owner {
				idx.byFQN[s.FQN] = s.ID
			}
			ids = append(ids, s.ID)
			dir := s.Dir()
			idx.byDir[dir] = append(idx.byDir[dir], s.ID)
		}
		if len(ids) == 0 {
			continue
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		idx.byName[name] = ids
		idx.names = append(idx.names, name)
	}
	sort.Strings(idx.names)
	for dir := range idx.byDir {
		slices.Sort(idx.byDir[dir])
	}
	for file := range idx.byFile {
		slices.Sort(idx.byFile[file])
	}
	return idx
}

// patchSymbolIndex builds the index of the run as it is now from base, the
// index of an earlier state of it, and fresh, the entries of the changed
// files read again: every other file's symbols are taken from base. The
// result is what buildSymbolIndex builds from every row of the run, because
// each lookup holds ids in ascending order and the owner of a duplicated
// qualified name is its lowest id, in both. base is not modified, and what
// the two share is never written again.
//
// The cost is copying four maps in memory and reading the changed files'
// rows; a fresh load reads and interns every symbol of the run.
func patchSymbolIndex(base *SymbolIndex, changed []int64, fresh map[string][]registry.SymbolIndexEntry) *SymbolIndex {
	idx := &SymbolIndex{
		runID:       base.runID,
		byID:        maps.Clone(base.byID),
		byFQN:       maps.Clone(base.byFQN),
		byName:      maps.Clone(base.byName),
		byDir:       maps.Clone(base.byDir),
		byFile:      maps.Clone(base.byFile),
		definitions: base.definitions,
	}
	arena := symarena.ForRun(base.runID)

	// What leaves: every symbol base held in a changed file.
	gone := make(map[int64]bool)
	names, dirs, fqns := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, file := range changed {
		for _, id := range base.byFile[file] {
			s := base.byID[id]
			gone[id] = true
			delete(idx.byID, id)
			if s.Kind == registry.FileCallerKind {
				continue
			}
			idx.definitions--
			names[s.Name], dirs[s.Dir()], fqns[s.FQN] = true, true, true
		}
		delete(idx.byFile, file)
	}

	// What arrives: the changed files' symbols as they are now.
	addName, addDir := map[string][]int64{}, map[string][]int64{}
	for _, entries := range fresh {
		for _, e := range entries {
			s := Symbol{
				ID: e.ID, Name: arena.Intern(e.Name), FQN: arena.Intern(e.FQN), Kind: arena.Intern(e.Kind),
				FilePath: arena.Intern(e.FilePath), Exported: e.Exported,
			}
			idx.byID[s.ID] = s
			idx.byFile[e.FileID] = append(idx.byFile[e.FileID], s.ID)
			if e.Kind == registry.FileCallerKind {
				continue
			}
			idx.definitions++
			names[s.Name], dirs[s.Dir()], fqns[s.FQN] = true, true, true
			addName[s.Name] = append(addName[s.Name], s.ID)
			addDir[s.Dir()] = append(addDir[s.Dir()], s.ID)
		}
	}
	for _, entries := range fresh {
		for _, e := range entries {
			if ids := idx.byFile[e.FileID]; !slices.IsSorted(ids) {
				slices.Sort(ids)
			}
		}
	}

	// A lookup's list is base's without what left, with what arrived, in
	// ascending order: a new slice, base's is shared with its readers.
	merge := func(was, add []int64) []int64 {
		out := make([]int64, 0, len(was)+len(add))
		for _, id := range was {
			if !gone[id] {
				out = append(out, id)
			}
		}
		out = append(out, add...)
		slices.Sort(out)
		return out
	}
	namesChanged := false
	for name := range names {
		_, had := base.byName[name]
		ids := merge(base.byName[name], addName[name])
		if len(ids) == 0 {
			delete(idx.byName, name)
			namesChanged = namesChanged || had
			continue
		}
		idx.byName[name] = ids
		namesChanged = namesChanged || !had
	}
	for dir := range dirs {
		if ids := merge(base.byDir[dir], addDir[dir]); len(ids) > 0 {
			idx.byDir[dir] = ids
		} else {
			delete(idx.byDir, dir)
		}
	}
	idx.names = base.names
	if namesChanged {
		idx.names = make([]string, 0, len(idx.byName))
		for name := range idx.byName {
			idx.names = append(idx.names, name)
		}
		sort.Strings(idx.names)
	}

	// The owner of each qualified name that lost or gained a symbol is
	// chosen again from every symbol holding it: one pass over the table in
	// memory, only when a name is in question.
	if len(fqns) > 0 {
		for fqn := range fqns {
			delete(idx.byFQN, fqn)
		}
		for id, s := range idx.byID {
			if s.Kind == registry.FileCallerKind || !fqns[s.FQN] {
				continue
			}
			if owner, seen := idx.byFQN[s.FQN]; !seen || id < owner {
				idx.byFQN[s.FQN] = id
			}
		}
	}
	return idx
}

// Len reports how many symbols the run contains. Reports quote it so a reader
// can judge the denominator behind "N callers found".
func (idx *SymbolIndex) Len() int { return idx.definitions }

// RunID is the run this index was built from.
func (idx *SymbolIndex) RunID() int64 { return idx.runID }

// Lookup hydrates one symbol id.
func (idx *SymbolIndex) Lookup(id int64) (Symbol, bool) {
	s, ok := idx.byID[id]
	return s, ok
}

// ByFQN finds a symbol by fully-qualified name.
func (idx *SymbolIndex) ByFQN(fqn string) (Symbol, bool) {
	id, ok := idx.byFQN[fqn]
	if !ok {
		return Symbol{}, false
	}
	return idx.byID[id], true
}

// ByName returns every symbol with exactly this name, ordered by id.
func (idx *SymbolIndex) ByName(name string) []Symbol {
	return idx.hydrate(idx.byName[name])
}

// InDir returns every symbol defined in files directly under dir.
func (idx *SymbolIndex) InDir(dir string) []Symbol {
	return idx.hydrate(idx.byDir[dir])
}

// WithPrefix returns symbols whose NAME begins with prefix and whose remainder
// satisfies accept.
//
// The accept callback exists because a bare prefix match is too loose to be
// honest: searching "TestUpdate" for target `Update` would also claim
// `TestUpdateStatus` as a test of `Update`. Callers therefore constrain what
// may follow the prefix (see conventionalSuffix in testfiles.go).
func (idx *SymbolIndex) WithPrefix(prefix string, accept func(rest string) bool) []Symbol {
	if prefix == "" {
		return nil
	}
	start := sort.SearchStrings(idx.names, prefix)
	var ids []int64
	for i := start; i < len(idx.names); i++ {
		name := idx.names[i]
		if !strings.HasPrefix(name, prefix) {
			break
		}
		if accept != nil && !accept(name[len(prefix):]) {
			continue
		}
		ids = append(ids, idx.byName[name]...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return idx.hydrate(ids)
}

func (idx *SymbolIndex) hydrate(ids []int64) []Symbol {
	if len(ids) == 0 {
		return nil
	}
	out := make([]Symbol, 0, len(ids))
	for _, id := range ids {
		if s, ok := idx.byID[id]; ok {
			out = append(out, s)
		}
	}
	return out
}

// symbolCache memoises the per-run facts every report needs, keyed by run id.
//
// Exactly one run is kept rather than a map of runs. A GraphLume process reads
// the committed run; when a new one is committed the old one's rows are
// deleted, so caching more than the current run caches garbage. Holding one
// also bounds memory at "one symbol table", which is the number the design
// budgeted for.
//
// Caching is sound because a run's contents are immutable once committed:
// registry.CommitRun publishes a finished run and never mutates it, and the
// next indexing pass gets a new id. Keying on the run id is therefore both the
// cache key and the invalidation.
type symbolCache struct {
	mu     sync.Mutex
	runID  int64
	idx    *SymbolIndex
	flight *symbolFlight

	// base is the index the cache held when the run last changed in place:
	// the next one is patched from it with the files the change log names,
	// in place of reading every symbol of the run again (patchSymbolIndex).
	base *SymbolIndex

	// stamp identifies the state of the run the cache was filled from; see
	// Deps.Freshen.
	stamp string

	statsRun int64
	stats    registry.ResolutionStats
	statsOK  bool

	langsRun int64
	langs    map[string]registry.LanguageBinding
	langsOK  bool
}

type symbolFlight struct {
	done  chan struct{}
	runID int64
	idx   *SymbolIndex
	err   error
}

// getLanguages memoises the run's per-language binding outcomes, for the same
// reason getStats exists: it is two full scans (references and edges) to
// recompute a table that cannot change once the run is committed.
func (c *symbolCache) getLanguages(runID int64, load func() (map[string]registry.LanguageBinding, error)) (map[string]registry.LanguageBinding, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.langsOK && c.langsRun == runID {
		return c.langs, nil
	}
	langs, err := load()
	if err != nil {
		return nil, err
	}
	c.langsRun, c.langs, c.langsOK = runID, langs, true
	return langs, nil
}

func newSymbolCache() *symbolCache { return &symbolCache{} }

// freshen drops everything cached when stamp differs from the one the cache
// was filled under. See Deps.Freshen.
func (c *symbolCache) freshen(stamp string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stamp == stamp {
		return
	}
	if c.stamp != "" {
		if c.idx != nil {
			c.base = c.idx
		}
		c.idx, c.runID = nil, 0
		c.statsOK, c.langsOK = false, false
		c.langs = nil
		c.flight = nil
	}
	c.stamp = stamp
}

// baseFor returns the index the cache held for runID before the run changed
// in place, or nil.
func (c *symbolCache) baseFor(runID int64) *SymbolIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.base != nil && c.base.runID == runID {
		return c.base
	}
	return nil
}

// get returns the cached index for runID, calling load at most once per run.
// Concurrent calls wait on the flight channel without blocking the mutex,
// and respect context cancellation.
func (c *symbolCache) get(ctx context.Context, runID int64, load func() (*SymbolIndex, error)) (*SymbolIndex, error) {
	c.mu.Lock()
	if c.idx != nil && c.runID == runID {
		idx := c.idx
		c.mu.Unlock()
		return idx, nil
	}
	if c.flight != nil && c.flight.runID == runID {
		fl := c.flight
		c.mu.Unlock()
		select {
		case <-fl.done:
			return fl.idx, fl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fl := &symbolFlight{done: make(chan struct{}), runID: runID}
	c.flight = fl
	go func() {
		var idx *SymbolIndex
		var loadErr error
		defer func() {
			if r := recover(); r != nil {
				loadErr = fmt.Errorf("symbol index load panicked: %v", r)
			}
			c.mu.Lock()
			if loadErr == nil && idx != nil && c.flight == fl {
				c.runID, c.idx = runID, idx
				// One table is held, not two: the base has served.
				c.base = nil
			}
			fl.idx, fl.err = idx, loadErr
			if c.flight == fl {
				c.flight = nil
			}
			close(fl.done)
			c.mu.Unlock()
		}()
		idx, loadErr = load()
	}()
	c.mu.Unlock()

	select {
	case <-fl.done:
		return fl.idx, fl.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// getStats memoises the run's resolution outcomes.
//
// Worth caching on its own: ResolutionStats is a GROUP BY over every reference
// row in the run, and a real repository has half a million of them. Measured on
// the 100k-symbol fixture (45,600 reference rows) it cost 7.1ms — which was
// 95% of a small impact query's total time, paid again on every call to
// recompute a number that cannot have changed.
func (c *symbolCache) getStats(runID int64, load func() (registry.ResolutionStats, error)) (registry.ResolutionStats, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.statsOK && c.statsRun == runID {
		return c.stats, nil
	}
	stats, err := load()
	if err != nil {
		return registry.ResolutionStats{}, err
	}
	c.statsRun, c.stats, c.statsOK = runID, stats, true
	return stats, nil
}

// PathMatch ranks how well a file path matches what a user typed to choose
// it: 3 the whole path, 2 whole trailing segments ("Store.java" for
// "src/com/shop/Store.java"), 1 any other substring ("Store.java" inside
// "SqlStore.java"), 0 no match.
func PathMatch(filePath, want string) int {
	want = strings.TrimPrefix(strings.TrimSpace(strings.ReplaceAll(want, `\`, "/")), "./")
	switch {
	case want == "":
		return 0
	case filePath == want:
		return 3
	case strings.HasSuffix(filePath, "/"+want) || strings.HasPrefix(filePath, want+"/") ||
		strings.Contains(filePath, "/"+want+"/"):
		return 2
	case strings.Contains(filePath, want):
		return 1
	}
	return 0
}

// BestPathMatches keeps the items whose path matches want best. --path
// Store.java must not choose SqlStore.java, the first by substring, when Store.java is
// also a candidate; a substring is used only when nothing matches whole
// segments.
func BestPathMatches[T any](items []T, pathOf func(T) string, want string) []T {
	best := 0
	for _, it := range items {
		best = max(best, PathMatch(pathOf(it), want))
	}
	if best == 0 {
		return nil
	}
	var out []T
	for _, it := range items {
		if PathMatch(pathOf(it), want) == best {
			out = append(out, it)
		}
	}
	return out
}
