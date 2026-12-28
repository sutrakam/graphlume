package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	acqfs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/proofcache"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// DefaultCompilerIndexTimeout bounds one indexer when the user has not chosen
// a limit of their own (accuracy.indexers.timeout).
const DefaultCompilerIndexTimeout = 10 * time.Minute

// cacheKeyVersion changes when the key's recipe does, so an old sidecar can
// never be mistaken for a current one.
const cacheKeyVersion = "4" // 4: the staged Python config is scip-pyrightconfig.json and yields to the project's own settings

// CompilerIndexOptions configures RunCompilerIndexers.
type CompilerIndexOptions struct {
	// Root is the repository root on disk.
	Root string
	// Config is the user's configuration. Which indexers may run, and how, comes
	// from here and never from the repository.
	Config config.Config
	// Runner reaches the operating system; nil means the real one.
	Runner indexer.Runner
	// Logger receives progress and the audit record of each subprocess.
	Logger *slog.Logger
	// Timeout bounds one indexer: what the command line asked for. Zero means
	// the user's setting, and DefaultCompilerIndexTimeout without one.
	Timeout time.Duration
	// AllowRepoBuild is the user's explicit opt-in to indexers that run the
	// repository's own build (Java natively, Rust): `resolve --allow-repo-build`.
	AllowRepoBuild bool
	// Language, when set, limits the run to indexers of that language: for
	// tests.
	Language indexer.Language

	// OnStepStart is called when an indexer step starts executing.
	OnStepStart func(step indexer.Step, current, total int)

	// OnStepDone is called when an indexer step finishes or is reported cached.
	OnStepDone func(step indexer.Step, current, total int, d time.Duration, cached bool, err error)

	// OnPhase names the work after the indexers have run (importing each
	// index, applying the proof), which on a large repository takes minutes
	// and otherwise shows nothing.
	OnPhase func(what string)

	// BeforeImport, when set, is called after the indexers have run and
	// before anything is written to the registry. Background enrichment runs
	// the indexers with no lock held and takes the write lock here: it
	// returns the run to import into (the committed run now, which a full
	// index may have replaced), and a function releasing the lock. Documents
	// whose file is not, byte for byte, what it was when this call began are
	// then skipped (see CompilerIndexOutcome.Changed).
	BeforeImport func(ctx context.Context) (runID int64, release func(), err error)

	// ShouldYield, when set with BeforeImport, is asked after each project's
	// import; true releases the write lock and takes it again through
	// BeforeImport, so a waiting writer goes first. If anything wrote the run
	// meanwhile the import starts over (fresh proof and scopes); after
	// maxImportRestarts restarts it starts over once more if needed and then
	// keeps the lock to the end.
	ShouldYield func() bool
}

// maxImportRestarts bounds how often an import starts over after yielding.
const maxImportRestarts = 3

type importResume int

const (
	resumeContinue       importResume = iota // nothing wrote: carry on
	resumeRestart                            // something wrote: start the imports over
	resumeRestartHolding                     // restarted enough: start over a last time, never yield again
)

// decideAfterYield says how an import goes on once it has the lock back: the
// proof and scopes it holds describe the run only if nobody wrote meanwhile.
// Past the restart limit it still starts over when the run moved: carrying on
// would import into, and apply a proof to, a run that was replaced or written
// while unlocked. Holding the lock from then on keeps that last pass final.
func decideAfterYield(sameRun bool, seqBefore, seqNow int64, restarts int) importResume {
	if sameRun && seqBefore == seqNow {
		return resumeContinue
	}
	if restarts >= maxImportRestarts {
		return resumeRestartHolding
	}
	return resumeRestart
}

// CompilerIndexStep is what happened to one project's compiler indexer.
type CompilerIndexStep struct {
	Language string
	Dir      string
	Indexer  string
	Version  string
	// Output is the .scip file, relative to the repository root.
	Output string

	// Ran is true when the indexer ran now; Reused when its earlier output was
	// still valid. Neither means it did not produce an index: see Skipped.
	Ran    bool
	Reused bool
	// Current: the index was reused and the run already holds exactly the proof
	// importing it would write (same cache key, same proof digest), as does every
	// other step of its language family; it was not imported again.
	Current bool
	// family is the file languages this project's indexer reads (projectFamily).
	family map[string]bool
	// key is the cache key the step's index is (or will be) kept under.
	key string
	// Skipped is why nothing was imported from this project: a plan blocked it,
	// the indexer is not installed, or it failed. Diagnostic is the indexer's own
	// first lines when it failed.
	Skipped    string
	Diagnostic []string
	// TimedOut: the indexer was stopped at its time limit, and Skipped says so.
	TimedOut bool
	// Notes say what the run covers and what it leaves out (a Cargo
	// workspace's member crates; build scripts and macros not run).
	Notes []string

	// RunTime is how long the indexer ran; zero when it was reused.
	RunTime time.Duration
	// PeakRSS is the indexer's peak memory in bytes, when the OS reports it.
	PeakRSS int64
	// ImportTime is how long reading the index into the graph took.
	ImportTime time.Duration

	Import scipimport.ImportResult
	Err    error
}

// CompilerIndexOutcome is what RunCompilerIndexers did, for resolve to print.
type CompilerIndexOutcome struct {
	Steps []CompilerIndexStep
	Proof scipimport.ProofStats
	// Withdrawn is the heuristic call edges the compilers proved false.
	Withdrawn int

	// Rebound is the references moved from a withdrawn edge's target to the
	// one definition the compiler proved on that line.
	Rebound int
	// Unproven is the edges an earlier pass imported that no index of this one
	// proves, withdrawn; Held is those left as they were, because this pass
	// could not judge them (see withdrawUnproven).
	Unproven, Held int
	// Folded is how many nested Python projects were not run on their own: the
	// index of the project above them already reads every file beneath it.
	Folded int
	// Planned holds the languages a step was planned for. It is nil when no
	// plan was made, and empty when the plan found no project.
	Planned map[indexer.Language]bool
	// Note explains an empty outcome: fast mode, no project found.
	Note string
	Err  error

	// Changed lists the files that changed while the indexers ran (only when
	// BeforeImport is set): their documents were not imported, and the
	// projects holding them need another run.
	Changed []string
	// ImportedInto is the run the compiler facts were written to.
	ImportedInto int64
}

// Imported is how many steps landed an index.
func (o CompilerIndexOutcome) Imported() int {
	n := 0
	for _, s := range o.Steps {
		if s.Skipped == "" && s.Err == nil && (s.Ran || s.Reused) && !s.Current {
			n++
		}
	}
	return n
}

// overturned is the heuristic call edges the imports themselves removed: the
// compiler resolved the very call an edge was written from to another
// definition.
func (o CompilerIndexOutcome) overturned() int {
	n := 0
	for _, s := range o.Steps {
		n += int(s.Import.Resolutions.Overturned)
	}
	return n
}

// RunCompilerIndexers runs the compiler-backed indexers that are already
// installed, imports every index they leave in the compiler cache (CompilerCacheDir), and records
// which files they read.
//
// The trust rules are the planner's, unchanged. The plan comes from the user's
// configuration; a step the plan marks blocked does not run (Java, unless its
// build is allowed); nothing is installed or downloaded here, so a step whose
// indexer is absent is reported and skipped; Go is left to the type checker
// built into this binary. A step that fails or times out is reported with the
// indexer's own first lines and does not stop the others, and none of it stops
// `resolve`.
func RunCompilerIndexers(ctx context.Context, reg *registry.Registry, runID int64, opts CompilerIndexOptions) CompilerIndexOutcome {
	// A closure: the run imported into can change at BeforeImport. With
	// BeforeImport the mark is made there, while its lock is still held.
	marked := false
	defer func() {
		if !marked {
			reg.MarkMutated(ctx, runID)
		}
	}()
	var out CompilerIndexOutcome
	cfg := opts.Config
	if cfg.Accuracy == config.AccuracyFast {
		out.Note = "accuracy fast: no compiler indexer runs"
		return out
	}
	iopts := indexer.Options{Runner: opts.Runner, Logger: opts.Logger, AllowRepoBuild: opts.AllowRepoBuild}
	if opts.Logger != nil {
		iopts.Audit = indexer.LogAudit{Logger: opts.Logger}
	}
	if opts.OnPhase != nil {
		// Planning walks the tree and asks each tool its version: seconds
		// on a large repository, before any indexer starts.
		opts.OnPhase("Planning compiler indexers")
	}
	plan, err := indexer.NewPlanWith(ctx, opts.Root, cfg, iopts)
	if err != nil {
		out.Err = fmt.Errorf("plan indexers: %w", err)
		return out
	}
	out.Planned = map[indexer.Language]bool{}
	for _, s := range plan.Steps {
		out.Planned[s.Project.Language] = true
	}
	if len(plan.Steps) == 0 {
		out.Note = plan.Note
		return out
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		out.Err = fmt.Errorf("read indexed files: %w", err)
		return out
	}

	// The compiler indexers' output is kept in the user cache directory (see
	// CompilerCacheDir). It is the cache as well as the product: an index
	// that is still valid is imported again without running the tool that
	// wrote it.
	dir, err := CompilerCacheDir(opts.Root)
	if err != nil {
		out.Err = err
		return out
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = cfg.IndexerTimeout
	}
	if timeout <= 0 {
		timeout = DefaultCompilerIndexTimeout
	}
	conv := newSvelteConverter(plan, opts.Runner, timeout)

	// One compiler pass at a time per repository. Two at once (a hook's
	// background pass and a manual resolve) shared one staging ledger and one
	// set of .scip outputs: the second removed the first one's staged files
	// mid-run and overwrote its indexes. The second pass now leaves the work
	// to the first and keeps the heuristic answers it already has.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		out.Err = fmt.Errorf("create %s: %w", dir, err)
		return out
	}
	passLock, err := acqfs.TryLock(filepath.Join(dir, "pass.lock"))
	if err != nil {
		if errors.Is(err, acqfs.ErrLocked) {
			out.Note = "another compiler pass is running in this repository; its exact answers land when it finishes (run resolve again afterwards to see them here)"
			return out
		}
		out.Err = fmt.Errorf("lock the compiler pass: %w", err)
		return out
	}
	defer func() { _ = passLock.Unlock() }()

	// Files an interrupted run left in the tree are removed first, whether or
	// not anything runs now: only ones still exactly as GraphLume wrote them.
	if removed, leftover := recoverStaged(dir, opts.Root); opts.Logger != nil {
		if removed > 0 {
			opts.Logger.Info("removed files an interrupted compiler pass left behind", "count", removed)
		}
		for _, f := range leftover {
			opts.Logger.Warn("an interrupted compiler pass may have left this inferred tsconfig.json; remove it if you did not write it", "path", f)
		}
	}

	var toRun []pending
	manifests := memberFiles(files)
	siblings, err := newSiblingSources(ctx, reg, runID, opts.Root, plan.Steps, files)
	if err != nil {
		out.Err = fmt.Errorf("read the imports of the indexed files: %w", err)
		return out
	}
	for _, s := range plan.Steps {
		if opts.Language != "" && s.Project.Language != opts.Language {
			continue
		}
		if s.Project.Language == indexer.LangPython && !s.Blocked && nestedInPlanned(plan.Steps, s) {
			// scip-python indexes every Python file beneath the directory it
			// is run in, so a project inside another one is already read.
			// Measured on pallets/click: the root run covers its ten example
			// projects, and running each of them again took 9 s apiece and
			// added no document. TypeScript is not folded: a nested tsconfig
			// is a separate program the outer one may exclude.
			out.Folded++
			continue
		}
		cs := CompilerIndexStep{
			Language: string(s.Project.Language), Dir: s.Project.Dir,
			Indexer: string(s.Indexer), family: projectFamily(s.Project),
		}
		switch {
		case s.Project.Language == indexer.LangGo:
			// The type checker built into this binary reads Go, and writes the
			// edges once: a second producer for the same call sites could only
			// disagree with it.
			continue
		case s.Blocked:
			cs.Skipped = s.Reason
		case noSourceFiles(s.Project, files):
			cs.Skipped = fmt.Sprintf("no %s source files under %s in the index, so there is nothing for %s to read "+
				"(the marker file alone, such as requirements.txt, does not make a project)",
				s.Project.Language, dirLabelOf(s.Project.Dir), s.Indexer)
		case s.NeedsProvision || (s.Installed.Path == "" && s.Installed.Image == ""):
			cs.Skipped = fmt.Sprintf("%s is not installed (resolve installs nothing; see 'graphlume indexers install')", s.Pin.Binary)
		default:
			cs.Notes = s.Notes
			cs.Version = s.Installed.Version
			if cs.Version == "" {
				// The version probe failed (it has a timeout, and a loaded
				// machine can miss it). Falling back to the pin made the key
				// differ from the run whose probe answered, so a valid cached
				// index was thrown away and the indexer ran again for minutes.
				// The same binary reports the same version: take the one
				// recorded beside the index when the binary is unchanged.
				if v, ok := recordedToolVersion(dir, s.Project, toolFingerprint(s.Installed)); ok {
					cs.Version = v
				} else {
					cs.Version = s.Pin.Version
				}
			}
			cs.Output = filepath.Join(dir, slugOf(s.Project)+".scip")
			mode := plan.Runner
			mode = nodeMode(mode, s.Project.Language, plan.Toolchain.Tools[indexer.ToolNode].Version)
			if s.Project.Language == indexer.LangRust && !opts.AllowRepoBuild && !cfg.RepoBuildAllowed(string(indexer.LangRust)) {
				// rust-analyzer reads less with build scripts and macros off:
				// an index from that mode must not satisfy a run that allows them.
				// "2": until then such a run did expand them.
				mode += "+no-build-scripts2"
			}
			if conv != nil && s.Project.Language == indexer.LangTypeScript && hasSvelteFiles(s.Project, files) {
				// Mirrors made by svelte2tsx prove what <script>-only mirrors
				// cannot: an index from one must not stand for the other.
				mode += "+svelte2tsx@" + conv.version
			}
			if cfg.IndexerVueMirrors == config.VueMirrorsShadow && s.Project.Language == indexer.LangTypeScript {
				mode += "+vue-shadow"
			}
			members := memberInputLines(opts.Root, s.Project, manifests)
			outside := siblings.lines(s.Project)
			key := cacheKey(opts.Root, s, cs.Version, mode, files, slices.Concat(members, siblings.keyLines(s.Project, outside))...)
			cs.key = key
			buildInputs := buildInputsDigest(opts.Root, filepath.Join(opts.Root, filepath.FromSlash(s.Project.Dir)), members...)
			buildCfg := buildConfigDigest(s, cs.Version, mode, buildInputs, outside...)
			// Checked once: it hashes the index, and discards one whose
			// bytes are not the ones its sidecar records.
			valid := reuseCachedIndex(dir, s.Project, key, opts.Logger)
			adopted := !valid &&
				adoptPulled(opts.Root, dir, s.Project, key, files, cs.Version, toolFingerprint(s.Installed), buildCfg, opts.Logger)
			if adopted || valid {
				cs.Reused = true
				if opts.OnStepDone != nil {
					opts.OnStepDone(s, len(out.Steps)+1, len(plan.Steps), 0, true, nil)
				}
				// An index written before the sidecar recorded file hashes gets
				// them now. The key matching means every source file is exactly
				// what the index was built from, so today's hashes are the
				// index's hashes (see RestoreCompilerProof).
				if !sidecarHasHashes(dir, s.Project) {
					if werr := writeCacheKey(dir, s.Project, key, files, cs.Version, toolFingerprint(s.Installed), sidecarExtra{NodeVersion: nodeVerFor(plan, s.Project.Language, plan.Toolchain.Tools[indexer.ToolNode].Version), BuildInputs: buildInputs, BuildConfig: buildCfg}); werr != nil && opts.Logger != nil {
						opts.Logger.Warn("could not record file hashes beside the cached index", "dir", dir, "error", werr)
					}
				}
			} else {
				toRun = append(toRun, pending{step: s, key: key, idx: len(out.Steps), inputs: buildInputs, buildCfg: buildCfg})
			}
		}
		out.Steps = append(out.Steps, cs)
	}

	// Set when indexes are imported as their indexers exit (see
	// startIndexStream); nil when every run has ended before the first import.
	var stream *indexStream
	// streaming_proof: background enrichment imports each project, and writes
	// its proof, under a lock of its own as its indexer ends (importStreamed).
	streaming := opts.BeforeImport != nil && cfg.IndexerStreamingProof
	if len(toRun) > 0 {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			out.Err = fmt.Errorf("create %s: %w", dir, err)
			return out
		}
		// An index an earlier run left for one of these projects stays until
		// this run has written a new one (indexer.Executor.Run replaces it only
		// then). A run that fails is reported as skipped, and imports nothing;
		// the older index still puts proof back after an edit, for the files
		// that are what it read (RestoreCompilerProof).
		//
		// scip-typescript, given --infer-tsconfig, writes the tsconfig.json it
		// inferred into the project and leaves it there. A file the user did
		// not write does not stay in their repository: note which projects
		// have none now, and remove what appears.
		//
		// svelte2tsx runs first, for as long as an indexer may: it writes
		// nothing to the repository, so a pass killed meanwhile leaves
		// nothing there.
		prep := convertSvelte(ctx, opts.Root, toRunProjects(toRun), files, conv, opts.Logger)
		tsInferred := inferredTsconfigs(opts.Root, toRunProjects(toRun))
		var written []string
		defer func() {
			for _, f := range append(tsInferred, written...) {
				_ = os.Remove(f)
			}
			pruneVueShadows(opts.Root, toRunProjects(toRun))
			clearStagingLedger(dir)
		}()
		// Recorded after each stager, before the indexers run, so a run
		// killed in the middle leaves a ledger the next run can clean up
		// from (see staging.go).
		ledgerWarned := false
		record := func(paths []string) {
			written = append(written, paths...)
			if err := writeStagingLedger(dir, written, tsInferred); err != nil && opts.Logger != nil && !ledgerWarned {
				ledgerWarned = true
				opts.Logger.Warn("could not record staged files", "dir", dir, "error", err)
			}
		}
		record(stagePythonConfigs(opts.Root, toRunProjects(toRun)))
		if cfg.IndexerVueMirrors == config.VueMirrorsShadow {
			record(stageVueShadow(opts.Root, toRunProjects(toRun)))
		} else {
			record(stageVueMirrors(opts.Root, toRunProjects(toRun)))
		}
		shadows, staged := stageSvelteShadows(opts.Root, prep)
		record(staged)
		record(stageIpynbMirrors(opts.Root, toRunProjects(toRun), files))
		sub := plan
		sub.Accuracy = config.AccuracyAuto
		sub.Timeout = timeout
		sub.Steps = nil
		for _, p := range toRun {
			sub.Steps = append(sub.Steps, p.step)
		}
		// settle records what one project's run produced. It runs on this
		// goroutine, once the run has ended and before its index is imported.
		settle := func(p pending, e *indexer.Execution, s *indexer.Skip) {
			cs := &out.Steps[p.idx]
			if e != nil {
				cs.Ran, cs.RunTime, cs.PeakRSS = true, e.Duration, e.PeakRSS
				// The record beside the index is of the one it replaced.
				_ = os.Remove(sidecarPath(dir, p.step.Project))
				if p.step.Project.Language == indexer.LangTypeScript {
					// Before the cache key: an index is kept only once it names
					// components, never the mirrors staged for them.
					st, rerr := rewriteSvelteIndex(ctx, e.IndexPath, p.step.Project.Dir, shadows)
					if rerr != nil {
						removeCachedIndex(dir, p.step.Project)
						cs.Skipped = "its index could not be mapped from the Svelte mirrors back to the components: " + firstLine(rerr.Error())
						return
					}
					cs.Notes = append(cs.Notes, svelteNote(shadows.under(p.step.Project.Dir), st)...)
					if prep.convertFailed && hasSvelteFiles(p.step.Project, files) {
						// Read <script>-only because svelte2tsx failed this
						// time, under the key of a svelte2tsx index: imported
						// now, not kept, so the next pass converts again.
						return
					}
				}
				// Crash points: the index is on disk without its key, then
				// with it, and not imported yet.
				store.Step("pipeline.compiler-cache.index-written")
				if werr := writeCacheKey(dir, p.step.Project, p.key, files, cs.Version, toolFingerprint(p.step.Installed), sidecarExtra{NodeVersion: nodeVerFor(plan, p.step.Project.Language, plan.Toolchain.Tools[indexer.ToolNode].Version), BuildInputs: p.inputs, BuildConfig: p.buildCfg}); werr != nil && opts.Logger != nil {
					opts.Logger.Warn("could not record the indexer cache key", "dir", dir, "error", werr)
				}
				store.Step("pipeline.compiler-cache.key-written")
				return
			}
			if s != nil {
				cs.Skipped = firstLine(s.Reason)
				if errors.Is(s.Err, context.DeadlineExceeded) {
					cs.Skipped = fmt.Sprintf("timed out after %s, and an indexer that is stopped leaves nothing to continue from; "+
						"give it longer: graphlume resolve --timeout %s, or accuracy.indexers.timeout in the user configuration", timeout, 3*timeout)
					cs.TimedOut = true
				}
				cs.Diagnostic = diagnosticLines(s.Diagnostic)
				return
			}
			if cs.Skipped == "" {
				cs.Skipped = "the indexer did not run"
			}
		}
		xopts := indexer.Options{
			Runner: opts.Runner, Logger: opts.Logger, Audit: iopts.Audit, OutputDir: dir,
			OnStepStart: func(step indexer.Step, current, total int) {
				if opts.OnStepStart != nil {
					opts.OnStepStart(step, current, total)
				}
			},
			OnStepDone: func(step indexer.Step, current, total int, d time.Duration, err error) {
				if opts.OnStepDone != nil {
					opts.OnStepDone(step, current, total, d, false, err)
				}
			},
		}
		if opts.BeforeImport != nil && !streaming {
			// Background enrichment takes the index's write lock at
			// BeforeImport, after the last indexer: taking it at the first
			// import instead would hold it, and stop every other writer, for
			// as long as the slowest indexer runs. So it imports nothing
			// until every indexer has exited, as it always has.
			results, err := indexer.Execute(ctx, sub, xopts)
			if err != nil {
				for _, p := range toRun {
					out.Steps[p.idx].Skipped = firstLine(err.Error())
				}
			}
			byKey := map[string]indexer.Execution{}
			for _, e := range results.Indexes {
				byKey[projectID(e.Project)] = e
			}
			skipped := map[string]indexer.Skip{}
			for _, s := range results.Skipped {
				skipped[projectID(s.Project)] = s
			}
			for _, p := range toRun {
				id := projectID(p.step.Project)
				if e, ok := byKey[id]; ok {
					settle(p, &e, nil)
				} else if s, ok := skipped[id]; ok {
					settle(p, nil, &s)
				} else {
					settle(p, nil, nil)
				}
			}
		} else {
			stream = startIndexStream(ctx, sub, xopts, toRun, func(p pending, e *indexer.Execution, s *indexer.Skip, execErr error) {
				if e == nil && s == nil && execErr != nil {
					out.Steps[p.idx].Skipped = firstLine(execErr.Error())
				}
				settle(p, e, s)
			})
			// Before the staged files are removed (deferred above, so run
			// after this): no indexer may still be reading them.
			defer stream.wait()
		}
	}

	if streaming {
		marked = true // importStreamed marks the run under each of its locks
		importStreamed(ctx, reg, runID, opts, &out, stream, files)
		return out
	}
	var skip func(string) bool
	release := func() {}
	if opts.BeforeImport != nil {
		target, rel, err := opts.BeforeImport(ctx)
		if err != nil {
			out.Err = err
			return out
		}
		release = rel
		marked = true
		defer func() {
			// Inside the lock: a write after release could land between
			// another writer's read and write. release is read at exit: a
			// yield swaps in the lock taken again.
			reg.MarkMutated(ctx, runID)
			release()
		}()
		current, err := reg.Files(ctx, target)
		if err != nil {
			out.Err = err
			return out
		}
		changed := changedFiles(files, current)
		for p := range changed {
			out.Changed = append(out.Changed, p)
		}
		sort.Strings(out.Changed)
		skip = func(p string) bool { return changed[p] }
		runID = target
	}
	out.ImportedInto = runID

	var (
		proof  *scipimport.Proof
		shared *scipimport.SharedTables
		marks  *scipimport.MarkScope
		// What earlier passes imported and this one has not proved yet.
		unproven *scipimport.Unproven
	)
	// How many indexes there are to import: those landed so far, and those
	// whose indexer is still running.
	toImport := func() int {
		n := 0
		for i := range out.Steps {
			if cs := &out.Steps[i]; !cs.Current && (stream.running(i) || (cs.Skipped == "" && (cs.Ran || cs.Reused))) {
				n++
			}
		}
		return n
	}
	// The indexes are imported one at a time, on this goroutine, in the
	// order of out.Steps, whatever order the indexers finish in: an import
	// waits for its own indexer and for every import before it. SQLite has
	// one writer, and the graph depends on the order the imports run in
	// (UpgradeEdges keeps the first of two equal edges, and each import
	// settles references against the edges written so far), so a fixed order
	// keeps it the graph it was when every import waited for the last
	// indexer.
	restarts, mayYield := 0, opts.ShouldYield != nil && opts.BeforeImport != nil
	imported := 0
imports:
	for {
		proof = scipimport.NewProof()
		shared = &scipimport.SharedTables{}
		// One settlement scope for the pass: each import after the first
		// settles references only in the files written since
		// (scipimport.MarkScope).
		marks = &scipimport.MarkScope{}
		unproven = nil
		for _, own := range ownPackages(opts.Root, files) {
			proof.AddOwn(own[0], own[1])
		}
		// A family whose proof the run already holds is not imported again;
		// its files keep their proof through Apply. A restart re-runs this, so
		// Current follows the run imported into.
		cur, cerr := currentSteps(ctx, reg, runID, out.Steps, stream.running)
		if cerr != nil {
			cur = nil
		}
		for i := range out.Steps {
			cs := &out.Steps[i]
			cs.Current = cur[i]
			if cs.Current {
				proof.Keep(projectPaths(files, cs.family, cs.Dir))
			}
		}
		imported = 0
		for i := range out.Steps {
			stream.await(i)
			cs := &out.Steps[i]
			if cs.Skipped != "" || (!cs.Ran && !cs.Reused) || cs.Current {
				continue
			}
			imported++
			if opts.OnPhase != nil {
				opts.OnPhase(fmt.Sprintf("Importing %s's index of %s (%d of %d)", cs.Indexer, dirLabelOf(cs.Dir), imported, toImport()))
			}
			if err := ctx.Err(); err != nil {
				out.Err = err
				break
			}
			start := time.Now()
			impOpts := scip.Options{
				RepoRoot: opts.Root, MaxBytes: scip.DefaultMaxBytes, Skip: skip,
			}
			if cs.Dir != "" && cs.Dir != "." {
				impOpts.PathPrefix = cs.Dir
			}
			stream.importing(i)
			if unproven == nil {
				if unproven, err = scipimport.LoadUnproven(ctx, reg, runID); err != nil {
					out.Err = err
					break imports
				}
			}
			imp := scipimport.NewImporter(reg, runID, impOpts).Collect(proof).ShareTables(shared).ShareMarkScope(marks).Follow(unproven)
			res, err := imp.Import(ctx, cs.Output)
			cs.ImportTime = time.Since(start)
			cs.Import = res
			if err != nil {
				cs.Err = err
			}
			if mayYield && opts.ShouldYield() {
				reg.MarkMutated(ctx, runID)
				seqBefore, _ := reg.MutationSeq(ctx, runID)
				release()
				release = func() {}
				target, rel, berr := opts.BeforeImport(ctx)
				if berr != nil {
					out.Err = berr
					break imports
				}
				release = rel
				seqNow, _ := reg.MutationSeq(ctx, target)
				switch resume := decideAfterYield(target == runID, seqBefore, seqNow, restarts); resume {
				case resumeRestart, resumeRestartHolding:
					if resume == resumeRestartHolding {
						mayYield = false // the last pass: it keeps the lock
					}
					restarts++
					runID = target
					out.ImportedInto = target
					if current, ferr := reg.Files(ctx, target); ferr == nil {
						changed := changedFiles(files, current)
						for p := range changed {
							out.Changed = append(out.Changed, p)
						}
						sort.Strings(out.Changed)
						out.Changed = slices.Compact(out.Changed)
						skip = func(p string) bool { return changed[p] }
					}
					continue imports
				}
			}
		}
		break
	}
	// Every run has ended and been recorded before the outcome is read. A
	// pass Execute ended early (Ctrl-C) reports its error for the runs that
	// were not imported, as it did when it ended before the first import.
	if notImported, err := stream.finish(); err != nil {
		for _, p := range notImported {
			if cs := &out.Steps[p.idx]; cs.Skipped == "" {
				cs.Skipped = firstLine(err.Error())
			}
		}
	}
	if out.Imported() > 0 && out.Err == nil {
		if opts.OnPhase != nil {
			opts.OnPhase("Applying what the compilers proved to the graph")
		}
		if !out.withdrawUnproven(ctx, reg, runID, opts.Root, skip, unproven) {
			return out
		}
		st, withdrawn, err := proof.Apply(ctx, reg, runID)
		out.Proof, out.Withdrawn = st, out.Withdrawn+withdrawn+out.overturned()
		if err != nil {
			out.Err = err
		} else if w, rb, cerr := reg.WithdrawContradictedCalls(ctx, runID); cerr != nil {
			out.Err = cerr
		} else {
			out.Withdrawn += w
			out.Rebound = rb
		}
		// An edge the compilers withdrew can leave a file's synthetic caller
		// with nothing to its name.
		if _, err := reg.PruneFileCallers(ctx, runID); err != nil && out.Err == nil {
			out.Err = err
		}
		if out.Err == nil && out.Held == 0 {
			// After PruneFileCallers: the digest is of the final state.
			if err := recordImports(ctx, reg, runID, out.Steps); err != nil && opts.Logger != nil {
				opts.Logger.Warn("could not record which compiler indexes were imported", "error", err)
			}
		}
	}
	return out
}

// pending is a step that has to run, with the cache key to record for it and
// its place in the outcome.
type pending struct {
	step indexer.Step
	key  string
	idx  int
	// inputs and buildCfg are the sidecar's BuildInputs and BuildConfig.
	inputs, buildCfg string
}

func toRunProjects(ps []pending) []indexer.Project {
	out := make([]indexer.Project, len(ps))
	for i, p := range ps {
		out[i] = p.step.Project
	}
	return out
}

// hasSvelteFiles reports whether the index has a Svelte component inside p.
func hasSvelteFiles(p indexer.Project, files []model.File) bool {
	for _, f := range files {
		if strings.HasSuffix(f.Path, ".svelte") && underAny(f.Path, []string{p.Dir}) {
			return true
		}
	}
	return false
}

// inferredTsconfigs lists the tsconfig.json files an indexer is about to
// create: those of TypeScript projects that have none.
func inferredTsconfigs(root string, projects []indexer.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangTypeScript {
			continue
		}
		f := filepath.Join(root, filepath.FromSlash(p.Dir), "tsconfig.json")
		if _, err := os.Lstat(f); errors.Is(err, os.ErrNotExist) {
			out = append(out, f)
		}
	}
	return out
}

// pythonExcludeList keeps scip-python out of virtualenvs, caches and build
// output, which it would otherwise traverse.
const pythonExcludeList = `["**/.venv*/**", "**/venv*/**", "**/env/**", "**/.env/**", "**/__pycache__", "**/node_modules", "**/.tox", "**/.mypy_cache", "**/.pytest_cache", "**/.ruff_cache", "**/.hypothesis", "**/.nox", "**/.git", "**/dist", "**/build", "**/.eggs", "**/*.egg-info", "**/site-packages", "**/.graphlume", "**/test-results", "**/htmlcov"]`

const pythonExcludeConfig = "{\"exclude\": " + pythonExcludeList + "}\n"

const pythonRootAndExcludeConfig = "{\"extraPaths\": [\"src\"], \"exclude\": " + pythonExcludeList + "}\n"

// pythonConfigNames are the files scip-python reads its analysis settings
// from, in its own order (packages/pyright-scip/src/config.ts, v0.6.8).
var pythonConfigNames = []string{"scip-pyrightconfig.json", "pyrightconfig.json"}

// pyprojectAnalysisTable finds a [tool.pyright] or [tool.scip] table (or a
// dotted tool.pyright.* / tool.scip.* key at the top level) in pyproject.toml.
var pyprojectAnalysisTable = regexp.MustCompile(`(?m)^[ \t]*\[[ \t]*tool\.(pyright|scip)[ \t]*[\].]|^[ \t]*tool\.(pyright|scip)\.`)

// hasPythonAnalysisConfig reports whether scip-python already finds settings
// for the project in dir. That means one of pythonConfigNames in dir or any
// directory above it up to root, or a pyproject.toml there with a
// [tool.pyright] or [tool.scip] table. scip-python stops at the first config
// FILE and reads pyproject.toml only without one, so a staged file would hide
// all of these.
func hasPythonAnalysisConfig(root, dir string) bool {
	for _, d := range dirsUpToRoot(root, dir) {
		for _, name := range pythonConfigNames {
			if _, err := os.Lstat(filepath.Join(d, name)); err == nil {
				return true
			}
		}
		b, err := security.ReadRegularFile(filepath.Join(d, "pyproject.toml"), security.MaxManifestBytes)
		if err == nil && pyprojectAnalysisTable.Match(b) {
			return true
		}
	}
	return false
}

// stagePythonConfigs writes a temporary scip-pyrightconfig.json for Python
// projects that configure neither scip-python nor pyright themselves. It
// combines src-layout extraPaths (when src/ is a real dir) with exclusions, so
// scip-python never traverses virtualenvs or caches.
//
// extraPaths tells the static analysis where a src-layout project's own
// modules are. Without it, `import click` in click's tests resolved to a copy
// in the user's site-packages, not the checkout, and no test call joined to a
// definition of the repository. This is analysis configuration: the
// repository's code is not run, and the content is a fixed literal.
//
// scip-pyrightconfig.json rather than pyrightconfig.json: scip-python reads
// it first, and an editor's pyright language server never does, so a run
// that dies before cleanup does not change the user's editor. Putting src on
// PYTHONPATH instead was rejected: the indexer starts a Python interpreter,
// which would import a sitecustomize.py or .pth file from it.
func stagePythonConfigs(root string, projects []indexer.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangPython {
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(p.Dir))
		if hasPythonAnalysisConfig(root, dir) {
			continue // the project's own settings win; see hasPythonAnalysisConfig
		}
		f := filepath.Join(dir, "scip-pyrightconfig.json")
		w, err := os.OpenFile(f, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a fixed name inside the project being indexed
		if err != nil {
			continue // already staged
		}
		content := pythonExcludeConfig
		if fi, serr := os.Lstat(filepath.Join(dir, "src")); serr == nil && fi.IsDir() {
			content = pythonRootAndExcludeConfig
		}
		_, werr := w.WriteString(content)
		if cerr := w.Close(); werr != nil || cerr != nil {
			_ = os.Remove(f)
			continue
		}
		out = append(out, f)
	}
	return out
}

// projectID names a project for matching an Execute result to its step.
func projectID(p indexer.Project) string { return string(p.Language) + "\x00" + p.Dir }

// slugOf is the output file stem of a project, the one the indexer package
// writes.
func slugOf(p indexer.Project) string { return indexer.OutputSlug(p) }

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// diagnosticLines keeps the indexer's own first few lines, which usually name
// the fix.
func diagnosticLines(d string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(d), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 300 {
				l = l[:300] + "..."
			}
			lines = append(lines, l)
		}
	}
	// A build tool prints a banner before it fails ("[INFO] Scanning for
	// projects..."), so the first lines are rarely the reason. Keep the
	// command (the "$ ..." line, when there is one) and the lines that say
	// what went wrong, without the build tool's boilerplate about how to get
	// more output; with no such line, the first lines are all there is.
	// What comes before the command line is GraphLume's own hint about the
	// failure (indexer.failureHint): kept whole, it is the most useful line.
	var out []string
	cmdAt := -1
	for i := 0; i < len(lines) && i < 3; i++ {
		if strings.HasPrefix(lines[i], "$ ") {
			cmdAt = i
			break
		}
	}
	if cmdAt >= 0 {
		out = append(out, lines[:cmdAt+1]...)
		lines = lines[cmdAt+1:]
	}
	head := len(out)
	follow := 0
	for _, l := range lines {
		if len(out) == head+6 {
			break
		}
		keep := isErrorLine(l) || follow > 0
		if follow > 0 {
			follow--
		}
		if strings.Contains(l, "What went wrong") {
			follow = 1 // Gradle's reason is the next line
		}
		if keep {
			out = append(out, l)
		}
	}
	if len(out) == head {
		for _, l := range lines {
			if len(out) == head+3 {
				break
			}
			out = append(out, l)
		}
	}
	return out
}

// isErrorLine is a line that states a failure, not a build tool's advice on
// how to see one.
func isErrorLine(l string) bool {
	lower := strings.ToLower(l)
	for _, noise := range []string{"to see the full stack trace", "re-run maven", "for more information about the errors",
		"re-run with", "run with --stacktrace", "run with --info", "run with --debug", "get more help at"} {
		if strings.Contains(lower, noise) {
			return false
		}
	}
	if rest := strings.TrimSpace(strings.TrimPrefix(l, "[ERROR]")); rest == "" || strings.HasPrefix(rest, "[Help") {
		return false
	}
	for _, mark := range []string{"[error]", "error:", "error ", "exception", "failed", "fatal", "unbound variable", "failure:", "what went wrong"} {
		if strings.Contains(lower, mark) {
			return true
		}
	}
	return false
}

// noSourceFiles reports whether a project of a language whose sources are
// found by extension has none in the index. A requirements.txt or a pom.xml
// beside a docs folder is a marker, not a project: the indexer would exit 0
// having read nothing, which reads as a failure of the compiler. TypeScript is
// left out because its sources include component files (.vue, .svelte) the
// indexed language of which is not in its family.
func noSourceFiles(p indexer.Project, files []model.File) bool {
	if p.Language == indexer.LangTypeScript || languageFamily(p.Language) == nil {
		return false
	}
	return len(projectFileHashes(p, files)) == 0
}

func dirLabelOf(d string) string {
	if d == "." || d == "" {
		return "the repository root"
	}
	return d
}

// languageFamily is the file languages an indexer reads.
func languageFamily(l indexer.Language) map[string]bool { return proofcache.LanguageFamily(string(l)) }

// buildInputs are files whose content decides what an indexer reads without
// being source: how the project is configured and which dependencies it pins.
var buildInputs = map[string]bool{
	"package.json": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true,
	"pyproject.toml": true, "setup.py": true, "setup.cfg": true, "uv.lock": true, "poetry.lock": true,
	"Pipfile.lock": true, "pom.xml": true,
	// scip-clang reads the compilation database, so a changed flag or include
	// path changes what it proves; cargo reads the manifest and lock file.
	"compile_commands.json": true, "Cargo.toml": true, "Cargo.lock": true, "build.gradle": true, "build.gradle.kts": true,
	// Workspace and multi-project build files, usually at the root above the
	// project: they decide which packages and versions the build resolves.
	"pnpm-workspace.yaml": true, "settings.gradle": true, "settings.gradle.kts": true, "gradle.properties": true,
	// MSBuild: the files that decide which projects, packages and targets
	// scip-dotnet loads.
	"Directory.Build.props": true, "Directory.Build.targets": true, "Directory.Packages.props": true,
	"global.json": true, "nuget.config": true, "NuGet.Config": true, "NuGet.config": true, "packages.lock.json": true,
	// Ruby: Gemfile and Rakefile
	"Gemfile": true, "Gemfile.lock": true, "Rakefile": true,
	// Bazel: the workspace, its lock and settings, and each package's rules.
	"MODULE.bazel": true, "MODULE.bazel.lock": true, "WORKSPACE": true, "WORKSPACE.bazel": true, ".bazelrc": true,
	".bazelversion": true, "BUILD": true, "BUILD.bazel": true,
	// What scip-java reads of its own: the JVM, the dependencies and the
	// compiler options to index with, under its name and its earlier one.
	"scip-java.json": true, "lsif-java.json": true,
}

// nestedBuildInputs are build inputs that sit below the directory they
// configure: Gradle's version catalog, the versions of Gradle and Maven a
// wrapper fetches, and Maven's own arguments and extensions.
var nestedBuildInputs = []string{
	"gradle/libs.versions.toml", "gradle/wrapper/gradle-wrapper.properties",
	".mvn/wrapper/maven-wrapper.properties", ".mvn/maven.config", ".mvn/jvm.config", ".mvn/extensions.xml",
}

// maxKeyedInput bounds how much of a build input is read for the key.
const maxKeyedInput = 8 << 20

// outsideRepository stands in a build-input line for the digest of a file
// outside the repository, which is never read (see tsconfigExtendsChain).
const outsideRepository = "outside-repository"

// cacheKey is what an indexer's output depends on, as one digest.
//
// It is made of: the indexer, its version (what the tool reports about itself,
// so an upgrade runs it again) and the runner; the project and its language;
// the content hash of every indexed source file of the indexer's languages
// under the project (from the index run, which already hashed them), and of
// the projects beside it that it uses (siblingSources); the
// content of the project's configuration and lock files, read from disk; and a
// stamp of the dependency directory, because scip-typescript and scip-python
// resolve imports through it and report less, without failing, when it
// changes. The stamp is the directory's modification time, which an install or
// removal of a top-level package moves; a package changed in place does not,
// which is a blind spot of the key's. siblingSources has the others.
func cacheKey(root string, s indexer.Step, version, runner string, files []model.File, members ...string) string {
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			_, _ = io.WriteString(h, p)
			_, _ = h.Write([]byte{0})
		}
	}
	put("graphlume-compiler-index", cacheKeyVersion, string(s.Indexer), version, runner,
		string(s.Project.Language), s.Project.Dir)
	if s.Installed.Image != "" {
		put(s.Installed.Image)
	}
	if s.Indexer == indexer.SCIPRuby {
		// Before this, the cached index could be an index.scip that came with
		// the repository.
		put("written by scip-ruby --index-file")
	}
	family := projectFamily(s.Project)
	prefix := ""
	if s.Project.Dir != "." && s.Project.Dir != "" {
		prefix = s.Project.Dir + "/"
	}
	var lines []string
	for _, f := range files {
		if prefix != "" && !strings.HasPrefix(f.Path, prefix) {
			continue
		}
		if family[f.Language] {
			lines = append(lines, f.Path+"\x00"+f.ContentHash)
		}
	}
	sort.Strings(lines)
	put(lines...)

	projectDir := filepath.Join(root, filepath.FromSlash(s.Project.Dir))
	// The project directory and every directory above it up to the
	// repository root: in a workspace the lock file, the hoisted
	// node_modules and the multi-project build settings live at the root.
	configs, depStamps := buildInputLines(root, projectDir)
	inputs := append(configs, depStamps...)
	inputs = append(inputs, members...)
	sort.Strings(inputs)
	put(inputs...)
	return hex.EncodeToString(h.Sum(nil))
}

// isBuildInput reports whether a file of this name configures a build.
func isBuildInput(name string) bool {
	if buildInputs[name] {
		return true
	}
	// tsconfig*.json only: tsconfig.tsbuildinfo is tsc -b output, not input.
	if strings.HasPrefix(name, "tsconfig") {
		return strings.HasSuffix(name, ".json")
	}
	for _, ext := range []string{".csproj", ".vbproj", ".sln", ".slnx", ".gemspec"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return strings.HasPrefix(name, "requirements")
}

// buildInputLines lists, for the project at projectDir, the build
// configuration files the indexer reads (with their content hashes) and,
// separately, the dependency directories' modification stamps.
//
// Every file is read through an os.Root at the repository root, so a build
// input that is a link out of the repository is not read (it hashes as
// "unreadable"), and neither is a tsconfig "extends" outside it
// (tsconfigExtendsChain).
func buildInputLines(root, projectDir string) (configs, depStamps []string) {
	repo, err := os.OpenRoot(root)
	if err == nil {
		defer func() { _ = repo.Close() }()
	} else {
		repo = nil
	}
	for _, dir := range dirsUpToRoot(root, projectDir) {
		rel, _ := filepath.Rel(root, dir)
		rel = filepath.ToSlash(rel)
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || !isBuildInput(name) {
					continue
				}
				configs = append(configs, rel+"/"+name+"\x00"+hashFile(repo, filepath.Join(rel, name)))
			}
		}
		for _, name := range nestedBuildInputs {
			if f := filepath.Join(rel, filepath.FromSlash(name)); regularIn(repo, f) {
				configs = append(configs, rel+"/"+name+"\x00"+hashFile(repo, f))
			}
		}
		for _, dep := range []string{"node_modules", ".venv", "venv"} {
			if fi, err := os.Stat(filepath.Join(dir, dep)); err == nil && fi.IsDir() {
				depStamps = append(depStamps, rel+"/"+dep+"\x00"+fmt.Sprint(fi.ModTime().UnixNano()))
			}
		}
	}
	// A tsconfig.json can extend one outside the project (../../tsconfig.base.json),
	// which the walk above reaches only when it sits in an ancestor directory.
	configs = append(configs, tsconfigExtendsChain(repo, root, filepath.Join(projectDir, "tsconfig.json"))...)
	return configs, depStamps
}

// buildInputsDigest is the digest of the build configuration alone: what a CI
// machine and this one must agree on for a pulled index to stand for the local
// tree. Dependency-directory times are left out; they never agree. members are
// the lines of memberInputLines for the project.
func buildInputsDigest(root, projectDir string, members ...string) string {
	configs, _ := buildInputLines(root, projectDir)
	configs = append(configs, members...)
	sort.Strings(configs)
	h := sha256.New()
	for _, c := range configs {
		_, _ = io.WriteString(h, c)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// buildConfigDigest adds to buildInputsDigest what else decides an index: the
// indexer, its version, the runner mode, the language, the project, and the
// sources outside it that the project uses (siblingSources.lines).
func buildConfigDigest(s indexer.Step, version, mode, inputs string, outside ...string) string {
	h := sha256.New()
	for _, p := range append([]string{"graphlume-build-config", string(s.Indexer), version, mode, string(s.Project.Language), s.Project.Dir, inputs}, outside...) {
		_, _ = io.WriteString(h, p)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// dirsUpToRoot lists dir and its ancestors up to and including root.
func dirsUpToRoot(root, dir string) []string {
	root, dir = filepath.Clean(root), filepath.Clean(dir)
	var out []string
	for i := 0; i < 64; i++ { // bounded: a path cannot be deeper than this in practice
		out = append(out, dir)
		if dir == root {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir || !strings.HasPrefix(parent, root) {
			break
		}
		dir = parent
	}
	return out
}

// regularIn reports whether rel names a regular file inside repo; a link is
// followed only while it stays inside.
func regularIn(repo *os.Root, rel string) bool {
	if repo == nil {
		return false
	}
	fi, err := repo.Stat(rel)
	return err == nil && fi.Mode().IsRegular()
}

// readKeyedInput reads at most maxKeyedInput bytes of rel inside repo, and
// reports whether the file holds more. Nothing outside repo is opened.
func readKeyedInput(repo *os.Root, rel string) (data []byte, truncated bool, err error) {
	if repo == nil {
		return nil, false, os.ErrNotExist
	}
	if !regularIn(repo, rel) {
		return nil, false, errIndexNotRegular
	}
	f, err := repo.Open(rel)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	data, err = io.ReadAll(io.LimitReader(f, maxKeyedInput+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxKeyedInput {
		return data[:maxKeyedInput], true, nil
	}
	return data, false, nil
}

// tsconfigExtends reads the "extends" of a tsconfig file. tsconfig allows
// comments, so this is a pattern match rather than a JSON parse; only a
// relative path is followed (a package name resolves inside node_modules,
// which the key already stamps).
var tsconfigExtends = regexp.MustCompile(`"extends"\s*:\s*"(\.{1,2}/[^"]+)"`)

// tsconfigExtendsChain follows relative "extends" from the tsconfig at start,
// at most a few levels, and returns a build-input line for each file it
// reaches: "extends:<path>\x00<digest>".
//
// The chain is repository content and is read only inside the repository,
// through repo. A link that leaves it, by ".." or through a symbolic link, is
// not opened: its line carries outsideRepository in place of a digest and the
// chain stops there. A file outside the repository is not the repository's to
// key on, and reading it would make the key (and the build-inputs digest a CI
// artifact carries) depend on, and so disclose a digest of, whatever a
// hostile tsconfig names: "../../../../home/u/.npmrc". The cost is that an
// edit to a base config outside the repository does not invalidate the cached
// index; the marker records that such a base exists. A relative extends into
// node_modules inside the repository is followed as before.
func tsconfigExtendsChain(repo *os.Root, root, start string) []string {
	var out []string
	cur, err := filepath.Rel(root, start)
	if err != nil || !filepath.IsLocal(cur) {
		return nil
	}
	for i := 0; i < 5; i++ {
		raw, truncated, err := readKeyedInput(repo, cur)
		if err != nil || truncated {
			break
		}
		m := tsconfigExtends.FindSubmatch(raw)
		if m == nil {
			break
		}
		next := filepath.Join(filepath.Dir(cur), filepath.FromSlash(string(m[1])))
		if !filepath.IsLocal(next) {
			// ".." out of the repository: decided on the text, nothing stat'ed.
			out = append(out, "extends:"+filepath.ToSlash(next)+"\x00"+outsideRepository)
			break
		}
		if !strings.HasSuffix(next, ".json") && !regularIn(repo, next) {
			next += ".json"
		}
		if _, err := repo.Stat(next); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				// A link out of the repository (os.Root refuses to follow it).
				out = append(out, "extends:"+filepath.ToSlash(next)+"\x00"+outsideRepository)
			}
			break
		}
		if !regularIn(repo, next) {
			break
		}
		out = append(out, "extends:"+filepath.ToSlash(next)+"\x00"+hashFile(repo, next))
		cur = next
	}
	return out
}

// hashFile is the content digest of a small file inside repo (its first
// maxKeyedInput bytes), or a marker for one that cannot be read there.
func hashFile(repo *os.Root, rel string) string {
	data, _, err := readKeyedInput(repo, rel)
	if err != nil {
		return "unreadable"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// cacheSidecar is the record kept beside an index.
//
// Language, Dir and Files exist for RestoreCompilerProof, which re-imports a
// cached index after an incremental refresh without running the indexer. Files
// is the content hash of every source file of the project's languages at the
// time the index was written (the same files and hashes the key is made of), so
// a later pass can tell which documents of the index still describe the file on
// disk. The key does not say that: it is one digest, and a digest cannot name
// the file that changed. The list is about 100 bytes a file, 2.5 MB on a
// 25,000-file project, read only on that path.
type cacheSidecar struct {
	// NodeVersion is the `node --version` banner of the Node a native
	// TypeScript or Python index was made with.
	NodeVersion string `json:"node_version,omitempty"`
	Key         string `json:"key"`
	Size        int64  `json:"size"`
	Language    string `json:"language,omitempty"`
	Dir         string `json:"dir,omitempty"`
	// Family is the file languages the project's indexer read (projectFamily);
	// an older sidecar has none and the language-wide family stands in.
	Family []string          `json:"family,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	// ToolVersion is the version the indexer reported when the index was
	// written, and ToolBinary the fingerprint of the binary that reported it
	// (toolFingerprint). Together they let a later run whose version probe
	// timed out key the index as the same tool did.
	ToolVersion string `json:"tool_version,omitempty"`
	ToolBinary  string `json:"tool_binary,omitempty"`
	// BuildInputs digests the build-configuration files; BuildConfig adds the
	// indexer, version, runner mode, language and project (Task 20).
	BuildInputs string `json:"build_inputs,omitempty"`
	BuildConfig string `json:"build_config,omitempty"`
	// SHA256 is the hex SHA-256 of the index file itself, recorded when the
	// index is written or adopted and checked before every import (see
	// scipcache_digest.go). Empty in a sidecar an older binary wrote.
	SHA256 string `json:"sha256,omitempty"`
}

// sidecarExtra is what a sidecar records beyond the key and the files:
// provenance a later run or a reader of the index wants.
type sidecarExtra struct {
	NodeVersion string
	BuildInputs string
	BuildConfig string
	// IndexSHA256 is the index's digest when the caller already has it (it
	// hashed the bytes as it wrote them); empty makes writeCacheKey hash the
	// file.
	IndexSHA256 string
}

// nodeMode adds the Node major to a native TypeScript or Python run's
// runner mode, so an index made under one Node line is not reused under
// another (their module resolution differs between lines). A patch
// release does not change it.
func nodeMode(mode string, lang indexer.Language, nodeBanner string) string {
	if mode != indexer.RunnerNative || (lang != indexer.LangTypeScript && lang != indexer.LangPython) {
		return mode
	}
	if major, ok := indexer.ParseNodeMajor(nodeBanner); ok {
		return fmt.Sprintf("%s+node@%d", mode, major)
	}
	return mode
}

// nodeVerFor is the Node banner a sidecar should record: the plan's Node when
// it ran the indexer, "" when the indexer ran elsewhere or is not Node.
func nodeVerFor(plan indexer.Plan, lang indexer.Language, banner string) string {
	if nodeMode(plan.RunnerFor(lang), lang, banner) == plan.RunnerFor(lang) {
		return ""
	}
	return strings.TrimSpace(banner)
}

// toolFingerprint identifies an installed indexer without running it: its
// path, size and modification time, or its container image. "" when there is
// nothing to identify it by.
func toolFingerprint(inst indexer.Installed) string {
	if inst.Path != "" {
		fi, err := os.Stat(inst.Path)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("%s|%d|%d", inst.Path, fi.Size(), fi.ModTime().UnixNano())
	}
	if inst.Image != "" {
		return "image|" + inst.Image
	}
	return ""
}

// recordedToolVersion is the version recorded beside a project's cached index
// when it was written by the binary fingerprint names.
func recordedToolVersion(dir string, p indexer.Project, fingerprint string) (string, bool) {
	if fingerprint == "" {
		return "", false
	}
	sc, ok := readSidecar(sidecarPath(dir, p))
	if !ok || sc.ToolBinary != fingerprint || sc.ToolVersion == "" {
		return "", false
	}
	return sc.ToolVersion, true
}

func sidecarPath(dir string, p indexer.Project) string {
	return filepath.Join(dir, slugOf(p)+".key")
}

func indexPath(dir string, p indexer.Project) string {
	return filepath.Join(dir, slugOf(p)+".scip")
}

func readSidecar(path string) (cacheSidecar, bool) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a name this package derives from the project, inside the repository's .graphlume directory
	if err != nil {
		return cacheSidecar{}, false
	}
	var sc cacheSidecar
	if json.Unmarshal(raw, &sc) != nil {
		return cacheSidecar{}, false
	}
	return sc, true
}

// cachedIndexValid reports whether the index on disk for p was written under
// key and is still the file that was written: its size and, when the sidecar
// records one, its SHA-256. Like reuseCachedIndex, which it is without a
// logger, it removes an index whose digest does not match and records the
// digest of one whose sidecar predates digests.
func cachedIndexValid(dir string, p indexer.Project, key string) bool {
	return reuseCachedIndex(dir, p, key, nil)
}

// sidecarHasHashes reports whether p's sidecar already records file hashes.
func sidecarHasHashes(dir string, p indexer.Project) bool {
	sc, ok := readSidecar(sidecarPath(dir, p))
	return ok && sc.Files != nil
}

// projectFileHashes is the content hash of every indexed source file the
// project's indexer reads: the files cacheKey is made of.
func projectFileHashes(p indexer.Project, files []model.File) map[string]string {
	family := projectFamily(p)
	prefix := ""
	if p.Dir != "." && p.Dir != "" {
		prefix = p.Dir + "/"
	}
	out := make(map[string]string)
	for _, f := range files {
		if (prefix == "" || strings.HasPrefix(f.Path, prefix)) && family[f.Language] {
			out[f.Path] = f.ContentHash
		}
	}
	return out
}

func writeCacheKey(dir string, p indexer.Project, key string, files []model.File, toolVersion, toolBinary string, extra sidecarExtra) error {
	fi, err := os.Lstat(indexPath(dir, p))
	if err != nil {
		return err
	}
	size, digest := fi.Size(), extra.IndexSHA256
	if digest == "" {
		if digest, size, err = indexSHA256(indexPath(dir, p)); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(cacheSidecar{
		Key: key, Size: size, SHA256: digest, Language: string(p.Language), Dir: p.Dir, Family: familyLanguages(projectFamily(p)),
		Files:       projectFileHashes(p, files),
		ToolVersion: toolVersion, ToolBinary: toolBinary,
		NodeVersion: extra.NodeVersion,
		BuildInputs: extra.BuildInputs, BuildConfig: extra.BuildConfig,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(sidecarPath(dir, p), raw, 0o600)
}

// removeCachedIndex deletes an index that must not be used, and its key.
func removeCachedIndex(dir string, p indexer.Project) {
	_ = os.Remove(sidecarPath(dir, p))
	_ = os.Remove(indexPath(dir, p))
}

// nestedInPlanned reports whether another runnable Python step is a proper
// ancestor of s's directory.
func nestedInPlanned(steps []indexer.Step, s indexer.Step) bool {
	for _, o := range steps {
		if o.Project.Language != indexer.LangPython || o.Blocked || o.Project.Dir == s.Project.Dir {
			continue
		}
		if o.Project.Dir == "." || strings.HasPrefix(s.Project.Dir, o.Project.Dir+"/") {
			return true
		}
	}
	return false
}

// ownPackages are the packages the repository itself provides, as (manager,
// name) pairs: the Python packages and modules it contains, and the npm
// packages its package.json files name. See scipimport.Proof.AddOwn for why an
// indexer's view of them has to be recognised.
func ownPackages(root string, files []model.File) [][2]string {
	seen := map[[2]string]bool{}
	var out [][2]string
	add := func(manager, name string) {
		k := [2]string{manager, name}
		if name != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, f := range files {
		switch {
		case f.Language == "python":
			parts := strings.Split(strings.TrimSuffix(f.Path, ".py"), "/")
			if len(parts) > 0 && parts[len(parts)-1] == "__init__" {
				parts = parts[:len(parts)-1]
			}
			for _, part := range parts {
				add("python", part)
			}
		case filepath.Base(f.Path) == "Cargo.toml":
			raw, err := readRegular(root, f.Path, maxKeyedInput)
			if err != nil {
				continue
			}
			add("cargo", cargoPackageName(string(raw)))
		case filepath.Base(f.Path) == "package.json":
			raw, err := readRegular(root, f.Path, maxKeyedInput)
			if err != nil {
				continue
			}
			var pj struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &pj) == nil {
				add("npm", pj.Name)
			}
		}
	}
	return out
}

// cargoPackageName is the `name` of a Cargo.toml's [package] table, or "".
// Read for provenance only (see Proof.AddOwn): the SCIP symbols of a Cargo
// package carry it as their package name.
func cargoPackageName(manifest string) string {
	inPackage := false
	for _, line := range strings.Split(manifest, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inPackage = line == "[package]"
			continue
		}
		if !inPackage {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "name" {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			return val[1 : len(val)-1]
		}
	}
	return ""
}

// changedFiles returns the paths of now whose content is not what it was in
// before: a different hash, or absent from before. A file absent from before
// was created after the indexers' snapshot, so the version an indexer read is
// unknown and it is treated as changed.
func changedFiles(before, now []model.File) map[string]bool {
	was := make(map[string]string, len(before))
	for _, f := range before {
		was[f.Path] = f.ContentHash
	}
	changed := map[string]bool{}
	for _, f := range now {
		if h, ok := was[f.Path]; !ok || h != f.ContentHash {
			changed[f.Path] = true
		}
	}
	return changed
}

// projectFamily is languageFamily for one project: a JVM project's family
// depends on its build tool, since scip-java compiles Kotlin under Gradle only.
func projectFamily(p indexer.Project) map[string]bool {
	if p.Language == indexer.LangJava {
		return indexer.JavaLanguageFamily(p)
	}
	return languageFamily(p.Language)
}
