package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/git"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/autorun"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/procreg"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/sharedstore"
	"github.com/sutrakam/graphlume/internal/store"
)

// autoIndexRegistered, when set by a test, sees the entry auto-index records.
var autoIndexRegistered func(procreg.Entry)

const (
	// maxAutoIndexPasses caps how many folded reindex.pending passes one
	// background auto-index invocation will execute before yielding.
	maxAutoIndexPasses = 3
	// autoIndexBudget is how long a background update works before it yields:
	// it starts no new step after this, commits what it has, and lets go of
	// the lock so a waiting writer (an agent's edit check, enrichment, a hook)
	// gets in. What it did not reach is picked up by the next slice.
	autoIndexBudget = 30 * time.Second
	// autoIndexBatch is how many changed files one step applies and commits.
	autoIndexBatch = 100
	// autoIndexResolveCap is how many unchanged files one step re-resolves
	// because a change made their references stale. The rest wait in a
	// backlog beside the index and are taken by the next step.
	autoIndexResolveCap = 400
	// maxAutoIndexSlices caps how many slices one invocation runs to drain a
	// large change, about half an hour at the budget above. Past it the rest is
	// left for the next trigger.
	maxAutoIndexSlices = 60
	// autoIndexPassTimeout is the backstop for a single step that never
	// returns (a hung indexer, a locked disk). The budget, not this, is what
	// bounds a normal pass; a step is a hundred files, seconds to a minute.
	autoIndexPassTimeout = 10 * time.Minute
	// autoIndexSlotWait is how long a pass waits for a machine-wide background
	// slot before leaving its trigger for the next pass.
	autoIndexSlotWait = 10 * time.Minute
)

func autoIndexWorkers() int {
	return min(4, max(1, runtime.NumCPU()/2))
}

func hasCommittedIndexRun(ctx context.Context, g *Global) bool {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return false
	}
	db, err := openReadOnlySingleWithBusy(ctx, dbPath, hookIndexBusy)
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	_, err = registry.New(db).CurrentRun(ctx)
	return err == nil
}

func newAutoIndexCmd(g *Global) *cobra.Command {
	// afterRewrite is set by the post-rewrite hook. Git runs that hook while
	// its rebase state is still on disk, with the work tree already at the
	// rebase's result, so that pass must not be put off as mid-rebase.
	var afterRewrite bool
	cmd := &cobra.Command{
		Use:    "auto-index",
		Short:  "Execute serialized background re-indexing with lock folding",
		Hidden: true, // internal command invoked by git hooks and file watchers
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			root := g.Config().RepoRoot
			metaDir := filepath.Join(root, ".graphlume")
			logDir := filepath.Join(metaDir, "logs")
			// A repository can commit .graphlume or .graphlume/logs as a link
			// to any directory the user can write; creating, rotating and
			// appending the log through it would remove and write files
			// there. Both must be real directories (or not exist yet), and
			// the log itself is opened without following a link.
			if err := refuseLinkedIndexDir(metaDir); err != nil {
				return err
			}
			if err := refuseLinkedIndexDir(logDir); err != nil {
				return err
			}
			if err := refuseTrackedIndexDir(root); err != nil {
				return err
			}
			if err := os.MkdirAll(logDir, 0o750); err != nil {
				return err
			}

			lockPath := filepath.Join(metaDir, "reindex.lock")
			pendingPath := filepath.Join(metaDir, "reindex.pending")
			logPath := filepath.Join(logDir, "auto-index.log")

			rotateLogIfNeeded(logPath)

			// Listed in `graphlume ps` while it runs: it holds reindex.lock
			// for minutes on a large change, and a person looking for what
			// holds the index must be able to see it.
			if autoIndexRegistered != nil {
				autoIndexRegistered(procreg.Entry{Command: "auto-index", Project: root})
			}
			defer registerProcess(g, "auto-index", "", "")()
			// A git hook's background pass gives way to the user's work.
			lowerPriority()

			// safefile.NoFollow is 0 on Windows, so the Lstat is what keeps a linked
			// log from being followed there; an unusable log only means the
			// run goes unlogged.
			var logFile *os.File
			if fi, lerr := os.Lstat(logPath); lerr != nil || fi.Mode().IsRegular() {
				if f, err := os.OpenFile(filepath.Clean(logPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY|safefile.NoFollow, 0o600); err == nil {
					logFile = f
				}
			}
			if logFile != nil {
				defer func() { _ = logFile.Close() }()
			}
			logMsg := func(format string, args ...any) {
				msg := fmt.Sprintf("[%s] ", time.Now().Format(time.RFC3339)) + fmt.Sprintf(format, args...) + "\n"
				if logFile != nil {
					_, _ = logFile.WriteString(msg)
				}
			}

			// A watcher on this repository reads reindex.pending within a
			// second and updates the index itself; a second pass would only
			// queue behind it for the same lock.
			if watchedByOther(metaDir) {
				markPending(metaDir)
				logMsg("a watcher keeps this repository current; left reindex.pending for it")
				return nil
			}
			// Mid-operation every intermediate commit fires a hook. The work tree
			// is updated once when the operation ends.
			if op, ok := git.OperationInProgress(root); !afterRewrite && ok {
				markPending(metaDir)
				logMsg("a git %s is in progress; left reindex.pending for when it ends", op)
				return nil
			}

			autoG := g.cloneForBackground(autoIndexWorkers(), true)
			var remaining atomic.Int64
			var rebuilt atomic.Bool
			autoG.refreshBatch, autoG.refreshBudget, autoG.refreshRemaining = autoIndexBatch, autoIndexBudget, &remaining
			autoG.refreshResolveCap, autoG.refreshBulk = autoIndexResolveCap, &rebuilt

			// pass runs incremental index (which already re-resolves changed
			// files, checks Go types if Go changed, and restores cached SCIP
			// proof), or full index + resolve when no committed run exists yet.
			pass := func() (yielded bool) {
				start := time.Now()
				remaining.Store(0)
				logMsg("starting background auto-index pass")

				// Execute incremental index. The subcommands are called directly,
				// not through cobra, so they inherit nothing: without this
				// context the store opens its database with a nil context
				// and panics, and a hook's background run dies silently.
				baseCtx := cmd.Context()
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				// A checkout with no index yet (the post-checkout hook of
				// `git worktree add`, a fresh clone) starts from the shared
				// store or another worktree's live index (see
				// seedFromSharedStore), so the pass below is an incremental update, not a cold build.
				if from := seedFromSharedStore(baseCtx, autoG); from != "" {
					logMsg("started from %s; updating it to the work tree", from)
				}
				build := func() error {
					hadRun := hasCommittedIndexRun(baseCtx, autoG)
					// Only an update has a backstop: a first build of a large
					// repository can need longer than any cap, and cutting it off
					// would fail it on every trigger and never produce an index.
					// The update's real bound is its budget (autoIndexBudget),
					// which yields between steps and keeps what was done.
					var (
						passCtx context.Context
						cancel  context.CancelFunc
					)
					if hadRun {
						passCtx, cancel = context.WithTimeout(baseCtx, autoIndexPassTimeout)
					} else {
						passCtx, cancel = context.WithCancel(baseCtx)
					}
					defer cancel()
					// This process holds reindex.lock for the whole pass.
					passCtx = withIndexLockHeld(passCtx)
					// A rebuild, if one is allowed, is not cut off by the pass cap.
					autoG.bulkCtx = withIndexLockHeld(baseCtx)

					idxCmd := newIndexCmd(autoG)
					idxCmd.SetContext(passCtx)
					idxCmd.SetOut(logWriter(logFile))
					idxCmd.SetErr(logWriter(logFile))
					if err := idxCmd.RunE(idxCmd, nil); err != nil {
						return fmt.Errorf("index: %w", err)
					}
					if !hadRun {
						// Initial full build: run resolve once (heuristic + built-in
						// go/types; external SCIP compilers are left to explicit
						// `resolve` / `enrich` so git hooks never spawn multi-minute
						// Node/JVM/Rust subprocesses).
						resCmd := newResolveCmd(autoG)
						resCmd.SetContext(passCtx)
						resCmd.SetOut(logWriter(logFile))
						resCmd.SetErr(logWriter(logFile))
						if err := resCmd.RunE(resCmd, nil); err != nil {
							return fmt.Errorf("resolve: %w", err)
						}
					}
					return nil
				}
				failure := build()
				// A damaged index is set aside and built again, once a day at
				// most (see selfHealIndex).
				if failure != nil && selfHealIndex(baseCtx, autoG, autoG.DBPath(), failure, time.Now(), logMsg) != "" {
					if from := seedFromSharedStore(baseCtx, autoG); from != "" {
						logMsg("started from %s; updating it to the work tree", from)
					}
					failure = build()
				}
				took := time.Since(start)
				switch left := remaining.Load(); {
				case failure != nil:
					logMsg("auto-index failed at %v", failure)
				case left > 0:
					logMsg("auto-index yielded after %v with %d changed file(s) left; the next slice continues", took, left)
				default:
					logMsg("auto-index completed successfully in %v", took)
					_ = writeRefreshStamp(metaDir, start)
					store.ClearRebuilding(metaDir)
				}
				_ = autorun.WriteOutcome(metaDir, start, took, failure, remaining.Load())
				return failure == nil && remaining.Load() > 0
			}

			// A trigger that arrives while a pass runs is folded into the next
			// pass by the reindex.pending flag. Bound total passes so a busy
			// working tree cannot keep a background process looping endlessly.
			passes, slices := 0, 0
			// One of the machine's background slots, held for the whole run
			// and taken before reindex.lock (see governor.go).
			slot, err := acquireBackgroundSlot(ctx, autoIndexSlotWait)
			if err != nil {
				if errors.Is(err, fs.ErrLocked) {
					logMsg("every background slot is busy for %v; set reindex.pending and left it for the next pass", autoIndexSlotWait)
					_ = safefile.WriteNoFollow(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
					return nil
				}
				return err
			}
			defer slot.Release()
			for passes < maxAutoIndexPasses {
				lock, err := acquireIndexLock(ctx, lockPath, prioBackground, 5*time.Second, g.Config().Freshness.Fair())
				if err != nil {
					if errors.Is(err, fs.ErrLocked) {
						// Another indexer holds the lock. Set pending flag so it folds our trigger.
						logMsg("another indexer holds lock; set reindex.pending and folded")
						_ = safefile.WriteNoFollow(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
						return nil
					}
					logMsg("failed to acquire lock: %v", err)
					return err
				}
				yielded := false
				for passes < maxAutoIndexPasses {
					_ = os.Remove(pendingPath)
					if pass() {
						// Out of budget with changed files left. Not a folded
						// pass: it is the same one, continued after the lock
						// has been let go of.
						yielded = true
						break
					}
					passes++
					if _, err := os.Stat(pendingPath); os.IsNotExist(err) {
						break
					}
					if passes >= maxAutoIndexPasses {
						logMsg("pending triggers detected; reached max %d folded passes, leaving remaining trigger for next run", maxAutoIndexPasses)
						break
					}
					logMsg("pending triggers detected; repeating auto-index pass (%d/%d)", passes+1, maxAutoIndexPasses)
				}
				_ = lock.Unlock()
				if yielded {
					slices++
					if slices >= maxAutoIndexSlices {
						logMsg("reached %d slices with changed files left; the next trigger continues", maxAutoIndexSlices)
						_ = safefile.WriteNoFollow(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
						return nil
					}
					// The lock was free for this moment so that a writer that
					// was waiting (an agent's edit check, enrichment, a hook)
					// can take it; it is taken again below.
					time.Sleep(300 * time.Millisecond)
					continue
				}
				if _, err := os.Stat(pendingPath); os.IsNotExist(err) {
					return nil
				}
				if passes >= maxAutoIndexPasses {
					return nil
				}
				logMsg("a trigger arrived as the lock was released; taking it")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&afterRewrite, "after-rewrite", false, "run by the post-rewrite hook: the rebase has finished")
	return cmd
}

const maxAutoIndexLogSize = 5 << 20 // 5 MiB

// rotateLogIfNeeded moves an oversized log aside. Lstat, not Stat: the size
// of whatever a committed symbolic link points at is no reason to touch it.
func rotateLogIfNeeded(logPath string) {
	if fi, err := os.Lstat(logPath); err == nil && fi.Mode().IsRegular() && fi.Size() > maxAutoIndexLogSize { //nolint:gosec // G703: logPath is a log file under the project's .graphlume directory
		backup := logPath + ".1"
		_ = os.Remove(backup)          //nolint:gosec // G703: logPath is a log file under the project's .graphlume directory
		_ = os.Rename(logPath, backup) //nolint:gosec // G703: logPath is a log file under the project's .graphlume directory
	}
}

// logWriter is where a subcommand's output goes. When the log file could not
// be opened, a nil *os.File would make every write fail, so output is
// discarded instead: the run itself must still happen.
func logWriter(f *os.File) io.Writer {
	if f == nil {
		return io.Discard
	}
	return f
}

// seedFromSharedStore gives the checkout an index to start from when it has
// none: the shared store's committed index of HEAD or its nearest ancestor, or
// the live index of another worktree when that is nearer. It returns what it
// started from, in words, or "" when there is an index already, the store is
// off or refused, or there is nothing to start from. A .graphlume that is a
// link or that the repository commits gets nothing: init, which the answer
// then names, says why.
func seedFromSharedStore(ctx context.Context, g *Global) string {
	root := g.Config().RepoRoot
	if refuseLinkedIndexDir(filepath.Join(root, IndexDir)) != nil || refuseTrackedIndexDir(root) != nil {
		return ""
	}
	if _, err := os.Lstat(g.DBPath()); !os.IsNotExist(err) {
		return ""
	}
	s := sharedStoreFor(g)
	if s == nil {
		return ""
	}
	_, from := startIndex(ctx, g, s)
	return from
}

// startIndex is seedFromSharedStore for a caller that has the store open and
// knows the checkout has no index. commit is the commit started from, and from
// names the index in words; both are "" when nothing was seeded.
func startIndex(ctx context.Context, g *Global, s *sharedstore.Store) (commit, from string) {
	root := g.Config().RepoRoot
	head, ok := sharedstore.Head(ctx, root)
	if !ok {
		return "", ""
	}
	commit, ok = s.Seed(root, head, liveIndexes(ctx, g, s.SettingsHash)...)
	if !ok {
		return "", ""
	}
	if p, ok := sharedstore.ReadPointer(root); ok && p.SeededCheckout != "" {
		return commit, fmt.Sprintf("the live index of %s at commit %s", p.SeededCheckout, shortSHA(commit))
	}
	return commit, "the shared store's index of commit " + shortSHA(commit)
}

// maxLiveIndexes bounds how many worktrees' indexes are considered for a new
// one: each is opened and its commit compared with HEAD.
const maxLiveIndexes = 8

// liveIndexes are the other worktrees of the project's repository that have
// an index made under the same settings (settingsHash), the most recently
// written first.
func liveIndexes(ctx context.Context, g *Global, settingsHash string) []sharedstore.LiveIndex {
	type candidate struct {
		root    string
		written time.Time
	}
	var found []candidate
	for _, root := range git.SiblingRoots(ctx, g.Config().RepoRoot) {
		db := filepath.Join(root, IndexDir, IndexFile)
		fi, err := os.Lstat(db)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		written := fi.ModTime()
		if wal, err := os.Lstat(db + "-wal"); err == nil && wal.ModTime().After(written) {
			written = wal.ModTime()
		}
		found = append(found, candidate{root, written})
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].written.After(found[j].written) })
	var live []sharedstore.LiveIndex
	for _, c := range found {
		if len(live) == maxLiveIndexes {
			break
		}
		cfg, err := config.Load(c.root)
		if err != nil {
			continue
		}
		other := g.cloneForBackground(0, false)
		other.Project, other.cfg, other.dbOverride = c.root, cfg, ""
		if indexSettingsHash(other) == settingsHash {
			live = append(live, sharedstore.LiveIndex{Root: c.root})
		}
	}
	return live
}
