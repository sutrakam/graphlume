package deps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/capability/supplychain"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/store"
)

// ServiceOptions configures a Service.
type ServiceOptions struct {
	// RepoRoot is the repository; deps.db is Path(RepoRoot).
	RepoRoot string
	// MaxBytes is deps.max_mb in bytes, for fills.
	MaxBytes int64
	// Imports reads the repository's imports from its index. Only a fill
	// calls it.
	Imports func(ctx context.Context) (Imports, error)
	// Select configures the selection a fill runs.
	Select SelectOptions
	// LazyFill lets a lookup that finds a package not filled, or filled at
	// a version the repository no longer pins, start a fill of that package
	// in the background, outside the request. Off, lookups only read and
	// the answer says to run `graphlume deps warm`.
	LazyFill bool
	// FillTimeout bounds one background fill; 0 is two minutes.
	FillTimeout time.Duration
}

// Service answers dependency lookups for one repository. A lookup only
// reads deps.db, through a read-only open; with LazyFill it may queue work
// that a background goroutine does afterwards, under the deps lock: filling
// the packages a lookup found missing, and recording which packages lookups
// used so eviction keeps them. The answer to the lookup that queued a fill
// says that it is incomplete.
type Service struct {
	opts ServiceOptions

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	running bool
	fill    map[PackageKey]bool
	touch   map[PackageKey]bool
	// verdict is why a fill did not store a package a lookup asked for,
	// under the pin fingerprint it was reached at.
	verdict map[PackageKey]string
	// current is the stored version a fill confirmed is what the
	// repository pins, for a pin the cheap manifest read spells differently.
	current map[PackageKey]string
	// failed is the last background failure, reported once.
	failed      string
	fingerprint string
	pins        map[PackageKey]string
}

// NewService starts a service. Close it to stop background work.
func NewService(opts ServiceOptions) *Service {
	if opts.FillTimeout <= 0 {
		opts.FillTimeout = 2 * time.Minute
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		opts: opts, ctx: ctx, cancel: cancel,
		fill: map[PackageKey]bool{}, touch: map[PackageKey]bool{},
		verdict: map[PackageKey]string{}, current: map[PackageKey]string{},
	}
}

// Close cancels background work and waits for it to stop.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

// Wait blocks until the background work queued so far is done.
func (s *Service) Wait() { s.wg.Wait() }

// Request is one lookup.
type Request struct {
	// Ecosystem is go, npm or pypi; empty tries each in that order.
	Ecosystem string
	// Package is an import path as source writes it: a Go package, an npm
	// specifier ("lodash/fp" is lodash's), a Python module
	// ("requests.adapters" is requests').
	Package string
	// Symbol is a name, or Container.Name; empty lists the package.
	Symbol string
	// Limit bounds the symbols; 0 is DefaultLookupLimit.
	Limit int
}

// Answer is a lookup's result.
type Answer struct {
	// Ecosystem and Package are the stored package the request resolved to;
	// for a package not found, the first one it could have been.
	Ecosystem string
	Package   string
	Result    Result
	// Pinned is the version the repository pins now, where it could be read
	// without running a selection.
	Pinned string
	// Incomplete is true when the answer may lack what deps.db will hold once
	// a fill has run: the package is not filled yet, is stored at a version
	// the repository no longer pins, or a fill is under way. Notes say which.
	Incomplete bool
	// Filling is true when this lookup queued a background fill.
	Filling bool
	Notes   []string
}

// Lookup answers a request from deps.db. It never writes in the request:
// opening, reading and closing are read-only, and what it queues runs on a
// background goroutine after it returns.
func (s *Service) Lookup(ctx context.Context, req Request) (Answer, error) {
	var a Answer
	keys := requestKeys(req)
	if len(keys) == 0 {
		// The caller's mistake, not a fault: invalid_argument, not internal
		// (E2E D17).
		return a, errs.New(errs.KindInvalid, "dependency",
			fmt.Sprintf("%q is not a package import in any ecosystem deps.db reads (go, npm, pypi)", req.Package))
	}
	a.Ecosystem, a.Package = keys[0].Ecosystem, keys[0].ImportPath
	a.Result.Status = StatusNotIndexed

	st, err := s.openReadOnly(ctx)
	if err != nil {
		return a, err
	}
	if st != nil {
		defer func() { _ = st.Close() }()
		for _, k := range keys {
			r, err := st.Lookup(ctx, Query{Ecosystem: k.Ecosystem, ImportPath: k.ImportPath, Symbol: req.Symbol, Limit: req.Limit})
			if err != nil {
				return a, err
			}
			if r.Status != StatusNotIndexed {
				a.Ecosystem, a.Package, a.Result = k.Ecosystem, k.ImportPath, r
				break
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshPins()
	key := PackageKey{a.Ecosystem, a.Package}
	if a.Result.Status == StatusFound {
		a.Pinned = s.pinFor(key, a.Result.Package.Module)
		if a.Pinned != "" && !samePin(a.Result.Package.Version, a.Pinned) && s.current[key] != a.Result.Package.Version+"|"+a.Pinned {
			a.Result.Status = StatusStale
			a.Result.Symbols, a.Result.Truncated = nil, false
		}
	}
	switch a.Result.Status {
	case StatusFound:
		if s.opts.LazyFill {
			s.touch[key] = true
			s.kickLocked()
		}
	case StatusStale:
		a.Incomplete = true
		a.Notes = append(a.Notes, fmt.Sprintf("deps.db holds %s at %s, but the repository now pins %s; its rows are not served.",
			a.Package, a.Result.Package.Version, a.Pinned))
		a.Filling = s.queueLocked(key)
	default:
		if why, ok := s.verdictFor(keys); ok {
			a.Notes = append(a.Notes, why)
			break
		}
		a.Incomplete = true
		a.Filling = s.queueLocked(keys...)
		if !a.Filling {
			a.Notes = append(a.Notes, "deps.db has nothing for "+req.Package+
				" yet; run 'graphlume deps warm' to fill it. Not indexed is not absent.")
		}
	}
	if a.Filling {
		a.Notes = append(a.Notes, "A fill of "+a.Package+" is running in the background, outside this request; ask again in a few seconds.")
	} else if s.running && a.Result.Status != StatusFound {
		a.Incomplete = true
		a.Notes = append(a.Notes, "A deps.db fill is running in the background; this answer may change when it finishes.")
	}
	if s.failed != "" {
		a.Notes = append(a.Notes, "The last background fill failed: "+s.failed)
		s.failed = ""
	}
	if a.Result.Status == StatusFound && a.Result.Package.FilesSkipped > 0 {
		a.Notes = append(a.Notes, fmt.Sprintf("%d file(s) of %s were not read (secret-bearing, generated, oversized or unparseable): a symbol absent here is not proof it does not exist.",
			a.Result.Package.FilesSkipped, a.Package))
	}
	return a, nil
}

// requestKeys are the stored packages a request could mean, in ecosystem
// order.
func requestKeys(req Request) []PackageKey {
	ecos := []string{EcosystemGo, EcosystemNPM, EcosystemPyPI}
	if req.Ecosystem != "" {
		ecos = []string{req.Ecosystem}
	}
	var out []PackageKey
	for _, e := range ecos {
		if p := PackageOf(e, strings.TrimSpace(req.Package)); p != "" {
			out = append(out, PackageKey{e, p})
		}
	}
	return out
}

// openReadOnly opens deps.db for reading, or returns nil when there is none.
func (s *Service) openReadOnly(ctx context.Context) (*Store, error) {
	p := Path(s.opts.RepoRoot)
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	st, err := OpenReadOnly(ctx, p)
	if errors.Is(err, store.ErrDepsForeign) {
		return nil, nil // as good as none; the next fill replaces it
	}
	return st, err
}

// verdictFor is what a fill concluded about the first of keys it reached.
func (s *Service) verdictFor(keys []PackageKey) (string, bool) {
	for _, k := range keys {
		if v, ok := s.verdict[k]; ok {
			return v, true
		}
	}
	return "", false
}

// queueLocked queues keys for a background fill; false when lazy fills are
// off.
func (s *Service) queueLocked(keys ...PackageKey) bool {
	if !s.opts.LazyFill || s.ctx.Err() != nil {
		return false
	}
	for _, k := range keys {
		s.fill[k] = true
	}
	s.kickLocked()
	return true
}

func (s *Service) kickLocked() {
	if s.running || s.ctx.Err() != nil {
		return
	}
	s.running = true
	s.wg.Add(1)
	go s.work()
}

// work drains the queue: one fill of everything queued, one touch of
// everything used, then again until nothing is left.
func (s *Service) work() {
	defer s.wg.Done()
	for {
		s.mu.Lock()
		fill, touch := s.fill, s.touch
		s.fill, s.touch = map[PackageKey]bool{}, map[PackageKey]bool{}
		if len(fill) == 0 && len(touch) == 0 || s.ctx.Err() != nil {
			s.running = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		err := s.runOnce(fill, touch)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.mu.Lock()
			s.failed = err.Error()
			s.mu.Unlock()
		}
	}
}

func sortedPackageKeys(m map[PackageKey]bool) []PackageKey {
	out := make([]PackageKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		return lessKey(out[i].Ecosystem, out[i].ImportPath, out[j].Ecosystem, out[j].ImportPath)
	})
	return out
}

func (s *Service) runOnce(fill, touch map[PackageKey]bool) error {
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.FillTimeout)
	defer cancel()
	st, err := Open(ctx, Path(s.opts.RepoRoot))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	if len(fill) > 0 {
		keys := sortedPackageKeys(fill)
		if _, err := s.Warm(ctx, st, keys...); err != nil {
			return err
		}
	}
	byEco := map[string][]string{}
	for _, k := range sortedPackageKeys(touch) {
		byEco[k.Ecosystem] = append(byEco[k.Ecosystem], k.ImportPath)
	}
	for _, eco := range sortedKeys(byEco) {
		if err := st.Touch(ctx, eco, byEco[eco]...); err != nil {
			return err
		}
	}
	return nil
}

// Warm selects the repository's dependencies and fills st with them: every
// candidate, or only those keys names. It records, for each key it was
// asked about, why it was not stored, so later lookups can say so instead of
// queueing the same fill again.
func (s *Service) Warm(ctx context.Context, st *Store, keys ...PackageKey) (WarmReport, error) {
	var rep WarmReport
	if s.opts.Imports == nil {
		return rep, errors.New("deps: no import reader: the index is needed to know what the repository imports")
	}
	im, err := s.opts.Imports(ctx)
	if err != nil {
		return rep, fmt.Errorf("read the index's imports: %w", err)
	}
	sel, err := Select(ctx, s.opts.RepoRoot, im, s.opts.Select)
	if err != nil {
		return rep, err
	}
	rep.Excluded = sel.Excluded
	if len(keys) > 0 {
		sel = sel.Only(keys...)
	}
	rep.Fill, err = st.Fill(ctx, sel, FillOptions{MaxBytes: s.opts.MaxBytes})
	if errors.Is(err, context.DeadlineExceeded) {
		// The deadline is a bound the caller chose, not a failure: what
		// was stored stays, and what was not reached is reported.
		rep.NotReached = notReached(sel.Candidates, rep.Fill)
		err = nil
	}
	if err != nil {
		return rep, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshPins()
	for _, p := range append(append([]Package(nil), rep.Fill.Indexed...), rep.Fill.Current...) {
		k := PackageKey{p.Ecosystem, p.ImportPath}
		delete(s.verdict, k)
		if pin := s.pinFor(k, p.Module); pin != "" && !samePin(p.Version, pin) {
			s.current[k] = p.Version + "|" + pin
		}
	}
	for _, k := range keys {
		if v := verdictOf(k, rep.Fill, rep.Excluded); v != "" {
			s.verdict[k] = v
		}
	}
	return rep, nil
}

// WarmReport is what Warm did.
type WarmReport struct {
	Fill FillReport
	// Excluded are the imports left out as not direct pins.
	Excluded []Excluded
	// NotReached are the candidates the deadline stopped the fill before,
	// in (ecosystem, import path) order.
	NotReached []Candidate
}

func notReached(cands []Candidate, rep FillReport) []Candidate {
	done := map[PackageKey]bool{}
	for _, p := range append(append([]Package(nil), rep.Indexed...), rep.Current...) {
		done[PackageKey{p.Ecosystem, p.ImportPath}] = true
	}
	for _, sk := range rep.Skipped {
		done[PackageKey{sk.Package.Ecosystem, sk.Package.ImportPath}] = true
	}
	var out []Candidate
	for _, c := range uniqueCandidates(cands) {
		if !done[PackageKey{c.Ecosystem, c.ImportPath}] {
			out = append(out, c)
		}
	}
	return out
}

// verdictOf is why a fill did not store k, or "" when it did.
func verdictOf(k PackageKey, rep FillReport, excluded []Excluded) string {
	for _, p := range append(append([]Package(nil), rep.Indexed...), rep.Current...) {
		if p.Ecosystem == k.Ecosystem && p.ImportPath == k.ImportPath {
			return ""
		}
	}
	for _, sk := range rep.Skipped {
		if sk.Package.Ecosystem == k.Ecosystem && sk.Package.ImportPath == k.ImportPath {
			return k.ImportPath + " could not be stored: " + sk.Reason
		}
	}
	for _, m := range rep.Missing {
		if m.Ecosystem == k.Ecosystem && m.ImportPath == k.ImportPath {
			return fmt.Sprintf("%s %s is pinned but %s", m.ImportPath, m.Version, m.Reason)
		}
	}
	for _, x := range excluded {
		if x.Ecosystem == k.Ecosystem && x.ImportPath == k.ImportPath {
			return k.ImportPath + " is not indexed: " + x.Reason
		}
	}
	return k.ImportPath + " is not imported by any file in the index (or is the standard library or this repository's own code), so deps.db does not index it"
}

// pinFiles are the manifests and lockfiles a pin is read from.
var pinFiles = []string{
	"go.mod", "package.json", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock",
	"pyproject.toml", "poetry.lock", "uv.lock",
}

// refreshPins drops what was concluded under manifests and lockfiles that
// have changed since: their size and modification time are the fingerprint.
func (s *Service) refreshPins() {
	files := append([]string(nil), pinFiles...)
	if reqs, err := filepath.Glob(filepath.Join(s.opts.RepoRoot, "requirements*.txt")); err == nil {
		for _, r := range reqs {
			files = append(files, filepath.Base(r))
		}
	}
	sort.Strings(files)
	var b strings.Builder
	for _, f := range files {
		if fi, err := os.Stat(filepath.Join(s.opts.RepoRoot, f)); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", f, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	if fp := b.String(); fp != s.fingerprint {
		s.fingerprint = fp
		s.pins = map[PackageKey]string{}
		s.verdict = map[PackageKey]string{}
		s.current = map[PackageKey]string{}
	}
}

// pinFor is the version the repository's manifests pin module at, read
// without running a selection; "" when it cannot be read that way.
func (s *Service) pinFor(k PackageKey, module string) string {
	if v, ok := s.pins[k]; ok {
		return v
	}
	v := s.readPin(k.Ecosystem, module)
	s.pins[k] = v
	return v
}

func (s *Service) readPin(eco, module string) string {
	root := s.opts.RepoRoot
	res := supplychain.NewResolver(repoReader(root))
	switch eco {
	case EcosystemGo, EcosystemNPM:
		name := "go.mod"
		if eco == EcosystemNPM {
			name = "package.json"
		}
		mf, ok, err := readManifest(root, name)
		if err != nil || !ok {
			return ""
		}
		for _, d := range mf.Dependencies {
			if d.Name == module && !d.Indirect {
				v, _, _ := pinnedVersion(res, d, name)
				return v
			}
		}
	case EcosystemPyPI:
		decls, err := pythonDeclarations(root)
		if err != nil {
			return ""
		}
		if d, ok := decls[pyNormalize(module)]; ok {
			v, _, _ := pinnedVersion(res, d.dep, d.manifest)
			return v
		}
	}
	return ""
}

// samePin reports whether a stored version is the pin. A Go module replaced
// by another at a version is stored as "v1 => path v2", whose pin is v2.
func samePin(stored, pin string) bool {
	return stored == pin || strings.HasSuffix(stored, " "+pin)
}
