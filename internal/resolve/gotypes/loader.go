package gotypes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"go/version"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/security"
)

// Options configures one Check.
type Options struct {
	// Root is the repository root. Required.
	Root string

	// Files are the repo-relative, slash-separated paths of the Go files the
	// index holds. When non-nil only directories containing one of them are
	// loaded, and only those files carry facts: a file the index does not hold
	// has no symbol for an edge to land on. Nil means every Go file found.
	Files []string

	// Env reads an environment variable; nil means os.Getenv. A parameter so a
	// test can point GOMODCACHE at an empty directory without touching the
	// process.
	Env func(string) string

	// Timeout bounds the whole run; zero means DefaultTimeout.
	Timeout time.Duration

	// MemoryLimit is the heap, after a collection, above which no further
	// dependency is loaded from source (the rest become stubs and the result
	// says so). Zero means DefaultMemoryLimit.
	MemoryLimit uint64

	// Overlay replaces the content of repository files, keyed by their
	// repo-relative slash-separated path, for this run only: a patch is
	// type-checked without being written to disk. A file the overlay names
	// must already exist; one it adds is not discovered.
	Overlay map[string][]byte

	// CollectErrors records every hard type error in a repository file in
	// Result.TypeErrors, for a caller that needs to know what does not
	// compile and where.
	CollectErrors bool

	// CacheDir is where checked dependency packages are kept between runs.
	// Empty means the user cache directory. It is a place, not a switch: the
	// cache is always used, and a directory that cannot be read or written
	// leaves the run exactly as it would be without one.
	CacheDir string

	// Workers is how many repository packages are checked at once (resolve
	// --workers); zero means GRAPHLUME_GOTYPES_WORKERS, else GOMAXPROCS. The
	// memory budget may hold it lower.
	Workers int

	// Session, when set, keeps the dependency and standard-library packages
	// this check loads for the next check of the same session, and answers
	// from what an earlier one kept. Long-lived processes (watch, serve) hold
	// one; nil checks as if no earlier check had run. See Session.
	Session *Session

	// ExtraGOOS and ExtraTags name build configurations to check besides the
	// host's (index.go_goos, index.go_build_tags). Each GOOS is one more
	// check with the tags added; tags alone make one more check on the host
	// GOOS. A file that only a variant accepts gets facts from it; the host
	// check's facts are never replaced. Files no checked configuration
	// accepts are listed in Result.Unchecked.
	ExtraGOOS []string
	ExtraTags []string

	// noCache runs the uncached check, the reference the cache is proved
	// against. Tests only.
	noCache bool
	// workers overrides how many repository packages are checked at once:
	// 1 is the serial path, the reference the concurrent one is proved
	// against; 0 means GRAPHLUME_GOTYPES_WORKERS, else GOMAXPROCS.
	workers int
	// adm overrides the admission repository packages are checked under
	// (see admission.go); nil means one on the machine-wide budget.
	adm *admission
	// cacheLimit overrides the cache's size bound; tests use it.
	cacheLimit int64
	// ctxOverride adjusts the build contexts before anything is read. Tests
	// use it to check another GOOS on this machine.
	ctxOverride func(*build.Context)
}

const (
	// DefaultTimeout is the ceiling on one run. The standard-library closure
	// of a typical program checks in a few seconds and a very large module in
	// well under a minute (see the measurements in the change that added this
	// package); five minutes is for a pathological repository, after which the
	// run stops and reports what it has rather than holding resolve open.
	DefaultTimeout = 5 * time.Minute

	// DefaultMemoryLimit is the live heap at which dependency loading stops.
	// Function bodies of dependencies are never parsed (see stripBodies), so
	// the live set is the declarations of what is imported; 2 GiB is several
	// times the largest closure measured and well under a developer machine.
	DefaultMemoryLimit = 2 << 30
)

// Check type-checks every Go package of the repository and returns the facts
// the compiler's own front end proves about it. It uses the standard library
// only: no `go list`, no child process, no network. See the package comment.
func Check(ctx context.Context, opts Options) (*Result, error) {
	if opts.Root == "" {
		return nil, fmt.Errorf("gotypes: no repository root")
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("gotypes: %w", err)
	}
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	limit := opts.MemoryLimit
	if limit == 0 {
		limit = DefaultMemoryLimit
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	workers := checkWorkers(opts, env)
	res, mixed := runCheck(ctx, opts, root, env, limit, timeout, workers)
	if mixed && ctx.Err() == nil {
		// A concurrent phase checked a package of another module's build
		// list (see concurrency.go): its answer could depend on scheduling,
		// so it is replaced by the serial run's.
		res, _ = runCheck(ctx, opts, root, env, limit, timeout, 1)
	}
	checkVariants(ctx, opts, root, env, limit, timeout, res)
	res.Stats.Elapsed = time.Since(start)
	return res, nil
}

// checkVariants runs the configured extra GOOS and tag variants after the
// host check and folds in what only they can prove: the facts of files the
// host configuration rejects. The host's own facts, stats and errors stand.
// Result.Unchecked keeps the files no variant accepted either.
func checkVariants(ctx context.Context, opts Options, root string, env func(string) string, limit uint64, timeout time.Duration, res *Result) {
	if len(opts.ExtraGOOS) == 0 && len(opts.ExtraTags) == 0 {
		return
	}
	goos := opts.ExtraGOOS
	if len(goos) == 0 {
		goos = []string{""} // the host's, with the extra tags
	}
	have := map[string]bool{}
	for _, f := range res.Files {
		have[f.Path] = true
	}
	stillOut := map[string]bool{}
	for _, f := range res.Unchecked {
		stillOut[f] = true
	}
	for _, g := range goos {
		if ctx.Err() != nil {
			return
		}
		vo := opts
		vo.ExtraGOOS, vo.ExtraTags = nil, nil
		vo.Session = nil // its packages belong to the host configuration
		vo.CollectErrors = false
		prev := opts.ctxOverride
		tags := opts.ExtraTags
		vo.ctxOverride = func(c *build.Context) {
			if prev != nil {
				prev(c)
			}
			if g != "" && g != c.GOOS {
				c.GOOS = g
				c.CgoEnabled = false
			}
			c.BuildTags = append(append([]string(nil), c.BuildTags...), tags...)
		}
		vres, _ := runCheck(ctx, vo, root, env, limit, timeout, 1)
		if ctx.Err() != nil {
			return
		}
		accepted := map[string]bool{}
		for f := range stillOut {
			accepted[f] = true
		}
		for _, f := range vres.Unchecked {
			delete(accepted, f)
		}
		for _, f := range vres.Files {
			if accepted[f.Path] && !have[f.Path] {
				res.Files = append(res.Files, f)
				have[f.Path] = true
			}
		}
		for f := range accepted {
			delete(stillOut, f)
		}
	}
	res.Unchecked = res.Unchecked[:0]
	for f := range stillOut {
		res.Unchecked = append(res.Unchecked, f)
	}
	res.Unchecked = sortedUnique(res.Unchecked)
}

// runCheck is one whole check with the given number of workers. mixed reports
// that a concurrent phase strayed outside its module's build list.
func runCheck(ctx context.Context, opts Options, root string, env func(string) string, limit uint64, timeout time.Duration, workers int) (res *Result, mixed bool) {
	l := newLoader(ctx, opts, root, env, limit)
	if opts.Session != nil {
		l.session = opts.Session
		l.fset, l.sessionGen = opts.Session.begin()
	}
	l.cache = newExportCache(l, opts.CacheDir)
	if opts.noCache {
		l.cache.dir = ""
	}
	if opts.cacheLimit > 0 {
		l.cache.limit = opts.cacheLimit
	}

	l.work = loadWorkspace(root)
	l.discover(opts.Files)
	l.goroot = findGoroot(env, l.modcache, l.requiredGo())
	l.stats.Goroot = l.goroot

	l.checkUnits(workers)
	if ctx.Err() != nil {
		l.stats.Aborted = fmt.Sprintf("stopped at the %s time ceiling; packages not yet checked keep their heuristic edges", timeout)
	}
	l.mergeSinks()

	l.implementations()
	l.cache.trim()

	for _, u := range l.units {
		l.stats.tally(u)
	}
	l.stats.finish(l.missing)
	res = l.out.result()
	res.Stats = l.stats
	res.TypeErrors = l.typeErrs
	res.Unjudged = l.unjudged.sorted()
	res.Unchecked = sortedUnique(l.unchecked)
	return res, l.cc.mixed.Load()
}

// newLoader is the loader a Check and an Unparsed both start from: the build
// contexts, the overlay and the file limit, with nothing discovered yet.
func newLoader(ctx context.Context, opts Options, root string, env func(string) string, limit uint64) *loader {
	l := &loader{
		ctx:       ctx,
		root:      root,
		fset:      token.NewFileSet(),
		env:       env,
		limit:     limit,
		modcache:  findModCache(env),
		stubs:     map[string]*types.Package{},
		missing:   map[string]struct{}{},
		repoFile:  map[string]string{},
		localDefs: map[string]bool{},
		report:    map[string]bool{},
		allPath:   map[string]*unit{},
		out:       newBuilder(),
		adm:       opts.adm,
	}
	if l.adm == nil {
		l.adm = newAdmission(nil)
	}
	if len(opts.Overlay) > 0 {
		l.overlay = make(map[string][]byte, len(opts.Overlay))
		for rel, src := range opts.Overlay {
			l.overlay[filepath.Join(root, filepath.FromSlash(rel))] = src
		}
	}
	l.collect = opts.CollectErrors
	l.host = build.Default
	l.pure = build.Default
	l.pure.CgoEnabled = false
	l.stats.GOOS, l.stats.GOARCH = l.host.GOOS, l.host.GOARCH
	l.stats.ModCache = l.modcache
	l.sizes = types.SizesFor("gc", l.host.GOARCH)
	if opts.ctxOverride != nil {
		opts.ctxOverride(&l.host)
		opts.ctxOverride(&l.pure)
		l.stats.GOOS, l.stats.GOARCH = l.host.GOOS, l.host.GOARCH
		l.sizes = types.SizesFor("gc", l.host.GOARCH)
	}
	if l.overlay != nil {
		// Build constraints are read from the overlay's text where it has one,
		// so a patch that adds or removes a //go:build line is judged as it
		// will be built.
		l.host.OpenFile = func(name string) (io.ReadCloser, error) {
			if src, ok := l.overlay[name]; ok {
				return io.NopCloser(bytes.NewReader(src)), nil
			}
			return os.Open(name) //nolint:gosec // a file of the repository, as build.Context would open it
		}
	}
	if opts.Files != nil {
		l.only = make(map[string]bool, len(opts.Files))
		for _, f := range opts.Files {
			l.only[f] = true
		}
	}
	return l
}

// loader holds one run's state. Nothing here is shared between runs except
// what a Session keeps: its file set and the dependency packages in it.
type loader struct {
	unchecked   []string // files the build constraints left out
	uncheckedMu sync.Mutex
	ctx         context.Context
	root        string
	overlay     map[string][]byte // by absolute path
	collect     bool
	typeErrs    []TypeError
	// seenErr holds the errors already in typeErrs: a package's own file is
	// checked again with its in-package tests, and says the same thing.
	seenErr  map[TypeError]bool
	fset     *token.FileSet
	env      func(string) string
	limit    uint64
	goroot   string
	modcache string
	host     build.Context // repository files: the host platform as the go tool sees it
	pure     build.Context // dependencies and std: pure Go, no cgo
	sizes    types.Sizes
	only     map[string]bool // indexed files, or nil
	work     *workspace      // go.work at the root, or nil

	mods    []*module
	units   []*unit
	allPath map[string]*unit // import path -> unit, first module wins

	stubs   map[string]*types.Package // guarded by cc.stubMu; see isStub
	missing map[string]struct{}       // guarded by cc.stubMu

	localDefs map[string]bool
	// repoFile and report are complete before checking starts and are not
	// written while workers run; a unit made lazily meanwhile records its
	// files beside them (see addRepoFile, relOf).
	repoFile map[string]string // absolute filename -> repo-relative, every file of every unit
	report   map[string]bool   // repo-relative files that may carry facts

	cc  concurrency // what lets units be checked at once; see concurrency.go
	adm *admission  // the memory budget packages are checked under; see admission.go

	heapTick   int // heapTick to memStopped: guarded by cc.memMu
	heapPeak   uint64
	lastGC     time.Time
	memStopped bool

	unjudged Unjudged

	// origins says which declarations are typed by a stubbed package, for the
	// packages that import them (stuborigin.go).
	origins originStore

	cache *exportCache
	// session, when set, keeps dependency packages across the checks of one
	// process; sessionGen is the generation this check began in (session.go).
	session    *Session
	sessionGen int
	stats      Stats
	out        *builder
	impl       []implCandidate
}

type module struct {
	dir       string
	file      modFile
	goVersion string
	vendor    string
	byPath    map[string]*unit
	notfound  map[string]bool
	work      *workspace // the go.work this module is a member of, or nil
}

// requirements is what the module's dependencies are built at: its own go.mod,
// or, inside a workspace, the highest version any member requires.
func (m *module) requirements() map[string]string {
	if m.work != nil {
		return m.work.require
	}
	return m.file.Require
}

// replacements is the replace directives that apply to the module.
func (m *module) replacements() []modReplace {
	if m.work != nil {
		return m.work.replace
	}
	return m.file.Replace
}

// unit is one directory: up to three type-checks, as the go tool does them.
type unit struct {
	dir        string
	rel        string
	mod        *module
	importPath string

	srcFiles []string // absolute, non-test, accepted by the host's build constraints
	tstFiles []string // absolute _test.go, accepted
	rejected int      // .go files the host's build constraints exclude
	pkgName  string

	split      sync.Once
	inPkgTests []string
	xtestTests []string

	res   [3]*variantResult
	sinks [3]*sink // what each variant's check found, merged in unit order

	parseFailed bool
	stubbed     bool
	errors      int
	cgo         bool
}

type variant int

const (
	varPkg   variant = iota // the package's non-test files: what importers get
	varTest                 // the package plus its in-package tests
	varXTest                // the external _test package
)

type variantResult struct {
	pkg    *types.Package
	failed bool
}

type extEntry struct {
	pkg *types.Package
	err error
}

// discover finds the modules and the package directories under the root.
func (l *loader) discover(files []string) {
	dirs := map[string]bool{}
	if files != nil {
		for _, f := range files {
			if !strings.HasSuffix(f, ".go") || skipPath(f) {
				continue
			}
			dirs[path.Dir(f)] = true
		}
	} else {
		_ = filepath.WalkDir(l.root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // an unreadable entry is not part of the walk; the rest is
			}
			rel, _ := filepath.Rel(l.root, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel != "." && skipPath(rel+"/x.go") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".go") {
				dirs[path.Dir(rel)] = true
			}
			return nil
		})
	}
	rels := make([]string, 0, len(dirs))
	for d := range dirs {
		rels = append(rels, d)
	}
	sort.Strings(rels)

	modAt := map[string]*module{}
	var findMod func(dir string) *module
	findMod = func(dir string) *module {
		if m, ok := modAt[dir]; ok {
			return m
		}
		var m *module
		if data, err := security.ReadRegularFile(filepath.Join(dir, "go.mod"), security.MaxManifestBytes); err == nil {
			mf := parseGoMod(data)
			m = &module{dir: dir, file: mf, byPath: map[string]*unit{}, notfound: map[string]bool{}}
			m.goVersion = l.langVersion(mf.GoVersion)
			if l.work != nil && l.work.dirs[dir] {
				m.work = l.work
			}
			if fi, err := os.Stat(filepath.Join(dir, "vendor")); err == nil && fi.IsDir() {
				m.vendor = filepath.Join(dir, "vendor")
			}
			l.mods = append(l.mods, m)
		} else if dir != l.root {
			m = findMod(filepath.Dir(dir))
		}
		modAt[dir] = m
		return m
	}

	l.prescan(rels)
	for _, rel := range rels {
		dir := filepath.Join(l.root, filepath.FromSlash(rel))
		m := findMod(dir)
		if m == nil || m.file.Path == "" {
			l.stats.NoModule++
			continue
		}
		u := &unit{dir: dir, rel: rel, mod: m}
		sub, _ := filepath.Rel(m.dir, dir)
		sub = filepath.ToSlash(sub)
		u.importPath = m.file.Path
		if sub != "." {
			u.importPath = m.file.Path + "/" + sub
		}
		if !l.scanDir(u) {
			continue
		}
		l.units = append(l.units, u)
		if _, dup := m.byPath[u.importPath]; !dup {
			m.byPath[u.importPath] = u
		}
		if _, dup := l.allPath[u.importPath]; !dup {
			l.allPath[u.importPath] = u
		}
	}
	// Every module the go.work uses is part of the build, whether or not a
	// listed file is in it: with files set only their directories were seen,
	// and lazyUnit finds an imported repository package only in l.mods, so an
	// import of a sibling workspace module would otherwise be stubbed. Only a
	// directory with a go.mod: findMod would walk up from anything else, and
	// a `use` may point outside the root.
	if l.work != nil {
		uses := make([]string, 0, len(l.work.dirs))
		for d := range l.work.dirs {
			uses = append(uses, d)
		}
		sort.Strings(uses)
		for _, d := range uses {
			if fi, err := os.Stat(filepath.Join(d, "go.mod")); err == nil && !fi.IsDir() {
				findMod(d)
			}
		}
	}
	sort.Slice(l.units, func(i, j int) bool {
		return l.units[i].importPath+"|"+l.units[i].rel < l.units[j].importPath+"|"+l.units[j].rel
	})
	sort.Slice(l.mods, func(i, j int) bool { return l.mods[i].dir < l.mods[j].dir })
	l.stats.Modules = len(l.mods)
	l.stats.Packages = len(l.units)
}

// requiredGo is the newest Go release any module of the repository asks for in
// its go.mod `go` line, or "" when none does.
func (l *loader) requiredGo() string {
	need := ""
	for _, m := range l.mods {
		v := m.file.GoVersion
		if v == "" || !version.IsValid("go"+v) {
			continue
		}
		if need == "" || version.Compare("go"+v, "go"+need) > 0 {
			need = v
		}
	}
	return need
}

// skipPath reports whether a repo-relative file lives where the go tool does
// not look for packages: vendor, testdata, or a directory starting with '.' or
// '_'. node_modules is skipped too: it can hold Go files, never of this module.
func skipPath(rel string) bool {
	for _, part := range strings.Split(path.Dir(rel), "/") {
		switch {
		case part == "." || part == "":
		case part == "vendor" || part == "testdata" || part == "node_modules":
			return true
		case part[0] == '.' || part[0] == '_':
			return true
		}
	}
	return false
}

// scanDir lists the unit's Go files that the host platform's build
// constraints accept, and learns the package name. Files the constraints
// reject are counted and never read again.
func (l *loader) scanDir(u *unit) bool {
	ents, err := os.ReadDir(u.dir)
	if err != nil {
		return false
	}
	names := map[string]int{}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") {
			continue
		}
		if !regularFile(u.dir, e) {
			u.rejected++
			continue
		}
		abs := filepath.Join(u.dir, n)
		rel := path.Join(u.rel, n)
		if u.rel == "." {
			rel = n
		}
		ok, err := l.matchFile(u.dir, n)
		if err != nil || !ok {
			u.rejected++
			if err == nil && (l.only == nil || l.only[rel]) {
				l.noteUnchecked(rel)
			}
			continue
		}
		l.addRepoFile(abs, rel)
		name, cgo := l.packageName(abs)
		if name == "" {
			continue
		}
		if cgo {
			u.cgo = true
		}
		if strings.HasSuffix(n, "_test.go") {
			u.tstFiles = append(u.tstFiles, abs)
			if base := strings.TrimSuffix(name, "_test"); base != "" {
				names[base]++
			}
			continue
		}
		u.srcFiles = append(u.srcFiles, abs)
		names[name]++
	}
	best, bestN := "", 0
	for n, c := range names {
		if c > bestN || (c == bestN && n < best) {
			best, bestN = n, c
		}
	}
	u.pkgName = best
	l.stats.FilesRejected += u.rejected
	return best != ""
}

// noteUnchecked records a repository file the build constraints of this
// configuration left out.
func (l *loader) noteUnchecked(rel string) {
	l.uncheckedMu.Lock()
	l.unchecked = append(l.unchecked, rel)
	l.uncheckedMu.Unlock()
}

// packageName reads only the package clause and the imports of a file.
func (l *loader) packageName(file string) (name string, cgo bool) {
	h := l.fileHead(file)
	return h.name, h.cgo
}

// langVersion turns a go.mod `go` line into a go/types language version the
// running toolchain can honour, or "" for the toolchain's own.
func (l *loader) langVersion(v string) string {
	if v == "" {
		return ""
	}
	gv := "go" + v
	if !version.IsValid(gv) {
		return ""
	}
	if version.Compare(version.Lang(gv), version.Lang(runtime.Version())) > 0 {
		return ""
	}
	return version.Lang(gv)
}

// pos is where a token really is. fset.Position would apply //line
// directives, which generated code (cgo, yacc, templates) uses to point at the
// file it was generated from: a use reported at the generator's file and line
// is a fact about a place that does not hold it.
func (l *loader) pos(p token.Pos) token.Position { return l.fset.PositionFor(p, false) }

// process runs the checks of one directory and extracts the facts.
func (l *loader) process(j *job, u *unit) {
	if u.parseFailed {
		return
	}
	if len(u.srcFiles) > 0 {
		l.checkPkg(j, u)
	}
	if u.parseFailed {
		return
	}
	inPkg, xtest := l.splitTests(u)
	if len(inPkg) > 0 {
		l.checkVariant(j, u, varTest, nil, true)
	}
	if len(xtest) > 0 && u.parseFailed {
		// The in-package tests did not parse. The go tool builds the external
		// test against the package with those tests, so it cannot be built
		// either; checking it against the package without them would judge a
		// program that does not exist.
		l.noteXTestUnjudged(&l.sinkFor(u, varXTest).unjudged, u)
		return
	}
	if len(xtest) > 0 {
		under := u.res[varTest]
		if under == nil || under.pkg == nil {
			under = u.res[varPkg]
		}
		if under != nil && under.pkg != nil {
			ov := &override{path: u.importPath, pkg: under.pkg, rebuilt: map[string]*types.Package{}}
			l.checkVariant(j, u, varXTest, ov, true)
		} else if len(u.srcFiles) == 0 && len(inPkg) == 0 {
			// No package under test: nothing to override, check it as it stands.
			l.checkVariant(j, u, varXTest, nil, true)
		}
	}
}

// splitTests separates a unit's test files into the in-package ones and the
// external `_test` package's, by package clause.
func (l *loader) splitTests(u *unit) (inPkg, xtest []string) {
	// Once: a dependant re-checked against an external test asks for its
	// files from whichever worker does that.
	u.split.Do(func() {
		for _, f := range u.tstFiles {
			name, _ := l.packageName(f)
			switch name {
			case u.pkgName:
				u.inPkgTests = append(u.inPkgTests, f)
			case u.pkgName + "_test":
				u.xtestTests = append(u.xtestTests, f)
			}
		}
	})
	return u.inPkgTests, u.xtestTests
}

// checkPkg type-checks the non-test files of a unit once, with cycle
// detection. It is what an importer receives. A worker that needs a unit
// another is checking waits for it (see flights.enter).
func (l *loader) checkPkg(j *job, u *unit) *variantResult {
	f, own := l.cc.fl.enter(j, u)
	if f == nil {
		return nil // an import cycle: this stack is already checking u
	}
	if !own {
		return u.res[varPkg]
	}
	defer l.cc.fl.finish(f)
	if j.src != nil && srcOf(u.mod) != j.src {
		l.cc.mixed.Store(true)
	}
	return l.checkVariant(j, u, varPkg, nil, true)
}

// checkVariant is one go/types run over one variant of a unit.
//
// override, when set, is an external test's view of the world: the package
// under test is the test-augmented one, and anything that imports it is
// re-checked against it, as the go tool recompiles dependants.
func (l *loader) checkVariant(j *job, u *unit, v variant, ov *override, extract bool) *variantResult {
	if extract && u.res[v] != nil {
		return u.res[v]
	}
	files, reportFiles := l.variantFiles(u, v)
	r := &variantResult{}
	var sk *sink // what this check finds; merged in unit order after the run
	if extract {
		u.res[v] = r
		sk = l.sinkFor(u, v)
	}
	if len(files) == 0 {
		r.failed = true
		return r
	}
	asts, ok := l.parseAll(files, false, nil)
	if !ok {
		r.failed = true
		if extract {
			u.parseFailed = true
			sk.n.SkippedParse++
			l.noteUnjudged(&sk.unjudged, u, v, reportFiles)
		}
		return r
	}

	l.prefetchImports(j, u.mod, asts)
	flags := &importFlags{}
	imp := &importer{l: l, job: j, mod: u.mod, flags: flags, ov: ov, self: u}
	info := &types.Info{
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Implicits:  map[ast.Node]types.Object{},
	}
	hard := 0
	conf := types.Config{
		Importer:    imp,
		FakeImportC: true,
		GoVersion:   u.mod.goVersion,
		Sizes:       l.sizes,
		Error: func(err error) {
			var te types.Error
			if errors.As(err, &te) && te.Soft {
				return
			}
			hard++
			if l.collect && extract && errors.As(err, &te) {
				// Unadjusted, as l.pos: a //line directive would move the
				// error to the generator's file, often outside the root.
				pos := te.Fset.PositionFor(te.Pos, false)
				if rel, rerr := filepath.Rel(l.root, pos.Filename); rerr == nil && !strings.HasPrefix(rel, "..") {
					sk.errs = append(sk.errs, TypeError{Path: filepath.ToSlash(rel), Line: pos.Line, Col: pos.Column, Msg: te.Msg})
				}
			}
			if extract && len(sk.samples) < 8 {
				sk.samples = append(sk.samples, err.Error())
			}
		},
	}
	pkgPath := u.importPath
	if v == varXTest {
		pkgPath += "_test"
	}
	pkg := l.safeCheck(&conf, pkgPath, asts, info, &hard, sk)
	r.pkg = pkg
	origins := l.newOrigins(pkg, asts, info, hard > 0 || flags.stubbed)
	if extract {
		u.errors += hard
		if flags.stubbed {
			u.stubbed = true
		}
		// The files this variant reports, not every file it checked: the
		// in-package test variant re-checks the package's own files, and
		// counting them again printed more files than the repository holds.
		sk.n.FilesChecked += len(reportFiles)
	}
	if extract && pkg != nil {
		x := &extractor{l: l, s: sk, info: info, pkg: pkg, origins: origins}
		x.run(asts, reportFiles)
		// An external test sees the package under test as ov.pkg; its types
		// implement that package object's interfaces, not the plain one's.
		world := pkg
		if ov != nil {
			world = ov.pkg
		}
		// Collected when the sinks are merged, in unit order (mergeSinks).
		sk.implPkg, sk.implWorld = pkg, world
	}
	return r
}

// safeCheck runs the checker and turns a panic inside it into an error count:
// a repository must not be able to take the whole resolve down.
// The sample goes to sk, or, with none (a dependency, a re-check against an
// external test), to the run's own list.
func (l *loader) safeCheck(conf *types.Config, path string, files []*ast.File, info *types.Info, hard *int, sk *sink) (pkg *types.Package) {
	defer func() {
		if r := recover(); r != nil {
			*hard++
			l.sample(sk, fmt.Sprintf("go/types panicked on %s: %v", path, r))
		}
	}()
	pkg, _ = conf.Check(path, l.fset, files, info)
	return pkg
}

// variantFiles lists the files a variant checks and the subset that carries
// facts (the files only this variant is the authority for).
func (l *loader) variantFiles(u *unit, v variant) (files []string, report map[string]bool) {
	report = map[string]bool{}
	inPkg, xtest := l.splitTests(u)
	switch v {
	case varPkg:
		files = u.srcFiles
		for _, f := range files {
			report[f] = true
		}
	case varTest:
		files = append(append([]string(nil), u.srcFiles...), inPkg...)
		for _, f := range inPkg {
			report[f] = true
		}
	case varXTest:
		files = xtest
		for _, f := range xtest {
			report[f] = true
		}
	}
	return files, report
}

var parseWorkers = max(2, runtime.GOMAXPROCS(0))

// parseAll parses files in parallel and returns them in input order, so the
// result does not depend on scheduling. ok is false when any file did not
// parse: a package whose own files are not syntax is skipped, not guessed at.
// strip blanks function bodies first (dependencies only).
func (l *loader) parseAll(files []string, strip bool, data map[string][]byte) ([]*ast.File, bool) {
	out := make([]*ast.File, len(files))
	bad := make([]bool, len(files))
	sem := make(chan struct{}, parseWorkers)
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			src, ok := data[f]
			if !ok {
				src, ok = l.overlay[f]
			}
			if !ok {
				var err error
				src, err = security.ReadRegularFile(f, security.MaxSourceBytes)
				if err != nil {
					bad[i] = true
					return
				}
			}
			if strip {
				src = stripBodies(src)
			}
			af, err := parser.ParseFile(l.fset, f, src, parser.SkipObjectResolution)
			if err != nil || af == nil {
				bad[i] = true
				if strip && af != nil {
					out[i], bad[i] = af, false // a dependency keeps what parsed
				}
				return
			}
			out[i] = af
		}()
	}
	wg.Wait()
	kept := out[:0]
	for i := range out {
		if bad[i] {
			if !strip {
				return nil, false
			}
			continue
		}
		if out[i] != nil {
			kept = append(kept, out[i])
		}
	}
	return kept, true
}

// override is an external test package's view: path resolves to pkg, and any
// repository package that depends on path is checked again against it.
type override struct {
	path    string
	pkg     *types.Package
	rebuilt map[string]*types.Package
}

type importFlags struct{ stubbed bool }

type importer struct {
	l     *loader
	job   *job // the worker whose stack this import is on
	mod   *module
	flags *importFlags
	ov    *override
	std   bool // importing from the standard library: its vendor directory applies
	self  *unit
}

func (i *importer) Import(p string) (*types.Package, error) { return i.ImportFrom(p, "", 0) }

func (i *importer) ImportFrom(p, _ string, _ types.ImportMode) (*types.Package, error) {
	l := i.l
	if p == "unsafe" {
		return types.Unsafe, nil
	}
	if err := l.ctx.Err(); err != nil {
		return i.stub(p), nil //nolint:nilerr // a stopped run degrades to stubs, it does not fail the check
	}
	if !i.std {
		if u := i.repoUnit(p); u != nil {
			if pkg := i.importRepo(u, p); pkg != nil {
				return pkg, nil
			}
			return nil, fmt.Errorf("import %q: package could not be checked", p)
		}
	}
	if dir, std := l.locate(p, i); dir != "" {
		if pkg := l.loadExt(dir, p, std, i); pkg != nil {
			return pkg, nil
		}
	}
	return i.stub(p), nil
}

func (i *importer) repoUnit(p string) *unit {
	// Held across lazyUnit: it adds to a module's byPath and records files.
	i.l.cc.unitMu.Lock()
	defer i.l.cc.unitMu.Unlock()
	if i.mod != nil {
		if u := i.mod.byPath[p]; u != nil {
			return u
		}
	}
	if u := i.l.allPath[p]; u != nil {
		return u
	}
	u := i.l.lazyUnit(i.mod, p)
	if u != nil {
		i.l.cc.lazy = append(i.l.cc.lazy, u)
	}
	return u
}

// lazyUnit makes a unit for a package of a repository module that the index
// holds no file of (a directory it excludes, say), because an import of it
// must still be a real package and not a stub. It is checked when imported and
// carries no facts: none of its files is indexed.
func (l *loader) lazyUnit(m *module, p string) *unit {
	for _, cand := range append([]*module{m}, l.mods...) {
		if cand == nil || cand.file.Path == "" {
			continue
		}
		sub, ok := strings.CutPrefix(p, cand.file.Path+"/")
		if !ok && p != cand.file.Path {
			continue
		}
		dir := cand.dir
		if ok {
			dir = filepath.Join(cand.dir, filepath.FromSlash(sub))
		}
		if cand.notfound[p] || !hasGoFiles(dir) || skipPath(sub+"/x.go") {
			continue
		}
		if _, nested := os.Stat(filepath.Join(dir, "go.mod")); nested == nil && dir != cand.dir {
			continue
		}
		rel, err := filepath.Rel(l.root, dir)
		if err != nil {
			continue
		}
		u := &unit{dir: dir, rel: filepath.ToSlash(rel), mod: cand, importPath: p}
		if !l.scanDir(u) {
			cand.notfound[p] = true
			continue
		}
		cand.byPath[p] = u
		return u
	}
	return nil
}

func (i *importer) importRepo(u *unit, p string) *types.Package {
	l := i.l
	if i.ov != nil {
		if p == i.ov.path {
			return i.ov.pkg
		}
		if pkg, ok := i.ov.rebuilt[p]; ok {
			return pkg
		}
		if r := l.checkPkg(i.job, u); r != nil && r.pkg != nil && dependsOn(r.pkg, i.ov.path, map[*types.Package]bool{}) {
			// The override and its rebuilt packages belong to this worker
			// alone, so a cycle among them is this job's stack.
			key := "rebuild:" + p
			if i.job.inprog[key] {
				return nil
			}
			i.job.inprog[key] = true
			defer delete(i.job.inprog, key)
			r2 := l.checkVariant(i.job, u, varPkg, i.ov, false)
			i.ov.rebuilt[p] = r2.pkg
			return r2.pkg
		}
	}
	r := l.checkPkg(i.job, u)
	if r == nil || r.pkg == nil {
		return nil
	}
	return r.pkg
}

func dependsOn(p *types.Package, target string, seen map[*types.Package]bool) bool {
	if seen[p] {
		return false
	}
	seen[p] = true
	for _, im := range p.Imports() {
		if im.Path() == target || dependsOn(im, target, seen) {
			return true
		}
	}
	return false
}

// stub is the last resort for an import that cannot be found: an empty,
// complete package, so that checking continues and every use of it is an
// error the checker records and does not resolve.
func (i *importer) stub(p string) *types.Package {
	l := i.l
	if i.flags != nil {
		i.flags.stubbed = true
	}
	l.cc.stubMu.Lock()
	defer l.cc.stubMu.Unlock()
	l.missing[p] = struct{}{}
	if s, ok := l.stubs[p]; ok {
		return s
	}
	s := types.NewPackage(p, guessName(p))
	s.MarkComplete()
	l.stubs[p] = s
	l.addStub(s)
	return s
}

// guessName names a stub the way importers conventionally name a package:
// the last element, minus a major-version suffix, a "go-" prefix or ".go"
// suffix.
func guessName(p string) string {
	elems := strings.Split(p, "/")
	n := elems[len(elems)-1]
	if len(elems) > 1 && len(n) >= 2 && n[0] == 'v' && strings.Trim(n[1:], "0123456789") == "" {
		n = elems[len(elems)-2]
	}
	if i := strings.Index(n, ".v"); i > 0 {
		n = n[:i]
	}
	n = strings.TrimPrefix(n, "go-")
	n = strings.TrimSuffix(strings.TrimSuffix(n, ".go"), "-go")
	n = strings.NewReplacer("-", "_", ".", "_").Replace(n)
	if n == "" {
		return "stub"
	}
	return n
}

// locate finds where an import that is not a repository package lives:
// the standard library, then the repository's vendor directory, then the
// module cache. It returns the directory and whether it is the standard
// library, or "" when none has it.
func (l *loader) locate(p string, i *importer) (dir string, std bool) {
	if l.goroot != "" {
		if i.std {
			if d := filepath.Join(l.goroot, "src", "vendor", filepath.FromSlash(p)); l.hasGo(d) {
				return d, true
			}
		}
		first := p
		if k := strings.Index(p, "/"); k >= 0 {
			first = p[:k]
		}
		if !strings.Contains(first, ".") {
			if d := filepath.Join(l.goroot, "src", filepath.FromSlash(p)); l.hasGo(d) {
				return d, true
			}
		}
	}
	if i.std || i.mod == nil {
		return "", false
	}
	if i.mod.vendor != "" {
		if d := filepath.Join(i.mod.vendor, filepath.FromSlash(p)); l.hasGo(d) {
			return d, false
		}
	}
	if d := l.moduleDir(i.mod, p); d != "" {
		return d, false
	}
	return "", false
}

// moduleDir resolves a dependency's directory the way the main module's go.mod
// says: the required version, with `replace` honoured (by version or by a
// local directory), in the module cache's case-escaped layout.
func (l *loader) moduleDir(m *module, p string) string {
	for cand := p; cand != "." && cand != ""; {
		ver, required := m.requirements()[cand]
		if required {
			suffix := strings.TrimPrefix(strings.TrimPrefix(p, cand), "/")
			modPath, modVer, local := cand, ver, ""
			for _, r := range m.replacements() {
				if r.Old != cand || (r.OldVersion != "" && r.OldVersion != ver) {
					continue
				}
				if strings.HasPrefix(r.New, "./") || strings.HasPrefix(r.New, "../") || filepath.IsAbs(r.New) {
					local = r.New
					if !filepath.IsAbs(local) {
						from := m.dir
						if r.Dir != "" {
							from = r.Dir
						}
						local = filepath.Join(from, local)
					}
				} else {
					modPath, modVer = r.New, r.NewVersion
				}
				break
			}
			var base string
			switch {
			case local != "":
				base = local
			case l.modcache != "" && modVer != "":
				base = filepath.Join(l.modcache, escapePath(modPath)+"@"+modVer)
			}
			if base != "" {
				d := filepath.Join(base, filepath.FromSlash(suffix))
				if l.hasGo(d) {
					return d
				}
			}
		}
		k := strings.LastIndex(cand, "/")
		if k < 0 {
			break
		}
		cand = cand[:k]
	}
	return ""
}

// regularFile reports whether a directory entry is a regular file, following
// a symlink. A FIFO, socket or device named *.go is not source, and opening a
// FIFO blocks in open(2) until a writer appears: neither the context nor the
// run's Timeout can interrupt that, so such entries are never opened.
func regularFile(dir string, e os.DirEntry) bool {
	t := e.Type()
	if t.IsRegular() {
		return true
	}
	if t&os.ModeSymlink == 0 {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && fi.Mode().IsRegular()
}

func hasGoFiles(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}

// loadExt type-checks a dependency or standard-library package from source,
// declarations only. Results are shared by directory: one worker loads a
// directory, any other that needs it meanwhile waits for it.
func (l *loader) loadExt(dir, p string, std bool, from *importer) *types.Package {
	f, own := l.cc.fl.enter(from.job, dir)
	if f == nil {
		return nil // a cycle: this stack is already loading dir
	}
	if !own {
		if f.ext == nil || f.ext.err != nil {
			return nil
		}
		return f.ext.pkg
	}
	var e *extEntry
	defer func() {
		if e == nil || l.ctx.Err() != nil {
			l.cc.fl.abandon(dir, f) // not remembered: a later import tries again
			return
		}
		f.ext = e
		l.cc.fl.finish(f)
	}()
	e = l.loadExtOwned(from.job, dir, p, std, from)
	if e == nil || e.err != nil {
		return nil
	}
	return e.pkg
}

// loadExtOwned is loadExt for the worker that owns dir's load. nil means the
// memory ceiling refused it.
func (l *loader) loadExtOwned(j *job, dir, p string, std bool, from *importer) *extEntry {
	if l.memoryExceeded() {
		return nil
	}
	l.depEnter(j)
	defer l.depExit(j)

	ents, err := os.ReadDir(dir)
	if err != nil {
		return &extEntry{err: err}
	}
	// Every candidate file is read ONCE: the build-constraint check and the
	// parse both work from these bytes. A closure of hundreds of packages is
	// tens of thousands of files and opening each twice was the largest single
	// cost of the run.
	var cands []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || !regularFile(dir, e) {
			continue
		}
		cands = append(cands, n)
	}
	data := l.readAll(dir, cands)
	ctxt := l.pure
	ctxt.OpenFile = func(p string) (io.ReadCloser, error) {
		if b, ok := data[p]; ok {
			return io.NopCloser(bytes.NewReader(b)), nil
		}
		return os.Open(p) //nolint:gosec // a file of the Go toolchain or module cache
	}
	var files []string
	for _, n := range cands {
		if ok, err := ctxt.MatchFile(dir, n); err != nil || !ok {
			continue
		}
		files = append(files, filepath.Join(dir, n))
	}
	// With a cache, the direct imports are loaded first, through the normal
	// importer, so the key can name them and a hit can be read against them.
	var deps map[string]*types.Package
	var key string
	if l.cache.on() {
		deps = map[string]*types.Package{}
		var depsMu sync.Mutex
		l.prefetch(j, directImports(files, data), func(kid *job, q string) {
			di := &importer{l: l, job: kid, mod: from.mod, flags: nil, std: std}
			if pkg, err := di.ImportFrom(q, "", 0); err == nil && pkg != nil {
				depsMu.Lock()
				deps[q] = pkg
				depsMu.Unlock()
			}
		})
		key = l.cache.key(p, std, files, data, deps)
		if key != "" && l.session != nil {
			if pkg := l.session.get(l.sessionGen, key, p, deps); pkg != nil {
				l.count(func(s *Stats) { s.Dependencies++; s.SessionHits++ })
				l.cache.setKey(pkg, key)
				return &extEntry{pkg: pkg}
			}
		}
		if key != "" {
			if pkg := l.cache.read(key, p, deps); pkg != nil {
				l.count(func(s *Stats) { s.Dependencies++; s.CacheHits++ })
				l.cache.setKey(pkg, key)
				if l.session != nil {
					l.session.put(l.sessionGen, key, pkg)
				}
				return &extEntry{pkg: pkg}
			}
		}
	}
	asts, parsed := l.parseAll(files, true, data)
	asts = majorityPackage(asts)
	if len(asts) == 0 {
		return &extEntry{err: fmt.Errorf("no Go files")}
	}
	imp := &importer{l: l, job: j, mod: from.mod, flags: nil, std: std}
	errs := 0
	conf := types.Config{
		Importer:         imp,
		FakeImportC:      true,
		IgnoreFuncBodies: true,
		Sizes:            l.sizes,
		Error:            func(error) { errs++ },
	}
	pkg := l.safeCheck(&conf, p, asts, &types.Info{}, &errs, nil)
	l.count(func(s *Stats) {
		s.Dependencies++
		if errs > 0 {
			s.DependencyErrors++
		}
	})
	if l.cache.on() && key != "" && pkg != nil && parsed && errs == 0 && l.ctx.Err() == nil && !l.memoryStopped() && pkg.Complete() && cleanImports(l, pkg, deps) {
		l.cache.setKey(pkg, key)
		l.cache.write(key, pkg)
		if l.session != nil {
			l.session.put(l.sessionGen, key, pkg)
		}
	}
	return &extEntry{pkg: pkg}
}

// readAll reads the named files of a directory in parallel, keyed by the path
// MatchFile will ask for. A file that cannot be read is absent from the map.
func (l *loader) readAll(dir string, names []string) map[string][]byte {
	out := make(map[string][]byte, len(names))
	var mu sync.Mutex
	sem := make(chan struct{}, parseWorkers)
	var wg sync.WaitGroup
	for _, n := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			p := filepath.Join(dir, n)
			b, err := os.ReadFile(p) //nolint:gosec // a file of the Go toolchain or module cache
			if err != nil {
				return
			}
			mu.Lock()
			out[p] = b
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// majorityPackage keeps the files of the most common package clause, so a
// stray `package main` or documentation file cannot poison a package.
func majorityPackage(fs []*ast.File) []*ast.File {
	count := map[string]int{}
	for _, f := range fs {
		count[f.Name.Name]++
	}
	best, n := "", 0
	for name, c := range count {
		if c > n || (c == n && name < best) {
			best, n = name, c
		}
	}
	out := fs[:0]
	for _, f := range fs {
		if f.Name.Name == best {
			out = append(out, f)
		}
	}
	return out
}

// memoryExceeded is the memory ceiling. Every few dependency loads it reads
// the heap; above the limit it collects once and re-reads, and only a live set
// still over the limit stops further loading (the rest become stubs, and the
// result says so).
func (l *loader) memoryExceeded() bool {
	l.cc.memMu.Lock()
	defer l.cc.memMu.Unlock()
	if l.memStopped {
		return true
	}
	l.heapTick++
	if l.heapTick%8 != 0 {
		return false
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	if ms.HeapInuse > l.heapPeak {
		l.heapPeak = ms.HeapInuse
		l.stats.PeakHeapMB = int(l.heapPeak >> 20)
	}
	if ms.HeapInuse <= l.limit {
		return false
	}
	if !l.lastGC.IsZero() && time.Since(l.lastGC) < 2*time.Second {
		// Throttled: GC ran recently, avoid GC thrashing
		return false
	}
	l.lastGC = time.Now()
	runtime.GC()
	runtime.ReadMemStats(&ms)
	if ms.HeapInuse > l.limit {
		l.memStopped = true
		l.stats.Aborted = fmt.Sprintf("stopped loading dependencies at the %d MiB memory ceiling; the rest are stubs", l.limit>>20)
		return true
	}
	return false
}

// noteUnjudged records that variant v of u did not parse. Its report files
// carry no facts; and when it is the package's own variant, every call into
// the package is one the run could not prove either.
func (l *loader) noteUnjudged(dst *Unjudged, u *unit, v variant, report map[string]bool) {
	for abs := range report {
		if rel, ok := l.relOf(abs); ok {
			dst.Files = append(dst.Files, rel)
		}
	}
	if v != varPkg {
		return
	}
	for _, abs := range u.srcFiles {
		if rel, ok := l.relOf(abs); ok {
			dst.Targets = append(dst.Targets, rel)
		}
	}
}

// Unparsed finds, without type-checking anything, what a Check of the same
// options could not judge because a package did not parse: the same discovery,
// the same build constraints and the same parse as Check's, so the two agree
// on which packages are skipped. It is what a full index asks before it has
// run a type check, to carry the last build's proof for those packages.
func Unparsed(ctx context.Context, opts Options) (Unjudged, error) {
	if opts.Root == "" {
		return Unjudged{}, fmt.Errorf("gotypes: no repository root")
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return Unjudged{}, fmt.Errorf("gotypes: %w", err)
	}
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	l := newLoader(ctx, opts, root, env, 0)
	l.work = loadWorkspace(root)
	l.discover(opts.Files)
	for _, u := range l.units {
		if err := ctx.Err(); err != nil {
			return Unjudged{}, fmt.Errorf("gotypes: %w", err) // a partial answer would carry too little
		}
		l.probe(u)
	}
	return l.unjudged.sorted(), nil
}

// probe parses the variants of u that process would check, and records the
// ones that do not parse.
func (l *loader) probe(u *unit) {
	try := func(v variant) bool {
		files, report := l.variantFiles(u, v)
		if len(files) == 0 {
			return true
		}
		if _, ok := l.parseAll(files, false, nil); ok {
			return true
		}
		l.noteUnjudged(&l.unjudged, u, v, report)
		return false
	}
	if len(u.srcFiles) > 0 && !try(varPkg) {
		return
	}
	inPkg, xtest := l.splitTests(u)
	testOK := true
	if len(inPkg) > 0 {
		testOK = try(varTest)
	}
	if len(xtest) > 0 {
		if testOK {
			try(varXTest)
		} else {
			l.noteXTestUnjudged(&l.unjudged, u) // as process does
		}
	}
}

// noteXTestUnjudged records u's external test files as unjudged, for a unit
// whose in-package tests did not parse.
func (l *loader) noteXTestUnjudged(dst *Unjudged, u *unit) {
	if _, report := l.variantFiles(u, varXTest); len(report) > 0 {
		l.noteUnjudged(dst, u, varXTest, report)
	}
}
