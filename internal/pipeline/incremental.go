package pipeline

import (
	"context"
	"errors"
	"fmt"
	iofs "io/fs"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/analyze/infra"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// afterReplaceFileForTest, when set, runs after a changed file's row is
// written and before the rest of its rows. Tests use it to fail a write
// half way. Nil outside tests.
var afterReplaceFileForTest func(path string) error

// ChangeKind classifies what happened to a file since the last index.
type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeModified ChangeKind = "modified"
	ChangeDeleted  ChangeKind = "deleted"
	ChangeSame     ChangeKind = "unchanged"
)

// FileChange is one difference between the committed index and the working tree.
type FileChange struct {
	Path string
	Kind ChangeKind

	// Touched marks an unchanged file whose size or modification time no
	// longer matches the index: it was read, and its content is what the index
	// already holds. Incremental records the new size and time so the next
	// pass can leave it unread; nothing is re-parsed.
	Touched     bool
	SizeBytes   int64
	ModTimeUnix int64

	// SkipReason is the walk's reason for not reading the file; such a file is
	// recorded, never opened.
	SkipReason string
}

// IncrementalStats reports what an incremental pass did.
type IncrementalStats struct {
	Examined  int64
	Added     int64
	Modified  int64
	Deleted   int64
	Unchanged int64
	Symbols   int64
	// FilesFromCache is how many changed files' parse results came from the
	// parse cache instead of a parse.
	FilesFromCache int64
	// DefinitionsBackfilled is how many functions and methods were given
	// definition text because the index was built before it was stored.
	DefinitionsBackfilled int64
	// CompilerProofRestored is how many exact edges from a cached SCIP index
	// were put back after files were replaced; see RestoreCompilerProof.
	CompilerProofRestored int64
	// ProofLowered is how many exact edges into or out of a changed file this
	// pass lowered to high because no compiler checked them after the edit
	// (registry.LowerEdited); they await re-proof.
	ProofLowered int
	// CompilerProofProjects is how many cached compiler indexes that repair
	// read. Engine v2 keeps a changed file's definitions on their rows, so it
	// is 0 unless a definition was deleted, inserted or re-signed.
	CompilerProofProjects int64
	// ReResolved is how many files had their references resolved again,
	// changed files included; see reresolve.go for how they are chosen.
	ReResolved int64
	// IdentityFallbacks counts files the v2 engine could not update in place
	// (a UNIQUE conflict) and deleted and re-inserted instead. Each is logged.
	IdentityFallbacks int
	// BodyOnlyDefinitions counts definitions the v2 engine kept whose body
	// changed and whose signature did not (symbols.body_hash moved, sig_hash
	// did not): edges into them stay and their callers are not resolved
	// again (gap K7).
	BodyOnlyDefinitions int
	// CommentOnly counts the modified Go files whose edit changed nothing but
	// comments (commentedit.go): their rows were moved to their new lines and
	// nothing was resolved or type-checked for them.
	CommentOnly int64
	// ScopedBinders counts the table and configuration binders that ran over
	// the changed files only (engine v2, no declaration of their family
	// changed).
	ScopedBinders int
	// ScopedClientCalls counts passes whose client-call binder ran over the
	// changed files only (engine v2, no endpoint declaration changed, no
	// router mount ran, nothing older owed).
	ScopedClientCalls int
	// GoTypesFiles is the Go files the scoped type check read (0 when it did
	// not run or checked every file).
	GoTypesFiles int
	// GoTypesSessionHits is the dependency packages the pass's type check
	// took from IncrementalOptions.GoTypes, loaded by an earlier check of the
	// same process (gotypes.Stats.SessionHits).
	GoTypesSessionHits int
	// DurableFiles counts changed vendored or generated files, which take
	// the coarse selection under v2.
	DurableFiles int
	// ReResolvedPaths is the files this pass resolved again, sorted; `graphlume
	// doctor --engine` compares them between engines.
	ReResolvedPaths []string
	// SummaryCutoffs counts modified files whose summary hash did not change
	// (v2): nothing beyond the file itself was selected for them.
	SummaryCutoffs int
	// Remaining is how many changed files a pass left for the next one
	// because its time budget ran out (RefreshOptions.Budget). Zero means the
	// run is up to date; the files left still differ from the index, so the
	// next pass finds them again with nothing recorded about this one.
	Remaining int64
	// VanishedKept is the modified files left as they were because their
	// symbols vanished and no parse proved them gone: the parse failed or
	// stopped early and produced none, twice. Their stored state is kept,
	// they stay pending, and the next pass tries them again.
	VanishedKept []string
	// ParseTooSlow is the modified files left as the index holds them
	// because the wall clock stopped registry.ClockStopsBeforeSkip parses in
	// a row of their unchanged content (see skipTooSlow). They are not
	// pending: a refresh reads them again once they change, the parse limit
	// is raised, or a full index runs.
	ParseTooSlow []string

	// unapplied is the changed files a pass stopped before because
	// IncrementalOptions.overrun said so: still different from the index,
	// left out of the pass's resolve, and handed to the next step.
	unapplied []string
}

// DiffOptions adjusts how the working tree is compared with the index.
type DiffOptions struct {
	// Rehash reads and hashes every file, as every pass did before files
	// could be trusted by size and time. It is the answer to the cases
	// internal/acquire/fs/trust.go lists as not covered.
	Rehash bool
}

// Diff compares the working tree against a committed index run.
//
// The verdict on a file is its content hash, never its modification time.
// mtime is unreliable across checkouts, clones and restores — `git checkout`
// rewrites timestamps on files whose content is unchanged, which would make an
// mtime-based diff re-index a whole repository after a branch switch.
//
// What size and time are used for is deciding which files need hashing at all.
// A file whose size and times match the index, and are old enough to be
// believed, is not read; every other file is hashed and the hash decides. The
// rule is stated once, with its limits, in internal/acquire/fs/trust.go. It
// exists because hashing was the cost of a pass: on django's 7,090 files a
// re-index that changed nothing spent 1.1 s to 4.5 s reading files to learn
// that, and with it 0.3 s.
//
// A content hash answers "did the SOURCE change". It cannot answer "would this
// build extract something different from the same source", and a version-
// crossing re-index faces both questions — so runningAs names the build doing
// the work, and diffAgainst below explains what happens when it differs.
//
// runningAs is a parameter and not a package variable on purpose. It was a
// package variable first, which meant every entry point had to remember to set
// it; the incremental path did not, so it saw an empty string, concluded it
// could not prove a match, and re-parsed the entire repository on every run.
func Diff(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	runningAs string,
) ([]FileChange, error) {
	return DiffWith(ctx, reg, runID, walker, runningAs, DiffOptions{})
}

// DiffWith is Diff with options.
func DiffWith(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	runningAs string,
	opts DiffOptions,
) ([]FileChange, error) {
	run, err := reg.Run(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read run %d: %w", runID, err)
	}
	verified := run.StartedUnix
	if opts.Rehash {
		verified = 0
	}
	return diffAgainst(ctx, reg, runID, walker, run.ProducerVersion, runningAs, verified)
}

// diffAgainst is Diff with the two producer identities supplied, so the
// version-crossing rule is testable without a second binary.
//
// THE RULE: a file is reused when its content hash matches AND the extractor
// version recorded on it is extractver.ForFile(its language, its path) for
// this build, or a later one (extractorStale).
//
// The hash answers "did the source change". The recorded version answers
// "would this build extract the same rows from it". A file indexed before the
// version was recorded has an empty one, so it is re-parsed once. A different
// build with unchanged extractors reuses every file. A file whose last parse a
// run-dependent limit stopped (model.ParseErrorDependsOnRun: the wall clock,
// the process heap) is never reused either: it is read again until a run
// reads it on its bytes alone.
//
// What a content hash and an extractor version still cannot show is that the
// RESOLVER binds the same way; Refresh covers that by queueing every file for
// re-resolution (registry.RestampAndQueueAll) when the producer changes, so
// the new resolver runs in slices instead of re-parsing the whole tree.
func diffAgainst(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	indexedBy, runningAs string,
	verifiedUnix int64,
) ([]FileChange, error) {
	_, _ = indexedBy, runningAs // a build change no longer decides dirtiness; see above

	indexed, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read indexed files: %w", err)
	}
	// Everything the comparison needs about each indexed file, in one map
	// whose values live in one slice: on a large repository five maps keyed
	// by every path (and a sixth for the walk's) were most of what a refresh
	// that changes nothing allocates.
	files := make([]priorFile, len(indexed))
	prior := make(map[string]*priorFile, len(indexed))
	// What the walk may leave unread. verifiedUnix is when the pass that last
	// looked at every file began; zero trusts nothing.
	var trust *fs.Trust
	if verifiedUnix > 0 {
		trust = &fs.Trust{Files: make(map[string]fs.Known, len(indexed)), VerifiedUnix: verifiedUnix}
	}
	for i, f := range indexed {
		pf := &files[i]
		prior[f.Path] = pf
		pf.detected = [2]string{f.Language, f.DetectedBy}
		if f.ContentHash == "" {
			pf.unhashed = skipRecord{reason: f.ParseError, size: f.SizeBytes}
		}
		if extractorStale(&f) || model.ParseErrorDependsOnRun(f.ParseError) {
			// Present, so neither added nor deleted, but never equal: this
			// build's extractor for the language may read it differently, or
			// the last parse was stopped by a limit that depends on the run
			// (the wall clock, the process heap), whose verdict says how busy
			// the machine was and not what the file holds.
			pf.hash = ""
			continue
		}
		pf.hash = f.ContentHash
		pf.hasStat, pf.size, pf.mtime = true, f.SizeBytes, f.ModTimeUnix
		if trust != nil {
			known := fs.Known{SizeBytes: f.SizeBytes, ModTimeUnix: f.ModTimeUnix, ContentHash: f.ContentHash,
				Language: f.Language, DetectedBy: f.DetectedBy}
			if f.ContentHash == "" {
				// A file the walk skipped is stored with its reason as the
				// parse error; see Runner.processFile.
				known.SkipReason = f.ParseError
			}
			trust.Files[f.Path] = known
		}
	}

	current, err := walker.WalkTrusting(ctx, trust)
	if err != nil {
		return nil, fmt.Errorf("discovery: %w", err)
	}

	// Every discovered file gets a row (ChangeSame included: callers count
	// and restat from those), and every indexed one not discovered another.
	var changes []FileChange
	if len(current) > 0 {
		changes = make([]FileChange, 0, len(current))
	}

	for _, d := range current {
		pf, existed := prior[d.Path]
		if existed {
			pf.seen = true
		}
		switch {
		case !existed:
			changes = append(changes, FileChange{Path: d.Path, Kind: ChangeAdded, SkipReason: skipReason(d)})
		case pf.hash != d.ContentHash, pf.hash == "" && d.Skipped && pf.unhashed != recordOfSkip(d, walker.MaxFileSize()),
			placedElsewhere(pf.detected, d):
			changes = append(changes, FileChange{Path: d.Path, Kind: ChangeModified, SkipReason: skipReason(d)})
		default:
			ch := FileChange{Path: d.Path, Kind: ChangeSame}
			// Read, identical, and stat'ed differently from the index: record
			// the new size and time so the next pass need not read it again.
			if pf.hasStat && !d.Unread && (!d.Skipped || d.SkipReason == fs.SkipBinary) &&
				(pf.size != d.SizeBytes || pf.mtime != d.ModTimeUnix) {
				ch.Touched, ch.SizeBytes, ch.ModTimeUnix = true, d.SizeBytes, d.ModTimeUnix
			}
			changes = append(changes, ch)
		}
	}

	// Anything indexed but no longer discovered has been deleted, moved, or
	// newly excluded. All three mean the same thing to the registry: its
	// symbols and edges must go, or queries will return results for code that
	// is not there.
	for path, pf := range prior {
		if !pf.seen {
			changes = append(changes, FileChange{Path: path, Kind: ChangeDeleted})
		}
	}

	// Deterministic ordering keeps incremental runs reproducible, which the
	// registry digest depends on.
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, nil
}

// extractorStale reports whether an indexed file must be read again because
// an earlier extractor than this build's read it. A file the walk skipped
// without naming a language (binary, over the size limit) was not read, and
// its record says nothing an extractor could change.
func extractorStale(f *model.File) bool {
	if f.Language == "" && f.ContentHash == "" {
		return false
	}
	return extractver.Stale(f.ExtractorVersion, f.Language, f.Path)
}

// placedElsewhere reports whether d, a file whose content is unchanged, was
// placed by the files beside it now or when it was indexed, and the two
// placements differ. Only that rule can move an unchanged file's language.
func placedElsewhere(was [2]string, d fs.Discovered) bool {
	neighbours := string(langdetect.ByNeighbours)
	if was[1] != neighbours && d.DetectedBy != neighbours {
		return false
	}
	return was != [2]string{d.Language, d.DetectedBy}
}

// priorFile is what diffAgainst compares a discovered file with.
type priorFile struct {
	// hash is the recorded content hash, or "" when this build's extractor
	// for the file's language differs from the one that indexed it.
	hash string
	// unhashed is the record of a file the index holds without a hash
	// (skipped): two skipped states share the empty hash, so the record tells
	// them apart. Zero for a hashed file.
	unhashed skipRecord
	// detected is how the file's language was found: a header placed by its
	// neighbours changes language when they change, its content unchanged.
	detected [2]string
	// size and mtime are the recorded stat, valid when hasStat (a file whose
	// extractor is current).
	size, mtime int64
	hasStat     bool
	// seen is set once the walk discovers the file.
	seen bool
}

// skipRecord is what the index stores for a file the walk did not read: its
// parse error and its size.
type skipRecord struct {
	reason string
	size   int64
}

// recordOfSkip is the record a full index writes for the skipped file d (see
// Runner.processFile). A file that stays skipped keeps an empty hash, so
// without comparing this an oversized file that grew, or one that became
// binary, would look unchanged.
func recordOfSkip(d fs.Discovered, limit int64) skipRecord {
	reason := d.SkipReason
	switch reason {
	case fs.SkipTooLarge:
		reason = parse.TooLargeError(d.SizeBytes, limit)
	case fs.SkipDataDump:
		reason = dataDumpError()
	case fs.SkipLFSPointer:
		reason = lfsPointerError()
	}
	return skipRecord{reason: reason, size: d.SizeBytes}
}

// skipReason is why the walk did not read d, or "" when it did.
func skipReason(d fs.Discovered) string {
	if d.Skipped {
		return d.SkipReason
	}
	return ""
}

// IncrementalOptions configures an incremental pass.
type IncrementalOptions struct {
	Parsers parse.Registry
	// ParseCache, when set, answers a changed file whose content was parsed
	// before (a branch switch back) without parsing it. See Options.ParseCache.
	ParseCache ParseCache
	// Resolve runs reference resolution for the changed files (and any caller
	// references un-resolved by their replacement) immediately after indexing,
	// restoring call edges across the graph.
	Resolve bool
	// Root is the repository root directory. When provided and Go files were
	// changed, CheckGoTypes runs in-process to preserve exact compiler edges.
	Root string
	// Vectors, when semantic search is on, embeds each replaced file's
	// symbols in the transaction that writes them (registry.WithVectors), so
	// a reader never sees the file's new symbols without their vectors. Nil
	// means semantic search is off for this pass.
	Vectors registry.VectorWriter
	// ResolveCap is the most unchanged files one step re-resolves because a
	// change made their references stale; the rest are queued in the index
	// and taken by the next step. Zero is no cap. Without it a single edit to a widely used name selected thousands of
	// files and held the writer lock for as long as they took.
	ResolveCap int
	// BacklogDir is the index's directory, read once for a resolve.backlog
	// file an earlier build left there.
	BacklogDir string
	// Workers is how many files are read and parsed ahead of the one being
	// written. Writing stays one file at a time, in order; parsing was the
	// part that kept a large change on one core. Zero is min(4, CPUs).
	Workers int
	// ShouldYield, when set, is asked between steps of a sliced pass; true
	// stops the pass after the current step, as a spent budget does: another
	// writer is waiting for the lock.
	ShouldYield func() bool
	// Engine chooses v1 or v2; the zero value is v1. See engine.go.
	Engine Engine
	// GoTypesScope is engine.gotypes_scope: config.GoTypesScopeAffected
	// limits the type check after a Go edit to the packages it can change;
	// anything else checks every Go package.
	GoTypesScope string
	// GoVariants are the extra build configurations the type check loads
	// (index.go_goos, index.go_build_tags).
	GoVariants GoVariants
	// GoTypes keeps the type checker's dependency packages from one pass to
	// the next; a long-lived process (watch, serve) passes the same one to
	// every pass. Nil checks each pass from the export-data cache.
	GoTypes *gotypes.Session

	// overrun, when set, is asked before each changed file after the first
	// one applied; true stops the writes there. The files written are then
	// resolved, once, and the rest are reported in IncrementalStats.unapplied
	// for the caller to apply later. A branch switch uses it to keep its one
	// write pass within the 2x budget rule of AtomicPass.
	overrun func() bool
}

// resolvePassForTest, when set, is called each time a pass starts resolving
// the references its changes moved.
var resolvePassForTest func()

// Incremental re-indexes only what changed, in place, on the committed run.
//
// Unlike a full index this does NOT create a new run and swap. Each file is
// replaced in its own transaction, so the index stays continuously queryable
// and the cost scales with the number of changed files rather than repository
// size — which is the entire promise of spec §12.
//
// The trade-off is deliberate: a full index is atomic all-or-nothing, while an
// incremental pass is atomic per file. Interrupting one leaves the index
// consistent but partially updated, which `graphlume status` reports honestly
// rather than papering over.
func Incremental(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	changes []FileChange,
	opts IncrementalOptions,
) (retStats IncrementalStats, retErr error) {
	var stats IncrementalStats
	// The sequence moves when the pass wrote something, the rollups and
	// figures its deferred steps write included; a pass with nothing to
	// apply leaves it, and every view keyed on it, alone.
	mark := reg.WriteMark(ctx)
	defer func() { reg.MarkMutatedSince(ctx, runID, mark) }()

	// Panics recovered while this pass parses are added to the run's count.
	// The counter is process-wide, so the pass records its own difference.
	// Best effort: the count is a coverage signal, and failing to store it
	// must not undo a pass that otherwise succeeded.
	panicsBefore := parse.RecoveredPanics.Load()
	defer func() {
		if n := parse.RecoveredPanics.Load() - panicsBefore; n > 0 {
			_ = reg.AddRecoveredPanics(context.WithoutCancel(ctx), runID, n)
		}
	}()

	// The file rollups follow every write this pass makes, including a pass
	// that fails halfway: the triggers have recorded what it touched, and the
	// rows are brought up to whatever it left. See registry.UpdateFileRollup.
	defer func() {
		if _, err := reg.UpdateFileRollup(context.WithoutCancel(ctx), runID); err != nil && retErr == nil {
			retErr = err
		}
	}()

	parsers := opts.Parsers
	if parsers == nil {
		parsers = parse.NewRegistry(parse.WithMaxSourceBytes(int(walker.MaxFileSize())))
	}
	// Asked for the wall-clock allowance (skipTooSlow), which the cache's
	// wrapper does not report.
	allowances := parsers
	parsers, cached := withParseCache(parsers, opts.ParseCache)
	defer func() {
		cached.flush()
		retStats.FilesFromCache = cached.fromCache()
	}()

	// A changed index.capture re-extracts every file, and is recorded on the
	// run once no change is left to apply. See capture.go.
	changes, recapture, err := reconcileCapture(ctx, reg, runID, walker, changes)
	if err != nil {
		return stats, err
	}
	if recapture {
		defer func() {
			if retErr != nil {
				return
			}
			if n, err := reg.PendingChangeCount(ctx, runID); err != nil || n > 0 {
				retErr = err
				return
			}
			retErr = RecordCapture(ctx, reg, runID, walker)
		}()
	}

	// A file the clock keeps stopping on the same content is left as it is.
	changes, stats.ParseTooSlow, err = skipTooSlow(ctx, reg, runID, walker, allowances, changes)
	if err != nil {
		return stats, err
	}

	// A Go file whose edit changed only comments keeps its rows, moved to
	// their new lines, and is no change to anything below. Not when the
	// capture settings changed: its rows are then not what this pass extracts.
	// See commentedit.go.
	if opts.Resolve && opts.Vectors == nil && !recapture {
		changes, stats.CommentOnly, err = applyCommentEdits(ctx, reg, runID, walker, parsers, changes, opts.Engine)
		stats.Modified += stats.CommentOnly
		stats.Examined += stats.CommentOnly
		if err != nil {
			return stats, err
		}
	}

	// Files whose event edges meet at a topic node a replaced or deleted file
	// holds lose those edges with the node, and are read again so that they
	// write them back (registry.EventEdgeFiles). They are not counted as
	// modified: their content is what the index holds.
	rereads, changes, err := withEventRereads(ctx, reg, runID, changes)
	if err != nil {
		return stats, err
	}

	// The files this pass does not change keep every definition they have;
	// see ErrSilentShrink. Counted before any file is replaced, checked once
	// the pass is done.
	guard, err := newShrinkGuard(ctx, reg, runID, changes)
	if err != nil {
		return stats, err
	}
	defer func() {
		if retErr != nil {
			return
		}
		if err := guard.check(ctx, reg, runID); err != nil {
			retErr = err
		}
	}()

	// What the run holds for the files about to be replaced, read before they
	// are: choosing which references to resolve again compares it with what
	// replaces it. See reresolve.go.
	var plan *reresolvePlan
	var routeTouched registry.RouteLangs
	if opts.Resolve {
		endPlan := phasetrace.Begin("update", "plan re-resolution")
		var err error
		if plan, err = planReresolveFor(ctx, reg, runID, changes, opts.Engine); err != nil {
			endPlan()
			return stats, fmt.Errorf("plan re-resolution: %w", err)
		}
		// Read before the files are replaced: the old text is part of the
		// answer (a removed include_router moves routes too).
		routeTouched = routeMountTouched(ctx, reg, runID, walker.Root(), changes)
		endPlan()
	}

	if opts.Engine.V2() {
		// Before any ReplaceFile: a file written before stable keys has only
		// NULL keys, which the in-place path treats as derived rows and
		// deletes, keeping no ids.
		if _, err := reg.BackfillStableKeys(ctx, runID); err != nil {
			return stats, fmt.Errorf("stable keys: %w", err)
		}
	}

	// The files this pass changed, and whether the Go type check ran over
	// them. A compiler edge into or out of one of them that no compiler in the
	// pass checked again is lowered to high with the reason
	// (registry.LowerEdited): its proof is about code that is no longer
	// there. Deferred before the kept edges' revert so that it runs after it,
	// and on every way out: a pass that stops halfway has changed files too.
	var edited []string
	typedEdits := false
	var restored CompilerRestoreOutcome
	defer func() {
		if len(edited) == 0 {
			return
		}
		skip := ""
		if typedEdits {
			// The check settled its own edges over these files: re-proved,
			// retracted, or lowered where a package did not parse.
			skip = gotypes.Detail
		}
		n, err := reg.LowerEdited(context.WithoutCancel(ctx), runID, edited, skip)
		if err != nil && retErr == nil {
			retErr = fmt.Errorf("lower compiler proof the edits predate: %w", err)
		}
		retStats.ProofLowered = n
		// After the pass's own files, whose edit is the reason to give for an
		// edge between one of them and a file changed before.
		n, err = reg.LowerRestored(context.WithoutCancel(ctx), runID, restored.Stale, restored.Exact)
		if err != nil && retErr == nil {
			retErr = fmt.Errorf("lower restored compiler proof: %w", err)
		}
		retStats.ProofLowered += n
	}()

	// Compiler edges a Go file kept across an edit (engine v2). They stand only
	// if the type check re-judges them in this pass; whatever path leaves
	// before that, they are turned back into what a full index without the
	// check holds.
	var keptCompiler []int64
	// Files whose in-place replacement (engine v2) lost a definition's row or
	// an edge into one, or created one; only these can owe the compiler's
	// proof back. See RestoreCompilerProof.
	lostProof := map[string]bool{}
	defer func() {
		if len(keptCompiler) == 0 {
			return
		}
		if _, err := reg.RevertKeptCompilerEdges(context.WithoutCancel(ctx), runID, keptCompiler); err != nil && retErr == nil {
			retErr = fmt.Errorf("revert kept compiler edges: %w", err)
		}
	}()

	var touched []registry.FileStat
	tableTouched := false
	configTouched := false
	// Under v2: whether a changed, added or deleted file changed what it
	// DECLARES for a binder family, so that a use anywhere may bind
	// differently. Without it, only the changed files' own use rows are bound
	// again (see FamilyHashes).
	var declTables, declConfig, declCalls bool
	// deleteFile removes a deleted file from the run.
	deleteFile := func(p string) error {
		tableTouched = true
		configTouched = true
		if opts.Engine.V2() && plan != nil {
			// Read before the delete takes the row with it. A family not
			// recorded as empty may have declared something.
			stored, ok, err := reg.StoredFileHashes(ctx, runID, p)
			if err != nil {
				return fmt.Errorf("hashes of %s: %w", p, err)
			}
			dt, dc, dk := declMoved(stored, ok, registry.FileHashes{Tables: noneHash, Config: noneHash, ClientCalls: noneHash})
			declTables, declConfig, declCalls = declTables || dt, declConfig || dc, declCalls || dk
		}
		// Removes the file's symbols, its search rows, and every edge it
		// evidenced. Stale edges surviving a delete is precisely the
		// failure spec §44 requires us to prevent.
		if err := reg.DeleteFile(ctx, runID, p, registry.AllowCommittedRun()); err != nil {
			return fmt.Errorf("delete %s: %w", p, err)
		}
		stats.Deleted++
		return nil
	}
	ownChanges := false
	ahead := startParseAhead(ctx, walker, parsers, changes, opts.Workers)
	defer ahead.stop()
	endWrite := phasetrace.Begin("update", "parse and write changed files")
	for i, ch := range changes {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if opts.overrun != nil && ch.Kind != ChangeSame && stats.Added+stats.Modified+stats.Deleted > stats.CommentOnly && opts.overrun() {
			// Past the budget: what is written is resolved below, the rest
			// is the caller's. A file not written leaves the plan, as a
			// file found unchanged does.
			for _, rest := range changes[i:] {
				if rest.Kind == ChangeSame {
					continue
				}
				stats.unapplied = append(stats.unapplied, rest.Path)
				if plan != nil {
					delete(plan.kinds, rest.Path)
					delete(plan.before, rest.Path)
				}
			}
			changes = changes[:i]
			break
		}
		stats.Examined++

		switch ch.Kind {
		case ChangeSame:
			stats.Unchanged++
			if ch.Touched {
				touched = append(touched, registry.FileStat{
					Path: ch.Path, SizeBytes: ch.SizeBytes, ModTimeUnix: ch.ModTimeUnix,
				})
			}
			continue

		case ChangeDeleted:
			if err := deleteFile(ch.Path); err != nil {
				return stats, err
			}
			continue

		case ChangeAdded, ChangeModified:
			facts, err := ahead.facts(ctx, i, walker, parsers, ch)
			if errors.Is(err, iofs.ErrNotExist) {
				// Deleted since the diff. The full walk drops such a file,
				// so it is a deleted file here too, not a failed pass. The
				// parse-ahead workers read changes, so the record of what
				// this pass did is a copy.
				if !ownChanges {
					changes = slices.Clone(changes)
					ownChanges = true
				}
				if ch.Kind == ChangeAdded {
					// Never indexed: nothing to remove.
					changes[i].Kind = ChangeSame
					if plan != nil {
						delete(plan.kinds, ch.Path)
					}
					continue
				}
				if err := planVanished(ctx, reg, runID, plan, ch.Path); err != nil {
					return stats, fmt.Errorf("plan re-resolution for %s: %w", ch.Path, err)
				}
				changes[i].Kind = ChangeDeleted
				if err := deleteFile(ch.Path); err != nil {
					return stats, err
				}
				continue
			}
			if err != nil {
				return stats, fmt.Errorf("reindex %s: %w", ch.Path, err)
			}
			if ch.Kind == ChangeModified && producedNothing(facts) {
				// The symbols vanished and no parse proved them gone: read
				// the file once more, then keep the old state if they still
				// do. A watcher race or a parser fault must not publish an
				// empty file over a good one.
				had, err := reg.CountSymbolsOfFile(ctx, runID, ch.Path)
				if err != nil {
					return stats, err
				}
				if had > 0 {
					if again, rerr := reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason); rerr == nil {
						facts = again
					}
					if producedNothing(facts) {
						stats.VanishedKept = append(stats.VanishedKept, ch.Path)
						if !ownChanges {
							changes = slices.Clone(changes)
							ownChanges = true
						}
						changes[i].Kind = ChangeSame
						if plan != nil {
							delete(plan.kinds, ch.Path)
						}
						continue
					}
				}
			}
			if len(facts.Analysis.Accesses) > 0 {
				tableTouched = true
			}
			if len(facts.Analysis.ConfigReads) > 0 || len(facts.Infra.Reads) > 0 {
				configTouched = true
			}
			for _, s := range facts.Analysis.Symbols {
				switch s.Kind {
				case model.KindTable:
					tableTouched = true
				case model.KindConfiguration:
					configTouched = true
				}
			}
			// An edit that takes a file's last table or key away moves what
			// other files bind to as much as one that adds it. Engine v2
			// compares the file's stored hashes for this instead.
			if ch.Kind == ChangeModified && !opts.Engine.V2() && (!tableTouched || !configTouched) {
				t, c, err := reg.StoredFamilies(ctx, runID, ch.Path)
				if err != nil {
					return stats, err
				}
				tableTouched, configTouched = tableTouched || t, configTouched || c
			}
			// Analysis symbols (endpoints, tables, columns, config keys) are
			// written with the parser's, exactly as the full path does. Leaving
			// them out is what made a one-file edit erase them.
			symbols := append(append([]model.Symbol(nil), facts.Symbols...),
				facts.Analysis.Symbols...)
			// Deployment nodes, appended last exactly as the full path appends
			// them, so a re-indexed manifest keeps its units and its keys.
			symbols = append(symbols, infraSymbols(facts.Infra)...)
			// model.DefaultFQN, not a fourth copy of the rule. The analyzer
			// attributes statements by the FQN the sink WILL assign, so a
			// local spelling here silently detaches every access from the
			// definition that made it.
			resolveFQNs(facts.File.Path, symbols)
			// Same collapse the full path performs, for the same constraint:
			// without it, editing a file whose tags produce two declarations on
			// one line fails the UNIQUE constraint and aborts the update.
			symbols, _ = collapseDuplicateDeclarations(symbols)
			f := facts.File
			// Incremental updates mutate the live run by design; see
			// registry/inplace.go for the consistency trade this makes.
			replaceOpts := []registry.ReplaceOption{registry.AllowCommittedRun()}
			summary := SummaryHash(f.Language, symbols, registryImports(facts), facts.References)
			if opts.Vectors != nil {
				replaceOpts = append(replaceOpts, registry.WithVectors(opts.Vectors))
			}
			if len(facts.Content) > 0 && model.TextIndexed(f.ParseStatus, f.ParseError) {
				// REDACTED, exactly as the full path redacts (see
				// RegistrySink.writeFileRows). Handing the raw
				// bytes to the search index would store a credential in a file edited
				// under `graphlume watch` unredacted until the next
				// full index. That is a gap for source files, and it cannot
				// be left open now that configuration formats (YAML, JSON, INI,
				// properties: text-only languages) are searchable, because
				// those are where credentials are written down.
				text, _ := security.RedactFile(f.Path, string(facts.Content))
				replaceOpts = append(replaceOpts, registry.WithContent(text))
			}
			var placed registry.ReplaceReport
			if opts.Engine.V2() {
				replaceOpts = append(replaceOpts, registry.WithStableIdentity(), registry.WithReport(&placed))
				if plan != nil && durable(facts) {
					plan.durable[f.Path] = true
				}
				if plan != nil {
					// Only when the pass resolves: a hash recorded for a file
					// whose dependants were never re-resolved would cut the
					// next pass off from changes nothing has acted on.
					hashes := withFamilies(registry.FileHashes{Summary: summary}, facts, symbols)
					replaceOpts = append(replaceOpts, registry.WithFileHashes(hashes))
					var stored registry.FileHashes
					var have bool
					if ch.Kind == ChangeModified {
						var err error
						if stored, have, err = reg.StoredFileHashes(ctx, runID, f.Path); err != nil {
							return stats, fmt.Errorf("hashes of %s: %w", f.Path, err)
						}
					} else {
						// A new file declared nothing before.
						stored, have = registry.FileHashes{Tables: noneHash, Config: noneHash, ClientCalls: noneHash}, true
					}
					dt, dc, dk := declMoved(stored, have, hashes)
					declTables, declConfig, declCalls = declTables || dt, declConfig || dc, declCalls || dk
					if err := plan.noteBefore(ctx, reg, runID, f.Path, summary); err != nil {
						return stats, fmt.Errorf("summary of %s: %w", f.Path, err)
					}
				}
				if opts.Resolve && opts.Root != "" {
					replaceOpts = append(replaceOpts, registry.WithKeptGoCompilerEdges())
				}
			}
			if err := reg.ApplyFile(ctx, runID, &f, symbols, nil, func(w *registry.FileTx) error {
				if afterReplaceFileForTest != nil {
					if err := afterReplaceFileForTest(ch.Path); err != nil {
						return err
					}
				}
				// Whether the clock stopped this parse, counted per content;
				// see skipTooSlow.
				if err := w.NoteParseClock(ctx, f.Path, f.ContentHash, facts.ClockLimit); err != nil {
					return err
				}
				// ApplyFile has written real row ids back into symbols and f, so
				// the staged analysis rows can be attributed now.
				if err := writeIncrementalAnalysis(ctx, w, runID, f.ID, facts, symbols); err != nil {
					return fmt.Errorf("analysis for %s: %w", ch.Path, err)
				}
				// The generated-code header, which went with the old file row.
				if err := w.AddGeneratedFrom(ctx, runID, f.ID, generatedRows(facts.Analysis.Generated)); err != nil {
					return fmt.Errorf("generated header of %s: %w", ch.Path, err)
				}
				// The column facts, likewise.
				if err := w.AddSchemaColumns(ctx, runID, f.ID, schemaColumnRows(facts.Analysis.Columns)); err != nil {
					return fmt.Errorf("schema columns of %s: %w", ch.Path, err)
				}
				// References and imports are extracted above and, before this,
				// were never written on the incremental path. A re-indexed file
				// was left with no references at all, so nothing in it could
				// resolve and its call edges never came back.
				if err := writeIncrementalReferences(ctx, w, runID, f.ID, facts); err != nil {
					return fmt.Errorf("references for %s: %w", ch.Path, err)
				}
				return nil
			}, replaceOpts...); err != nil {
				return stats, fmt.Errorf("replace %s: %w", ch.Path, err)
			}
			keptCompiler = append(keptCompiler, placed.KeptCompilerEdges...)
			stats.BodyOnlyDefinitions += placed.BodyOnly
			if placed.Fallback || placed.Removed > 0 || placed.Added > 0 || len(placed.Touching) > 0 {
				lostProof[ch.Path] = true
			}
			if placed.Fallback {
				// Fresh ids: a binding that pointed at one of this file's
				// declarations is gone, whatever its hash says.
				declTables, declConfig, declCalls = true, true, true
				stats.IdentityFallbacks++
				slog.Warn("incremental: could not keep definition ids; replaced the file whole",
					"path", f.Path)
			}
			if plan != nil {
				plan.notePlaced(placed)
				plan.noteWritten(f, symbols, registryImports(facts))
			}
			stats.Symbols += int64(len(symbols))
			switch {
			case rereads[ch.Path]:
			case ch.Kind == ChangeAdded:
				stats.Added++
			default:
				stats.Modified++
				edited = append(edited, ch.Path)
			}
		}
	}
	if err := reg.RestatFiles(ctx, runID, touched); err != nil {
		return stats, err
	}
	endWrite()
	if afterApplyForTest != nil {
		afterApplyForTest(ctx, reg, runID)
	}
	if opts.Resolve && (stats.Added > 0 || stats.Modified > stats.CommentOnly || stats.Deleted > 0) {
		if resolvePassForTest != nil {
			resolvePassForTest()
		}
		// Not only the changed files: every file whose references a change
		// can rebind, so the graph is the one a full index would build.
		backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
		queuedBefore, owed, err := backlog.load(ctx)
		if err != nil {
			return stats, fmt.Errorf("read the resolve queue: %w", err)
		}
		lim := resolveLimit{backlog: backlog, owed: owed, cap: opts.ResolveCap, take: opts.ResolveCap > 0, root: opts.Root}
		endResolve := phasetrace.Begin("update", "re-resolve references")
		paths, err := reresolveIncremental(ctx, reg, runID, plan, routeTouched, lim)
		endResolve()
		if err != nil {
			return stats, fmt.Errorf("incremental resolve: %w", err)
		}
		stats.ReResolved = int64(len(paths))
		stats.ReResolvedPaths = paths
		stats.SummaryCutoffs = len(plan.cutoff)
		stats.DurableFiles = len(plan.durable)
		// The type check judges the heuristic calls of every Go file it is
		// run over, so it runs whenever a Go file's calls were bound again,
		// changed or not: otherwise a call it had withdrawn would come back.
		// And only then. `changes` lists every file of the tree, unchanged
		// ones included, and this loop once tested the suffix alone, so any
		// repository holding one Go file type-checked its whole module on
		// every update: 12.8 s for an edit to install.sh on this repository.
		goTouched := false
		for _, ch := range changes {
			base := path.Base(ch.Path)
			if ch.Kind != ChangeSame && (strings.HasSuffix(ch.Path, ".go") || base == "go.mod" || base == "go.work") {
				goTouched = true
				break
			}
		}
		for _, p := range paths {
			if strings.HasSuffix(p, ".go") {
				goTouched = true
				break
			}
		}
		left, owedNow, err := backlog.load(ctx)
		if err != nil {
			return stats, fmt.Errorf("read the resolve queue: %w", err)
		}
		owedNow.GoTypes = owedNow.GoTypes || goTouched
		if lim.take && len(left) > 0 {
			// More files still to re-resolve: the run-wide passes and the type
			// check run once they are done, not after every step. They are
			// recorded as owed, so stopping here does not forget them.
			if err := backlog.save(ctx, left, owedNow); err != nil {
				return stats, fmt.Errorf("record what is owed: %w", err)
			}
		} else {
			// Only the packages this pass can have changed the proof of, when
			// engine.gotypes_scope says so and nothing older is owed.
			scope := opts.GoTypesScope
			if opts.Engine.V2() {
				scope = config.GoTypesScopeAffected
			}
			goFiles := scopedGoTypesFiles(ctx, reg, runID, opts.Root, scope, plan, changes, paths,
				owed.GoTypes || len(queuedBefore) > 0)
			if owedNow.GoTypes && goFiles != nil {
				stats.GoTypesFiles = len(goFiles)
			}
			// The client-call binder reads the endpoints of the whole run, so it
			// is scoped only when none of them can have moved: no declaration
			// changed, no router mount renamed a route, and no earlier pass
			// left binders owed for files this one does not know.
			var wide ResolveOptions
			if opts.Engine.V2() && !declCalls && !owed.Binders && !owedNow.GoMounts && owedNow.RouteMounts == 0 &&
				len(queuedBefore) == 0 && len(left) == 0 {
				wide.ClientCallsScoped = true
				wide.ClientCallFiles = plan.changedFileIDs(ctx, reg, runID)
				if owedNow.Binders {
					stats.ScopedClientCalls++
				}
			}
			typed, sessionHits, err := settleOwedChecked(ctx, reg, runID, opts.Root, opts.GoTypes, opts.GoVariants, owedNow, goFiles, wide)
			if err != nil {
				return stats, err
			}
			stats.GoTypesSessionHits += sessionHits
			if typed {
				typedEdits = true
				// Re-judged by the type check just run, except where the check
				// did not look: a kept edge in a file outside its scope stands
				// on nothing and is turned back.
				keptCompiler, err = keptOutside(ctx, reg, runID, keptCompiler, goFiles)
				if err != nil {
					return stats, err
				}
			}
			// Settled for the files resolved so far; the type check is still
			// owed if a queue this pass did not take holds more.
			if err := backlog.save(ctx, left, registry.ResolveOwed{GoTypes: len(left) > 0 && owedNow.GoTypes}); err != nil {
				return stats, fmt.Errorf("record what is owed: %w", err)
			}
		}
		// The other languages' proof comes from SCIP indexes `resolve` cached.
		// Engine v1 replaced a file by deleting its rows, and with them every
		// proven edge into it from files that did not change; read those
		// indexes again for exactly those edges. Engine v2 keeps the rows and
		// their edges, so only a file that lost or created a definition, or
		// an edge into one, is handed over, and a body edit reads no index.
		// Best effort, like the type check above: the heuristic edges stand.
		if opts.Root != "" {
			owed := changes
			if opts.Engine.V2() {
				owed = nil
				for _, ch := range changes {
					if lostProof[ch.Path] {
						owed = append(owed, ch)
					}
				}
			}
			endProof := phasetrace.Begin("update", "restore compiler proof")
			r := RestoreCompilerProof(ctx, reg, runID, opts.Root, owed)
			endProof()
			restored = r
			stats.CompilerProofRestored = int64(r.Restored)
			stats.CompilerProofProjects = int64(r.Projects)
		}
		endBind := phasetrace.Begin("update", "bind tables, configuration and declared edges")
		defer endBind()
		var changedIDs []int64
		if opts.Engine.V2() && (!declTables || !declConfig) {
			changedIDs = plan.changedFileIDs(ctx, reg, runID)
		}
		switch {
		case opts.Engine.V2() && !declTables && tableTouched:
			// Nothing to bind when only files were deleted: their rows went
			// with them.
			if len(changedIDs) > 0 {
				stats.ScopedBinders++
				if _, err := reg.BindTableAccessesIn(ctx, runID, changedIDs); err != nil {
					return stats, fmt.Errorf("bind table accesses: %w", err)
				}
			}
		case tableTouched || (opts.Engine.V2() && declTables):
			if _, err := reg.BindTableAccesses(ctx, runID); err != nil {
				return stats, fmt.Errorf("bind table accesses: %w", err)
			}
		}
		switch {
		case opts.Engine.V2() && !declConfig && configTouched:
			// Nothing to bind when only files were deleted: their rows went
			// with them.
			if len(changedIDs) > 0 {
				stats.ScopedBinders++
				if _, err := reg.BindConfigUsagesIn(ctx, runID, changedIDs); err != nil {
					return stats, fmt.Errorf("bind config usages: %w", err)
				}
			}
		case configTouched || (opts.Engine.V2() && declConfig):
			if _, err := reg.BindConfigUsages(ctx, runID); err != nil {
				return stats, fmt.Errorf("bind config usages: %w", err)
			}
		}
		if _, err := BindDeclared(ctx, reg, runID, opts.Root); err != nil {
			return stats, err
		}
		// Route mount prefixes (FastAPI, Flask, Express) depend on imports and
		// mounts that may have changed. The resolve above ran the mount
		// passes when a changed file declares or mounts routes, before or
		// after the change (routeMountTouched), and skipped them otherwise:
		// they re-read every route of the repository.
	}
	return stats, nil
}

// The routeDecl patterns find what makes a file matter to the route
// mount pass: a route declared on a receiver, a router created or mounted.
var (
	routeDeclPy = regexp.MustCompile(`include_router|register_blueprint|add_api_route|add_url_rule|APIRouter|Blueprint|` +
		`@[\w.]+\.(?:get|post|put|patch|delete|head|options|route|api_route|websocket)\s*\(`)
	// A mount's prefix may be a name, and the name's value in a file that
	// holds nothing but path constants.
	routeDeclJS = regexp.MustCompile(`\.(?:use|get|post|put|patch|delete|all|route)\s*\(\s*['"\x60/]|express|Router\s*\(|` +
		`\.(?:use|register|route|basePath|prefix|setGlobalPrefix)\s*\(|[=:]\s*['"\x60]/`)
	routeDeclRust   = regexp.MustCompile(`\.(?:nest|merge|service|configure|mount|route)\s*\(|#\[(?:\w+::)?(?:get|post|put|patch|delete|route)\b|\broutes!`)
	routeDeclKotlin = regexp.MustCompile(`io\.ktor|\bRoute\.\w`)
	routeDeclPHP    = regexp.MustCompile(`Route::|\bRoute\s*\(|withRouting|base_path|\brequire`)
	routeDeclCSharp = regexp.MustCompile(`\[\s*(?:Http\w+|Route|AcceptVerbs)\b|\.Map\w+\s*\(|Convention`)
	routeDeclYAML   = regexp.MustCompile(`\bresource\s*:`)
	routeDeclJava   = regexp.MustCompile(`@\w*Mapping\b|@Path\b|\bRouterFunction\b|@(?:Get|Post|Put|Patch|Delete)\s*\(`)
	routeDeclSwift  = regexp.MustCompile(`\bRoutesBuilder\b|\.grouped\s*\(|\bimport\s+Vapor\b`)
	// pathConst is a constant whose value is a path: routes of other files may
	// be named by it.
	pathConst = regexp.MustCompile(`\b(?:const|final|static|let|val)\b[^\n"'\x60]*=\s*(?:\w+\s*\+\s*)?["'\x60]/|(?m)^\s*[A-Z][A-Z0-9_]*\b[^=\n"']*=\s*[rf]?["']/`)
	// textConst is a constant with any string: it matters only while a route
	// has a part its own file does not give.
	textConst = regexp.MustCompile(`\b(?:const|final|static|let|val)\b[^\n"'\x60]*=\s*(?:\w+\s*\+\s*)?["'\x60{]|(?m)^\s*[A-Z][A-Z0-9_]*\b[^=\n"']*=\s*[rf]?["']|(?m)^\s*(?:export\s+default|module\.exports)\b`)
)

// withEventRereads returns changes with every unchanged file whose event
// edges a replaced or deleted file's topic nodes hold marked to be read again
// (added when changes does not list it), and the set of those files. A file
// read again is replaced too, so the files whose edges meet at ITS topic
// nodes are added in turn, until no file is added.
func withEventRereads(ctx context.Context, reg *registry.Registry, runID int64, changes []FileChange) (map[string]bool, []FileChange, error) {
	var replaced []string
	listed := make(map[string]int, len(changes))
	for i, ch := range changes {
		listed[ch.Path] = i
		if ch.Kind == ChangeModified || ch.Kind == ChangeDeleted {
			replaced = append(replaced, ch.Path)
		}
	}
	var rereads map[string]bool
	out := changes
	for len(replaced) > 0 {
		paths, err := reg.EventEdgeFiles(ctx, runID, replaced)
		if err != nil {
			return nil, changes, err
		}
		replaced = nil
		for _, p := range paths {
			i, ok := listed[p]
			if ok && out[i].Kind != ChangeSame {
				continue // replaced or deleted already, or read again
			}
			if rereads == nil {
				rereads = map[string]bool{}
				out = append([]FileChange(nil), changes...)
			}
			rereads[p] = true
			replaced = append(replaced, p)
			if ok {
				out[i].Kind, out[i].Touched = ChangeModified, false
			} else {
				listed[p] = len(out)
				out = append(out, FileChange{Path: p, Kind: ChangeModified})
			}
		}
	}
	return rereads, out, nil
}

// routeMountTouched reports the languages in which a changed source file
// declares, creates or mounts routes, in its indexed text (before) or on disk
// (after), or held endpoints in the index. A file that does none of these
// cannot move a mount prefix. A deleted or added file counts when its one
// readable side does; one that cannot be read counts, to be safe.
func routeMountTouched(ctx context.Context, reg *registry.Registry, runID int64, root string, changes []FileChange) registry.RouteLangs {
	unread := sync.OnceValue(func() bool {
		n, err := reg.CountUnreadRoutes(ctx, runID, api.UnreadPart)
		return err != nil || n > 0
	})
	var touched registry.RouteLangs
	for _, ch := range changes {
		if ch.Kind == ChangeSame {
			continue
		}
		var re *regexp.Regexp
		var lang registry.RouteLangs
		switch path.Ext(ch.Path) {
		case ".py":
			re, lang = routeDeclPy, registry.RoutePython
		case ".js", ".ts", ".tsx", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
			re, lang = routeDeclJS, registry.RouteJS
		case ".rs":
			re, lang = routeDeclRust, registry.RouteRust
		case ".kt":
			re, lang = routeDeclKotlin, registry.RouteJVM
		case ".java":
			re, lang = routeDeclJava, registry.RouteJVM
		case ".swift":
			re, lang = routeDeclSwift, registry.RouteSwift
		case ".php":
			re, lang = routeDeclPHP, registry.RoutePHP
		case ".yaml", ".yml":
			re, lang = routeDeclYAML, registry.RoutePHP
		case ".cs":
			re, lang = routeDeclCSharp, registry.RouteCSharp
		case ".csproj":
			// Which project a controller is in, so which convention it is under.
			touched |= registry.RouteCSharp
			continue
		case ".json":
			if strings.HasPrefix(path.Base(ch.Path), "appsettings") {
				touched |= registry.RouteCSharp // a convention's prefix may be configured
			}
			continue
		default:
			continue
		}
		if touched.Has(lang) {
			continue
		}
		if ch.Kind != ChangeAdded {
			old, err := reg.FileContent(ctx, runID, ch.Path)
			if err != nil || re.MatchString(old) || pathConst.MatchString(old) || textConst.MatchString(old) && unread() {
				touched |= lang
				continue
			}
			if n, err := reg.CountFileSymbols(ctx, runID, ch.Path, model.KindEndpoint); err != nil || n > 0 {
				touched |= lang
				continue
			}
		}
		if ch.Kind != ChangeDeleted {
			// A link or FIFO is recorded without its bytes, so it declares
			// nothing; see readRegular.
			b, err := readRegular(root, ch.Path, 0)
			if refusedRead(err) {
				continue
			}
			if err != nil || re.Match(b) || pathConst.Match(b) || textConst.Match(b) && unread() {
				touched |= lang
				continue
			}
		}
	}
	return touched
}

// RefreshOptions configures Refresh.
type RefreshOptions struct {
	// RunningAs names the build doing the work; see Diff.
	RunningAs string
	// Rehash reads every file instead of trusting size and time; see
	// DiffOptions.
	Rehash  bool
	Parsers parse.Registry
	// ParseCache is passed to Incremental; see IncrementalOptions.ParseCache.
	ParseCache ParseCache
	// Root is the repository root directory, passed to Incremental.
	Root string
	// Now is the wall clock, injectable for tests. It must be the clock file
	// times are stamped by, which is why it is not the registry's.
	Now func() time.Time
	// Vectors is passed to Incremental; see IncrementalOptions.Vectors.
	Vectors registry.VectorWriter
	// Workers is passed to Incremental; see IncrementalOptions.Workers.
	Workers int
	// ResolveCap and BacklogDir are passed to Incremental; see
	// IncrementalOptions.ResolveCap.
	ResolveCap int
	BacklogDir string
	// LeaveResolveQueue makes an uncapped pass leave files queued for
	// re-resolution by an earlier pass to a writer that drains them, for a
	// pass that must stay short (the edit refresher's check). Without it an
	// uncapped pass drains the queue, which is what a build change killed
	// between its stamp and its drain left.
	LeaveResolveQueue bool
	// BulkMin and BulkShare make a change too large for an in-place update
	// an error (ErrBulkChange), so the caller rebuilds instead. An update
	// runs at a few files a second and a full build at hundreds, so past a
	// size the rebuild is the cheaper of the two. The threshold is the larger
	// of BulkMin files and one in BulkShare of the files in the run. Zero
	// BulkMin turns it off.
	BulkMin   int
	BulkShare int
	// Batch, when positive, applies a large change in steps of this many
	// files, each committed (files, then the references they move) before the
	// next begins. With Budget it makes a pass a slice: progress is kept, and
	// a change too big for one slice is finished by the next pass instead of
	// being rolled back and started over. Zero applies everything in one go.
	Batch int
	// Budget stops a pass from starting another step once this long has
	// passed; what is left is reported in IncrementalStats.Remaining. A step
	// already running is finished, so a pass takes about Budget plus one step.
	// Zero is no limit. At least one step always runs.
	Budget time.Duration
	// ShouldYield is passed to the steps; see IncrementalOptions.ShouldYield.
	ShouldYield func() bool
	// Engine is passed to Incremental; see IncrementalOptions.Engine.
	Engine Engine
	// GoTypesScope is passed to Incremental; see IncrementalOptions.GoTypesScope.
	GoTypesScope string
	// GoVariants is passed to Incremental; see IncrementalOptions.GoVariants.
	GoVariants GoVariants
	// GoTypes is passed to Incremental; see IncrementalOptions.GoTypes.
	GoTypes *gotypes.Session
	// Atomic publishes a small pass whole, as one write transaction; see
	// AtomicPass. The zero value keeps every pass as Batch and Budget say.
	Atomic AtomicPass
	// Switch, when it names two commits, makes the pass a branch switch:
	// the changes come from git, are written in one write pass and are
	// resolved once. See Switch.
	Switch Switch
}

// Refresh brings a committed run up to date with the working tree, in place,
// and records that it did.
//
// It is Diff, then Incremental, then the three facts a completed pass
// establishes: which build's rules the run now reflects, when the pass began,
// and when it ended. `graphlume index` and `graphlume watch` both go through
// it, so the steps are never done separately or differently. Skipping the
// build stamp would make every batch of events after an upgrade re-parse
// the whole repository, and skipping the time would make an index updated a
// minute ago report the age of its first full build.
//
// The time the pass BEGAN is taken before discovery starts and is what the
// next pass trusts file times against. Nothing is stamped when the pass fails.
func Refresh(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	opts RefreshOptions,
) (IncrementalStats, error) {
	mark := reg.WriteMark(ctx)
	stats, anchor, finished, err := refresh(ctx, reg, runID, walker, opts)
	// Before the run's times are stamped: they are written by every pass
	// that finishes, and a pass that changed nothing else must not move the
	// sequence for them (registry.MarkMutatedSince).
	reg.MarkMutatedSince(ctx, runID, mark)
	if err != nil || !finished {
		return stats, err
	}
	if err := reg.MarkUpdated(ctx, runID, anchor); err != nil {
		return stats, err
	}
	return stats, nil
}

// refresh is Refresh up to the stamp of the run's times: finished reports a
// pass that brought the run up to date, whose times the caller stamps with
// anchor (registry.MarkUpdated).
func refresh(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	opts RefreshOptions,
) (_ IncrementalStats, anchor int64, finished bool, _ error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	started := now().Unix()

	// An index built before definition text was stored has none. Filled
	// from the stored file text before any file is replaced: a replaced file
	// writes its own rows, and the backfill runs only while there are none.
	backfilled, err := reg.BackfillDefinitionText(ctx, runID)
	if err != nil {
		return IncrementalStats{}, 0, false, err
	}

	run, err := reg.Run(ctx, runID)
	if err != nil {
		return IncrementalStats{}, 0, false, fmt.Errorf("read run %d: %w", runID, err)
	}
	if extractver.NewerBuild(run.ProducerVersion, opts.RunningAs) {
		// A later build is at work on this index too. Its stamp stays: taking
		// it would queue every file again, for that build to take back on its
		// next pass. This pass still applies what changed on disk.
		opts.RunningAs = run.ProducerVersion
	}
	restamped := false
	if opts.RunningAs != "" && run.ProducerVersion != opts.RunningAs {
		// The resolver may bind differently under this build; no hash shows
		// that. Queue every file for re-resolution and stamp now, in one
		// commit, so the queue (drained in slices below and by later passes)
		// is the record of what the new build has not bound yet.
		if err := reg.RestampAndQueueAll(ctx, runID, opts.RunningAs); err != nil {
			return IncrementalStats{}, 0, false, err
		}
		restamped = true
	}

	// The verification anchor the pass leaves on the run; see Switch for
	// why a switch keeps the old one.
	anchor = started
	var changes []FileChange
	files := 0
	switched := false
	if !restamped && !opts.Rehash {
		if changes, files, switched, err = switchChanges(ctx, reg, runID, walker, opts.Switch); err != nil {
			return IncrementalStats{}, 0, false, err
		}
	}
	if switched {
		anchor = run.StartedUnix
	} else {
		endDiff := phasetrace.Begin("update", "compare the working tree")
		changes, err = DiffWith(ctx, reg, runID, walker, opts.RunningAs, DiffOptions{Rehash: opts.Rehash})
		endDiff()
		if err != nil {
			return IncrementalStats{}, 0, false, fmt.Errorf("diff working tree: %w", err)
		}
		files = len(changes)
	}
	if n := opts.bulkThreshold(files); n > 0 {
		// Added files weigh less than changed ones (bulkWork): a new subtree
		// is applied in place where the same number of edits would rebuild.
		if work := countWork(changes); bulkWork(changes) >= n {
			// A switch back to content the parse cache holds is cheaper in
			// place up to a larger share of the run; see switchBulkShare.
			cachedSwitch := switched && work < opts.switchThreshold(files) &&
				sampleCached(walker, opts.Parsers, opts.ParseCache, changes)
			if !cachedSwitch {
				return IncrementalStats{}, 0, false, &ErrBulkChange{Changed: work, Files: files, Threshold: n}
			}
		}
	}
	incOpts := IncrementalOptions{
		Parsers: opts.Parsers, ParseCache: opts.ParseCache, Resolve: true, Root: opts.Root, Vectors: opts.Vectors, Workers: opts.Workers,
		ResolveCap: opts.ResolveCap, BacklogDir: opts.BacklogDir, Engine: opts.Engine, GoTypesScope: opts.GoTypesScope, GoVariants: opts.GoVariants,
		GoTypes: opts.GoTypes, ShouldYield: opts.ShouldYield,
	}
	began := time.Now()
	var stats IncrementalStats
	if switched {
		stats, err = incrementalSwitch(ctx, reg, runID, walker, changes, incOpts, opts.Batch, opts.Budget, opts.Atomic)
	} else {
		stats, err = incrementalInSlices(ctx, reg, runID, walker, changes, incOpts, opts.Batch, opts.Budget, opts.Atomic)
	}
	stats.DefinitionsBackfilled = int64(backfilled)
	if err != nil {
		return stats, 0, false, err
	}
	endAfter := phasetrace.Begin("update", "queue, run figures and stamps")
	defer endAfter()
	if stats.Remaining == 0 {
		// Files an earlier pass replaced and died before re-resolving.
		n, err := recoverQueuedChanges(ctx, reg, runID, incOpts)
		if err != nil {
			return stats, 0, false, err
		}
		stats.ReResolved += int64(n)
	}
	if stats.Remaining == 0 && opts.ResolveCap == 0 && (restamped || !opts.LeaveResolveQueue) {
		// A foreground pass with no slicing owns the debt it just created,
		// and the debt an earlier one left: a build change stamps the run
		// and queues every file in one commit, so a pass killed before this
		// drain leaves a stamped run that no later pass sees as a build
		// change. With nothing queued or owed this reads the queue and stops.
		if _, err := drainResolveBacklog(ctx, reg, runID, incOpts, 0, began); err != nil {
			return stats, 0, false, err
		}
	}
	if stats.Remaining == 0 && opts.ResolveCap > 0 {
		// Every changed file is in. Files whose references a step left for the
		// next are resolved now, while the budget lasts. An uncapped pass
		// (the edit refresher's check) leaves a queue another writer holds.
		left, err := drainResolveBacklog(ctx, reg, runID, incOpts, opts.Budget, began)
		if err != nil {
			return stats, 0, false, err
		}
		stats.Remaining += int64(left)
	}
	if stats.Remaining > 0 {
		// A slice of the work, not all of it. What was done is complete and
		// committed (each file, and each batch's references), so the run's
		// figures are brought up to date, but the pass is not stamped as
		// finished: files it did not reach are still different from the
		// index, and the anchor next pass trusts file times against must
		// not move past them. See registry.MarkUpdated.
		if stats.Added+stats.Modified+stats.Deleted > 0 {
			if err := reg.RefreshRunHealth(ctx, runID); err != nil {
				return stats, 0, false, err
			}
			if err := reg.RefreshRunStats(ctx, runID); err != nil {
				return stats, 0, false, err
			}
		}
		return stats, 0, false, nil
	}
	// The run's own status was written when it was first published. Files have
	// just been rewritten in place, so recompute it from what the run holds
	// now; see registry.RefreshRunHealth for the case that made this matter.
	if stats.Added+stats.Modified+stats.Deleted > 0 {
		if err := reg.RefreshRunHealth(ctx, runID); err != nil {
			return stats, 0, false, err
		}
		// And the binding figures every relationship answer opens with, which
		// the pass above changed. See registry.RefreshRunStats.
		if err := reg.RefreshRunStats(ctx, runID); err != nil {
			return stats, 0, false, err
		}
		// Notes about symbols the pass removed are stamped orphaned (and
		// deleted past the retention); a changed symbol's notes read as stale
		// on their own. A failure never shows a note as current.
		_, _ = reg.ReconcileNotes(ctx, runID)
	}
	// The pass succeeded, so this run's contents are now this build's work.
	// Skipping this would turn the build-crossing rule into a permanent
	// penalty: the differ treats a version mismatch as "everything is dirty".
	if err := reg.StampProducer(ctx, runID, opts.RunningAs); err != nil {
		return stats, 0, false, err
	}
	return stats, anchor, true, nil
}

// planVanished records in plan a file the diff found modified and that was
// deleted before the pass could read it, as planReresolveFor records a
// deleted file: its old definitions, the files with an edge into it and its
// supertype relations, read before the delete takes them with it. Engine v1
// read the first two for every modified file already.
func planVanished(ctx context.Context, reg *registry.Registry, runID int64, p *reresolvePlan, path string) error {
	if p == nil {
		return nil
	}
	p.kinds[path] = ChangeDeleted
	if p.lazy {
		snap, ok, err := reg.SnapshotFile(ctx, runID, path)
		if err != nil {
			return err
		}
		if ok {
			p.before[path] = snap
			inh, err := reg.HeuristicInheritance(ctx, runID, []string{path})
			if err != nil {
				return err
			}
			p.inheritance = append(p.inheritance, inh...)
		}
		touching, err := reg.EdgeEvidenceTouching(ctx, runID, []string{path})
		if err != nil {
			return err
		}
		p.touching = append(p.touching, touching...)
	}
	if p.oldPaths == nil {
		// The layout moves with a delete. The run's file list before the
		// pass: files this pass added are left out.
		files, err := reg.RunFiles(ctx, runID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if p.kinds[f.Path] != ChangeAdded {
				p.oldPaths = append(p.oldPaths, f.Path)
			}
		}
	}
	return nil
}

// reindexOne parses a single file, mirroring the full pipeline's failure
// policy: a file that cannot be read or parsed is recorded with a non-ok status
// rather than aborting.
//
// It never opens what the full walk would not. A symlink escaping the root
// would put host data in the index, and opening a FIFO blocks the pass
// forever. skipReason is the walk's verdict on the path; the entry is judged
// again here because it may have been replaced since the walk.
func reindexOne(ctx context.Context, walker *fs.Walker, parsers parse.Registry, relPath, skipReason string) (FileFacts, error) {

	switch skipReason {
	case fs.SkipSymlink, fs.SkipSymlinkEscape, fs.SkipIrregular, fs.SkipUnreadable, fs.SkipControlChar:
		return unopened(walker, relPath, skipReason, 0), nil
	}
	// Judged by the path alone, which no replacement on disk can change.
	if fs.HasControlChar(relPath) {
		return unopened(walker, relPath, fs.SkipControlChar, 0), nil
	}
	// Lstat, not Stat: the file may have become a link or a FIFO since the
	// walk. Through an os.Root, so a directory swapped for a link out of the
	// repository is refused rather than stat'ed.
	info, err := security.LstatContained(walker.Root(), relPath)
	if err != nil {
		// A parent directory swapped for a link out of the repository: the
		// full walk records such a path as a link escape and opens nothing.
		if _, verr := security.ValidatePath(walker.Root(), relPath); verr != nil && !errors.Is(err, iofs.ErrNotExist) {
			return unopened(walker, relPath, fs.SkipSymlinkEscape, 0), nil
		}
		return FileFacts{}, err
	}
	switch {
	case info.Mode()&iofs.ModeSymlink != 0:
		return unopened(walker, relPath, fs.SkipSymlink, info.ModTime().Unix()), nil
	case !info.Mode().IsRegular():
		return unopened(walker, relPath, fs.SkipIrregular, info.ModTime().Unix()), nil
	}

	// The size limit, checked BEFORE the read. The full path never reads a
	// file discovery refused; this path is handed bare paths, so without the
	// check an edit to a multi-gigabyte file would be read into memory whole
	// in order to be told it is too large.
	limit := walker.MaxFileSize()
	readLimit := walker.ScanLimit()
	tooLarge := func(size int64) FileFacts {
		// Identified by name alone, as the full walk identifies a file it did
		// not read: that includes how it was identified.
		// A manifest is recorded with the problem, as unopened records it.
		facts := unopened(walker, relPath, fs.SkipTooLarge, info.ModTime().Unix())
		facts.File.SizeBytes = size
		facts.File.ParseError = parse.TooLargeError(size, limit)
		return facts
	}
	// Over the limit, judged by its head as the full walk judges it: an
	// oversized file may be binary or a data dump rather than "too large".
	if info.Size() > limit {
		head, _, herr := security.ReadHeadContained(walker.Root(), relPath, fs.SniffLen)
		if herr != nil {
			head = nil // unreadable here: named by its size alone
		}
		if f, ok := contentSkipped(walker, relPath, info, head); ok {
			return f, nil
		}
		// Text over the limit is still read, up to the scan bound.
		if info.Size() > readLimit {
			return tooLarge(info.Size()), nil
		}
	}

	// Read inside the root, not by the joined name: a directory above the file
	// can have become a link out of the root since the Lstat, and the open is
	// non-blocking and judges the handle it got, so a FIFO swapped in after the
	// Lstat cannot hang the pass either.
	src, _, err := security.ReadFileContained(walker.Root(), relPath, security.WithMaxBytes(readLimit))
	switch {
	case errors.Is(err, security.ErrTooLarge):
		// Grown past the bound since the Lstat; at most readLimit+1 bytes were read.
		return tooLarge(readLimit + 1), nil
	case errors.Is(err, security.ErrOutsideRoot):
		return unopened(walker, relPath, fs.SkipSymlinkEscape, info.ModTime().Unix()), nil
	case errors.Is(err, security.ErrNotRegular):
		return unopened(walker, relPath, fs.SkipIrregular, info.ModTime().Unix()), nil
	case errors.Is(err, security.ErrAmbiguousPath):
		// A name the reader refuses, and will refuse on every pass. One such
		// file must not stop the update of all the others.
		return unreadableName(walker, parsers, relPath, info, err), nil
	case err != nil:
		return FileFacts{}, err
	}

	// A SQL export is a data dump to the full walk, decided before anything
	// else about its content, and never parsed.
	if f, ok := contentSkipped(walker, relPath, info, src); ok {
		return f, nil
	}

	// A binary file is recorded as the full walk records it: skipped, no hash,
	// its size kept. Read and hashed here it would differ from a full index.
	if fs.IsBinaryHead(src) {
		facts := unopened(walker, relPath, fs.SkipBinary, info.ModTime().Unix())
		facts.File.SizeBytes = info.Size()
		return facts, nil
	}

	sum, hash := contentSum(src)
	rawLen := int64(len(src))
	raw := src
	src, offsets := decodeText(src)
	gen, ven := walker.LinguistClass(relPath)
	facts := FileFacts{
		Marked: gen || ven,
		File: model.File{
			Path:        relPath,
			SizeBytes:   info.Size(),
			ModTimeUnix: info.ModTime().Unix(),
			ContentHash: hash,
			ParseStatus: string(parse.StatusOK),
		},
		Content: src,
	}

	// Detected from the bytes just read, by the walker's own detector, so a
	// re-indexed file cannot arrive at a different language than the full
	// index gave it.
	det := walker.Detect(relPath, src)
	facts.File.DetectedBy = string(det.Method)
	if rawLen > limit {
		// Over the size limit, as the full walk's Oversized files are.
		facts.File.Language = det.Language
		offsets.Remap(markOversized(ctx, &facts, src, limit, parsers.ForLanguage(det.Language)))
		return facts, nil
	}
	p := parsers.ForLanguage(det.Language)
	if p == nil {
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = noGrammarReason(det.Recognised)
		// Mirrors the full path: no grammar does not mean nothing to learn.
		// Configuration files and dependency manifests carry declarations that
		// need text rather than a syntax tree.
		if analyze.Wants(relPath) {
			facts.Analysis = analyze.File(relPath, src, nil)
		}
		// And so does the deployment layer. Editing a compose file is exactly
		// the change a watch session sees most, and without this it would
		// delete every service the file declares: ReplaceFile drops the old
		// rows first, and rows nobody re-staged do not come back.
		if infra.Candidate(relPath) {
			facts.Infra, facts.HasInfra = infra.Parse(relPath, src)
		}
		return facts, nil
	}
	facts.File.Language = p.Language()
	if allowance, over := overParseMemory(int64(len(src))); over {
		offsets.Remap(markOverParseMemory(ctx, &facts, src, allowance, p))
		return facts, nil
	}

	res, err := p.Parse(withContentSum(ctx, raw, sum), relPath, src)
	if err != nil {
		return facts, err
	}
	facts.File.ParseStatus = string(res.Status)
	if res.Err != nil {
		facts.File.ParseError = parseReason(res, det.Recognised)
	}
	facts.ClockLimit = res.ClockLimit
	facts.Symbols = res.Symbols
	facts.References = res.References
	facts.Imports = res.Imports

	// THE INCREMENTAL PATH MUST ANALYSE TOO.
	//
	// It did not, and the consequence was silent data loss rather than a
	// missing feature: ReplaceFile deletes the file's existing rows before
	// writing the new ones, so re-indexing a file with no analysis attached
	// ERASED its endpoints, its table accesses and its config usages.
	//
	// Reproduced: a controller declaring POST /payment/callback and writing
	// `transactions` lost both after the file was touched — `graphlume api`
	// went from 1 endpoint to 0. With `graphlume watch` running, the whole
	// analysis layer erodes over a working session, and nothing reports it,
	// because an empty result and a correct empty result look identical.
	//
	// The full path in pipeline.go has always done this. Two write paths, one
	// of them updated — the same shape as every other bug in this file's
	// history.
	facts.Analysis = analyze.File(relPath, src, res.Symbols)

	// Outbound calls for the same reason and with the same hazard: they are
	// deleted with the old file row, so a component re-indexed on save would
	// otherwise lose every API call it makes until the next full index.
	facts.Calls = analyze.AttributeCalls(relPath, api.ExtractCalls(relPath, src), res.Symbols)
	if infra.Candidate(relPath) {
		facts.Infra, facts.HasInfra = infra.Parse(relPath, src)
	}
	offsets.Remap(res)
	offsets.Remap(&parse.Result{Symbols: facts.Analysis.Symbols}) // as the full path does
	applyCapture(walker, &facts)
	return facts, nil
}

// producedNothing reports a parse that was tried, did not finish cleanly and
// left no symbols: it proves nothing about what the file declares. A clean
// parse with no symbols is proof (the file was emptied), and a file with no
// grammar is judged by its content, so neither counts.
func producedNothing(f FileFacts) bool {
	switch parse.Status(f.File.ParseStatus) {
	case parse.StatusFailed, parse.StatusPartial:
	default:
		return false
	}
	a := f.Analysis
	return len(f.Symbols) == 0 && len(a.Symbols) == 0 && len(a.Exposures) == 0 &&
		len(a.Accesses) == 0 && len(a.ConfigReads) == 0 && len(a.EventBindings) == 0 &&
		len(a.DocMentions) == 0 && len(a.Columns) == 0 && len(f.Calls) == 0 && !f.HasInfra
}

// fileRowWriter is what writeIncrementalAnalysis and writeIncrementalReferences
// write through: a *registry.FileTx inside ApplyFile.
type fileRowWriter interface {
	AddResolvedEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error)
	ReplaceFileAnalysis(ctx context.Context, runID, fileID int64, accesses []registry.TableAccess, usages []registry.ConfigUsage) error
	ReplaceFileCalls(ctx context.Context, runID, fileID int64, calls []registry.ClientCall) error
	ReplaceFileInfra(ctx context.Context, runID, fileID int64, units []registry.InfraUnitRecord, keySets []registry.InfraKeySetRecord, problems []registry.InfraProblem) error
	ReplaceFileReferences(ctx context.Context, runID, fileID int64, refs []registry.Reference, imports []registry.Import) error
	AddGeneratedFrom(ctx context.Context, runID, fileID int64, rows []registry.GeneratedFrom) error
	AddSchemaColumns(ctx context.Context, runID, fileID int64, rows []registry.SchemaColumn) error
}

// writeIncrementalAnalysis re-attaches one file's analysis facts after an
// in-place replace.
//
// Mirrors RegistrySink.writeAnalysis, which the full path uses. Two write paths
// existing at all is the underlying hazard — one of them was updated when the
// analysis layer landed and the other was not, and the failure was silent.
func writeIncrementalAnalysis(
	ctx context.Context,
	reg fileRowWriter,
	runID, fileID int64,
	facts FileFacts,
	written []model.Symbol,
) error {
	res := facts.Analysis
	if len(res.Symbols) == 0 && len(res.Accesses) == 0 &&
		len(res.ConfigReads) == 0 && len(facts.Calls) == 0 && !facts.HasInfra {
		return nil
	}

	// Real ids, keyed both by FQN and by bare name — a route names its handler
	// by name, and both ends are in this one file.
	byFQN := make(map[string]int64, len(written)*2)
	for _, s := range written {
		byFQN[s.FQN] = s.ID
		if s.Name != "" {
			if _, dup := byFQN["\x00"+s.Name]; !dup {
				byFQN["\x00"+s.Name] = s.ID
			}
			// The keys inFileHandler reads, shared with the full path's sink.
			if _, dup := byFQN[nameKey(s.Name)]; !dup {
				byFQN[nameKey(s.Name)] = s.ID
			}
		}
	}

	var edges []model.Edge
	for _, exp := range res.Exposures {
		endpointID, ok := byFQN[exp.EndpointFQN]
		if !ok {
			continue
		}
		// As in RegistrySink.writeAnalysis: middleware named on the route is
		// linked whether or not the handler is a definition of this file.
		for _, mw := range exp.Middlewares {
			mwID, ok := byFQN["\x00"+mw]
			if !ok {
				continue
			}
			edges = append(edges, model.Edge{
				SrcID: endpointID, DstID: mwID, Kind: model.EdgeExposes,
				Confidence: exp.Confidence,
				Evidence: model.Evidence{
					FilePath: facts.File.Path,
					Range:    model.Range{Start: model.Position{Line: exp.Line}},
					Source:   model.SourceSourceCode,
					Detail:   "middleware",
				},
			})
		}
		if exp.HandlerName == "" {
			continue
		}
		handlerID, ok := inFileHandler(byFQN, facts.File.Path, exp)
		if !ok {
			continue
		}
		edges = append(edges, model.Edge{
			SrcID: endpointID, DstID: handlerID, Kind: model.EdgeExposes,
			Confidence: exp.Confidence,
			Evidence: model.Evidence{
				FilePath: facts.File.Path,
				Range:    model.Range{Start: model.Position{Line: exp.Line}},
				Source:   model.SourceSourceCode,
				Detail:   exp.Detail,
			},
		})
	}

	for _, b := range res.EventBindings {
		eventFQN := analyze.EventFQN(b.Broker, b.Topic)
		eventID, ok := byFQN[eventFQN]
		if !ok {
			continue
		}
		var srcID int64
		if b.Function != "" {
			srcID = byFQN["\x00"+b.Function]
		}
		if srcID == 0 && b.SrcSymbolFQN != "" {
			srcID = byFQN[b.SrcSymbolFQN]
		}
		if srcID == 0 {
			continue
		}
		edges = append(edges, model.Edge{
			SrcID:      srcID,
			DstID:      eventID,
			Kind:       b.EdgeKind,
			Confidence: b.Confidence,
			Evidence: model.Evidence{
				FilePath: facts.File.Path,
				Range:    model.Range{Start: model.Position{Line: b.Line}},
				Source:   model.SourceSourceCode,
				Detail:   string(b.Broker) + " " + string(b.Direction),
			},
		})
	}

	if len(edges) > 0 {
		if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
			return err
		}
	}

	accesses := make([]registry.TableAccess, 0, len(res.Accesses))
	for _, a := range res.Accesses {
		accesses = append(accesses, registry.TableAccess{
			Table: a.Table, Access: string(a.Mode), Verb: a.Verb,
			SrcID: byFQN[a.SrcSymbolFQN], Line: a.Line, Certain: a.Certain,
		})
	}
	configReads := res.ConfigReads
	if manifestReads := infraConfigReads(facts.Infra); len(manifestReads) > 0 {
		configReads = append(append([]analyze.ConfigRead(nil), configReads...), manifestReads...)
	}
	usages := make([]registry.ConfigUsage, 0, len(configReads))
	for _, u := range configReads {
		usages = append(usages, registry.ConfigUsage{
			Key: u.Key, Mechanism: u.Mechanism,
			SrcID: byFQN[u.SrcSymbolFQN], Line: u.Line,
		})
	}
	if err := reg.ReplaceFileAnalysis(ctx, runID, fileID, accesses, usages); err != nil {
		return err
	}

	calls := make([]registry.ClientCall, 0, len(facts.Calls))
	for _, c := range facts.Calls {
		var srcID int64
		if c.CallerFQN != "" {
			srcID = byFQN[c.CallerFQN]
		}
		if srcID == 0 && c.Caller != "" {
			srcID = byFQN["\x00"+c.Caller]
		}
		calls = append(calls, registry.ClientCall{
			Method: c.Method, Path: c.Path, Client: clientLabel(c),
			SrcID: srcID, Line: c.Line, Dynamic: c.Dynamic, Confidence: c.Confidence,
		})
	}
	if err := reg.ReplaceFileCalls(ctx, runID, fileID, calls); err != nil {
		return err
	}

	// Deployment facts, re-staged for the same reason and with the same
	// hazard. The edges a manifest states are intra-file, so they are rebuilt
	// here from the ids ReplaceFile has just written; the cross-file join is
	// left to the next resolve, which is where it lives on the full path too.
	if facts.HasInfra {
		units, keySets, problems := infraRows(facts.Infra, func(fqn string) int64 { return byFQN[fqn] })
		if err := reg.ReplaceFileInfra(ctx, runID, fileID, units, keySets, problems); err != nil {
			return err
		}
		infraEdgeSet := infraEdges(facts.Infra, func(fqn string) int64 { return byFQN[fqn] })
		if len(infraEdgeSet) > 0 {
			if _, err := reg.AddResolvedEdges(ctx, runID, infraEdgeSet); err != nil {
				return err
			}
		}
	}
	return nil
}

// registryImports is a file's imports as the registry stores them.
func registryImports(facts FileFacts) []registry.Import {
	imports := make([]registry.Import, 0, len(facts.Imports))
	for _, imp := range facts.Imports {
		imports = append(imports, registry.Import{Path: imp.Path, Alias: imp.Alias, Line: imp.Range.Start.Line, Scopes: imp.Scopes})
	}
	return imports
}

// writeIncrementalReferences re-attaches one file's references and imports
// after ReplaceFile has recreated it.
//
// The full path writes these through the batched Writer; the incremental path
// does not use the Writer and simply dropped them. See
// registry.ReplaceFileReferences for what that cost.
func writeIncrementalReferences(
	ctx context.Context,
	reg fileRowWriter,
	runID, fileID int64,
	facts FileFacts,
) error {
	refs := make([]registry.Reference, 0, len(facts.References))
	for _, ref := range facts.References {
		refs = append(refs, registry.Reference{
			Name:            ref.Name,
			Kind:            ref.Kind,
			Receiver:        ref.Receiver,
			ReceiverKind:    ref.ReceiverKind,
			ArgCount:        ref.ArgCount,
			Line:            ref.Range.Start.Line,
			Col:             ref.Range.Start.Col,
			ValueLine:       ref.Value.Line,
			ValueCol:        ref.Value.Col,
			Reassigns:       ref.Reassigns,
			Block:           ref.Block,
			ReceiverGeneric: ref.ReceiverGeneric,
			Header:          ref.Header,
			TypeArgs:        ref.TypeArgs,
			Nested:          ref.Nested,
			NestedOwner:     ref.NestedOwner,
			Outside:         ref.Outside,
		})
	}
	// The full path writes a doc file's backticked mentions as "documents"
	// references after the file's own (WriteFile); leaving them out made an
	// edited README lose them.
	for _, doc := range facts.Analysis.DocMentions {
		refs = append(refs, registry.Reference{Name: doc.SymbolName, Kind: "documents", Line: doc.Line})
	}
	return reg.ReplaceFileReferences(ctx, runID, fileID, refs, registryImports(facts))
}

// unopened records relPath as the full walk records a file it refused to open:
// skipped, with the reason as its parse error, and its language from the name
// alone.
// contentSkipped records a file the full walk would skip by its size and head
// (binary or a data dump) as the walk records it: unread, its size kept. ok is
// false when the walk would read it, or would call it only too large.
func contentSkipped(walker *fs.Walker, relPath string, info iofs.FileInfo, head []byte) (FileFacts, bool) {
	reason := walker.ContentSkip(relPath, info.Size(), head)
	if reason != fs.SkipBinary && reason != fs.SkipDataDump && reason != fs.SkipLFSPointer {
		return FileFacts{}, false
	}
	// The manifest problem names the walk's reason, as Runner.processFile's
	// does; the stored parse error is the full path's wording.
	facts := unopened(walker, relPath, reason, info.ModTime().Unix())
	facts.File.SizeBytes = info.Size()
	switch reason {
	case fs.SkipDataDump:
		facts.File.ParseError = dataDumpError()
	case fs.SkipLFSPointer:
		facts.File.ParseError = lfsPointerError()
	}
	return facts, true
}

// unreadableName is the record of a file whose name the reader refuses with
// err, as Runner.processFile writes it: failed, with the reason, or skipped
// when no grammar would have read it.
//
// The walk hashes such a file, so its hash is recorded: without it every pass
// would find the file changed.
func unreadableName(walker *fs.Walker, parsers parse.Registry, relPath string, info iofs.FileInfo, err error) FileFacts {
	sum, binary, herr := walker.ContentHash(relPath)
	if herr == nil && binary {
		return unopened(walker, relPath, fs.SkipBinary, info.ModTime().Unix())
	}
	facts := unopened(walker, relPath, "", info.ModTime().Unix())
	facts.File.SizeBytes = info.Size()
	facts.File.ContentHash = sum
	if parsers.ForLanguage(facts.File.Language) == nil {
		facts.File.ParseError = noGrammarReason(walker.DetectUnread(relPath).Recognised)
		return facts
	}
	facts.File.ParseStatus = string(parse.StatusFailed)
	facts.File.ParseError = "read: " + err.Error()
	return facts
}

func unopened(walker *fs.Walker, relPath, reason string, modTime int64) FileFacts {
	det := walker.DetectUnread(relPath)
	facts := FileFacts{File: model.File{
		Path:        relPath,
		Language:    det.Language,
		DetectedBy:  string(det.Method),
		ModTimeUnix: modTime,
		ParseStatus: string(parse.StatusSkipped),
		ParseError:  reason,
	}}
	// As Runner.processFile does: a refused manifest is a problem the infra
	// report shows, not an absence.
	if infra.Candidate(relPath) {
		facts.Infra = infra.File{Path: relPath, Problems: []infra.Problem{{Reason: reason}}}
		facts.HasInfra = true
	}
	return facts
}

// clientLabel is what a staged call stores as its client: the convention that
// matched, or, for a gateway route-table entry, the service it forwards to.
func clientLabel(c api.Call) string {
	if c.Upstream != "" {
		return registry.GatewayClient(c.Upstream)
	}
	return string(c.Client)
}
