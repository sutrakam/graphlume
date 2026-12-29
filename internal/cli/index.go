package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

func newIndexCmd(g *Global) *cobra.Command {
	var (
		workers  int
		showDig  bool
		accuracy string
		full     bool
		rehash   bool
		memLimit string
		planOnly bool
		pdgOn    bool
		// timeout is --timeout: a deadline on the whole run (0: none).
		timeout time.Duration
		// keepNested is this command's --keep-nested; see the flag.
		keepNested bool
	)

	cmd := &cobra.Command{
		Use:   "index",
		Short: "Build or update the index for this project",
		Long: `Walks the repository, parses every supported file, and makes the result
queryable.

By default this is incremental: only files whose content changed are reparsed,
so an update costs a small fraction of a rebuild. It is not independent of
repository size. Every file is stat'ed on every run, and after a change every
reference the change can rebind is resolved again, wherever it is, so the
result is the graph --full would build. docs/performance.md has
measured figures. Use --full to rebuild from scratch.

A file is read only when it might have changed. If its size and modification
time match the index, and both are more than two seconds older than the
previous run, it is taken as unchanged without being opened; on Linux and macOS
the inode change time must be that old too, which catches an edit whose
modification time was put back. Every other file is hashed and the hash
decides, so a touched file with the same content is not reparsed and a same-size
edit made in the same second is not missed. Windows has no change time to
check: there, a same-size edit whose modification time was restored to the
second is not seen. --rehash reads and hashes every file regardless.

A full rebuild publishes atomically — the new revision becomes visible only
once the entire run is written, so an interrupted rebuild leaves the previous
revision in place.`,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			if timeout < 0 {
				return exitUsage(fmt.Errorf("--timeout %s: must be zero (no limit) or positive", timeout))
			}
			if timeout > 0 {
				ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
				defer cancel()
				cmd.SetContext(ctx)
				// Registered first, so it runs last and also covers --pdg.
				defer func() {
					if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
						err = exitOperational(fmt.Errorf("index stopped after --timeout %s: the index keeps its last committed state "+
							"(a full rebuild publishes nothing), and the next index carries on: %w", timeout, err)).withLegacy(1)
					}
				}()
			}
			sweepAbandonedTemp()
			if keepNested {
				g.keepNested = true
			}
			// --plan walks and reports; it must run before anything is
			// created, locked or opened for writing.
			if planOnly {
				return runIndexPlan(cmd.Context(), cmd.OutOrStdout(), g)
			}
			// Validate before choosing a path. Validating only inside
			// the full-index branch would let `index --accuracy nonsense` exit 0
			// on the incremental path having silently ignored the flag — a
			// typo in CI would look like success.
			switch accuracy {
			case "", string(config.AccuracyFast), string(config.AccuracyAuto), string(config.AccuracyExact):
			default:
				return fmt.Errorf("--accuracy %q: want fast, auto or exact", accuracy)
			}
			if workers < 0 {
				return fmt.Errorf("--workers %d: must be zero (use the default) or positive", workers)
			}

			limiter, err := newIndexMemoryLimit(memLimit, g.Log())
			if err != nil {
				return err
			}
			defer limiter.Restore()

			if full && rehash {
				return fmt.Errorf("--rehash applies to an incremental update; --full already reads every file")
			}

			// One writer at a time, for the incremental pass and the full
			// build alike (the first can fall through to the second).
			dbPath := g.DBPath()
			if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
				// Asking to index a project is asking for its index: create
				// the empty one init would, then fill it.
				if err := createMissingIndex(cmd, g); err != nil {
					return err
				}
			}
			hold, done, err := holdIndex(cmd.Context(), dbPath, g.Config().Freshness.Fair())
			if err != nil {
				return err
			}
			defer done()
			// --pdg runs once the index is written, under the same lock.
			defer func() {
				if err == nil && pdgOn {
					err = runPDGPass(cmd, g)
				}
			}()
			// The janitor for indexes set aside by init and the trust
			// check: each is as large as the index, so only the newest is
			// kept, and only for a week.
			for _, p := range pruneSetAside(dbPath, time.Now()) {
				g.Log().Info("deleted a set-aside index", "path", p)
			}
			if !full {
				g.bulkRebuild = g.mayBulkRebuild()
				done, err := tryIncremental(cmd, g, workers, showDig, rehash, limiter)
				var bulk *pipeline.ErrBulkChange
				switch {
				case errors.As(err, &bulk):
					// Too much changed to update in place: a rebuild reads the
					// files in parallel and is much faster per file. It is
					// followed by resolve, which an update does inline.
					if !g.Quiet && !g.JSON {
						NewUI(cmd.ErrOrStderr()).Info("%d of %d files changed: rebuilding the index, which is faster than updating it in place.", bulk.Changed, bulk.Files)
					}
					if g.refreshBulk != nil {
						g.refreshBulk.Store(true)
					}
					// A rebuild is not cut off by a background pass's cap:
					// cancelling it part way would lose all of it.
					if g.bulkCtx != nil {
						cmd.SetContext(g.bulkCtx)
					}
					if err := runIndex(cmd, g, workers, showDig, accuracy, limiter); err != nil {
						return err
					}
					return resolveAfterRebuild(withIndexHold(cmd.Context(), hold), cmd, g)
				case err != nil:
					return err
				}
				if done {
					if (workers > 0 || accuracy != "") && !g.Quiet && !g.JSON {
						NewUI(cmd.ErrOrStderr()).Warn("--workers and --accuracy apply only to full rebuilds (--full); incremental update kept the existing run settings")
					}
					return nil
				}
				// No committed revision to update — fall through to a full build.
			}
			return runIndex(cmd, g, workers, showDig, accuracy, limiter)
		},
	}

	cmd.AddCommand(newIndexExportCmd(g), newIndexPullCmd(g), newIndexCompactCmd(g), newIndexImportCmd(g))

	addMemoryFlags(cmd, &workers, &memLimit)
	cmd.Flags().BoolVar(&showDig, "digest", false, "print the registry digest (determinism gate)")
	// Bound to its own variable: init builds this command too, and binding
	// g.keepNested here would reset what init's own flag set.
	cmd.Flags().BoolVar(&keepNested, "keep-nested", false, keepNestedHelp)
	cmd.Flags().StringVar(&accuracy, "accuracy", "", "override accuracy mode: fast|auto|exact")
	cmd.Flags().BoolVar(&full, "full", false,
		"rebuild from scratch instead of updating incrementally (what a compiler proved is read back for files that have not changed; 'graphlume resolve' proves the rest)")
	cmd.Flags().BoolVar(&rehash, "rehash", false,
		"read and hash every file instead of trusting an unchanged size and modification time")
	cmd.Flags().BoolVar(&planOnly, "plan", false,
		"walk only and report what an index would cover and cost: files per language with proof tier, indexers found or missing, the largest excluded trees, and time, memory and size estimates; writes nothing (--json for a document)")
	cmd.Flags().BoolVar(&pdgOn, "pdg", false, pdgFlagHelp)
	cmd.Flags().DurationVar(&timeout, "timeout", 0,
		"stop the run after this long, such as 30m, and exit 3; an update keeps the steps it committed and a full rebuild publishes nothing (0: no limit)")
	addWorkspaceFlag(cmd, g)
	return cmd
}

// mayBulkRebuild is whether a change too large to apply in slices may become
// a full rebuild. A foreground index may; a background pass never does: a
// rebuild of a large repository is minutes of CPU nobody asked for, and the
// slices it applies instead are proven equal to one (TestSlicedIncrementalEquivalence).
func (g *Global) mayBulkRebuild() bool {
	return !g.background
}

type incrementalReport struct {
	// Mode is "incremental": it tells this document from a full build's
	// (indexReport), whose counts are named differently.
	Mode      string `json:"mode"`
	Project   string `json:"project"`
	IndexRun  int64  `json:"index_run"`
	Examined  int64  `json:"files_examined"`
	Added     int64  `json:"files_added"`
	Modified  int64  `json:"files_modified"`
	Deleted   int64  `json:"files_deleted"`
	Unchanged int64  `json:"files_unchanged"`
	Symbols   int64  `json:"symbols_written"`
	// Remaining is how many changed files this update left for the next one
	// because it stopped at its time budget; zero when it finished.
	Remaining int64 `json:"files_remaining,omitempty"`
	// Reclaimed is the free space this update gave back to the file system
	// (see store.Compact); zero when there was too little to bother.
	Reclaimed  int64  `json:"reclaimed_bytes"`
	Digest     string `json:"registry_digest,omitempty"`
	DurationMS int64  `json:"duration_ms"`

	// Parse describes every file now in the index, not only the ones this
	// pass touched: what a reader wants after an update is the state of the
	// index, and a file skipped for its size last week is still skipped.
	Parse registry.ParseSummary `json:"parse"`

	// Nested is what happened to the indexes of sub-folders this one covers.
	Nested []nestedOutcome `json:"nested_indexes,omitempty"`
}

// tryIncremental updates the committed revision in place.
//
// Returns false when there is nothing to update — no index, or an index that
// has never been populated — so the caller can fall back to a full build.
func tryIncremental(cmd *cobra.Command, g *Global, workers int, showDigest, rehash bool, limiter *indexMemoryLimit) (bool, error) {
	// The update is the path `index` takes most, so it is profiled the way
	// a full build is (GRAPHLUME_PROFILE_DIR).
	defer startProfiling()()
	// Apply the default soft heap limit on incremental updates too, where the
	// live working set is bounded to changed files rather than the whole repo.
	limiter.Discovered(1, 1<<20)
	ctx := cmd.Context()
	cfg := g.Config()
	start := time.Now()

	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return false, errNoIndex(dbPath)
	}

	db, err := openForBuild(ctx, g, dbPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	if err := reRedactOnOpen(ctx, g, db); err != nil {
		return false, err
	}

	reg := registry.New(db)
	// A full index that died leaves its uncommitted staging run, a whole copy
	// of the index. The index lock is held, so no other writer owns it.
	if reclaimed, err := reg.ReclaimAbandoned(ctx); err != nil {
		return false, fmt.Errorf("reclaim abandoned runs: %w", err)
	} else if len(reclaimed) > 0 {
		g.Log().Warn("reclaimed abandoned index runs", "runs", reclaimed)
	}
	current, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			// No committed revision yet: this is a first index, not an error.
			return false, nil
		}
		return false, fmt.Errorf("read current index revision: %w", err)
	}

	if workers == 0 && g.backgroundWorkers > 0 {
		workers = g.backgroundWorkers
	}
	var walkerOpts []fs.Option
	if workers > 0 {
		walkerOpts = append(walkerOpts, fs.WithWorkers(workers))
	}
	walker, err := fs.NewWalker(cfg.RepoRoot, cfg, walkerOpts...)
	if err != nil {
		return false, fmt.Errorf("prepare discovery: %w", err)
	}

	incSpin := newProgressBar(cmd.OutOrStdout(), "Incremental", g.Quiet || g.JSON)
	incSpin.StartSpinCycleTTYOnly([]string{
		"Scanning working tree for modified files...",
		"Comparing file hashes against committed revision...",
		"Updating changed AST symbols & edges...",
	})
	defer incSpin.Stop()

	stats, reclaimed, err := refreshIndex(ctx, reg, current, walker, cfg.RepoRoot, rehash, g.compactPolicy(), g.semanticRuntime(), g)
	incSpin.Stop()
	if err != nil {
		return false, fmt.Errorf("incremental update failed: %w", err)
	}
	// An update with little or nothing to change reads only a few tables, so
	// a damaged page elsewhere went unseen and the index was reported current
	// while resolve then failed on it. Every table's first page is read
	// before the index is called up to date.
	if err := store.ProbeTables(ctx, db.DB, dbPath); err != nil {
		return false, err
	}

	report := incrementalReport{
		Mode:       "incremental",
		Project:    cfg.ProjectName,
		IndexRun:   current.ID,
		Examined:   stats.Examined,
		Added:      stats.Added,
		Modified:   stats.Modified,
		Deleted:    stats.Deleted,
		Unchanged:  stats.Unchanged,
		Symbols:    stats.Symbols,
		Remaining:  stats.Remaining,
		Reclaimed:  reclaimed,
		DurationMS: time.Since(start).Milliseconds(),
	}
	if report.Parse, err = reg.ParseSummary(ctx, current.ID); err != nil {
		return false, err
	}
	if showDigest {
		digest, err := reg.RegistryDigest(ctx, current.ID)
		if err != nil {
			return false, fmt.Errorf("compute digest: %w", err)
		}
		report.Digest = digest
	}

	if !g.ephemeral {
		updateProjectRegistry(ctx, cfg.RepoRoot, cfg.ProjectName, dbPath, headRevision(ctx, cfg.RepoRoot),
			indexedLanguages(ctx, reg, current.ID))
	}
	dropRecoveryCopies(dbPath)
	report.Nested = g.settleNested(cfg.RepoRoot, walker.NestedIndexes())

	if g.JSON {
		return true, emitJSON(cmd.OutOrStdout(), report)
	}
	defer writeNestedOutcomes(cmd.OutOrStdout(), report.Project, report.Nested)
	out := cmd.OutOrStdout()
	changed := report.Added + report.Modified + report.Deleted
	if changed == 0 {
		_, _ = fmt.Fprintf(out, "%s%s is up to date (%d files, revision %d, %dms)\n",
			donePrefix(out), report.Project, report.Unchanged, report.IndexRun, report.DurationMS)
		// Said even when nothing changed. A file left out for its size is left
		// out on every run, and a command that reports "up to date" over it
		// without naming it is how it stayed unnoticed.
		writeIndexGaps(out, report.Parse)
		writeSkippedSubmodules(out, cfg)
		writeReclaimed(out, "  ", report.Reclaimed)
	} else {
		if colorSupported(out) {
			_, _ = fmt.Fprintf(out, "%s%s◆%s %sUpdated %s%s · revision %d\n", ansiBold, ansiCyan, ansiReset, ansiBold, report.Project, ansiReset, report.IndexRun)
		} else {
			_, _ = fmt.Fprintf(out, "Updated %s (revision %d)\n", report.Project, report.IndexRun)
		}
		_, _ = fmt.Fprintf(out, "  Added:          %d\n", report.Added)
		_, _ = fmt.Fprintf(out, "  Modified:       %d\n", report.Modified)
		_, _ = fmt.Fprintf(out, "  Deleted:        %d\n", report.Deleted)
		_, _ = fmt.Fprintf(out, "  Unchanged:      %d\n", report.Unchanged)
		_, _ = fmt.Fprintf(out, "  Symbols:        %d written\n", report.Symbols)
		if report.Remaining > 0 {
			_, _ = fmt.Fprintf(out, "  Remaining:      %d changed %s left for the next update (this one stopped at its time budget)\n",
				report.Remaining, plural(int(report.Remaining), "file", "files"))
		}
		writeParseSummary(out, report.Parse, "  ", indexLabelWidth)
		writeSkippedSubmodules(out, cfg)
		if report.Digest != "" {
			_, _ = fmt.Fprintf(out, "  Digest:         %s\n", report.Digest)
		}
		_, _ = fmt.Fprintf(out, "  Duration:       %s\n", roundForPeople(time.Duration(report.DurationMS)*time.Millisecond))
		writeReclaimed(out, "  ", report.Reclaimed)
	}
	return true, nil
}

type indexReport struct {
	// Mode is "full": it tells this document from an incremental update's
	// (incrementalReport), whose counts are named differently.
	Mode          string `json:"mode"`
	Project       string `json:"project"`
	IndexRun      int64  `json:"index_run"`
	GitRevision   string `json:"git_revision,omitempty"`
	Files         int64  `json:"files_discovered"`
	Indexed       int64  `json:"files_indexed"`
	Skipped       int64  `json:"files_skipped"`
	ParseFailures int64  `json:"parse_failures"`
	PartialParses int64  `json:"partial_parses"`
	Symbols       int64  `json:"symbols"`
	References    int64  `json:"references"`
	// ReferencesBound is how many references were bound before publishing;
	// 0 when none were.
	ReferencesBound int64  `json:"references_bound"`
	Imports         int64  `json:"imports"`
	Digest          string `json:"registry_digest,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	AccuracyMode    string `json:"accuracy_mode"`
	// Reclaimed is the free space given back to the file system after the
	// previous revision was deleted (see store.Compact).
	Reclaimed int64 `json:"reclaimed_bytes"`

	// Nested is what happened to the indexes of sub-folders this one covers.
	Nested []nestedOutcome `json:"nested_indexes,omitempty"`

	// Parse says what happened to every file: how many parsed cleanly, with
	// syntax errors, or incompletely; how many are searchable text only; and
	// which were left out for their size, by name.
	Parse registry.ParseSummary `json:"parse"`
	// MaxFileBytes is the size limit this run applied.
	MaxFileBytes int64 `json:"max_file_bytes"`
}

// writeIndexGaps prints only the rows of a summary that name something missing
// from the index. Used where the full breakdown would be noise.
func writeIndexGaps(out io.Writer, s registry.ParseSummary) {
	gaps := registry.ParseSummary{
		Incomplete: s.Incomplete, IncompleteFiles: s.IncompleteFiles,
		Failed: s.Failed, FailedFiles: s.FailedFiles,
		TooLarge: s.TooLarge, LineScanned: s.LineScanned, LargestTooLarge: s.LargestTooLarge,
	}
	for _, l := range parseSummaryLines(gaps) {
		if l.Label == "Parsed" {
			continue
		}
		_, _ = fmt.Fprintf(out, "  %s: %s\n", l.Label, l.Value)
		for _, d := range l.Detail {
			_, _ = fmt.Fprintf(out, "      %s\n", d)
		}
	}
}

func runIndex(cmd *cobra.Command, g *Global, workers int, showDigest bool, accuracyOverride string, limiter *indexMemoryLimit) error {
	ctx := cmd.Context()
	cfg := g.Config()
	log := g.Log()
	start := time.Now()
	defer startProfiling()()

	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return errNoIndex(dbPath)
	}

	db, err := openForBuild(ctx, g, dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := reRedactOnOpen(ctx, g, db); err != nil {
		return err
	}

	// Stamped with this build, so an index produced by different resolution
	// (or redaction) rules is detectable later rather than silently answering
	// with them.
	reg := registry.New(db, registry.WithProducerVersion(Version), registry.WithRedactorVersion(security.RedactorVersion))

	// A previous run may have died mid-index. Its rows are invisible (never
	// committed) but they occupy space, so reclaim before starting.
	if reclaimed, err := reg.ReclaimAbandoned(ctx); err != nil {
		return fmt.Errorf("reclaim abandoned runs: %w", err)
	} else if len(reclaimed) > 0 {
		log.Warn("reclaimed abandoned index runs", "runs", reclaimed)
	}

	accuracy := string(cfg.Accuracy)
	if accuracyOverride != "" {
		accuracy = accuracyOverride
	}

	// Git revision is metadata, not a requirement. GraphLume must work on a
	// plain directory, so a missing repository is recorded as empty and the
	// run proceeds.
	gitRev := ""
	if repo, err := acquiregit.Open(cfg.RepoRoot); err != nil {
		// Reported, not swallowed. Testing `if err == nil` alone would make a
		// repository go-git declines look exactly like a plain directory, and
		// the index would record no revision at all — silently.
		log.Warn("git unavailable; the index will record no revision", "err", err)
	} else {
		if d := repo.Degraded(); d != "" {
			if repo.HistoryAvailable() {
				log.Info("go-git declined this repository; revision is read from .git and history through the git binary",
					"reason", d)
			} else {
				log.Warn("git support is degraded; revision is read directly from .git and history is unavailable",
					"reason", d)
			}
		}
		if info, err := repo.Info(ctx); err != nil {
			log.Warn("git revision unavailable", "err", err)
		} else if info.IsRepo {
			gitRev = info.HeadSHA
			if info.Dirty {
				log.Info("working tree has uncommitted changes; the index describes files on disk, not the commit")
			}
		}
	}

	run, err := reg.BeginRun(ctx, accuracy, gitRev)
	if err != nil {
		return fmt.Errorf("begin index run: %w", err)
	}

	// Any failure past this point must leave the previous revision intact.
	committed := false
	defer func() {
		if !committed {
			if err := reg.AbortRun(context.WithoutCancel(ctx), run.ID); err != nil {
				log.Error("failed to abort staging run; 'graphlume index' will reclaim it", "run", run.ID, "error", err)
			}
		}
	}()

	// The first index of a project writes into tables nothing else reads, so
	// its secondary indexes and statistics triggers are built after the load
	// instead of being maintained row by row (see registry.DeferBulkObjects).
	// A run that replaces an index somebody may be querying keeps the indexes
	// and sets aside only the triggers (registry.DeferTriggers).
	bulk := false
	if ok, err := reg.BulkLoadEligible(ctx); err != nil {
		return err
	} else {
		deferObjects := reg.DeferTriggers
		if ok {
			deferObjects = reg.DeferBulkObjects
		}
		n, err := deferObjects(ctx)
		if err != nil {
			return err
		}
		bulk = n > 0
	}
	if workers == 0 && g.backgroundWorkers > 0 {
		workers = g.backgroundWorkers
	}
	var walkerOpts []fs.Option
	if workers > 0 {
		walkerOpts = append(walkerOpts, fs.WithWorkers(workers))
	}
	walkerOpts = append(walkerOpts, fs.WithDeferredHash())
	walker, err := fs.NewWalker(cfg.RepoRoot, cfg, walkerOpts...)
	if err != nil {
		return fmt.Errorf("prepare discovery: %w", err)
	}
	// The run's rows are all extracted under this index.capture; answers that
	// read a family it leaves out say so.
	if err := pipeline.RecordCapture(ctx, reg, run.ID, walker); err != nil {
		return err
	}

	// Plan the load from statistics that describe the index it is about to
	// become, not the nearly empty one it is now. The expected size is the
	// previous run's file count; a first index has nothing to go on before
	// discovery, so it assumes defaultExpectedFiles. The bounded ANALYZE at
	// publish replaces these with measured values. A failure only costs plan
	// quality.
	expectedFiles := defaultExpectedFiles
	if prev, err := reg.CurrentRun(ctx); err == nil && prev != nil && prev.FilesDiscovered > 0 {
		expectedFiles = int(prev.FilesDiscovered)
	}
	if err := reg.SeedPlannerStats(ctx, expectedFiles); err != nil {
		log.Warn("could not seed planner statistics; the load is planned from the current ones", "err", err)
	}

	writer, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		return fmt.Errorf("open writer: %w", err)
	}
	defer func() { _ = writer.Close() }()

	sink := pipeline.NewRegistrySink(writer)

	// A repository whose last full index held more than StreamingThreshold
	// files streams discovery instead of collecting the whole tree first: the
	// collected list alone is about 240 MB at a million files. The
	// size is read from the previous run because the point is not to walk
	// the tree twice to learn it; a first index of a huge repository pays the
	// collected list once.
	streaming := false
	if prev, err := reg.CurrentRun(ctx); err == nil && prev != nil &&
		prev.FilesDiscovered > pipeline.StreamingThreshold {
		streaming = true
		log.Info("streaming discovery", "previous_files", prev.FilesDiscovered, "threshold", pipeline.StreamingThreshold)
	}

	// Parse workers report progress concurrently; progMu serialises the
	// callback so the progress bar is updated by one at a time.
	var progMu sync.Mutex
	bar := newProgressBar(cmd.OutOrStdout(), "Indexing files", g.Quiet || g.JSON)
	bar.StartSpinCycle([]string{
		"Walking repository tree (.gitignore aware)...",
		"Filtering binary & oversized assets...",
		"Hashing source files for incremental delta...",
		"Preparing pure-Go tree-sitter AST parsers...",
	})
	defer bar.Stop()
	// Panics recovered in this pass only: in watch and in a long-lived
	// server the process counter also holds every earlier pass.
	panicsBefore := parse.RecoveredPanics.Load()
	runner := pipeline.NewRunner(walker, pipeline.Options{
		ParseCache:   parseCacheFor(g),
		Workers:      workers,
		MemoryLimit:  limiter.SizingLimit(),
		Streaming:    streaming,
		OnDiscovered: limiter.Discovered,
		OnProgress: func(done, total int64) {
			if g.Quiet || g.JSON {
				return
			}
			progMu.Lock()
			defer progMu.Unlock()
			bar.Update(done, total)
			if total == 0 {
				// Streaming: the total is not known until discovery ends.
				if !bar.isTerminal && done%50_000 == 0 {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "  indexed %d files\n", done)
				}
				return
			}
			// Without a terminal the bar itself prints a line at each
			// quarter; a second set of lines here said the same thing twice.
		},
	})

	log.Debug("parse workers", "workers", runner.Workers())
	endParse := phasetrace.Begin("index", "parse files")
	stats, err := runner.Run(ctx, sink)
	endParse()
	if err != nil {
		if ctx.Err() != nil {
			bar.Stop()
			return &stoppedError{msg: "indexing cancelled; previous revision left in place",
				detail: "Nothing was published; the previous revision is left in place."}
		}
		return fmt.Errorf("indexing failed: %w", err)
	}
	// No symbol count here: this is what the parsers returned, and the
	// summary below counts the rows stored, which another pass adds to. Two
	// different numbers for one thing, a few lines apart, read as a bug.
	// Refuse to publish or flush a run the user interrupted: a partial index that looks
	// complete is worse than no new index at all. Checked before the "Parsed"
	// line, which would read as a finished pass.
	if err := ctx.Err(); err != nil {
		bar.Stop()
		return &stoppedError{msg: "indexing cancelled; previous revision left in place",
			detail: "Nothing was published; the previous revision is left in place."}
	}
	bar.Finish(fmt.Sprintf("Parsed %d files in %s", stats.FilesIndexed, roundForPeople(time.Since(start))))
	if stats.FilesChangedDuringIndex > 0 && !g.Quiet && !g.JSON {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "note: %d file(s) changed while indexing; the index holds what was read. Run graphlume index again to pick up later edits.\n", stats.FilesChangedDuringIndex)
	}
	commitSpin := newProgressBar(cmd.OutOrStdout(), "Publishing", g.Quiet || g.JSON)
	commitSpin.StartSpinCycle([]string{
		"Flushing symbol & reference batches...",
		"Rebuilding SQLite FTS5 & covering indexes...",
		"Reconciling graph-anchored invariants...",
		"Committing atomic index revision...",
	})
	defer commitSpin.Stop()
	endFlush := phasetrace.Begin("index", "flush the writer")
	if err := sink.Flush(ctx); err != nil {
		commitSpin.Finish("Index flush failed")
		return fmt.Errorf("flush: %w", err)
	}
	if err := writer.Close(); err != nil {
		commitSpin.Finish("Index writer close failed")
		return fmt.Errorf("close writer: %w", err)
	}
	endFlush()

	if bulk {
		// Before publishing, so a revision a reader can see always has every
		// index and trigger its queries and writers rely on. A failure here
		// aborts the run, and the abort puts back whatever is still set aside.
		endBuild := phasetrace.Begin("index", "build the indexes")
		_, err := reg.RestoreDeferred(ctx)
		endBuild()
		if err != nil {
			commitSpin.Finish("Index build failed")
			return fmt.Errorf("build the indexes: %w", err)
		}
	}

	// Bind before publishing, so the first revision a reader sees has its
	// references bound and a crash between publishing and binding cannot
	// leave a published revision unbound.
	stopBind := busy(cmd.OutOrStdout(), g, "Binding cross-file references")
	endBind := phasetrace.Begin("index", "bind references")
	bound, berr := bindStaging(ctx, reg, run.ID, cfg.RepoRoot)
	endBind()
	stopBind()
	if berr != nil {
		commitSpin.Finish("Index build failed")
		return fmt.Errorf("before publishing: %w", berr)
	}

	// What the compilers proved about files that have not changed since. A
	// failure is reported and never stops the publish, as for Go below.
	if cfg.Accuracy != config.AccuracyFast {
		stopProof := busy(cmd.OutOrStdout(), g, "Reading back what the compilers proved")
		endProof := phasetrace.Begin("index", "restore compiler proof")
		out := pipeline.RestoreRebuiltProof(ctx, reg, run.ID, cfg.RepoRoot)
		endProof()
		stopProof()
		if err := ctx.Err(); err != nil {
			commitSpin.Finish("Index build stopped")
			return fmt.Errorf("before publishing: %w", err)
		}
		if out.Err != nil {
			log.Warn("compiler proof was not all read back; graphlume resolve proves it again", "err", out.Err)
		} else if out.Projects > 0 {
			log.Info("read back what the compilers proved", "projects", out.Projects, "edges", out.Restored)
		}
	}

	// A Go package that does not parse (an edit in progress) cannot be
	// type-checked, so the new revision would hold none of the compiler's proof
	// for it. Keep the last good proof, while the revision it came from still
	// exists. Best effort: a failure here is reported and never stops the
	// publish, and the calls stay what the resolver bound.
	if prev, perr := reg.CurrentRun(ctx); perr == nil && prev != nil && prev.ID != run.ID {
		if out := pipeline.CarryGoProof(ctx, reg, prev.ID, run.ID, cfg.RepoRoot); out.Err != nil {
			log.Warn("compiler proof for Go packages that do not parse was not carried", "err", out.Err)
		} else if out.Carried > 0 {
			log.Info("kept the last compiler proof for Go packages that do not parse", "edges", out.Carried)
		}
	}

	// Semantic vectors for the new revision, while it is still invisible, so
	// a reader never sees it without them. Off unless the user consented;
	// a failure is reported once and never stops the publish.
	g.semanticRuntime().embed(ctx, reg, run.ID)

	commitOpts := []registry.CommitOption{registry.WithRecoveredPanics(parse.RecoveredPanics.Load() - panicsBefore)}
	if cfg.Storage.PublishFlip() {
		commitOpts = append(commitOpts, registry.WithPublishFlip())
	}
	endPublish := phasetrace.Begin("index", "publish the revision")
	err = reg.CommitRun(ctx, run.ID, commitOpts...)
	endPublish()
	if err != nil {
		commitSpin.Finish("Index publish failed")
		return fmt.Errorf("publish index revision: %w", err)
	}
	committed = true
	// The figures every relationship answer opens with, for the bound
	// revision; resolve writes them the same way.
	if err := reg.RefreshRunStats(ctx, run.ID); err != nil {
		return fmt.Errorf("store run figures: %w", err)
	}
	_, _ = reg.ReconcileInvariantStaleness(ctx, cfg.RepoRoot)
	// Notes about symbols this pass removed are stamped orphaned (and deleted
	// past the retention); a changed symbol's notes read as stale on their
	// own. A failure leaves the stamps behind, never a note shown as current.
	_, _ = reg.ReconcileNotes(ctx, run.ID)
	commitSpin.Finish(fmt.Sprintf("Published revision %d", run.ID))

	if cfg.Storage.PublishFlip() {
		// The flip left the previous revision's rows; they go in short
		// transactions of their own.
		stopReclaim := busy(cmd.OutOrStdout(), g, "Removing the previous revision")
		for {
			done, err := reg.ReclaimRetired(ctx, time.Second)
			if err != nil {
				stopReclaim()
				return fmt.Errorf("remove the previous revision: %w", err)
			}
			if done {
				break
			}
		}
		stopReclaim()
	}

	// Publishing deleted the previous revision's rows, which is where most of
	// an index's free pages come from.
	endCompact := phasetrace.Begin("index", "compact")
	reclaimed := g.compactPolicy().after(ctx, reg)
	endCompact()

	// Symbols and parse outcomes are counted from the rows just published,
	// not from the pipeline's running tally.
	//
	// The two disagreed, and the rows were right. The tally counts what the
	// parsers returned for files whose parse succeeded. The index also holds
	// the endpoints, tables, configuration keys and deployment units the
	// analysers found, and the symbols of files that parsed only in part, and
	// it holds one row where a file declared the same thing twice on a line.
	// On Newtonsoft.Json this command printed 6,432 symbols and 43 parse
	// failures while the run it had just stored said 6,745 and 48, and
	// `graphlume status` then printed 6,745. The 48 was 43 files that failed
	// and 5 that parsed in part, which is how they are shown: the same two
	// numbers, from the same rows, that `status` prints.
	//
	// `graphlume resolve` can still lower the symbol count afterwards: it
	// folds an event topic declared in several files into one node, and says
	// how many it merged. This repository's index reads 14,550 and its status
	// 14,549 for that reason, which is not a miscount.
	counts, err := reg.Counts(ctx, run.ID)
	if err != nil {
		return fmt.Errorf("count the published revision: %w", err)
	}

	report := indexReport{
		Mode:         "full",
		Project:      cfg.ProjectName,
		IndexRun:     run.ID,
		GitRevision:  gitRev,
		Files:        stats.FilesDiscovered,
		Indexed:      stats.FilesIndexed,
		Skipped:      stats.FilesSkipped,
		Symbols:      counts.Symbols,
		References:   stats.References,
		Imports:      stats.Imports,
		DurationMS:   time.Since(start).Milliseconds(),
		AccuracyMode: accuracy,
		Reclaimed:    reclaimed,
		MaxFileBytes: walker.MaxFileSize(),
	}
	report.ReferencesBound = bound.Resolved
	if report.Parse, err = reg.ParseSummary(ctx, run.ID); err != nil {
		return fmt.Errorf("summarise index run: %w", err)
	}
	// The same two figures `status` prints, from the same rows.
	report.ParseFailures = report.Parse.Abandoned()
	report.PartialParses = report.Parse.SyntaxErrors + report.Parse.Incomplete + report.Parse.LegacyPartial
	if showDigest {
		digest, err := reg.RegistryDigest(ctx, run.ID)
		if err != nil {
			return fmt.Errorf("compute digest: %w", err)
		}
		report.Digest = digest
	}

	if !g.ephemeral {
		updateProjectRegistry(ctx, cfg.RepoRoot, cfg.ProjectName, dbPath, report.GitRevision,
			indexedLanguages(ctx, reg, run.ID))
	}
	dropRecoveryCopies(dbPath)

	// The index is published and answers queries: a sub-folder's own index
	// is now a second, staler copy of part of it.
	report.Nested = g.settleNested(cfg.RepoRoot, walker.NestedIndexes())

	return renderIndexReport(cmd, g, report)
}

// indexLabelWidth is the label column of both index summaries, the parse
// rows included: the longest label ("Parse failures:") and one space.
const indexLabelWidth = 16

func renderIndexReport(cmd *cobra.Command, g *Global, r indexReport) error {
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), r)
	}
	out := cmd.OutOrStdout()
	if colorSupported(out) {
		// The summary's heading, as resolve's is: a section, not a log line.
		_, _ = fmt.Fprintf(out, "\n%s%s◆%s %sIndexed %s%s\n", ansiBold, ansiCyan, ansiReset, ansiBold, r.Project, ansiReset)
	} else {
		_, _ = fmt.Fprintf(out, "Indexed %s\n", r.Project)
	}
	_, _ = fmt.Fprintf(out, "  Revision:       %d\n", r.IndexRun)
	if r.GitRevision != "" {
		short := r.GitRevision
		if len(short) > 12 {
			short = short[:12]
		}
		_, _ = fmt.Fprintf(out, "  Git:            %s\n", short)
	}
	_, _ = fmt.Fprintf(out, "  Files:          %d indexed, %d skipped (%d discovered)\n", r.Indexed, r.Skipped, r.Files)
	_, _ = fmt.Fprintf(out, "  Symbols:        %d\n", r.Symbols)
	_, _ = fmt.Fprintf(out, "  References:     %d (%d bound before publishing)\n", r.References, r.ReferencesBound)
	_, _ = fmt.Fprintf(out, "  Imports:        %d\n", r.Imports)
	// What happened to each file, from the index itself. "Skipped" above is
	// every file no syntax tree was built for; these rows say which of them
	// are still searchable, which were too large, and name the largest.
	writeParseSummary(out, r.Parse, "  ", indexLabelWidth)
	writeSkippedSubmodules(out, g.Config())
	if r.Digest != "" {
		_, _ = fmt.Fprintf(out, "  Digest:         %s\n", r.Digest)
	}
	_, _ = fmt.Fprintf(out, "  Duration:       %s (parsing, then writing the index)\n", roundForPeople(time.Duration(r.DurationMS)*time.Millisecond))
	writeReclaimed(out, "  ", r.Reclaimed)
	writeNestedOutcomes(out, r.Project, r.Nested)
	return nil
}

// context helper for Go versions without context.WithoutCancel semantics in
// scope; kept explicit so the abort path is obviously immune to the cancelled
// parent context.

// refreshIndex brings the committed run up to date with the working tree, in
// place, and records which commit its contents now describe.
//
// `index` and `watch` share it. pipeline.Refresh stamps the build and the time
// of the pass; the commit is stamped here because reading it needs git, which
// the pipeline does not depend on. Only the full path stamps a commit at
// BeginRun, because only it creates a run; without this an incrementally
// updated index keeps naming the commit it was FIRST built at, so
// `head_matches_build` reports a mismatch for an index that is in fact current.
// The portal's index bar and the MCP provenance block both read that field,
// and a provenance claim that is wrong is worse than absent.
//
// current.GitRevision is updated to match, so a long-lived caller (watch)
// compares the next pass against what is stored and not against what it read
// at start-up.
//
// Every pass then gives free pages back to the file system
// when there are enough of them (compactPolicy.after); the second result is
// the bytes reclaimed.
// atomicPassUnderLock is the atomic-pass setting (index.atomic_pass_files,
// index.atomic_pass_budget) for a refresh whose caller already holds
// reindex.lock: the pass's transaction begins after the lock, never before.
func atomicPassUnderLock(cfg config.Config) pipeline.AtomicPass {
	return pipeline.AtomicPass{
		Files:    cfg.AtomicPassFiles,
		Budget:   cfg.AtomicPassBudgetDuration(),
		LockHeld: func() bool { return true },
	}
}

func refreshIndex(
	ctx context.Context,
	reg *registry.Registry,
	current *model.IndexRun,
	walker *fs.Walker,
	repoRoot string,
	rehash bool,
	compact compactPolicy,
	sem *semanticRuntime,
	g *Global,
) (pipeline.IncrementalStats, int64, error) {
	if g == nil {
		g = &Global{}
	}
	ropts := pipeline.RefreshOptions{
		RunningAs:    Version,
		Rehash:       rehash,
		Root:         repoRoot,
		Vectors:      sem.vectors(),
		Batch:        g.refreshBatch,
		Budget:       g.refreshBudget,
		Engine:       pipeline.EngineFrom(g.Config().IncrementalEngine),
		GoTypesScope: g.Config().GoTypesScope,
		GoVariants:   pipeline.GoVariants{GOOS: g.Config().GoGOOS, Tags: g.Config().GoBuildTags},
		GoTypes:      goTypesSession(),
		ParseCache:   parseCacheFor(g),
		// Both callers (index, watch) hold the index lock here.
		Atomic: atomicPassUnderLock(g.Config()),
	}
	if g.refreshBatch > 0 && g.refreshResolveCap > 0 {
		ropts.ResolveCap = g.refreshResolveCap
	}
	if g.refreshBatch > 0 {
		// A slicing pass steps aside between steps for a writer waiting on
		// the lock (freshness.fair_lock).
		lockPath := filepath.Join(filepath.Dir(g.DBPath()), "reindex.lock")
		fair := g.Config().Freshness.Fair()
		ropts.ShouldYield = func() bool { return indexLockWaiters(lockPath, fair) }
	}
	// Read once for a resolve.backlog an earlier build left beside the index.
	ropts.BacklogDir = filepath.Dir(g.DBPath())
	if g.bulkRebuild {
		// A change this large is applied faster by rebuilding; see
		// pipeline.ErrBulkChange.
		ropts.BulkMin, ropts.BulkShare = bulkRebuildMin, bulkRebuildShare
	}
	// HEAD moved since the run was stamped: a branch switch (or a commit),
	// whose files git names; see pipeline.Switch.
	rev := headRevision(ctx, repoRoot)
	if rev != "" && current.GitRevision != "" && rev != current.GitRevision {
		ropts.Switch = pipeline.Switch{From: current.GitRevision, To: rev}
	}
	stats, err := pipeline.Refresh(ctx, reg, current.ID, walker, ropts)
	if g.refreshRemaining != nil {
		g.refreshRemaining.Store(stats.Remaining)
	}
	if err != nil {
		return stats, 0, err
	}
	if rev != "" && rev != current.GitRevision {
		if err := reg.StampGitRevision(ctx, current.ID, rev); err != nil {
			return stats, 0, err
		}
		current.GitRevision = rev
	}
	// Each changed file's new symbols were embedded in the transaction that
	// wrote them (RefreshOptions.Vectors). What is left for one pass over the
	// run, in the same locked pass: the cap, symbols a whole-run step added,
	// and a model change. A pass that changed nothing writes nothing, unless
	// the vectors are not complete and current (an earlier pass could not
	// embed), which this repairs.
	if stats.Added+stats.Modified+stats.Deleted > 0 || sem.stale(ctx, reg, current.ID) {
		sem.embed(ctx, reg, current.ID)
	}
	// What an interrupted flip publish left behind drains here, a little at a
	// time, so an update never waits on it.
	_, _ = reg.ReclaimRetired(ctx, 2*time.Second)
	// Also after a pass that changed nothing: the drain above frees pages, and
	// so did a write whose own reclaim ran out of time.
	return stats, compact.after(ctx, reg), nil
}

// headRevision reads the commit HEAD names, or "" when this is not a repository.
//
// It reads the ref and nothing else. Calling Repo.Info would also
// compute whether the working tree is dirty by comparing every tracked file
// with the git index. Nothing here uses that answer, and on django it is half
// of an update that changed nothing: about 1 s of 2.5 s, spent after the index
// was already up to date.
//
// Extracted so the incremental path can stamp the same value the full path
// records at BeginRun. Warnings are the caller's business: this is used on the
// incremental path where a missing revision is not worth a second warning.
func headRevision(ctx context.Context, root string) string {
	repo, err := acquiregit.Open(root)
	if err != nil {
		return ""
	}
	sha, err := repo.HeadSHA(ctx)
	if err != nil {
		return ""
	}
	return sha
}

func updateProjectRegistry(ctx context.Context, repoRoot, projectName, dbPath, gitRev string, langs []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	// The root commit walks the whole history: read it once, at the first
	// index, and reuse the recorded one after. The origin key is one config
	// read and follows a changed remote.
	origin, rootCommit := repoOriginKey(ctx, repoRoot), ""
	if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
		// The entry for this root exactly: one for an enclosing directory is
		// another repository.
		want := multirepo.CanonicalPath(repoRoot)
		for _, p := range reg.Projects {
			if multirepo.CanonicalPath(p.RootPath) == want {
				rootCommit = p.RootCommit
				break
			}
		}
	}
	if rootCommit == "" {
		rootCommit = repoRootCommit(ctx, repoRoot)
	}
	schema, _ := store.LatestVersion()
	_ = multirepo.RecordIndexed(ctx, home, multirepo.ProjectEntry{
		SchemaVersion: schema,
		Origin:        origin,
		RootCommit:    rootCommit,
		Name:          projectName,
		RootPath:      repoRoot,
		DBPath:        dbPath,
		LockPath:      filepath.Join(filepath.Dir(dbPath), "reindex.lock"),
		LastIndexedAt: time.Now().UTC().Format(time.RFC3339),
		GitHead:       gitRev,
		Languages:     langs,
	})
}

// indexedLanguages names the run's code languages, most files first, at most
// five: the LANGS column of `ui projects`. Prose and data formats are left
// out, as status leaves them out of compiler coverage.
func indexedLanguages(ctx context.Context, reg *registry.Registry, runID int64) []string {
	counts, err := reg.LanguageCounts(ctx, runID)
	if err != nil {
		return nil
	}
	langs := make([]string, 0, len(counts))
	for l := range counts {
		if !documentLanguage[l] {
			langs = append(langs, l)
		}
	}
	sort.Slice(langs, func(i, j int) bool {
		if counts[langs[i]] != counts[langs[j]] {
			return counts[langs[i]] > counts[langs[j]]
		}
		return langs[i] < langs[j]
	})
	if len(langs) > 5 {
		langs = langs[:5]
	}
	return langs
}

const (
	// bulkRebuildMin and bulkRebuildShare set where `index` rebuilds instead
	// of updating: the larger of this many changed files and one in this many
	// of the files in the index. Measured on a 36,700-file polyglot
	// repository with 1,600 files changed (4.4 %): the update took 127 s
	// (about 13 files a second) and the rebuild 145 s (about 250 files a
	// second over the whole index), with identical results, so the two break
	// even near one file in 20. At one in 50 (2 %) a change that size rebuilt
	// and took longer than updating. A branch switch whose files the parse
	// cache holds is applied in place up to one in four files instead; see
	// pipeline.Switch.
	bulkRebuildMin   = 300
	bulkRebuildShare = 20
)

// resolveAfterRebuild binds the references a rebuild leaves unbound, as an
// update does inline. It runs under the lock its caller holds: ctx says so
// (withIndexLockHeld), or carries the hold (withIndexHold) for resolve to let
// go of while compiler indexers run.
func resolveAfterRebuild(ctx context.Context, cmd *cobra.Command, g *Global) error {
	res := newResolveCmd(g)
	res.SetContext(ctx)
	res.SetOut(cmd.OutOrStdout())
	res.SetErr(cmd.ErrOrStderr())
	if err := res.RunE(res, nil); err != nil {
		return fmt.Errorf("resolve after rebuild: %w", err)
	}
	return nil
}

// createMissingIndex runs a plain 'graphlume init' for the project: it creates
// the index directory, the empty index and the registry entry, and nothing
// else (no agent files, hooks or rules). Its prose goes to stderr, or nowhere
// under --json, so index's own output is unchanged.
func createMissingIndex(cmd *cobra.Command, g *Global) error {
	initCmd := newInitCmd(g)
	initCmd.SilenceUsage = true
	initCmd.SilenceErrors = true
	initCmd.SetArgs([]string{})
	initCmd.SetIn(cmd.InOrStdin())
	if g.JSON || g.Quiet {
		initCmd.SetOut(io.Discard)
		initCmd.SetErr(io.Discard)
	} else {
		initCmd.SetOut(cmd.ErrOrStderr())
		initCmd.SetErr(cmd.ErrOrStderr())
	}
	initCmd.SetContext(withCreatingForIndex(cmd.Context()))
	if err := initCmd.Execute(); err != nil {
		return fmt.Errorf("no index at %s and creating one failed: %w", g.DBPath(), err)
	}
	return nil
}

// creatingForIndexKey marks the context of the init that createMissingIndex
// runs, so init leaves the user's files alone (no schema comment).
type creatingForIndexKey struct{}

func withCreatingForIndex(ctx context.Context) context.Context {
	return context.WithValue(ctx, creatingForIndexKey{}, true)
}

func creatingForIndex(ctx context.Context) bool {
	v, _ := ctx.Value(creatingForIndexKey{}).(bool)
	return v
}

// defaultExpectedFiles sizes the planner statistics seeded before a first
// index, when no earlier run says how large the repository is.
const defaultExpectedFiles = 5000
