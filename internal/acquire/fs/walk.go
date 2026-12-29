// Package fs is the acquisition layer's front door: it decides which files in a
// repository are worth indexing and fingerprints them.
//
// Two properties govern the design.
//
//  1. THE REPOSITORY IS UNTRUSTED. Everything this package reads — directory
//     entries, symlink targets, .gitignore rules, .graphlume.yml globs — is
//     attacker-controlled the moment someone clones a hostile repo. So symlinks
//     are never followed out of the root, config Exclude patterns cannot be
//     negated away, and ignore-file parsing is fuzzed. Spec §33.
//
//  2. OUTPUT MUST BE BYTE-FOR-BYTE REPRODUCIBLE. A determinism gate downstream
//     compares two index runs of the same tree. The walk is concurrent, so
//     discovery order is nondeterministic by construction; results are
//     therefore sorted by path before they leave Walk. Nothing else in the
//     pipeline is allowed to depend on arrival order.
//
// Note the import alias: this package is named fs, so the standard library's
// io/fs is imported as iofs.
package fs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/langdetect"
)

// DefaultMaxFileSize is the largest file that will be hashed and offered to the
// parsers. Generated bundles and checked-in datasets dominate the tail of every
// real repository and yield nothing useful per byte spent.
//
// It is the same number as parse.DefaultMaxSourceBytes on purpose: there is one
// size limit. A file under it is read, hashed, parsed and text-indexed; a file
// over it is recorded as skipped with reason too_large and its size, and is
// named by `graphlume index` and `graphlume status`. A repository changes the
// limit with index.max_file_bytes in .graphlume.yml (config.Config.MaxFileBytes).
const DefaultMaxFileSize int64 = config.DefaultMaxFileBytes

// binarySniffLen is git's own heuristic window: a NUL byte within the first
// 8000 bytes means binary. Matching git matters more than being clever here,
// because users reason about GraphLume's file set by comparing it to git's.
const binarySniffLen = 8000

// Skip reasons. These are stable identifiers, not prose: they end up in the
// index and in `graphlume doctor` output, so changing one is a schema change.
const (
	SkipTooLarge      = "too_large"
	SkipBinary        = "binary"
	SkipSymlink       = "symlink"
	SkipSymlinkEscape = "symlink_escapes_root"
	SkipIrregular     = "irregular"
	SkipUnreadable    = "unreadable"
	SkipDataDump      = "data_dump"
	SkipControlChar   = "control_char_in_path"
	SkipLFSPointer    = "lfs_pointer"
)

// Discovered is one file found by the walk, with everything needed to decide
// whether it changed since the last run. Field names and JSON tags mirror
// model.File so the registry layer can map across without translation.
type Discovered struct {
	// Path is repo-relative and ALWAYS uses forward slashes, on every OS. The
	// content hash of an index must not differ between a Windows and a Linux
	// run of the same commit.
	Path     string `json:"path"`
	Language string `json:"language"` // "" when unrecognised

	// DetectedBy is how Language was decided: one of the langdetect.Method
	// values. "extension_ambiguous" marks a language that is a guess from an
	// extension several languages share, which is the first thing to check
	// when such a file then parses into nothing.
	DetectedBy string `json:"detected_by,omitempty"`

	// Recognised names what the content is when no grammar exists for it
	// ("coq", "mumps"). Language is then empty and the file is not parsed.
	Recognised string `json:"recognised,omitempty"`

	// ContentHash is the hex sha256 of the file's bytes. Empty for skipped
	// files: we deliberately do not read a file we have decided not to index,
	// so claiming a hash for it would be a fabrication.
	ContentHash string `json:"content_hash,omitempty"`

	SizeBytes   int64 `json:"size_bytes"`
	ModTimeUnix int64 `json:"mod_time_unix"`

	Skipped    bool   `json:"skipped"`
	SkipReason string `json:"skip_reason,omitempty"`

	// Unread is true when this walk did not open the file: its size and times
	// matched what an earlier pass recorded, so ContentHash (or the binary
	// skip) is that pass's and not a fresh reading. Only WalkTrusting sets
	// it; see trust.go for the rule and what it does not cover.
	Unread bool `json:"-"`

	// Oversized is true for a text file over the size limit that is read all
	// the same, up to config.OversizedScanMaxBytes: it is hashed and its text
	// is indexed for search, but never parsed (see parse.ScanDefinitions).
	// Not Skipped; the reader must pass ScanLimit to the read.
	Oversized bool `json:"oversized,omitempty"`

	// HashDeferred is set when the walker ran WithDeferredHash: it read the
	// head only, and ContentHash is empty until the reader hashes the bytes
	// it parsed (pipeline.adoptReadHash). Never set on a skipped file.
	HashDeferred bool `json:"-"`

	// Generated and Vendored are the root .gitattributes' linguist-generated
	// and linguist-vendored answers for this path (see LinguistClass). Never
	// set on a skipped file.
	Generated bool `json:"-"`
	Vendored  bool `json:"-"`
}

// Option adjusts a Walker. The knobs here are operational rather than
// repository-scoped: a hostile repo must not be able to spawn workers, and the
// size ceiling it CAN set (index.max_file_bytes) is validated against a hard
// maximum in config.Config.Validate before it reaches this package.
type Option func(*Walker)

// WithDeferredHash makes the walk read only each file's head: enough for the
// binary sniff and for language detection. The full build hashes the bytes it
// parses instead (one read per file, not two). Never use it with a Trust: an
// empty hash is never trusted, so every file would be re-read.
func WithDeferredHash() Option {
	return func(w *Walker) { w.deferHash = true }
}

// WithMaxFileSize overrides DefaultMaxFileSize. A value <= 0 restores the
// default rather than disabling the limit, because an unbounded limit is a
// memory-exhaustion primitive.
func WithMaxFileSize(n int64) Option {
	return func(w *Walker) {
		if n <= 0 {
			n = DefaultMaxFileSize
		}
		w.maxFileSize = n
	}
}

// WithWorkers overrides the concurrency bound, which defaults to
// runtime.NumCPU(). Mainly for tests that want a deterministic single-threaded
// walk.
func WithWorkers(n int) Option {
	return func(w *Walker) {
		if n < 1 {
			n = 1
		}
		w.workers = n
	}
}

// Walker discovers indexable files beneath a repository root. It is safe for
// concurrent use and holds no state between calls to Walk.
type Walker struct {
	// capture carries only index.capture, for Captures.
	capture config.Config

	// deferHash makes inspect read only the head of each file; see
	// WithDeferredHash.
	deferHash bool

	// root is absolute and fully symlink-resolved. Resolving once, here, is
	// what makes the containment check in withinRoot meaningful: on macOS
	// /tmp is itself a symlink to /private/tmp, so an unresolved root would
	// make every file under it look like an escape.
	root string

	include []pattern
	exclude []excludePattern

	// trackedSourceDirs holds repo-relative slash-separated directory paths
	// that contain (directly or transitively) a git-tracked file. Default
	// build-output excludes do not drop these dirs: build output is untracked.
	trackedSourceDirs map[string]bool

	// gitExcludes are git's exclude files outside the tree (core.excludesFile,
	// then .git/info/exclude), read at the start of every walk. It waits for
	// the git runs NewWalker started (startGitExcludeFiles).
	gitExcludes func() []string

	// detector decides each file's language. It carries the repository's
	// index.language_overrides, which is why it belongs to the walker rather
	// than being a package-level function: the same file can be a different
	// language in a different repository.
	detector *langdetect.Detector

	// includeHidden is the subset of include whose globs name a hidden
	// component, which is the only way to bring back something the hidden-file
	// rule leaves out. See hidden.go.
	includeHidden []pattern

	maxFileSize int64
	scanBound   int64
	// includeDataDumps is index.include_data_dumps; see datadump.go.
	includeDataDumps bool
	// submodules is index.submodules; see linkedgit.go.
	submodules bool
	workers    int

	// nested is what the last finished walk found: the folders below the
	// root that hold an index of their own. See NestedIndexes.
	nestedMu sync.Mutex
	nested   []string
	// dirs is every folder below the root the last finished walk entered.
	// See Dirs.
	dirs []string

	// linguist is the root .gitattributes' linguist-generated and
	// linguist-vendored rules, read once on first use. See LinguistClass.
	linguistOnce sync.Once
	linguist     []linguistRule
}

// NestedIndexes lists, sorted and slash-separated, the folders below the root
// that the last finished walk entered and found an index of their own in
// (a .graphlume folder). A folder the walk left out (excluded, ignored, or
// inside another index) is not covered by this index and is not listed.
func (w *Walker) NestedIndexes() []string {
	w.nestedMu.Lock()
	defer w.nestedMu.Unlock()
	return slices.Clone(w.nested)
}

func (w *Walker) setNested(found []string) {
	slices.Sort(found)
	w.nestedMu.Lock()
	w.nested = found
	w.nestedMu.Unlock()
}

// Dirs lists, slash-separated and in no set order, every folder below the
// root that the last finished walk entered, those holding no file included.
// A file added to a folder changes that folder's modification time and no
// other: a check that stats these folders sees a file added where the walk
// found nothing (internal/cli/diskfresh.go).
func (w *Walker) Dirs() []string {
	w.nestedMu.Lock()
	defer w.nestedMu.Unlock()
	return slices.Clone(w.dirs)
}

// finished records what a walk found that outlives it.
func (w *Walker) finished(st *walkState) {
	w.setNested(st.nested)
	w.nestedMu.Lock()
	w.dirs = st.dirs
	w.nestedMu.Unlock()
}

// NewWalker compiles cfg's include/exclude globs and validates root.
func NewWalker(root string, cfg config.Config, opts ...Option) (*Walker, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("walker: root must not be empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("walker: resolve root %q: %w", root, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("walker: resolve symlinks in root %q: %w", abs, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("walker: stat root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("walker: root %q is not a directory", resolved)
	}

	w := &Walker{
		root:        filepath.Clean(resolved),
		maxFileSize: DefaultMaxFileSize,
		scanBound:   config.OversizedScanMaxBytes,
		workers:     runtime.NumCPU(),
	}
	if cfg.MaxFileBytes > 0 {
		w.maxFileSize = cfg.MaxFileBytes
	}
	w.includeDataDumps = cfg.IncludeDataDumps
	w.submodules = cfg.Submodules
	w.capture = config.Config{Capture: cfg.Capture}

	include := cfg.Include
	if len(include) == 0 {
		include = []string{"**"}
	}
	for _, g := range include {
		if p, ok := compilePattern(g, ""); ok {
			w.include = append(w.include, p)
			if !p.negate && namesHidden(g) {
				w.includeHidden = append(w.includeHidden, p)
			}
		}
	}
	if len(w.include) == 0 {
		// A config whose include list compiled to nothing would silently index
		// an empty repository. Fail loudly instead.
		return nil, fmt.Errorf("walker: index.include %v contains no usable pattern", cfg.Include)
	}

	buildDefaults := make(map[string]bool)
	for _, pat := range config.DefaultBuildOutputExcludes() {
		buildDefaults[pat] = true
	}
	hasBuildDefault := false
	for _, g := range cfg.Exclude {
		p, ok := compilePattern(g, "")
		if !ok {
			continue
		}
		// SECURITY: exclusions are additive defaults that a repository must
		// never be able to remove. .graphlume.yml is attacker-controlled and its
		// exclude list is appended to the defaults (see config.applyRepo), so a
		// repo could otherwise smuggle in "!.git/**" and have GraphLume index
		// the object store. This is the enforcement point.
		//
		// Negated entries are discarded rather than coerced into positive ones:
		// rewriting "!**" as "**" would honour the letter of the rule while
		// handing a repository a way to blank its own index. An exclude list
		// has no use for negation in the first place.
		if p.negate {
			continue
		}
		isBuild := buildDefaults[g]
		if isBuild {
			hasBuildDefault = true
		}
		w.exclude = append(w.exclude, excludePattern{p: p, buildDefault: isBuild})
	}
	// git's exclude files outside the tree (gitexclude.go): their names are
	// asked once, in the background while the walker is set up, and their
	// rules read on every walk.
	w.gitExcludes = startGitExcludeFiles(w.root)

	if hasBuildDefault {
		dirs, err := loadTrackedSourceDirs(w.root)
		if err != nil {
			return nil, err
		}
		w.trackedSourceDirs = dirs
	}

	if err := langdetect.CheckLanguages(cfg.Languages); err != nil {
		return nil, fmt.Errorf("walker: %w", err)
	}
	overrides := make([]langdetect.Override, 0, len(cfg.LanguageOverrides))
	for _, o := range cfg.LanguageOverrides {
		ov := langdetect.Override{Pattern: o.Pattern, Language: o.Language}
		// Compiled by the matcher index.include and index.exclude use, so one
		// glob dialect covers the whole file. A negated pattern has no meaning
		// in a map from files to languages and is left unusable, which New
		// reports.
		if p, ok := compilePattern(o.Pattern, ""); ok && !p.negate {
			ov.Match = func(rel string) bool { return p.match(rel, false) }
		}
		overrides = append(overrides, ov)
	}
	det, err := langdetect.New(overrides)
	if err != nil {
		return nil, fmt.Errorf("walker: %w", err)
	}
	w.detector = det

	for _, opt := range opts {
		opt(w)
	}
	return w, nil
}

// Detect decides the language of one file from its path and content, exactly
// as Walk does for the same bytes.
//
// For callers that already hold a file's content: incremental re-indexing
// reads a changed file once and must not arrive at a different language than
// the full walk did. src may be the whole file; only its head is examined. The
// directory is listed only for a header whose content settles nothing.
func (w *Walker) Detect(rel string, src []byte) langdetect.Result {
	head := src
	if len(head) > langdetect.HeadBytes {
		head = head[:langdetect.HeadBytes]
	}
	if head == nil {
		head = []byte{}
	}
	return w.detect(rel, head, int64(len(src)), func() langdetect.Neighbours {
		var n langdetect.Neighbours
		// Listed through the root, as the walk lists it: no component of rel
		// can lead outside the repository, and a FIFO does not block.
		root, err := os.OpenRoot(w.root)
		if err != nil {
			return n
		}
		defer func() { _ = root.Close() }()
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		entries, err := readDirIn(root, osRel(dir))
		if err != nil {
			return n
		}
		observeNeighbours(&n, entries)
		return n
	})
}

// detect decides the language of a file from its head and size. A file the
// repository marks as generated or vendored is not taken as plain text: with
// no language, its text is the bulk nobody asks for.
func (w *Walker) detect(rel string, head []byte, size int64, siblings func() langdetect.Neighbours) langdetect.Result {
	r := w.detector.DetectSized(rel, head, size, siblings)
	if r.Language == langdetect.PlainText && r.Method == langdetect.ByContent {
		if generated, vendored := w.LinguistClass(rel); generated || vendored {
			return w.detector.Detect(rel, head, siblings)
		}
	}
	return r
}

// DetectUnread decides the language of a file whose content was not read, as
// the walk decides it for a file it skipped: by name, never by an empty head.
// Detect(rel, nil) reads nil as an empty file, which is named for certain
// where an unread one is a guess.
func (w *Walker) DetectUnread(rel string) langdetect.Result {
	return w.detector.Detect(rel, nil, nil)
}

// directoryMayDecide reports whether an unchanged file's language may have
// changed with the files beside it, so that it must be read rather than
// trusted. That holds for a header whose content settled nothing (the earlier
// pass named it by extension or by its neighbours) when the directory as it
// is now places it differently. The content is unchanged and settled nothing,
// so a one-byte head no content rule claims stands in for it.
func (w *Walker) directoryMayDecide(rel string, k Known, siblings func() langdetect.Neighbours) bool {
	if k.DetectedBy != string(langdetect.ByExtension) && k.DetectedBy != string(langdetect.ByNeighbours) {
		return false
	}
	if !w.detector.NeedsContent(rel) {
		return false
	}
	r := w.detector.Detect(rel, []byte("x"), siblings)
	return r.Language != k.Language || string(r.Method) != k.DetectedBy
}

// observeNeighbours summarises the files of one directory. Every entry that
// is not a directory counts, ignored or not: what a header sits beside is a
// fact about the directory, and the full walk and a single-file re-index must
// see the same one.
func observeNeighbours(n *langdetect.Neighbours, entries []iofs.DirEntry) {
	for _, e := range entries {
		if !e.IsDir() {
			n.Observe(e.Name())
		}
	}
}

// Root reports the absolute, symlink-resolved repository root.
func (w *Walker) Root() string { return w.root }

// MaxFileSize reports the size limit this walker enforces, so the parsers can
// be given the same one and a skipped file can be recorded with the limit it
// exceeded.
func (w *Walker) MaxFileSize() int64 { return w.maxFileSize }

// ScanLimit is the largest file the walk reads: the size limit, or for a
// text file over it, config.OversizedScanMaxBytes.
func (w *Walker) ScanLimit() int64 { return max(w.maxFileSize, w.scanBound) }

// WithScanBound overrides config.OversizedScanMaxBytes, the largest text file
// over the size limit that is still read. A bound at or under the size limit
// turns the feature off: every file over the limit is too large. For tests.
func WithScanBound(n int64) Option {
	return func(w *Walker) { w.scanBound = n }
}

// Captures reports whether index.capture keeps the named family of nodes and
// edges (config.CaptureFields, config.CaptureIO).
func (w *Walker) Captures(group string) bool { return w.capture.CaptureEnabled(group) }

// CaptureSet is index.capture as a run records it: all when every family is
// kept (the setting unset), and the kept families otherwise.
func (w *Walker) CaptureSet() (kept []string, all bool) {
	if w.capture.Capture == nil {
		return nil, true
	}
	kept = []string{}
	for _, g := range config.CaptureGroups {
		if w.capture.CaptureEnabled(g) {
			kept = append(kept, g)
		}
	}
	if len(kept) == len(config.CaptureGroups) {
		return nil, true
	}
	return kept, false
}

// Walk discovers every indexable file beneath the root.
//
// The returned slice is sorted by Path and includes skipped files, so callers
// can distinguish "not present" from "present but not indexed" — the difference
// between a deleted file and an oversized one.
func (w *Walker) Walk(ctx context.Context) ([]Discovered, error) {
	return w.WalkTrusting(ctx, nil)
}

// WalkStream streams every discovered file beneath the root to fn as it is found,
// avoiding buffering 1,000,000 files in a single contiguous slice in memory.
//
// Unlike Walk, the order is NOT sorted: directories are read in parallel, so a
// caller that needs a deterministic order must impose one itself. fn is called
// from one goroutine at a time, never while the walker holds its own lock, so
// it may block (for example on a channel send) without stalling bookkeeping.
// An error from fn stops the walk and is returned.
func (w *Walker) WalkStream(ctx context.Context, fn func(Discovered) error) error {
	return w.WalkStreamTrusting(ctx, nil, fn)
}

// WalkStreamTrusting streams discovered files with trust-cache acceleration.
func (w *Walker) WalkStreamTrusting(ctx context.Context, trust *Trust, fn func(Discovered) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fn == nil {
		return errors.New("walker: WalkStream requires a non-nil callback")
	}

	// A callback error cancels the walk; the caller's own cancellation still
	// reaches it through the parent.
	walkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return fmt.Errorf("read repository root %q: %w", w.root, err)
	}
	defer func() { _ = root.Close() }()
	st := &walkState{w: w, root: root, ctx: walkCtx, done: walkCtx.Done(), trust: trust, onEmit: fn, stop: cancel, staged: w.StagedFiles()}
	if n := w.workers - 1; n > 0 {
		st.sem = make(chan struct{}, n)
	}

	st.walkDir(w.root, "", gitExcludeRules(w.gitExcludeFiles()))
	st.wg.Wait()

	if err := st.firstErr(); err != nil {
		return err
	}
	w.finished(st)
	return nil
}

// WalkTrusting is Walk for a tree an earlier pass has already read. A file
// whose size and times match what that pass recorded, and whose times are old
// enough to be believed, is returned with the recorded hash and Unread set,
// without being opened. Everything else is read and hashed exactly as Walk
// does. A nil trust is Walk.
//
// The rule, its reasoning and its limits are in trust.go. The saving is the
// difference between one stat and one open, read and close per file, which is
// most of what a pass over an unchanged tree costs.
func (w *Walker) WalkTrusting(ctx context.Context, trust *Trust) ([]Discovered, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(w.root)
	if err != nil {
		return nil, fmt.Errorf("read repository root %q: %w", w.root, err)
	}
	defer func() { _ = root.Close() }()
	st := &walkState{w: w, root: root, ctx: ctx, done: ctx.Done(), trust: trust, staged: w.StagedFiles()}
	// One slot per worker beyond the caller's own goroutine, which does real
	// work rather than blocking on a queue.
	if n := w.workers - 1; n > 0 {
		st.sem = make(chan struct{}, n)
	}

	st.walkDir(w.root, "", gitExcludeRules(w.gitExcludeFiles()))
	st.wg.Wait()

	if err := st.firstErr(); err != nil {
		return nil, err
	}
	w.finished(st)
	st.dropStaged()

	slices.SortFunc(st.out, func(a, b Discovered) int { return strings.Compare(a.Path, b.Path) })
	return st.out, nil
}

type walkState struct {
	w *Walker
	// root is the repository root, opened once for the walk. Every directory
	// and file the walk reads is opened through it (rootopen.go), so nothing
	// swapped in after a listing can lead the read outside the repository.
	// os.Root is safe for concurrent use.
	root *os.Root
	ctx  context.Context
	done <-chan struct{} // ctx.Done(), hoisted so the hot path never calls it

	// trust is read-only for the whole walk, so workers share it unlocked.
	trust *Trust

	// staged is what a compiler pass had written into the tree when the walk
	// began (staged.go). Read-only for the whole walk.
	staged StagedFiles

	sem chan struct{}
	wg  sync.WaitGroup

	// mu guards both out and err. Results arrive from every worker, and the
	// first error wins so a cancelled walk reports context.Canceled rather
	// than whichever goroutine noticed last.
	mu     sync.Mutex
	out    []Discovered
	err    error
	nested []string // folders below the root holding their own index
	dirs   []string // folders below the root the walk entered
	onEmit func(Discovered) error

	// emitMu serialises onEmit calls without holding mu, so a callback that
	// blocks does not stall error bookkeeping. stop cancels the walk when the
	// callback fails.
	emitMu sync.Mutex
	stop   context.CancelFunc

	// trackedIgnored is what git tracks that the ignore rules exclude, read
	// once per walk when the first rule excludes anything (tracked.go). Per
	// walk, not per walker: watch keeps one walker across updates, and a set
	// read before .gitignore grew a line dropped the tracked files it newly
	// covered.
	trackedIgnoredOnce sync.Once
	trackedIgnored     *trackedIgnored
	trackedIgnoredErr  error
}

func (st *walkState) fail(err error) {
	st.mu.Lock()
	if st.err == nil {
		st.err = err
	}
	st.mu.Unlock()
}

func (st *walkState) firstErr() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.err
}

func (st *walkState) emit(d Discovered) {
	if st.onEmit != nil {
		if st.isStaged(st.staged, &d) {
			return
		}
		st.emitMu.Lock()
		err := st.onEmit(d)
		st.emitMu.Unlock()
		if err != nil {
			st.fail(err)
			if st.stop != nil {
				st.stop()
			}
		}
		return
	}
	st.mu.Lock()
	st.out = append(st.out, d)
	st.mu.Unlock()
}

// cancelled is checked once per directory entry, from every worker. A plain
// ctx.Err() would take the context's mutex on each call and turn cancellation
// checking into the walk's contention point; a non-blocking receive on Done
// does not.
func (st *walkState) cancelled() bool {
	select {
	case <-st.done:
		return true
	default:
		return false
	}
}

// walkDir processes one directory. rel is its repo-relative slash path ("" for
// the root) and rules are the ignore rules inherited from its ancestors.
func (st *walkState) walkDir(dir, rel string, rules ruleSet) {
	if st.cancelled() {
		st.fail(st.ctx.Err())
		return
	}

	entries, err := readDirIn(st.root, osRel(rel))
	if err != nil {
		// One unreadable directory must not sink the run, but it must not
		// vanish either: an index that silently omits a subtree looks identical
		// to one where the subtree was deleted. Record it and continue.
		if rel == "" {
			st.fail(fmt.Errorf("read repository root %q: %w", dir, err))
			return
		}
		st.emit(Discovered{Path: rel, Skipped: true, SkipReason: SkipUnreadable})
		return
	}

	if rel != "" {
		st.mu.Lock()
		st.dirs = append(st.dirs, rel)
		st.mu.Unlock()
	}

	rules = loadDirRules(st.root, rules, rel, entries)

	// Computed at most once per directory, and only if a header in it needs
	// placing by what it sits beside. walkDir handles a directory's entries on
	// one goroutine, so the memo needs no lock.
	var (
		neighbours     langdetect.Neighbours
		haveNeighbours bool
	)
	siblings := func() langdetect.Neighbours {
		if !haveNeighbours {
			observeNeighbours(&neighbours, entries)
			haveNeighbours = true
		}
		return neighbours
	}

	// Change times, when the FileInfo has none (Windows): read for the whole
	// directory at once, only if a file in it is checked against trust.
	var (
		dirTimes     map[string]int64
		haveDirTimes bool
	)
	ctimeOf := func(info iofs.FileInfo) (int64, bool) {
		if t, ok := changeTimeUnix(info); ok {
			return t, true
		}
		if !haveDirTimes {
			dirTimes, haveDirTimes = dirChangeTimes(dir), true
		}
		t, ok := dirTimes[info.Name()]
		return t, ok
	}

	for _, entry := range entries {
		if st.cancelled() {
			st.fail(st.ctx.Err())
			return
		}

		name := entry.Name()
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		isSymlink := entry.Type()&iofs.ModeSymlink != 0
		isDir := entry.IsDir() && !isSymlink
		// One split of the path serves every rule it is tested against below.
		rp := relPath{rel: childRel}

		// Config exclusions are checked first and cannot be negated; see
		// NewWalker. Checking them before the repo's own ignore rules also
		// means a repo cannot make GraphLume spend time inside node_modules.
		if st.w.configExcludedPath(&rp, isDir) {
			continue
		}
		// Hidden entries that are editor or tool state, by the rule in
		// hidden.go. Checked here, before the symlink and ignore-file logic,
		// for the same reason config exclusions are: nothing a repository
		// commits should be able to make the walk enter `.git`.
		if st.w.hiddenExcluded(childRel, name, isDir) {
			if isDir && name == IndexDirName && rel != "" {
				st.mu.Lock()
				st.nested = append(st.nested, rel)
				st.mu.Unlock()
			}
			continue
		}
		// Joined only for an entry no exclusion rule has dropped.
		childPath := filepath.Join(dir, name)

		if isSymlink {
			if HasControlChar(childRel) {
				st.emit(st.w.controlPath(childRel))
				continue
			}
			st.emit(st.symlink(childPath, childRel))
			continue
		}

		if isDir {
			childRules := rules
			if rules.tracked != nil {
				// Inside an excluded directory: only where a tracked file is.
				if !rules.tracked.dirs[childRel] || ownRuleExcludes(rules.prunedBy(&rp)) {
					continue
				}
			} else if p := rules.prunedBy(&rp); p != nil {
				// A directory the rules exclude is entered when git tracks
				// something in it, and then only for those files.
				if p.own {
					continue
				}
				kept, err := st.trackedIgnoredFiles()
				if err != nil {
					st.fail(err)
					return
				}
				if !kept.dirs[childRel] {
					continue
				}
				childRules.tracked = kept
			}
			if st.w.linkedCheckout(st.root, childRel) {
				continue
			}
			st.descend(childPath, childRel, childRules)
			continue
		}

		if rules.tracked != nil {
			if !rules.tracked.files[childRel] || ownRuleExcludes(rules.ignoredBy(&rp)) {
				continue
			}
		} else if p := rules.ignoredBy(&rp); p != nil {
			// A tracked file is not ignored, whatever .gitignore says: that
			// file only keeps untracked files out (tracked.go).
			if p.own {
				continue
			}
			kept, err := st.trackedIgnoredFiles()
			if err != nil {
				st.fail(err)
				return
			}
			if !kept.files[childRel] {
				continue
			}
		}
		if !st.w.includedPath(&rp) {
			continue
		}
		// Not opened: the path itself is the hazard (controlpath.go). A
		// directory with such a name is still entered, so each file under it
		// is recorded here with this reason rather than vanishing.
		if HasControlChar(childRel) {
			st.emit(st.w.controlPath(childRel))
			continue
		}

		switch {
		case entry.Type()&iofs.ModeSymlink != 0:
			st.emit(st.symlink(childPath, childRel))
		case entry.Type().IsRegular():
			st.emit(st.w.inspect(st.root, childRel, entry, siblings, st.trust, ctimeOf))
		default:
			// Sockets, devices and FIFOs. Opening a FIFO blocks until a writer
			// appears, which would hang the indexer indefinitely on a
			// repository that commits one; never open them.
			st.emit(Discovered{Path: childRel, Skipped: true, SkipReason: SkipIrregular})
		}
	}
}

// descend visits a subdirectory, on a new goroutine when a worker slot is free.
//
// Trying the semaphore non-blockingly and otherwise recursing inline is what
// keeps this deadlock-free: a bounded pool fed from a channel can wedge when
// every worker is blocked publishing more work, whereas inline recursion always
// makes progress.
func (st *walkState) descend(dir, rel string, rules ruleSet) {
	select {
	case st.sem <- struct{}{}:
		st.wg.Add(1)
		go func() {
			defer st.wg.Done()
			defer func() { <-st.sem }()
			st.walkDir(dir, rel, rules)
		}()
	default:
		st.walkDir(dir, rel, rules)
	}
}

// symlink classifies a symbolic link. Links are never followed.
//
// PATH TRAVERSAL IS IN THE THREAT MODEL. A repository can commit a symlink
// named `config.go` pointing at /etc/passwd or ../../secrets; following it
// would hash and index host data, and an agent would then happily quote it. We
// resolve the target purely to report *why* the link was skipped, and the
// containment test uses the symlink-resolved root so that macOS's /tmp ->
// /private/tmp does not read as an escape.
//
// Links that stay inside the root are skipped too. Following them cannot leak
// data, but it creates cycles and indexes the same content under two paths,
// and git does not follow them either.
func (st *walkState) symlink(full, rel string) Discovered {
	d := Discovered{Path: rel, Skipped: true, SkipReason: SkipSymlink}
	// A link is never opened, so its language is whatever the name says.
	d.setDetection(st.w.detector.Detect(rel, nil, nil))

	target, err := filepath.EvalSymlinks(full)
	if err != nil {
		// Broken or cyclic link. Unresolvable is not the same as escaping, but
		// both are skipped.
		d.SkipReason = SkipUnreadable
		return d
	}
	if !withinRoot(st.w.root, target) {
		d.SkipReason = SkipSymlinkEscape
	}
	return d
}

// withinRoot reports whether target is root or lies beneath it. Both arguments
// must already be absolute, cleaned and symlink-resolved.
func withinRoot(root, target string) bool {
	target = filepath.Clean(target)
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+string(filepath.Separator))
}

// setDetection records what language detection concluded.
func (d *Discovered) setDetection(r langdetect.Result) {
	d.Language = r.Language
	d.DetectedBy = string(r.Method)
	d.Recognised = r.Recognised
}

// headPool recycles the buffers that carry a file's first bytes from the
// hashing loop to language detection. Only files whose extension is ambiguous
// or unknown take one, and nothing keeps it past inspect.
var headPool = sync.Pool{New: func() any {
	b := make([]byte, 0, langdetect.HeadBytes)
	return &b
}}

// inspect stats, sizes, sniffs, hashes and identifies a regular file.
//
// The language is decided from bytes the hashing loop has already read:
// detection never opens a file a second time. A file that is skipped before or
// during the read is identified by name alone. With a trust it stops after the
// stat when the file provably has not changed. Every read goes through root.
func (w *Walker) inspect(root *os.Root, rel string, entry iofs.DirEntry, siblings func() langdetect.Neighbours, trust *Trust, ctimeOf func(iofs.FileInfo) (int64, bool)) Discovered {
	d := Discovered{Path: rel}

	info, err := entry.Info()
	if err != nil {
		d.setDetection(w.detector.Detect(rel, nil, siblings))
		d.Skipped, d.SkipReason = true, SkipUnreadable
		return d
	}
	d.SizeBytes = info.Size()
	d.ModTimeUnix = info.ModTime().Unix()

	limit := w.maxFileSize
	if d.SizeBytes > w.maxFileSize {
		if trust != nil {
			changed, hasChange := ctimeOf(info)
			if known, ok := trust.unchanged(rel, d.SizeBytes, d.ModTimeUnix, changed, hasChange); ok && known.SkipReason == SkipBinary {
				d.setDetection(w.detector.Detect(rel, nil, nil))
				d.Unread = true
				d.Skipped, d.SkipReason = true, SkipBinary
				return d
			}
		}
		if reason := w.oversizedReason(root, rel, d.SizeBytes); reason != "" {
			d.setDetection(w.detector.Detect(rel, nil, siblings))
			d.Skipped, d.SkipReason = true, reason
			return d
		}
		// Text over the limit: read it, bounded, and mark it.
		d.Oversized, limit = true, w.ScanLimit()
	}

	// A SQL file that is only rows is an export, not schema (datadump.go).
	// Decided before the trust, on every pass: the trust carries a hash
	// forward, and a file indexed while index.include_data_dumps was on, or
	// before this rule, would otherwise keep that hash after the setting is
	// off. The cost is one head read per .sql file. The other direction
	// needs nothing here: a data_dump skip is never trusted (trust.go), so
	// turning the setting on reads and hashes the file.
	if !w.includeDataDumps && sqlHeadIsData(root, rel) {
		d.setDetection(w.detector.Detect(rel, nil, siblings))
		d.Skipped, d.SkipReason = true, SkipDataDump
		return d
	}

	if trust != nil {
		changed, hasChange := ctimeOf(info)
		if known, ok := trust.unchanged(rel, d.SizeBytes, d.ModTimeUnix, changed, hasChange); ok && !w.directoryMayDecide(rel, known, siblings) {
			// Not opened, so identified by name alone. Nothing re-parses an
			// unchanged file, and the language the index holds for it stands.
			d.setDetection(w.detector.Detect(rel, nil, nil))
			d.Unread = true
			d.ContentHash = known.ContentHash
			if known.ContentHash == "" {
				d.Skipped, d.SkipReason = true, known.SkipReason
			}
			return d
		}
	}

	// A Git LFS pointer is small, so only a small file is opened for it. A
	// skip without a hash is never trusted (trust.go), so this runs again on
	// every walk, at the cost of one short read per small file that was
	// skipped before.
	if d.SizeBytes <= lfsPointerMaxSize && lfsPointerHead(root, rel) {
		d.setDetection(w.detector.Detect(rel, nil, siblings))
		d.Skipped, d.SkipReason = true, SkipLFSPointer
		return d
	}

	var head *[]byte
	if w.detector.NeedsContent(rel) {
		head = headPool.Get().(*[]byte) //nolint:errcheck,forcetypeassert // the pool only ever holds *[]byte
		*head = (*head)[:0]
		defer headPool.Put(head)
	}

	var (
		sum    string
		binary bool
	)
	if w.deferHash {
		binary, err = sniffFileHead(root, rel, head)
	} else {
		sum, binary, err = hashFileHead(root, rel, limit, head)
	}
	switch {
	case errors.Is(err, errTooLarge):
		d.Skipped, d.SkipReason = true, SkipTooLarge
	case errors.Is(err, errNotRegular):
		// Listed as a regular file, opened as something else: replaced
		// during the walk. Recorded as the listing of a FIFO would be.
		d.Skipped, d.SkipReason = true, SkipIrregular
	case err != nil:
		d.Skipped, d.SkipReason = true, SkipUnreadable
	case binary:
		d.Skipped, d.SkipReason = true, SkipBinary
	default:
		d.ContentHash = sum
		d.HashDeferred = w.deferHash
	}

	if head != nil && !d.Skipped {
		d.setDetection(w.detect(rel, *head, d.SizeBytes, siblings))
	} else {
		d.setDetection(w.detector.Detect(rel, nil, siblings))
	}
	if !d.Skipped {
		d.Generated, d.Vendored = w.LinguistClass(rel)
	}
	return d
}

// oversizedReason is why a file over the size limit is skipped, or "" when
// it is read as an oversized text file. A spreadsheet or archive over the
// limit is binary first: raising the limit would never index it, so "too
// large" would be the wrong advice. The same sniff as a file under the limit,
// of its head only. A data file over the limit is a data dump, unless
// index.include_data_dumps admits those. Text past the scan bound is too large.
func (w *Walker) oversizedReason(root *os.Root, rel string, size int64) string {
	switch {
	case headIsBinary(root, rel):
		return SkipBinary
	case !w.includeDataDumps && isDataExt(rel):
		return SkipDataDump
	case size > w.ScanLimit():
		return SkipTooLarge
	}
	return ""
}

// SniffLen is how much of a file's head ContentSkip needs.
const SniffLen = binarySniffLen

// ContentSkip is the walk's verdict on a file it would skip by its size and
// head alone: too large, binary or a data dump, or "" when the walk would
// read it. head is the file's first SniffLen bytes (fewer if it is shorter).
// A caller handed a bare path (the incremental path) reads the head its own
// guarded way and asks this, so it records the file as a full walk would.
func (w *Walker) ContentSkip(rel string, size int64, head []byte) string {
	if len(head) > SniffLen {
		head = head[:SniffLen]
	}
	if size > w.maxFileSize {
		switch {
		case IsBinaryHead(head):
			return SkipBinary
		case !w.includeDataDumps && isDataExt(rel):
			return SkipDataDump
		case size > w.ScanLimit():
			return SkipTooLarge
		}
		return ""
	}
	if !w.includeDataDumps && strings.ToLower(path.Ext(rel)) == ".sql" && headIsRows(head) {
		return SkipDataDump
	}
	if size <= lfsPointerMaxSize && isLFSPointer(head) {
		return SkipLFSPointer
	}
	return ""
}

// headIsBinary reports whether the first binarySniffLen bytes of a file hold a
// NUL, the test hashFileHead applies. rel is repo-relative and read through
// root. A file that cannot be read, or is not a regular file, is not called
// binary.
func headIsBinary(root *os.Root, rel string) bool {
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, binarySniffLen)
	n, _ := io.ReadFull(f, buf)
	return IsBinaryHead(buf[:n])
}

// IsBinaryHead reports whether head, the leading bytes of a file, mark it
// binary: a NUL within the first binarySniffLen bytes, the test the walk
// applies. A caller that already holds a file's bytes uses it to agree with
// the walk about a file the walk would have refused.
func IsBinaryHead(head []byte) bool {
	if langdetect.IsUTF16(head) {
		return false
	}
	if len(head) > binarySniffLen {
		head = head[:binarySniffLen]
	}
	return bytes.IndexByte(head, 0) >= 0
}

// errTooLarge signals that a file outgrew the limit between stat and read.
var errTooLarge = errors.New("file exceeds size limit")

// hashFile returns the hex sha256 of a file, or reports it as binary.
//
// Size is re-checked while streaming rather than trusted from the earlier
// stat: a file can grow between the two, whether through an ordinary
// concurrent write or a deliberate one, and the stat'd size is not a bound on
// what we are about to buffer.
//
// A binary file stops the read at the sniff window instead of hashing to the
// end. There is nothing to gain from the digest of a file we will not index,
// and repositories that commit hundreds of megabytes of binaries are common.
func hashFile(root *os.Root, rel string, limit int64) (sum string, binary bool, err error) {
	return hashFileHead(root, rel, limit, nil)
}

// ContentHash is the hash the walk records for the file at rel, and whether
// its content is binary, which is not hashed. The file is opened through the
// repository's root and refused unless regular.
func (w *Walker) ContentHash(rel string) (sum string, binary bool, err error) {
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = root.Close() }()
	return hashFile(root, rel, w.ScanLimit())
}

// readBufPool recycles the 32 KB streaming read buffers used during file hashing
// to avoid allocating a fresh 32 KB slice on every indexed file.
var readBufPool = sync.Pool{New: func() any {
	b := make([]byte, 32*1024)
	return &b
}}

// hashFileHead is hashFile that also copies the first langdetect.HeadBytes of
// the file into head, when head is not nil.
//
// Detection needs a few kilobytes of a file this loop is reading anyway.
// Handing them over from here is what keeps "look at the content" from
// meaning "read every ambiguous file twice".
//
// rel is repo-relative and opened through root; anything but a regular file
// is refused with errNotRegular without blocking.
func hashFileHead(root *os.Root, rel string, limit int64, head *[]byte) (sum string, binary bool, err error) {
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	bufPtr := readBufPool.Get().(*[]byte) //nolint:errcheck,forcetypeassert // pool only holds *[]byte
	defer readBufPool.Put(bufPtr)
	buf := *bufPtr
	var total, sniffed int64

	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if sniffed < binarySniffLen {
				window := chunk
				if sniffed+int64(len(window)) > binarySniffLen {
					window = window[:binarySniffLen-sniffed]
				}
				if sniffed == 0 && langdetect.IsUTF16(window) {
					// UTF-16 text is NUL-rich by construction; its mark
					// makes it text, decoded where it is parsed.
					sniffed = binarySniffLen
				} else if bytes.IndexByte(window, 0) >= 0 {
					return "", true, nil
				} else {
					sniffed += int64(len(window))
				}
			}
			if head != nil && len(*head) < langdetect.HeadBytes {
				take := chunk
				if room := langdetect.HeadBytes - len(*head); len(take) > room {
					take = take[:room]
				}
				*head = append(*head, take...)
			}
			total += int64(n)
			if total > limit {
				return "", false, errTooLarge
			}
			h.Write(chunk)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", false, rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), false, nil
}

// sniffFileHead is hashFileHead without the hash: it reads at most
// max(binarySniffLen, langdetect.HeadBytes) bytes, reports a NUL in the first
// binarySniffLen, and copies the detection head. rel is opened through root
// as hashFileHead opens it.
func sniffFileHead(root *os.Root, rel string, head *[]byte) (binary bool, err error) {
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	n := binarySniffLen
	if langdetect.HeadBytes > n {
		n = langdetect.HeadBytes
	}
	buf := make([]byte, n)
	got, rerr := io.ReadFull(f, buf)
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		return false, rerr
	}
	buf = buf[:got]
	sniff := buf
	if len(sniff) > binarySniffLen {
		sniff = sniff[:binarySniffLen]
	}
	if !langdetect.IsUTF16(sniff) && bytes.IndexByte(sniff, 0) >= 0 {
		return true, nil
	}
	if head != nil {
		take := buf
		if len(take) > langdetect.HeadBytes {
			take = take[:langdetect.HeadBytes]
		}
		*head = append(*head, take...)
	}
	return false, nil
}

// configExcluded reports whether a config Exclude glob covers the entry. For
// directories it also honours the "dir/**" form so the subtree is pruned rather
// than walked and discarded.
func (w *Walker) configExcluded(rel string, isDir bool) bool {
	return w.configExcludedPath(&relPath{rel: rel}, isDir)
}

type excludePattern struct {
	p            pattern
	buildDefault bool
}

func loadTrackedSourceDirs(root string) (map[string]bool, error) {
	// .git is looked up through the root like every other repository path,
	// so a root swapped for a link after NewWalker resolved it is not followed.
	out, ok, err := gitList(root, "ls-files", "-z")
	if err != nil || !ok {
		return nil, err
	}
	dirs := make(map[string]bool)
	for _, raw := range bytes.Split(out, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		rel := string(raw)
		for dir := path.Dir(rel); dir != "." && dir != ""; dir = path.Dir(dir) {
			if dirs[dir] {
				break
			}
			dirs[dir] = true
		}
	}
	return dirs, nil
}

func (w *Walker) hasTrackedSource(rel string, isDir bool) bool {
	if len(w.trackedSourceDirs) == 0 {
		return false
	}
	if isDir {
		return w.trackedSourceDirs[rel]
	}
	dir := path.Dir(rel)
	return dir != "." && w.trackedSourceDirs[dir]
}

// configExcludedPath is configExcluded for a path whose split is shared with
// the ignore-file checks that follow it in the walk.
func (w *Walker) configExcludedPath(rp *relPath, isDir bool) bool {
	for i := range w.exclude {
		if w.exclude[i].buildDefault && w.hasTrackedSource(rp.rel, isDir) {
			continue
		}
		if isDir {
			if w.exclude[i].p.coversDirPath(rp) {
				return true
			}
			continue
		}
		if w.exclude[i].p.matchPath(rp, false) {
			return true
		}
	}
	return false
}

// includedPath reports whether a file matches at least one Include glob; the
// path's split is shared with the exclusion checks before it.
//
// Include is only applied to files. A restrictive pattern such as "**/*.go"
// matches no directory, so testing directories against it would prune the
// entire tree at depth one.
func (w *Walker) includedPath(rp *relPath) bool {
	for i := range w.include {
		if w.include[i].matchPath(rp, false) {
			return true
		}
	}
	return false
}

// Excluded reports whether rel, repository-relative and slash-separated, is
// left out by the configured index.exclude patterns: the same rule the walk
// applies, so a caller planning work on a directory skips exactly what the
// index skips.
func (w *Walker) Excluded(rel string, isDir bool) bool {
	return w.configExcluded(rel, isDir)
}
