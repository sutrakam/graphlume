package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/observe"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/power"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/watch"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

func newWatchCmd(g *Global) *cobra.Command {
	var (
		debounce time.Duration
		all      bool
		maxRepos int
		debugMem bool
		workers  int
		memLimit string
	)

	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Keep the index current as files change",
		Long: `Watches the repository and updates the index incrementally as you edit.

Runs until interrupted. Editors produce bursts of filesystem events for a
single save, so changes are debounced and coalesced before any reparsing
happens.

It holds one watch per directory and none per file. On Linux and Windows the
kernel reports every change through those. On macOS the kernel reports a file
created, deleted or renamed, which is how most editors save, at once; a file
rewritten in place is found by a sweep of file sizes and times every two
seconds or so (longer on a tree that takes long to sweep), so such an edit can
take that long to be noticed.

The index stays queryable throughout: each file is updated in its own
transaction, so an agent querying concurrently always sees a file either
entirely before or entirely after a change.

One watcher per repository: a second 'watch' (or a 'serve --watch') on a
repository already watched leaves it to the first. Git hooks installed by
'init --all' leave their update to a running watcher. During a rebase the
watcher waits for it to end and updates once.

--all watches every repository 'init' registered, from one process: the
--max most recently used (8 by default), following the registry as you
initialise or use others. Updates across them share the machine's background
slots, so a pull in ten repositories is applied a few at a time. The rest stay
current through their git hooks and an agent's edit check.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sweepAbandonedTemp()
			if err := validateMemoryFlags(workers, memLimit); err != nil {
				return err
			}
			defer registerProcess(g, "watch", "", "")()
			// Only the watch command: `serve --watch` runs the same loop
			// inside the server, which stays at normal priority.
			backgroundWatch(g.Log())
			g.watchWorkers = workers
			if memLimit != "" {
				// An explicit limit replaces the background default.
				limiter, err := newIndexMemoryLimit(memLimit, g.Log())
				if err != nil {
					return err
				}
				defer limiter.Restore()
			}
			if all {
				return watchAll(cmd.Context(), g, debounce, maxRepos, debugMem, cmd.OutOrStdout())
			}
			err := runWatch(cmd, g, debounce)
			if errors.Is(err, errAlreadyWatched) {
				return fmt.Errorf("%w; it keeps the index current, so there is nothing for this one to do", err)
			}
			return err
		},
	}

	addMemoryFlags(cmd, &workers, &memLimit)
	cmd.Flags().DurationVar(&debounce, "debounce", 300*time.Millisecond,
		"quiet period before reacting to a burst of edits")
	cmd.Flags().BoolVar(&all, "all", false, "watch every repository registered by init (~/.graphlume/registry.json) from this one process, the most recently used first")
	cmd.Flags().BoolVar(&debugMem, "debug-mem", false, "with --all, print each repository's heap before and after it releases its idle writer")
	_ = cmd.Flags().MarkHidden("debug-mem")
	cmd.Flags().IntVar(&maxRepos, "max", watchAllDefaultMax, "with --all, how many repositories to watch at once (a registry entry with watch_policy: always is watched beyond it, and watch_policy: disabled keeps one out)")
	addWorkspaceFlag(cmd, g)
	cmd.AddCommand(newWatchStopCmd(g))
	return cmd
}

func runWatch(cmd *cobra.Command, g *Global, debounce time.Duration) error {
	return watchLoop(cmd.Context(), g, debounce, cmd.OutOrStdout(), cmd.ErrOrStderr())
}

// watchLoop is the watch command's body, also run inside `serve --watch`.
// out receives what a person at a terminal reads and errOut the start-up
// progress; serve passes io.Discard for both, because on stdio its stdout is
// the MCP transport and any stray byte there corrupts the protocol.
func watchLoop(ctx context.Context, g *Global, debounce time.Duration, out, errOut io.Writer) error {
	return watchLoopOpts(ctx, g, debounce, out, errOut, watchOpts{})
}

// watchOpts tunes one watchLoop. The zero value is the plain `watch`.
type watchOpts struct {
	// repo is the repo label of the watcher's metrics. Empty: the base name
	// of the project root, as the tool server of one project labels its
	// calls.
	repo string
	// idle, when positive, is how long a repository may see no change before
	// its writer connection and walker caches are let go; the next change
	// opens them again. `watch --all` sets it so a dozen quiet repositories
	// do not each hold a connection and a parsed ignore tree.
	idle time.Duration
	// onHold is told "released" and "reopened" as the held state changes.
	onHold func(event string)
	// memLine, when set, receives one line of memory use after each release,
	// for `--debug-mem`.
	memLine func(heapBefore, heapAfter uint64)
	// onReleased, when set, is given the connection just closed and whether
	// the ignore rules are still held, after each release. A test seam.
	onReleased func(closed *sql.DB, ignoreHeld bool)
	// writeFault, when set, is called before each update and its error
	// returned as the update's: a test seam for write failures such as a
	// full disk.
	writeFault func() error
	// freeBytes, when set, replaces the free-space reading of the index's
	// volume. A test seam.
	freeBytes func(dir string) (uint64, error)
	// power, when set, replaces the machine's battery and thermal reading
	// that watch.max_defer consults: a test seam.
	power power.Source
	// clock, when set, replaces the real clock for watch.max_defer.
	clock watch.Clock
}

// systemPower reads this machine's battery and thermal state for
// watch.max_defer. The tests replace it for the whole binary: a test must not
// read the state of the machine it runs on, or a laptop on low battery defers
// the refresh the test waits for.
var systemPower = power.System

// diskFullResumeBytes is the free space on the index's volume at which a
// watcher paused by a full disk resumes: room for a slice's WAL and pages,
// not just the one write that failed.
const diskFullResumeBytes = 64 << 20

// lazyIgnore answers the watcher's ignore questions from a walker it builds on
// demand and can drop. The watcher lives for the whole run, so a predicate
// taken straight from the refresh walker would keep that walker's ignore tree
// and caches alive after release; this one holds nothing while idle and
// rebuilds on the next event.
type lazyIgnore struct {
	mu   sync.Mutex
	cfg  config.Config
	root string
	pred func(string, bool) bool
}

func (l *lazyIgnore) ignore(rel string, isDir bool) bool {
	l.mu.Lock()
	if l.pred == nil {
		w, err := fs.NewWalker(l.root, l.cfg)
		if err != nil {
			l.mu.Unlock()
			return false
		}
		l.pred = w.IgnorePredicate()
	}
	p := l.pred
	l.mu.Unlock()
	return p(rel, isDir)
}

func (l *lazyIgnore) drop() {
	l.mu.Lock()
	l.pred = nil
	l.mu.Unlock()
}

func (l *lazyIgnore) held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pred != nil
}

func watchLoopOpts(ctx context.Context, g *Global, debounce time.Duration, out, errOut io.Writer, opts watchOpts) error {
	cfg := g.Config()
	log := g.Log()
	metricsRepo := opts.repo
	if metricsRepo == "" && cfg.RepoRoot != "" {
		metricsRepo = filepath.Base(cfg.RepoRoot)
	}
	if metricsRepo == "" {
		metricsRepo = "default"
	}

	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return errNoIndex(dbPath)
	}
	observe.Serve().SnapshotInto(filepath.Dir(dbPath))
	defer observe.Serve().StopSnapshot(filepath.Dir(dbPath))

	// One watcher per index: a second `watch`, or a `serve --watch` beside a
	// running watcher, leaves the work to the first.
	lease, err := acquireWatchLease(filepath.Dir(dbPath))
	if err != nil {
		return err
	}
	defer func() { _ = lease.Unlock() }()

	lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
	// wg is how every watcher pass updates the index: the user's config
	// (incremental engine, Go types scope, fair lock), the index beside this
	// repository, and a large change applied in slices that let go of the
	// lock between them, as a hook's auto-index does. No external compiler is
	// started from a watcher; resolve and enrich run those.
	watchWorkers := g.watchWorkers
	if watchWorkers == 0 {
		watchWorkers = autoIndexWorkers()
	}
	wg := g.cloneForBackground(watchWorkers, true)
	wg.refreshBatch, wg.refreshBudget, wg.refreshResolveCap = autoIndexBatch, autoIndexBudget, autoIndexResolveCap
	// A change too large to apply in place (pipeline.ErrBulkChange: at least
	// bulkRebuildMin files and one in bulkRebuildShare of the index) is
	// rebuilt instead, as `graphlume index` does.
	wg.bulkRebuild = true
	// healLog says what a self-heal did, or why it did not, where a person
	// running the watcher sees it.
	healLog := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Warn(msg)
		if !g.JSON && !g.Quiet {
			_, _ = fmt.Fprintf(errOut, "%s %s\n", time.Now().Format("15:04:05"), msg)
		}
	}

	db, err := openForBuild(ctx, g, dbPath)
	if err != nil && store.IsCorrupt(err) {
		// No one is at a terminal to run init for a background watcher: a
		// damaged index is set aside and rebuilt, once a day at most.
		if healed, herr := rebuildDamagedIndex(ctx, wg, dbPath, lockPath, err, healLog); herr != nil {
			return herr
		} else if healed {
			db, err = openForBuild(ctx, g, dbPath)
		}
	}
	if err != nil {
		return err
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()
	if err := reRedactOnOpen(ctx, g, db); err != nil {
		return err
	}
	// Another graphlume may migrate or rebuild this index while the watcher
	// runs. The guard notices before each slice, and the watcher stops
	// instead of writing tables it no longer understands.
	guard, err := newSchemaGuard(ctx, db.DB)
	if err != nil {
		return err
	}
	// stopOnSchema is non-nil when err says the index moved under the
	// watcher; that error ends this watcher (only this repository's, under
	// watch --all).
	stopOnSchema := func(err error) error {
		if moved := schemaMoved(err); moved != nil {
			log.Error(moved.Error())
			return moved
		}
		return nil
	}

	reg := registry.New(db)
	current, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			return fmt.Errorf("no committed index — run 'graphlume index' first")
		}
		return fmt.Errorf("read current index revision: %w", err)
	}

	walker, err := fs.NewWalker(cfg.RepoRoot, cfg)
	if err != nil {
		return fmt.Errorf("prepare discovery: %w", err)
	}

	// release lets go of the writer connection and the walker's caches while
	// the repository is quiet; reopen brings them back before the next
	// update. The filesystem watcher itself stays, so no event is missed.
	ign := &lazyIgnore{cfg: cfg, root: cfg.RepoRoot}
	release := func() {
		if db == nil {
			return
		}
		closed := db.DB
		ign.drop()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_ = db.Close()
		db, guard, reg, walker = nil, nil, nil, nil
		runtime.GC()
		debug.FreeOSMemory()
		runtime.ReadMemStats(&after)
		if opts.onHold != nil {
			opts.onHold("released")
		}
		if opts.memLine != nil {
			opts.memLine(before.HeapInuse, after.HeapInuse)
		}
		if opts.onReleased != nil {
			opts.onReleased(closed, ign.held())
		}
	}
	reopen := func() error {
		if db != nil {
			return nil
		}
		ndb, err := openForBuild(ctx, g, dbPath)
		if err != nil {
			return err
		}
		nguard, err := newSchemaGuard(ctx, ndb.DB)
		if err != nil {
			_ = ndb.Close()
			return err
		}
		nwalker, err := fs.NewWalker(cfg.RepoRoot, cfg)
		if err != nil {
			_ = ndb.Close()
			return fmt.Errorf("prepare discovery: %w", err)
		}
		db, guard, walker, reg = ndb, nguard, nwalker, registry.New(ndb)
		if opts.onHold != nil {
			opts.onHold("reopened")
		}
		return nil
	}
	lastActive := time.Now()

	// Watch first, reconcile second.
	//
	// The other order loses edits in the gap between the two:
	// the reconcile runs, then registering the tree takes 17
	// seconds to over a minute on a 7,100-file repository, and a file saved in
	// that time is neither in the reconcile that has already finished nor
	// seen by a watch that is not yet placed. Registering first means every
	// directory is covered from some moment during start-up, and the
	// reconcile that follows reads the tree as it is after all of them are.
	//
	// The context goes in so Ctrl-C during start-up stops it between two
	// directories instead of after the last one, and progress is printed so
	// that a slow start says it is still starting.
	started := time.Now()
	progress := func(dirs int) {
		if !g.JSON && !g.Quiet {
			fmt.Fprintf(errOut, "watching %d directories...\n", dirs)
		}
	}
	w, err := watch.New(cfg.RepoRoot, watch.Options{
		Ignore:   ign.ignore,
		Debounce: debounce,
		Context:  ctx,
		Progress: progress,
		Notice: func(msg string) {
			if !g.JSON && !g.Quiet {
				fmt.Fprintln(errOut, msg)
			}
		},
		// Zero keeps watch.DefaultMaxWatchDirs; a user who has raised the OS
		// limit it guards raises this with freshness.max_watch_dirs.
		MaxWatchDirs: cfg.Freshness.MaxWatchDirs,
	})
	if err != nil {
		if ctx.Err() != nil {
			// Interrupted while starting. Nothing was changed, so there is
			// nothing to report beyond having stopped.
			if !g.JSON {
				_, _ = fmt.Fprintln(out, "\nStopped before watching began.")
			}
			return nil
		}
		return fmt.Errorf("start watcher: %w", err)
	}
	defer func() { _ = w.Close() }()

	// Drain errors in background so a long lockedRefresh or lock wait never blocks
	// the watcher loop when w.Errors() buffer fills.
	go func() {
		for err := range w.Errors() {
			log.Warn("watcher error", "error", err)
		}
	}()

	// Files change while the watcher is not running (a branch switch, a pull,
	// an editor save between sessions) and while it was starting. Starting
	// from a stale index would leave those edits invisible until the affected
	// file happened to be touched again.

	// update brings the index up to date with the tree: in slices, or by a
	// rebuild when the change is that large.
	runUpdate := func(why string) (pipeline.IncrementalStats, error) {
		lastActive = time.Now()
		if err := reopen(); err != nil {
			return pipeline.IncrementalStats{}, err
		}
		if opts.writeFault != nil {
			if err := opts.writeFault(); err != nil {
				return pipeline.IncrementalStats{}, err
			}
		}
		stats, err := lockedRefresh(ctx, lockPath, wg, reg, current, walker, cfg.RepoRoot, guard, db.DB)
		if err != nil && store.IsCorrupt(err) {
			// The writer is let go of before the file under it is moved.
			_ = db.Close()
			db, guard, reg, walker = nil, nil, nil, nil
			healed, herr := rebuildDamagedIndex(ctx, wg, dbPath, lockPath, err, healLog)
			if herr != nil || !healed {
				return pipeline.IncrementalStats{}, errors.Join(err, herr)
			}
			if err := reopen(); err != nil {
				return pipeline.IncrementalStats{}, err
			}
			if refreshed, curErr := reg.CurrentRun(ctx); curErr == nil {
				current = refreshed
			}
			return pipeline.IncrementalStats{}, nil
		}
		var bulk *pipeline.ErrBulkChange
		if !errors.As(err, &bulk) {
			return stats, err
		}
		start := time.Now()
		log.Info("large change; rebuilding the index", "why", why, "changed", bulk.Changed, "files", bulk.Files)
		err = bulkReindex(ctx, lockPath, watchLockWait, wg.Config().Freshness.Fair(), func() error {
			return rebuildAndResolve(ctx, wg)
		})
		if err != nil {
			return pipeline.IncrementalStats{}, err
		}
		if refreshed, curErr := reg.CurrentRun(ctx); curErr == nil {
			current = refreshed
			log.Info("index rebuilt", "symbols", current.SymbolsFound, "took", time.Since(start).Round(time.Millisecond))
		}
		return pipeline.IncrementalStats{Modified: int64(bulk.Changed)}, nil
	}
	outcome := watchOutcome{metaDir: filepath.Dir(dbPath)}
	update := func(why string) (pipeline.IncrementalStats, error) {
		start := time.Now()
		stats, err := runUpdate(why)
		if ctx.Err() == nil {
			outcome.note(start, time.Since(start), err)
		}
		return stats, err
	}
	// A full disk pauses the writer: retrying each edit fails the same way,
	// so the watcher says so once, notes that the index is behind
	// (reindex.pending), and resumes by itself once there is room again.
	freeBytes := opts.freeBytes
	if freeBytes == nil {
		freeBytes = freeDiskBytes
	}
	metaDir := filepath.Dir(dbPath)
	paused := false
	pauseIfFull := func(err error) bool {
		if !store.IsDiskFull(err) {
			return false
		}
		markPending(metaDir)
		if paused {
			return true
		}
		paused = true
		left := "unknown"
		if n, ferr := freeBytes(metaDir); ferr == nil {
			left = humanBytes(int64(min(n, uint64(1<<62))))
		}
		msg := fmt.Sprintf("the disk is full (%s free on the volume holding %s; %s); index updates are paused and resume by themselves once %s is free",
			left, metaDir, store.ClassDiskFull, humanBytes(diskFullResumeBytes))
		log.Error(msg, "error", err)
		if !g.JSON {
			_, _ = fmt.Fprintf(errOut, "%s %s\n", time.Now().Format("15:04:05"), msg)
		}
		return true
	}
	// resumeIfRoom ends a pause once the volume has room again; the pending
	// marker then brings the index up to date.
	resumeIfRoom := func() {
		if n, err := freeBytes(metaDir); err != nil || n < diskFullResumeBytes {
			return
		}
		paused = false
		msg := "disk space is free again; index updates resume"
		log.Info(msg)
		if !g.JSON {
			_, _ = fmt.Fprintf(errOut, "%s %s\n", time.Now().Format("15:04:05"), msg)
		}
	}

	stopCatchUp := busy(out, g, "Catching up on changes made while not watching")
	stats, err := update("catching up on changes made while not watching")
	stopCatchUp()
	if err != nil && pauseIfFull(err) {
		err = nil
	}
	if err != nil {
		if ctx.Err() != nil {
			if !g.JSON {
				_, _ = fmt.Fprintln(out, "\nStopped before watching began.")
			}
			return nil
		}
		if moved := stopOnSchema(err); moved != nil {
			return moved
		}
		return fmt.Errorf("initial reconcile: %w", err)
	} else if changed := stats.Added + stats.Modified + stats.Deleted; changed > 0 {
		log.Info("reconciled changes made while not watching",
			"added", stats.Added, "modified", stats.Modified, "deleted", stats.Deleted)
	}

	if !g.JSON {
		fmt.Fprintf(out,
			"Watching %s: %d directories (revision %d), ready in %s. Press Ctrl-C to stop.\n",
			cfg.ProjectName, w.WatchedDirs(), current.ID, time.Since(started).Round(10*time.Millisecond))
	}

	// say tells a person at a terminal that the index changed, one line per
	// update: diagnostics are logged at info, which is hidden by default, and
	// a watcher that never says anything reads as one that does nothing.
	say := func(line string) {
		if !g.JSON && !g.Quiet {
			_, _ = fmt.Fprintf(out, "%s %s\n", time.Now().Format("15:04:05"), line)
		}
	}

	var stoppedPrinted bool
	printStopped := func() {
		if !g.JSON && !stoppedPrinted {
			stoppedPrinted = true
			_, _ = fmt.Fprintln(out, "\nStopped.")
		}
	}
	defer func() {
		if ctx.Err() != nil {
			printStopped()
		}
	}()

	// On low battery or under thermal pressure a refresh waits, at most
	// watch.max_defer; the edits are noted in reindex.pending meanwhile, and
	// the ticker brings the index up to date when the wait ends.
	psrc := systemPower()
	if opts.power != nil {
		psrc = opts.power
	}
	deferral := &watch.Deferral{Source: psrc, Clock: opts.clock, Max: cfg.Watch.MaxDeferDuration()}
	deferNoted := false
	// held reports whether the refresh waits now, saying why once per wait.
	held := func() bool {
		hold, why, until := deferral.Hold()
		if !hold {
			deferNoted = false
			return false
		}
		markPending(metaDir)
		if !deferNoted {
			deferNoted = true
			msg := fmt.Sprintf("index refresh deferred: %s; it runs by %s at the latest (watch.max_defer)", why, until.Format("15:04:05"))
			log.Info(msg)
			say(msg)
		}
		return true
	}

	pendingPath := filepath.Join(filepath.Dir(lockPath), "reindex.pending")
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// SIGINT/SIGTERM. Nothing to flush: every incremental pass has
			// already committed per file, so stopping here cannot lose or
			// corrupt work.
			printStopped()
			return nil

		case <-ticker.C:
			if opts.idle > 0 && db != nil && time.Since(lastActive) >= opts.idle {
				release()
			}
			if paused {
				resumeIfRoom()
				if paused {
					continue
				}
			}
			if outcome.retryDue(time.Now()) {
				// The edits of a failed update are not in the index, and no
				// further edit need ever come.
				markPending(metaDir)
			}
			if _, opInProgress := git.OperationInProgress(cfg.RepoRoot); !opInProgress {
				if _, err := os.Stat(pendingPath); err == nil && !held() {
					deferral.Done()
					stats, err := update("a git hook or rebase left reindex.pending")
					if moved := stopOnSchema(err); moved != nil {
						return moved
					}
					if pauseIfFull(err) {
						continue
					}
					if err != nil && !errors.Is(err, fs.ErrLocked) && ctx.Err() == nil {
						// Tried again when outcome says so, not every second.
						_ = os.Remove(pendingPath)
						log.Error("index update failed; it is tried again by itself", "error", err)
					}
					if err == nil {
						_ = os.Remove(pendingPath)
						changed := stats.Added + stats.Modified + stats.Deleted
						if changed > 0 {
							log.Info("index updated from pending reindex trigger",
								"added", stats.Added,
								"modified", stats.Modified,
								"deleted", stats.Deleted,
								"symbols", stats.Symbols)
							say(fmt.Sprintf("updated %d %s after a commit, merge, branch switch or rebase", changed, plural(int(changed), "file", "files")))
						}
					}
				}
			}

		case batch, ok := <-w.Changes():
			if !ok {
				if ctx.Err() != nil {
					printStopped()
				}
				return nil
			}
			if len(batch) == 0 {
				continue
			}
			lastActive = time.Now()
			if paused {
				// Nothing can be written; the edits are picked up from
				// reindex.pending when the pause ends.
				markPending(metaDir)
				continue
			}
			if _, ok := git.OperationInProgress(cfg.RepoRoot); ok {
				// A git operation walks the work tree through intermediate
				// commits or conflict states. Note that something changed and
				// update once it ends: the ticker reads reindex.pending.
				markPending(filepath.Dir(dbPath))
				continue
			}
			if held() {
				continue
			}
			deferral.Done()
			start := time.Now()

			// Re-diff rather than trusting the event batch. Events say a path
			// was touched, not that its content differs — editors rewrite
			// files unchanged, and formatters run on save. Hashing keeps the
			// no-op case cheap and, more importantly, correct.
			stats, err := update("files changed")
			if errors.Is(err, fs.ErrLocked) {
				// A hook's pass held the index for longer than the wait. The
				// next batch, or the server's own check, picks these edits up:
				// both compare the whole tree, not this batch.
				log.Warn("another index update held the lock; these edits will be picked up next", "events", len(batch))
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					printStopped()
					return nil
				}
				if moved := stopOnSchema(err); moved != nil {
					return moved
				}
				if pauseIfFull(err) {
					continue
				}
				log.Error("incremental update failed; index left unchanged", "error", err)
				continue
			}

			changed := stats.Added + stats.Modified + stats.Deleted
			if changed == 0 {
				// Touched but semantically identical. Common enough that
				// logging it at info would be noise.
				log.Debug("filesystem events produced no content change", "events", len(batch))
				continue
			}
			observe.Serve().WatchUpdate(metricsRepo, time.Since(start))
			log.Info("index updated",
				"added", stats.Added,
				"modified", stats.Modified,
				"deleted", stats.Deleted,
				"symbols", stats.Symbols,
				"took", time.Since(start).Round(time.Millisecond))
			say(fmt.Sprintf("updated %d %s (%d added, %d modified, %d deleted) in %s",
				changed, plural(int(changed), "file", "files"), stats.Added, stats.Modified, stats.Deleted,
				time.Since(start).Round(time.Millisecond)))
		}
	}
}

// rebuildDamagedIndex sets a damaged index aside and builds a new one, under
// the index's write lock, when selfHealIndex allows it. It reports whether it
// did; cause is the error that showed the damage.
func rebuildDamagedIndex(ctx context.Context, g *Global, dbPath, lockPath string, cause error, logf func(string, ...any)) (bool, error) {
	healed := false
	err := bulkReindex(ctx, lockPath, watchLockWait, g.Config().Freshness.Fair(), func() error {
		if selfHealIndex(ctx, g, dbPath, cause, time.Now(), logf) == "" {
			return nil
		}
		healed = true
		return rebuildAndResolve(ctx, g)
	})
	return healed, err
}

// rebuildAndResolve is a watcher's full rebuild, under the index lock its
// caller holds: the index pass and then the resolve pass `graphlume index`
// runs after its own rebuild. A rebuild alone publishes a revision whose
// references are all unbound, with no edge a compiler proved, and the
// one-file updates that follow only bind what they touch. Nothing is printed:
// under `serve --watch` stdout is the MCP transport.
func rebuildAndResolve(ctx context.Context, g *Global) error {
	reCmd := &cobra.Command{}
	reCmd.SetContext(ctx)
	reCmd.SetOut(io.Discard)
	reCmd.SetErr(io.Discard)
	if err := runIndex(reCmd, g, 0, false, "", nil); err != nil {
		return err
	}
	return resolveAfterRebuild(withIndexLockHeld(ctx), reCmd, g)
}

// bulkReindex runs a full index pass under the index's write lock. Without
// the lock the pass would race a git hook's or the server's writer, and
// would reclaim "abandoned" runs that may belong to a live writer. It
// returns fs.ErrLocked when another writer holds the lock past wait.
func bulkReindex(ctx context.Context, lockPath string, wait time.Duration, fair bool, run func() error) error {
	slot, err := acquireBackgroundSlot(ctx, wait) // before the lock: see governor.go
	if err != nil {
		return err
	}
	defer slot.Release()
	lock, err := acquireIndexLock(ctx, lockPath, prioBackground, wait, fair)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	return run()
}

// watchLockWait is how long a watcher pass waits for another writer (a git
// hook's background pass, a server's edit check) to finish with the index.
const watchLockWait = 2 * time.Minute

// watchMaxSlices bounds the slices one watcher pass runs to drain a large
// change; what is left is picked up by the next batch, which compares the
// whole tree.
const watchMaxSlices = maxAutoIndexSlices

// lockedRefresh is refreshIndex under the index's write lock, the one git
// hooks and the server's edit check take, so the three never write at once.
//
// A large change is applied in slices of autoIndexBatch files and at most
// autoIndexBudget each. The lock is released between slices, so an agent's
// edit check, a hook or enrichment waiting for it gets in instead of timing
// out behind one unbounded pass. The machine-wide background slot is held
// across the slices.
func lockedRefresh(ctx context.Context, lockPath string, g *Global, reg *registry.Registry, current *model.IndexRun,
	walker *fs.Walker, root string, guard *schemaGuard, gdb *sql.DB) (pipeline.IncrementalStats, error) {
	slot, err := acquireBackgroundSlot(ctx, watchLockWait) // before the lock: see governor.go
	if err != nil {
		return pipeline.IncrementalStats{}, err
	}
	defer slot.Release()

	remaining := g.refreshRemaining
	if remaining == nil {
		remaining = new(atomic.Int64)
		g.refreshRemaining = remaining
	}
	fair := g.Config().Freshness.Fair()
	var total pipeline.IncrementalStats
	for slice := 0; slice < watchMaxSlices; slice++ {
		remaining.Store(0)
		stats, err := refreshSlice(ctx, lockPath, fair, g, reg, current, walker, root, guard, gdb)
		total.Added += stats.Added
		total.Modified += stats.Modified
		total.Deleted += stats.Deleted
		total.Symbols = stats.Symbols
		total.Remaining = stats.Remaining
		if err != nil {
			return total, err
		}
		if remaining.Load() == 0 {
			_ = os.Remove(filepath.Join(filepath.Dir(lockPath), "reindex.pending"))
			return total, nil
		}
	}
	return total, nil
}

// refreshSlice is one slice of lockedRefresh, under the lock. The schema
// guard (nil skips it) is checked first, under the lock, so a migration by
// another graphlume stops the slice before it writes anything.
func refreshSlice(ctx context.Context, lockPath string, fair bool, g *Global, reg *registry.Registry, current *model.IndexRun,
	walker *fs.Walker, root string, guard *schemaGuard, gdb *sql.DB) (pipeline.IncrementalStats, error) {
	lock, err := acquireIndexLock(ctx, lockPath, prioBackground, watchLockWait, fair)
	if err != nil {
		return pipeline.IncrementalStats{}, err
	}
	defer func() { _ = lock.Unlock() }()
	if err := guard.check(ctx, gdb); err != nil {
		return pipeline.IncrementalStats{}, err
	}

	// Re-read current run under the lock: an external 'graphlume index' may have
	// committed a new run and retired the previous one while we were watching.
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) && current != nil {
			run = current
		} else {
			return pipeline.IncrementalStats{}, fmt.Errorf("read current index revision: %w", err)
		}
	}
	compact := g.compactPolicy()
	stats, reclaimed, err := refreshIndex(ctx, reg, run, walker, root, false, compact, g.semanticRuntime(), g)
	if reclaimed > 0 && compact.log != nil {
		compact.log.Info("reclaimed free space in the index", "size", humanBytes(reclaimed))
	}
	return stats, err
}
