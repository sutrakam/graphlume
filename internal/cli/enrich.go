package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/store"
)

// Background compiler enrichment.
//
// On a large repository the compiler indexers take most of resolve's time
// (about 11 of 18 minutes on a 22,000-file monorepo), and nothing in the graph
// waits for them: tree-sitter and heuristic resolution already answer, at
// lower confidence. At a terminal, resolve therefore finishes once that graph
// is ready and leaves the indexers to `graphlume enrich`, a detached process
// that runs them with no lock held and writes what they proved under the
// index lock only while it imports. Everywhere a background process would be
// killed or unwatched (CI, a container, no terminal, a network file system,
// --foreground, GRAPHLUME_ENRICH=foreground), resolve runs them itself as
// before.

const (
	enrichLockName = "enrich.lock"
	enrichRerun    = "rerun"
	// enrichPasses bounds how often one enrichment re-runs projects whose
	// files kept changing while it ran.
	enrichPasses = 3
	// enrichRelaunches bounds how often an enricher takes its lock again, once
	// it has let go, for a rerun request it has not answered.
	enrichRelaunches = 2
	// enrichSlotWait is how long a detached enrichment waits for a
	// machine-wide background slot before it gives up and stops.
	enrichSlotWait = 30 * time.Minute
)

// enrichLockRetries is how many times importing waits indexLockWait for the
// index lock before giving up for this pass; a var for tests.
//
// Sixty waits of thirty seconds is the half hour a detached enrichment also
// waits for a background slot. The import follows indexer runs that took
// minutes, and what it waits behind is usually the index of the same
// repository: four waits (two minutes) gave up behind any cold index of a
// large one, and the proof stayed unimported, the graph heuristic, until
// someone ran resolve again. A holder that dies lets go of the lock, and a
// stop or Ctrl-C ends the wait at once.
var enrichLockRetries = 60

// enrichBeforeUnlock, when set, runs after each enrichment and before
// enrich.lock is let go; a test seam.
var enrichBeforeUnlock func()

// backgroundEnrichment decides whether resolve leaves the compiler indexers
// to a background process.
func backgroundEnrichment(g *Global, foreground bool) bool {
	// A temporary checkout (--at) is removed once it is indexed; a process
	// left behind would work on a tree that is gone.
	if g.ephemeral {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GRAPHLUME_ENRICH"))) {
	case "foreground":
		return false
	case "background":
		return !foreground && !inCIOrContainer() && !onNetworkFS(g)
	}
	if foreground || g.JSON || g.Config().Enrichment == config.EnrichmentForeground {
		return false
	}
	return setupInteractive() && !inCIOrContainer() && !onNetworkFS(g)
}

// inCIOrContainer is true in CI and in a container, where nobody is left at
// the terminal to wait for a background process. A variable so this package's
// tests can take the interactive path wherever they run (a CI runner sets CI,
// a container has /.dockerenv).
var inCIOrContainer = func() bool {
	if os.Getenv("CI") != "" || os.Getenv("GRAPHLUME_IN_CONTAINER") != "" {
		return true
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

func onNetworkFS(g *Global) bool {
	_, net := store.NetworkFileSystem(filepath.Dir(g.DBPath()))
	return net
}

func newEnrichCmd(g *Global) *cobra.Command {
	var allowBuild, detached bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "enrich",
		Short: "Run the compiler indexers and add what they prove to the index",
		Long: `Runs the compiler indexers installed for this repository and writes what
they prove into the index, raising edges to exact.

resolve starts this in the background at a terminal, once the graph is usable;
you rarely run it yourself. The indexers run with no lock held, so watch, git
hooks and agent edits keep the index current meanwhile; a file changed while
its indexer ran is left out and its project runs again.

  graphlume enrich status   what is running, what finished, what failed
  graphlume enrich wait     wait for it to finish (scripts, CI checks)
  graphlume enrich stop     stop it; what it already wrote stays`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := enrichOptions{AllowBuild: allowBuild, Detached: detached, Timeout: timeout}
			if !g.JSON {
				return runEnrich(cmd.Context(), g, cmd.OutOrStdout(), opts)
			}
			// Under --json the run's text goes nowhere, and one document
			// says how it went: what `enrich status --json` says, with
			// whether another enrichment was already running.
			already, err := enrichRun(cmd.Context(), g, io.Discard, opts)
			if err != nil {
				return err
			}
			s, ok := enrich.Load(filepath.Dir(g.DBPath()))
			doc := enrichStatusDoc(s, ok)
			doc["already_running"] = already
			doc["summary"] = enrichSummary(s, ok)
			return emitJSON(cmd.OutOrStdout(), doc)
		},
	}
	cmd.Flags().BoolVar(&allowBuild, "allow-repo-build", false, "let indexers that run the repository's own build run (see resolve --allow-repo-build)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "bound on each indexer subprocess (default 10m)")
	cmd.Flags().BoolVar(&detached, "detached", false, "")
	_ = cmd.Flags().MarkHidden("detached")
	cmd.AddCommand(newEnrichStatusCmd(g), newEnrichWaitCmd(g), newEnrichStopCmd(g))
	return cmd
}

type enrichOptions struct {
	AllowBuild bool
	Detached   bool
	Timeout    time.Duration
}

// enrichRecorder keeps the state file current from the indexers' callbacks
// and a heartbeat. Saves are serialised; a failed save is logged, never fatal.
type enrichRecorder struct {
	dir string
	mu  sync.Mutex
	s   enrich.State
	log func(string, ...any)
}

func (r *enrichRecorder) update(f func(*enrich.State)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(&r.s)
	r.s.Heartbeat = enrich.Now().Unix()
	if err := enrich.Save(r.dir, r.s); err != nil {
		r.log("could not record enrichment state", "error", err)
	}
}

func (r *enrichRecorder) step(project, ix string, f func(*enrich.Step)) {
	r.update(func(s *enrich.State) {
		for i := range s.Steps {
			if s.Steps[i].Project == project && s.Steps[i].Indexer == ix {
				f(&s.Steps[i])
				return
			}
		}
		st := enrich.Step{Project: project, Indexer: ix}
		f(&st)
		s.Steps = append(s.Steps, st)
	})
}

func runEnrich(ctx stdctx.Context, g *Global, out io.Writer, opts enrichOptions) error {
	_, err := enrichRun(ctx, g, out, opts)
	return err
}

// enrichRun is runEnrich, also reporting whether another enricher was
// already running, in which case this one asked it to run again and left.
func enrichRun(ctx stdctx.Context, g *Global, out io.Writer, opts enrichOptions) (alreadyRunning bool, err error) {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return false, errNoIndex(dbPath)
	}
	indexDir := filepath.Dir(dbPath)
	if err := os.MkdirAll(enrich.Dir(indexDir), 0o700); err != nil {
		return false, err
	}
	lockPath := filepath.Join(enrich.Dir(indexDir), enrichLockName)
	rerunPath := filepath.Join(enrich.Dir(indexDir), enrichRerun)
	lock, err := fs.TryLock(lockPath)
	if errors.Is(err, fs.ErrLocked) {
		// One enricher at a time. It re-plans before it finishes, so asking
		// again is enough.
		_ = safefile.WriteNoFollow(rerunPath, nil, 0o600)
		// Unless it looked for the request and let go between the TryLock
		// and the write: then the lock is free now, and this one answers
		// the request itself. A holder that lets go after this TryLock sees
		// the request when it looks after letting go (below).
		lock, err = fs.TryLock(lockPath)
		if errors.Is(err, fs.ErrLocked) {
			pid := "unknown"
			if s, ok := enrich.Load(indexDir); ok {
				pid = fmt.Sprint(s.PID)
			}
			_, _ = fmt.Fprintf(out, "Compiler enrichment is already running (pid %s); it runs again for the latest changes before it finishes.\n", pid)
			return true, nil
		}
	}
	if err != nil {
		return false, err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	for relaunch := 0; ; relaunch++ {
		finished, err := enrichLocked(ctx, g, out, opts, dbPath)
		if enrichBeforeUnlock != nil {
			enrichBeforeUnlock()
		}
		_ = lock.Unlock()
		if err != nil || !finished || ctx.Err() != nil || relaunch >= enrichRelaunches {
			return false, err
		}
		// A request that came after the last pass looked (its newcomer found
		// the lock held and left), or one the pass cap left over, would
		// otherwise wait for the next resolve: take the lock again for it.
		if _, serr := os.Stat(rerunPath); serr != nil {
			return false, nil
		}
		lock, err = fs.TryLock(lockPath)
		if errors.Is(err, fs.ErrLocked) {
			return false, nil // another enricher took over, request and all
		}
		if err != nil {
			return false, err
		}
	}
}

// enrichLocked is one enrichment, run while enrich.lock is held. finished
// is whether it ran to the end, the only case that looks for a rerun request
// after letting go: one that stopped (slots busy, interrupted) or failed
// leaves the request for the next resolve, as before.
func enrichLocked(ctx stdctx.Context, g *Global, out io.Writer, opts enrichOptions, dbPath string) (finished bool, err error) {
	indexDir := filepath.Dir(dbPath)
	defer registerProcess(g, "enrich", "", "")()
	if opts.Detached {
		lowerPriority()
	}

	exe, _ := os.Executable()
	rec := &enrichRecorder{dir: indexDir, log: func(m string, kv ...any) { g.Log().Warn(m, kv...) }}
	now := enrich.Now().Unix()
	// How the enrichment this one replaces ended, before its state is
	// overwritten: `enrich wait` on that one reads it here (enrich_status.go).
	var prev *enrich.Previous
	if p, ok := enrich.Load(indexDir); ok && p.PID > 0 {
		prev = p.AsPrevious()
	}
	rec.update(func(s *enrich.State) {
		*s = enrich.State{PID: os.Getpid(), Executable: exe, BinaryVersion: Version, Started: now, Phase: enrich.PhaseRunning, Previous: prev}
	})

	// Heartbeat: a live enricher whose indexer runs for minutes still says so.
	beatStop := make(chan struct{})
	beatDone := make(chan struct{})
	go func() {
		defer close(beatDone)
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-beatStop:
				return
			case <-t.C:
				rec.update(func(*enrich.State) {})
			}
		}
	}()
	defer func() { close(beatStop); <-beatDone }()

	finish := func(phase enrich.Phase, msg string) {
		rec.update(func(s *enrich.State) {
			s.Phase, s.Error, s.Finished = phase, msg, enrich.Now().Unix()
		})
	}

	// A detached enrichment is background work: it takes one of the machine's
	// slots, before any reindex.lock (see governor.go). A person's own
	// `graphlume enrich` is not governed: they are waiting for it.
	if opts.Detached {
		slot, err := acquireBackgroundSlot(ctx, enrichSlotWait)
		if err != nil {
			if errors.Is(err, fs.ErrLocked) {
				finish(enrich.PhaseStopped, "all background slots busy")
				return false, nil
			}
			finish(enrich.PhaseFailed, err.Error())
			return false, err
		}
		defer slot.Release()
		defer pruneCompilerCaches(g)
	}

	db, err := openWritable(ctx, g, dbPath)
	if err != nil {
		finish(enrich.PhaseFailed, err.Error())
		return false, err
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	cfg := g.Config()
	if cfg.Accuracy == config.AccuracyFast {
		finish(enrich.PhaseDone, "")
		return false, nil
	}

	for pass := 1; pass <= enrichPasses; pass++ {
		_ = os.Remove(filepath.Join(enrich.Dir(indexDir), enrichRerun))
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			finish(enrich.PhaseFailed, err.Error())
			return false, err
		}
		rec.update(func(s *enrich.State) { s.BaseRun = run.ID; s.Phase = enrich.PhaseRunning })
		traced := newTraceSteps()
		// A person running `graphlume enrich` at a terminal sees the runs
		// as resolve shows them; the detached enricher only writes state.
		var progress *compilerProgress
		if !opts.Detached && !g.Quiet && !g.JSON && colorSupported(out) {
			progress = newCompilerProgress(NewUI(out))
		}
		outcome := pipeline.RunCompilerIndexers(ctx, reg, run.ID, pipeline.CompilerIndexOptions{
			Root: cfg.RepoRoot, Config: cfg, Logger: g.Log(), AllowRepoBuild: opts.AllowBuild,
			Timeout: opts.Timeout,
			OnStepStart: func(step indexer.Step, _, total int) {
				traced.started(step)
				if progress != nil {
					progress.started(step, total)
				}
				rec.step(step.Project.Dir, string(step.Indexer), func(st *enrich.Step) {
					st.Status, st.Started, st.Finished, st.Code, st.Detail = "running", enrich.Now().Unix(), 0, "", ""
				})
			},
			OnStepDone: func(step indexer.Step, _, total int, d time.Duration, cached bool, err error) {
				traced.finished(step)
				switch {
				case progress == nil:
				case cached:
					progress.reused(step)
				default:
					progress.finished(step, total, d, err)
				}
				rec.step(step.Project.Dir, string(step.Indexer), func(st *enrich.Step) {
					st.Finished = enrich.Now().Unix()
					switch {
					case cached:
						st.Status = "reused"
					case err != nil:
						st.Status, st.Detail = "failed", firstLine(err.Error())
						st.Code = pipeline.StepCode(st.Detail)
					default:
						st.Status = "done"
					}
				})
			},
			BeforeImport: func(ctx stdctx.Context) (int64, func(), error) {
				rec.update(func(s *enrich.State) { s.Phase = enrich.PhaseImporting })
				traced.nextPhase("import what the indexers proved")
				unlock, err := lockIndexRetrying(ctx, dbPath, g.Config().Freshness.Fair())
				if err != nil {
					return 0, nil, err
				}
				cur, err := reg.CurrentRun(ctx)
				if err != nil {
					unlock()
					return 0, nil, err
				}
				return cur.ID, unlock, nil
			},
			ShouldYield: func() bool {
				return indexLockWaiters(filepath.Join(filepath.Dir(dbPath), "reindex.lock"), g.Config().Freshness.Fair())
			},
			OnPhase: func(what string) {
				if progress != nil {
					progress.phaseStarted(what)
				}
			},
		})
		traced.close()
		if progress != nil {
			progress.stop()
		}
		for _, cs := range outcome.Steps {
			if cs.Ran || cs.Reused {
				rec.step(cs.Dir, cs.Indexer, func(st *enrich.Step) {
					st.Documents = cs.Import.Ingest.DocumentsMatched
					st.PeakRSS = cs.PeakRSS
					st.ImportMS = cs.ImportTime.Milliseconds()
					st.Language = cs.Language
					st.SymbolsMatched = cs.Import.SymbolsMatched
					st.SymbolsUnmatched = cs.Import.SymbolsUnmatched
					st.RelationsUnresolved = cs.Import.RelationsUnresolved
					st.EdgesWritten = cs.Import.Edges.Inserted + cs.Import.Edges.Upgraded
					if why := cs.Degraded(); why != "" && (st.Status == "done" || st.Status == "reused") {
						st.Status, st.Code, st.Detail = "degraded", "low_match", why
					}
				})
			}
			if cs.Skipped != "" {
				code := pipeline.StepCode(cs.Skipped)
				rec.step(cs.Dir, cs.Indexer, func(st *enrich.Step) {
					if st.Status == "" || st.Status == "queued" || st.Status == "done" {
						st.Status = "skipped"
					}
					st.Code, st.Detail = code, cs.Skipped
					st.Diagnostic = cs.Diagnostic
				})
			}
		}
		if ctx.Err() != nil {
			finish(enrich.PhaseStopped, "stopped")
			return false, nil
		}
		if outcome.Err != nil {
			finish(enrich.PhaseFailed, outcome.Err.Error())
			return false, outcome.Err
		}
		if err := refreshFiguresLocked(ctx, reg, dbPath, outcome.ImportedInto); err != nil {
			g.Log().Warn("could not refresh the stored figures after enrichment", "error", err)
		}
		rec.update(func(s *enrich.State) { s.Changed = len(outcome.Changed) })
		_, rerun := os.Stat(filepath.Join(enrich.Dir(indexDir), enrichRerun))
		if len(outcome.Changed) == 0 && rerun != nil {
			break
		}
		// Files changed while the indexers ran, or another resolve asked:
		// let the edits settle, then run the projects again. Their cache keys
		// moved, so only they re-run.
		select {
		case <-ctx.Done():
			finish(enrich.PhaseStopped, "stopped")
			return false, nil
		case <-time.After(5 * time.Second):
		}
	}
	finish(enrich.PhaseDone, "")
	return true, nil
}

// lockIndexRetrying takes the index lock for an import, waiting behind other
// writers (watch, hooks, an incremental index) a few times before giving up.
// Every attempt is logged to enrich.log (enrich_lockwait.go).
func lockIndexRetrying(ctx stdctx.Context, dbPath string, fair bool) (func(), error) {
	var lastErr error
	retries := enrichRetries()
	for i := 0; i < retries; i++ {
		began := time.Now()
		unlock, err := lockIndexFair(ctx, dbPath, fair)
		if err == nil {
			logLockWait(dbPath, i+1, time.Since(began), "acquired")
			return unlock, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			logLockWait(dbPath, i+1, time.Since(began), "canceled")
			return nil, ctx.Err()
		}
		outcome := "busy"
		if i == retries-1 {
			outcome = "gave-up"
		}
		logLockWait(dbPath, i+1, time.Since(began), outcome)
	}
	return nil, fmt.Errorf("busy: %w", lastErr)
}

// refreshFiguresLocked recomputes the stored figures every answer opens with,
// under the index lock.
func refreshFiguresLocked(ctx stdctx.Context, reg *registry.Registry, dbPath string, runID int64) error {
	if runID == 0 {
		return nil
	}
	unlock, err := lockIndexRetrying(ctx, dbPath, false)
	if err != nil {
		return err
	}
	defer unlock()
	if err := reg.RefreshRunStats(ctx, runID); err != nil {
		return err
	}
	return reg.RefreshFileRollup(ctx, runID)
}

// spawnEnricher starts `graphlume enrich` detached from this terminal, its
// output in .graphlume/logs/enrich.log.
func spawnEnricher(g *Global, allowBuild bool, timeout time.Duration) error {
	return spawnEnricherAt(g.Config().RepoRoot, filepath.Dir(g.DBPath()), allowBuild, timeout)
}

// spawnEnricherAt starts `graphlume enrich` detached for the project at root,
// whose index directory is indexDir, its output in indexDir/logs/enrich.log.
// A timeout above zero is the bound on each indexer that was asked for.
func spawnEnricherAt(root, indexDir string, allowBuild bool, timeout time.Duration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath, err := enrichLogPath(indexDir)
	if err != nil {
		return err
	}
	logf, err := openLogFile(logPath)
	if err != nil {
		return err
	}
	defer func() { _ = logf.Close() }()
	args := []string{"enrich", "--detached", "--project", root}
	if allowBuild {
		args = append(args, "--allow-repo-build")
	}
	if timeout > 0 {
		args = append(args, "--timeout", timeout.String())
	}
	c := exec.Command(exe, args...) //nolint:gosec // G204: this binary, re-run with fixed arguments
	c.Dir = root
	c.Stdin = nil
	c.Stdout, c.Stderr = logf, logf
	return startDetached(c)
}

// startDetached starts c detached from this process and lets it go. It is a
// variable so this package's tests replace it: there, os.Executable is the
// test binary, and a detached `cli.test enrich ...` would ignore its
// arguments, run the whole suite again and outlive the test.
var startDetached = func(c *exec.Cmd) error {
	detach(c)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// enrichLogPath is .graphlume/logs/enrich.log, refusing a logs entry that is
// not a real directory (a symbolic link shipped in a repository).
func enrichLogPath(indexDir string) (string, error) {
	dir := filepath.Join(indexDir, "logs")
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	} else if err != nil {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "enrich.log"), nil
}

// maxLogBytes caps a log: past it, the log starts again.
const maxLogBytes = 4 << 20

// openLogFile appends to path, starting it again past maxLogBytes, and never
// follows a symbolic link.
func openLogFile(path string) (*os.File, error) {
	if fi, err := os.Lstat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", path)
		}
		if fi.Size() > maxLogBytes {
			_ = os.Rename(path, path+".1")
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY|safefile.NoFollow, 0o600) //nolint:gosec // G304: a fixed name under the index directory, checked above
}

// startBackgroundEnrichment starts the enricher and says so; a failure to
// start is reported with the command that does the same in the foreground.
func startBackgroundEnrichment(g *Global, ui *UI, out io.Writer, allowBuild bool, timeout time.Duration) {
	if err := spawnEnricher(g, allowBuild, timeout); err != nil {
		ui.Warn("Could not start compiler enrichment in the background (%v). Run graphlume enrich to add compiler proof now.", err)
		return
	}
	_, _ = fmt.Fprintln(out)
	ui.Success("Ready. The compiler indexers are adding proof in the background; graphlume status shows their progress.")
}
