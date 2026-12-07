package gotypes

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CHECKING UNITS CONCURRENTLY
//
// The repository's packages are checked by several workers at once, in
// dependency order, and the result is the serial run's, byte for byte. What
// makes that hold:
//
//   - A unit's own package (varPkg) and a dependency directory are each checked
//     once, by the first worker that needs it; any other that needs it
//     meanwhile waits (flights). A worker never waits on a load that is,
//     through other waiting workers, waiting on itself: that is an import
//     cycle, and it is answered as the serial run's in-progress check answered
//     it, with nothing.
//   - Nothing a check finds is written to the loader's result while workers
//     run. Each (unit, variant) check writes its facts, counters, error
//     samples, type errors, unjudged files and implementation candidates to its
//     own sink, and the sinks are merged after the run in unit order
//     (mergeSinks). The serial path writes the same sinks and merges them the
//     same way, so the two cannot differ by when a check ran.
//   - A dependency's declarations depend on the module whose build list it was
//     first loaded under (moduleDir resolves its imports there). The serial run
//     takes the units in import-path order, so a module's units come in one
//     contiguous stretch (a phase) and every dependency first needed in that
//     stretch is loaded under that module's build list. Phases run one after
//     another; only the units within one run concurrently, so every load is
//     under the same build list as in the serial run. A phase whose units
//     import a not-yet-checked unit of another build list (which the serial run
//     checks, and loads dependencies for, in the middle of the phase) runs
//     serially. Anything the import scan cannot foresee (a package made lazily
//     for another module, a dependency importing the repository) is caught as
//     it happens: the run is marked mixed and Check repeats it serially.
//   - Within a phase, a dependency's imports (and a repository package's
//     non-repository imports) are loaded by child workers at once before the
//     checker asks for them one by one (prefetch). A worker that waits for its
//     children is, for cycle detection, waiting on what they wait on.
//   - Discovery reads every file's build constraints and package clause in
//     parallel first (prescan), and then decides in order as before.
//   - Shared state that remains is guarded: stubs (stubMu, read through an
//     atomic snapshot), dependency statistics and the cache's keys (mu,
//     keysMu), the memory ceiling (memMu), lazily made units (unitMu, with
//     their files kept beside the complete maps until the run ends).
//
// The memory and time ceilings stop a concurrent run as they stop a serial
// one, but which packages a stopped run had reached is a matter of timing in
// either.

// concurrency is the loader's state for checking units at once.
type concurrency struct {
	fl flights

	mu        sync.Mutex // the Stats a dependency load or the cache writes; depActive, depSince; misc
	depActive int        // workers inside an outermost dependency load
	depSince  time.Time
	misc      []string // error samples with no unit: a dependency, a re-check

	memMu sync.Mutex // the memory ceiling's fields of loader

	stubMu   sync.Mutex
	stubSnap atomic.Pointer[map[*types.Package]bool]

	unitMu sync.Mutex // module byPath and notfound, lazy, Stats.FilesRejected while workers run
	lazy   []*unit    // units lazyUnit made, in the order made

	par  bool // workers may be running: repository files found now go to late
	late lateFiles

	mixed atomic.Bool
	spare atomic.Int64 // workers prefetch may still start

	hasGo sync.Map // directory -> bool: hasGoFiles, asked once per run
	heads sync.Map // absolute file -> *fileHead
	match sync.Map // absolute file -> matchResult
}

// fileHead is what an imports-only parse of a repository file says.
type fileHead struct {
	name    string // "" when the package clause did not parse
	cgo     bool
	imports []string // without "C" and "unsafe"
}

type matchResult struct {
	ok  bool
	err error
}

// fileHead parses file's package clause and imports once per run (from the
// overlay where it has the file).
func (l *loader) fileHead(file string) *fileHead {
	if h, ok := l.cc.heads.Load(file); ok {
		return h.(*fileHead)
	}
	var src any // nil: read the file; a nil []byte would parse as empty
	if b, ok := l.overlay[file]; ok {
		src = b
	}
	return l.parseHead(file, src)
}

func (l *loader) parseHead(file string, src any) *fileHead {
	h := &fileHead{}
	f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.ImportsOnly)
	if f != nil {
		for _, im := range f.Imports {
			if im.Path == nil {
				continue
			}
			if im.Path.Value == `"C"` {
				h.cgo = true
			}
			if p, err := strconv.Unquote(im.Path.Value); err == nil && p != "C" && p != "unsafe" {
				h.imports = append(h.imports, p)
			}
		}
		if err == nil || f.Name != nil {
			h.name = f.Name.Name
		} else {
			h.cgo = false
		}
	}
	l.cc.heads.Store(file, h)
	return h
}

// matchFile is l.host.MatchFile, once per file per run.
func (l *loader) matchFile(dir, name string) (bool, error) {
	key := filepath.Join(dir, name)
	if r, ok := l.cc.match.Load(key); ok {
		m := r.(matchResult)
		return m.ok, m.err
	}
	ok, err := l.host.MatchFile(dir, name)
	l.cc.match.Store(key, matchResult{ok, err})
	return ok, err
}

// prescan reads, in parallel, what scanDir will ask of every Go file in the
// repository directories rels: whether the build constraints accept it, and
// its package clause and imports. scanDir then runs in order, as before, on
// the remembered answers; reading thousands of files one by one was most of
// the cost of discovery.
func (l *loader) prescan(rels []string) {
	sem := make(chan struct{}, 2*runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for _, rel := range rels {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			dir := filepath.Join(l.root, filepath.FromSlash(rel))
			ents, err := os.ReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range ents {
				n := e.Name()
				if e.IsDir() || !strings.HasSuffix(n, ".go") || !regularFile(dir, e) {
					continue
				}
				// One read for both questions.
				abs := filepath.Join(dir, n)
				src, inOverlay := l.overlay[abs]
				if !inOverlay {
					if src, err = readRegularSource(abs); err != nil {
						continue // scanDir asks again itself
					}
				}
				ctxt := l.host
				ctxt.OpenFile = func(p string) (io.ReadCloser, error) {
					if p == abs {
						return io.NopCloser(bytes.NewReader(src)), nil
					}
					if l.host.OpenFile != nil {
						return l.host.OpenFile(p)
					}
					return os.Open(p) //nolint:gosec // as build.Context would open it
				}
				ok, err := ctxt.MatchFile(dir, n)
				l.cc.match.Store(abs, matchResult{ok, err})
				if err == nil && ok {
					l.cc.heads.Store(abs, l.parseHead(abs, src))
				}
			}
		}()
	}
	wg.Wait()
}

// hasGo is hasGoFiles(dir), remembered for the run: locate asks it for every
// import of every check, and the answer is the directory's, not the asker's.
func (l *loader) hasGo(dir string) bool {
	if v, ok := l.cc.hasGo.Load(dir); ok {
		return v.(bool)
	}
	ok := hasGoFiles(dir)
	l.cc.hasGo.Store(dir, ok)
	return ok
}

// job is one worker's stack: what it is waiting for, the external-test
// rebuilds in progress on it, and how deep in dependency loads it is.
type job struct {
	waiting  *flight // guarded by flights.mu
	kids     []*job  // guarded by flights.mu: prefetching workers it waits for
	inprog   map[string]bool
	extDepth int
	src      any // the build list of the phase it works in; nil: no check
}

func newJob(src any) *job { return &job{inprog: map[string]bool{}, src: src} }

// flight is one unit's package check or one dependency directory's load.
type flight struct {
	done     chan struct{}
	owner    *job
	finished bool      // guarded by flights.mu
	ext      *extEntry // a dependency's result, set before done is closed
}

type flights struct {
	mu sync.Mutex
	m  map[any]*flight
}

// enter claims key for j or waits until whoever has it is done. own reports
// that j must do the work and then call finish (or abandon). A nil flight means
// j's own stack, directly or through workers waiting on one another, is already
// on key: an import cycle.
func (fs *flights) enter(j *job, key any) (f *flight, own bool) {
	fs.mu.Lock()
	if fs.m == nil {
		fs.m = map[any]*flight{}
	}
	f, ok := fs.m[key]
	if !ok {
		f = &flight{done: make(chan struct{}), owner: j}
		fs.m[key] = f
		fs.mu.Unlock()
		return f, true
	}
	if f.finished {
		fs.mu.Unlock()
		return f, false
	}
	if waitsOn(f.owner, j, map[*job]bool{}) {
		fs.mu.Unlock()
		return nil, false
	}
	j.waiting = f
	fs.mu.Unlock()
	<-f.done
	fs.mu.Lock()
	j.waiting = nil
	fs.mu.Unlock()
	return f, false
}

// waitsOn reports whether o is, or waits (through flights it waits for and
// the prefetching workers it waits for) on, j. Called with flights.mu held.
func waitsOn(o, j *job, seen map[*job]bool) bool {
	if o == nil || seen[o] {
		return false
	}
	if o == j {
		return true
	}
	seen[o] = true
	// A finished flight is one its waiter has not yet woken from: that worker
	// is not waiting any more, whatever its field still says.
	if w := o.waiting; w != nil && !w.finished && waitsOn(w.owner, j, seen) {
		return true
	}
	for _, k := range o.kids {
		if waitsOn(k, j, seen) {
			return true
		}
	}
	return false
}

// prefetch runs load for every path, on workers of their own as far as the
// spare budget allows and on j's stack for the rest, and returns when all are
// done. A dependency load imports its imports one after another, so a large
// closure was loaded by one worker while the others waited for it; this lets
// independent branches load at once. Each path's result does not depend on
// who loads it (a phase has one build list), so neither does the run's. With
// no phase (the serial path), it is the loop it replaces.
func (l *loader) prefetch(j *job, paths []string, load func(kid *job, p string)) {
	if j.src == nil || len(paths) < 2 {
		for _, p := range paths {
			load(j, p)
		}
		return
	}
	var kids []*job
	var away, here []string
	for _, p := range paths {
		if l.cc.spare.Add(-1) >= 0 {
			kids = append(kids, newJob(j.src))
			away = append(away, p)
		} else {
			l.cc.spare.Add(1)
			here = append(here, p)
		}
	}
	// Registered before any starts, so a cycle through them is always seen;
	// from here until they are done j does nothing but wait for them.
	l.cc.fl.mu.Lock()
	j.kids = kids
	l.cc.fl.mu.Unlock()
	var wg sync.WaitGroup
	for k, p := range away {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer l.cc.spare.Add(1)
			load(kids[k], p)
		}()
	}
	wg.Wait()
	l.cc.fl.mu.Lock()
	j.kids = nil
	l.cc.fl.mu.Unlock()
	// Only now, with no kids: while j.kids is set, j must be blocked on them,
	// or another worker's wait would be judged a cycle through j that is not.
	for _, p := range here {
		load(j, p)
	}
}

// prefetchImports loads, before the checker asks for them one by one, the
// imports of files that are neither repository packages nor could be (a path
// inside a repository module is left to the checker: asking for it can make a
// lazy unit). Concurrent runs only.
func (l *loader) prefetchImports(j *job, mod *module, files []*ast.File) {
	if j.src == nil || l.ctx.Err() != nil {
		return
	}
	seen := map[string]bool{}
	var paths []string
	for _, f := range files {
		for _, im := range f.Imports {
			p, err := strconv.Unquote(im.Path.Value)
			if err != nil || p == "C" || p == "unsafe" || seen[p] || l.repoPathLike(p) {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	l.prefetch(j, paths, func(kid *job, p string) {
		i := &importer{l: l, job: kid, mod: mod}
		_, _ = i.ImportFrom(p, "", 0)
	})
}

// repoPathLike reports whether p is, or is inside, a repository module's path.
func (l *loader) repoPathLike(p string) bool {
	for _, m := range l.mods {
		if mp := m.file.Path; mp != "" && (p == mp || strings.HasPrefix(p, mp+"/")) {
			return true
		}
	}
	return false
}

func (fs *flights) finish(f *flight) {
	fs.mu.Lock()
	f.finished = true
	fs.mu.Unlock()
	close(f.done)
}

// abandon gives key up without a result: the next to need it tries again.
func (fs *flights) abandon(key any, f *flight) {
	fs.mu.Lock()
	if fs.m[key] == f {
		delete(fs.m, key)
	}
	f.finished = true
	fs.mu.Unlock()
	close(f.done)
}

// sink is what one (unit, variant) check found, kept apart until the merge.
type sink struct {
	out       *builder
	local     []ObjRef // addLocalDef candidates, in the order found
	n         counts
	samples   []string
	errs      []TypeError
	unjudged  Unjudged
	implPkg   *types.Package // collectImplCandidates(u, v, implPkg, implWorld) at the merge
	implWorld *types.Package
}

// counts are the Stats a repository check adds to.
type counts struct {
	Defs, Uses, Calls, Constructs, External, WithheldTaint, NoEnclosing int
	SkippedParse, FilesChecked                                          int
}

// sinkFor is the sink of u's variant v. Only the worker checking that variant
// calls it.
func (l *loader) sinkFor(u *unit, v variant) *sink {
	if u.sinks[v] == nil {
		u.sinks[v] = &sink{out: newBuilder()}
	}
	return u.sinks[v]
}

// sample records an error sample: in sk, or with no sink in the run's own list.
func (l *loader) sample(sk *sink, s string) {
	if sk != nil {
		if len(sk.samples) < 8 {
			sk.samples = append(sk.samples, s)
		}
		return
	}
	l.cc.mu.Lock()
	l.cc.misc = append(l.cc.misc, s)
	l.cc.mu.Unlock()
}

// count changes the Stats a dependency load or the cache keeps.
func (l *loader) count(f func(*Stats)) {
	l.cc.mu.Lock()
	f(&l.stats)
	l.cc.mu.Unlock()
}

// depEnter and depExit bracket a dependency load. DepTime is the wall time
// during which at least one worker was inside an outermost load: in a serial
// run, the outermost loads' time as before; never more than the run's.
func (l *loader) depEnter(j *job) {
	j.extDepth++
	if j.extDepth > 1 {
		return
	}
	l.cc.mu.Lock()
	if l.cc.depActive == 0 {
		l.cc.depSince = time.Now()
	}
	l.cc.depActive++
	l.cc.mu.Unlock()
}

func (l *loader) depExit(j *job) {
	j.extDepth--
	if j.extDepth > 0 {
		return
	}
	l.cc.mu.Lock()
	l.cc.depActive--
	if l.cc.depActive == 0 {
		l.stats.DepTime += time.Since(l.cc.depSince)
	}
	l.cc.mu.Unlock()
}

// memoryStopped reads the memory ceiling's verdict.
func (l *loader) memoryStopped() bool {
	l.cc.memMu.Lock()
	defer l.cc.memMu.Unlock()
	return l.memStopped
}

// isStub reports whether p is a package this run made up for a missing import.
func (l *loader) isStub(p *types.Package) bool {
	m := l.cc.stubSnap.Load()
	return m != nil && (*m)[p]
}

// addStub adds s to the stubs isStub knows. Called with stubMu held; the
// snapshot is replaced, never changed, so readers need no lock.
func (l *loader) addStub(s *types.Package) {
	old := l.cc.stubSnap.Load()
	next := map[*types.Package]bool{s: true}
	if old != nil {
		for p := range *old {
			next[p] = true
		}
	}
	l.cc.stubSnap.Store(&next)
}

// lateFiles are the files of units made while workers run, kept beside
// repoFile and report (which workers read without a lock) until they stop.
type lateFiles struct {
	mu     sync.RWMutex
	n      atomic.Int32
	file   map[string]string
	report map[string]bool
}

// addRepoFile records a file of a unit: abs is absolute, rel repo-relative.
func (l *loader) addRepoFile(abs, rel string) {
	rep := l.only == nil || l.only[rel]
	if !l.cc.par {
		l.repoFile[abs] = rel
		if rep {
			l.report[rel] = true
		}
		return
	}
	lf := &l.cc.late
	lf.mu.Lock()
	if lf.file == nil {
		lf.file, lf.report = map[string]string{}, map[string]bool{}
	}
	lf.file[abs] = rel
	if rep {
		lf.report[rel] = true
	}
	lf.n.Add(1)
	lf.mu.Unlock()
}

// relOf is repoFile[abs], including files recorded while workers run.
func (l *loader) relOf(abs string) (string, bool) {
	if rel, ok := l.repoFile[abs]; ok {
		return rel, true
	}
	lf := &l.cc.late
	if lf.n.Load() == 0 {
		return "", false
	}
	lf.mu.RLock()
	defer lf.mu.RUnlock()
	rel, ok := lf.file[abs]
	return rel, ok
}

// reported is report[rel], including files recorded while workers run.
func (l *loader) reported(rel string) bool {
	if l.report[rel] {
		return true
	}
	lf := &l.cc.late
	if lf.n.Load() == 0 {
		return false
	}
	lf.mu.RLock()
	defer lf.mu.RUnlock()
	return lf.report[rel]
}

// foldLate moves the files recorded while workers ran into repoFile and
// report, once no worker runs.
func (l *loader) foldLate() {
	lf := &l.cc.late
	for abs, rel := range lf.file {
		l.repoFile[abs] = rel
	}
	for rel := range lf.report {
		l.report[rel] = true
	}
	lf.file, lf.report = nil, nil
	lf.n.Store(0)
	l.cc.par = false
}

// checkWorkers is how many units are checked at once.
func checkWorkers(opts Options, env func(string) string) int {
	if opts.workers > 0 {
		return opts.workers
	}
	if n, err := strconv.Atoi(env("GRAPHLUME_GOTYPES_WORKERS")); err == nil && n > 0 {
		return n
	}
	return runtime.GOMAXPROCS(0)
}

// srcOf is the build list a module's dependencies are resolved in: a
// workspace's, shared by its members, or the module's own. A module with a
// vendor directory resolves through it, so it is its own.
func srcOf(m *module) any {
	if m.work != nil && m.vendor == "" {
		return m.work
	}
	return m
}

// checkUnits checks every unit: serially with one worker, as the go tool's
// order would, or by phases with several.
func (l *loader) checkUnits(workers int) {
	if workers <= 1 || len(l.units) < 2 {
		l.checkSerial(0, len(l.units))
		return
	}
	l.cc.par = true
	l.cc.spare.Store(int64(2 * workers))
	defer l.foldLate()
	g := l.importGraph(workers)
	for _, ph := range l.phases(g) {
		if l.ctx.Err() != nil {
			return
		}
		if ph.parallel {
			l.runPhase(g, ph, workers)
		} else {
			l.checkSerial(ph.lo, ph.hi)
		}
	}
}

// checkSerial processes units[lo:hi] in order on one stack.
func (l *loader) checkSerial(lo, hi int) {
	j := newJob(nil)
	for _, u := range l.units[lo:hi] {
		if l.ctx.Err() != nil {
			return
		}
		l.process(j, u)
	}
}

// unitGraph is the repository imports between units, read from the import
// declarations: pkg[i] are the units unit i's own files import, test[i] those
// its test files import (itself excluded). Indexes are into l.units.
type unitGraph struct {
	pkg, test [][]int
}

// importGraph scans every unit's imports, resolving them as importer.repoUnit
// does. It is a schedule, not a proof: an import it misses is still checked
// when the checker asks for it.
func (l *loader) importGraph(workers int) *unitGraph {
	n := len(l.units)
	idx := make(map[*unit]int, n)
	for i, u := range l.units {
		idx[u] = i
	}
	srcImps := make([][]string, n)
	tstImps := make([][]string, n)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, u := range l.units {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			for _, f := range u.srcFiles {
				srcImps[i] = append(srcImps[i], l.importsOf(f)...)
			}
			inPkg, xtest := l.splitTests(u)
			for _, f := range inPkg {
				tstImps[i] = append(tstImps[i], l.importsOf(f)...)
			}
			for _, f := range xtest {
				tstImps[i] = append(tstImps[i], l.importsOf(f)...)
			}
		}()
	}
	wg.Wait()
	g := &unitGraph{pkg: make([][]int, n), test: make([][]int, n)}
	resolve := func(u *unit, ps []string, self bool) []int {
		seen := map[int]bool{}
		var out []int
		for _, p := range ps {
			d := u.mod.byPath[p]
			if d == nil {
				d = l.allPath[p]
			}
			k, ok := idx[d]
			if d == nil || !ok || seen[k] || (!self && d == u) {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
		return out
	}
	for i, u := range l.units {
		g.pkg[i] = resolve(u, srcImps[i], true)
		g.test[i] = resolve(u, tstImps[i], false)
	}
	return g
}

// maxPrescanBytes bounds what prescan reads of one file; a larger one is left
// to scanDir's own reads.
const maxPrescanBytes = 64 << 20

// readRegularSource reads a regular file of at most maxPrescanBytes.
func readRegularSource(abs string) ([]byte, error) {
	f, err := os.Open(abs) //nolint:gosec // a file of the repository, found by its directory listing
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", abs)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxPrescanBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPrescanBytes {
		return nil, fmt.Errorf("%s: larger than %d bytes", abs, maxPrescanBytes)
	}
	return b, nil
}

// importsOf lists a file's import paths ("C" and "unsafe" left out).
func (l *loader) importsOf(file string) []string { return l.fileHead(file).imports }

// phase is a contiguous stretch of l.units under one build list.
type phase struct {
	lo, hi   int
	src      any
	parallel bool
}

// phases splits l.units into maximal stretches of one build list, and decides
// which may run concurrently: those whose own-package imports within the
// stretch are acyclic, and that import no unit of another build list not yet
// checked by an earlier stretch.
func (l *loader) phases(g *unitGraph) []phase {
	var out []phase
	for lo := 0; lo < len(l.units); {
		src := srcOf(l.units[lo].mod)
		hi := lo + 1
		for hi < len(l.units) && srcOf(l.units[hi].mod) == src {
			hi++
		}
		out = append(out, phase{lo: lo, hi: hi, src: src, parallel: hi-lo > 1 && l.phaseIsolated(g, lo, hi, src)})
		lo = hi
	}
	return out
}

func (l *loader) phaseIsolated(g *unitGraph, lo, hi int, src any) bool {
	for i := lo; i < hi; i++ {
		for _, deps := range [][]int{g.pkg[i], g.test[i]} {
			for _, d := range deps {
				if d >= hi && srcOf(l.units[d].mod) != src {
					return false
				}
			}
		}
	}
	// Acyclic among the stretch's own packages (Kahn).
	indeg := make([]int, hi-lo)
	for i := lo; i < hi; i++ {
		for _, d := range g.pkg[i] {
			if d >= lo && d < hi {
				indeg[i-lo]++
			}
		}
	}
	users := make([][]int, hi-lo)
	for i := lo; i < hi; i++ {
		for _, d := range g.pkg[i] {
			if d >= lo && d < hi {
				users[d-lo] = append(users[d-lo], i-lo)
			}
		}
	}
	var queue []int
	for k, n := range indeg {
		if n == 0 {
			queue = append(queue, k)
		}
	}
	done := 0
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		done++
		for _, w := range users[k] {
			if indeg[w]--; indeg[w] == 0 {
				queue = append(queue, w)
			}
		}
	}
	return done == hi-lo
}

// runPhase checks units[ph.lo:ph.hi] with up to workers workers. Each unit is
// two tasks: P, its own package (checkPkg), ready once the P of every unit of
// the stretch it imports is done; and T, the rest of process (its tests),
// ready once its own P and the P of every unit its tests import are done.
// Ready tasks go longest remaining chain first.
func (l *loader) runPhase(g *unitGraph, ph phase, workers int) {
	n := ph.hi - ph.lo
	pending := make([]int, 2*n)
	after := make([][]int, 2*n)
	edge := func(from, to int) {
		after[from] = append(after[from], to)
		pending[to]++
	}
	in := func(d int) bool { return d >= ph.lo && d < ph.hi }
	for k := 0; k < n; k++ {
		i := ph.lo + k
		for _, d := range g.pkg[i] {
			if in(d) && d != i {
				edge(2*(d-ph.lo), 2*k)
			}
		}
		edge(2*k, 2*k+1)
		for _, d := range g.test[i] {
			if in(d) {
				edge(2*(d-ph.lo), 2*k+1)
			}
		}
	}
	height := make([]int, 2*n)
	for t := range height {
		height[t] = -1
	}
	var h func(t int) int
	h = func(t int) int {
		if height[t] >= 0 {
			return height[t]
		}
		u := l.units[ph.lo+t/2]
		best := 0
		for _, s := range after[t] {
			best = max(best, h(s))
		}
		cost := len(u.srcFiles) + 1
		if t%2 == 1 {
			cost = len(u.tstFiles) + 1
		}
		height[t] = cost + best
		return height[t]
	}
	var ready []int
	for t := range pending {
		h(t)
		if pending[t] == 0 {
			ready = append(ready, t)
		}
	}

	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	remaining := 2 * n
	var wg sync.WaitGroup
	for w := 0; w < min(workers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j := newJob(ph.src)
			mu.Lock()
			defer mu.Unlock()
			for {
				for len(ready) == 0 && remaining > 0 && l.ctx.Err() == nil {
					cond.Wait()
				}
				if len(ready) == 0 || l.ctx.Err() != nil {
					cond.Broadcast()
					return
				}
				b := 0
				for x := range ready {
					if height[ready[x]] > height[ready[b]] || (height[ready[x]] == height[ready[b]] && ready[x] < ready[b]) {
						b = x
					}
				}
				t := ready[b]
				ready[b] = ready[len(ready)-1]
				ready = ready[:len(ready)-1]
				mu.Unlock()
				u := l.units[ph.lo+t/2]
				if t%2 == 0 {
					// Even with no files of its own: an importer may ask for
					// it while its tests are checked, and must find it settled.
					// With no files the check records nothing (checkVariant).
					l.checkPkg(j, u)
				} else {
					l.process(j, u)
				}
				mu.Lock()
				remaining--
				for _, s := range after[t] {
					if pending[s]--; pending[s] == 0 {
						ready = append(ready, s)
					}
				}
				cond.Broadcast()
			}
		}()
	}
	wg.Wait()
}

// mergeSinks adds every check's findings to the result, in unit order (then
// the lazily made units, by import path), so the result does not depend on
// which worker checked what when.
func (l *loader) mergeSinks() {
	lazy := append([]*unit(nil), l.cc.lazy...)
	sort.SliceStable(lazy, func(i, j int) bool {
		if lazy[i].importPath != lazy[j].importPath {
			return lazy[i].importPath < lazy[j].importPath
		}
		return lazy[i].rel < lazy[j].rel
	})
	for _, u := range append(append([]*unit(nil), l.units...), lazy...) {
		for v, s := range u.sinks {
			if s != nil {
				l.mergeSink(u, variant(v), s)
			}
		}
	}
	misc := append([]string(nil), l.cc.misc...)
	sort.Strings(misc)
	for _, s := range misc {
		if len(l.stats.ErrorSamples) < 8 {
			l.stats.ErrorSamples = append(l.stats.ErrorSamples, s)
		}
	}
	sort.SliceStable(l.typeErrs, func(i, j int) bool {
		a, b := l.typeErrs[i], l.typeErrs[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.Msg < b.Msg
	})
}

func (l *loader) mergeSink(u *unit, v variant, s *sink) {
	for path, ff := range s.out.files {
		dst := l.out.file(path)
		dst.Defs = append(dst.Defs, ff.Defs...)
		dst.Uses = append(dst.Uses, ff.Uses...)
		dst.Callees = append(dst.Callees, ff.Callees...)
	}
	for _, r := range s.local {
		l.addLocalDef(r)
	}
	st := &l.stats
	st.Defs += s.n.Defs
	st.Uses += s.n.Uses
	st.Calls += s.n.Calls
	st.Constructs += s.n.Constructs
	st.External += s.n.External
	st.WithheldTaint += s.n.WithheldTaint
	st.NoEnclosing += s.n.NoEnclosing
	st.SkippedParse += s.n.SkippedParse
	st.FilesChecked += s.n.FilesChecked
	for _, e := range s.samples {
		if len(st.ErrorSamples) < 8 {
			st.ErrorSamples = append(st.ErrorSamples, e)
		}
	}
	for _, e := range s.errs {
		if l.seenErr[e] {
			continue
		}
		if l.seenErr == nil {
			l.seenErr = map[TypeError]bool{}
		}
		l.seenErr[e] = true
		l.typeErrs = append(l.typeErrs, e)
	}
	l.unjudged.Files = append(l.unjudged.Files, s.unjudged.Files...)
	l.unjudged.Targets = append(l.unjudged.Targets, s.unjudged.Targets...)
	if s.implPkg != nil {
		l.collectImplCandidates(u, v, s.implPkg, s.implWorld)
	}
}
