package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/spf13/cobra"
)

const (
	// maxAutoIndexPasses caps how many folded reindex.pending passes one
	// background auto-index invocation will execute before yielding.
	maxAutoIndexPasses = 3
	// autoIndexPassTimeout bounds a single background auto-index pass so a
	// huge or contended repository cannot keep a hook process running for hours.
	autoIndexPassTimeout = 5 * time.Minute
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
			if err := os.MkdirAll(logDir, 0o750); err != nil {
				return err
			}

			lockPath := filepath.Join(metaDir, "reindex.lock")
			pendingPath := filepath.Join(metaDir, "reindex.pending")
			logPath := filepath.Join(logDir, "auto-index.log")

			rotateLogIfNeeded(logPath)

			logFile, err := os.OpenFile(filepath.Clean(logPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err == nil {
				defer func() { _ = logFile.Close() }()
			}
			logMsg := func(format string, args ...any) {
				msg := fmt.Sprintf("[%s] ", time.Now().Format(time.RFC3339)) + fmt.Sprintf(format, args...) + "\n"
				if logFile != nil {
					_, _ = logFile.WriteString(msg)
				}
			}

			autoG := g.cloneForBackground(autoIndexWorkers(), true)

			// pass runs incremental index (which already re-resolves changed
			// files, checks Go types if Go changed, and restores cached SCIP
			// proof), or full index + resolve when no committed run exists yet.
			pass := func() {
				start := time.Now()
				logMsg("starting background auto-index pass")

				// Execute incremental index. The subcommands are called directly,
				// not through cobra, so they inherit nothing: without this
				// context the store opens its database with a nil context
				// and panics, and a hook's background run dies silently.
				baseCtx := cmd.Context()
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				hadRun := hasCommittedIndexRun(baseCtx, autoG)
				// Only an update is bounded: a first build of a large
				// repository can need longer than the cap, and cutting it off
				// would fail it on every trigger and never produce an index.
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

				idxCmd := newIndexCmd(autoG)
				idxCmd.SetContext(passCtx)
				idxCmd.SetOut(logWriter(logFile))
				idxCmd.SetErr(logWriter(logFile))
				var failure error
				if err := idxCmd.RunE(idxCmd, nil); err != nil {
					failure = fmt.Errorf("index: %w", err)
				} else if !hadRun {
					// Initial full build: run resolve once (heuristic + built-in
					// go/types; external SCIP compilers are left to explicit
					// `resolve` / `enrich` so git hooks never spawn multi-minute
					// Node/JVM/Rust subprocesses).
					resCmd := newResolveCmd(autoG)
					resCmd.SetContext(passCtx)
					resCmd.SetOut(logWriter(logFile))
					resCmd.SetErr(logWriter(logFile))
					if err := resCmd.RunE(resCmd, nil); err != nil {
						failure = fmt.Errorf("resolve: %w", err)
					}
				}
				took := time.Since(start)
				if failure != nil {
					logMsg("auto-index failed at %v", failure)
				} else {
					logMsg("auto-index completed successfully in %v", took)
				}
				_ = autorun.Write(metaDir, start, took, failure)
			}

			// A trigger that arrives while a pass runs is folded into the next
			// pass by the reindex.pending flag. Bound total passes so a busy
			// working tree cannot keep a background process looping endlessly.
			passes := 0
			for passes < maxAutoIndexPasses {
				lock, err := lockWithin(ctx, lockPath, 5*time.Second)
				if err != nil {
					if errors.Is(err, fs.ErrLocked) {
						// Another indexer holds the lock. Set pending flag so it folds our trigger.
						logMsg("another indexer holds lock; set reindex.pending and folded")
						_ = os.WriteFile(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
						return nil
					}
					logMsg("failed to acquire lock: %v", err)
					return err
				}
				for passes < maxAutoIndexPasses {
					_ = os.Remove(pendingPath)
					passes++
					pass()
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
	return cmd
}

const maxAutoIndexLogSize = 5 << 20 // 5 MiB

func rotateLogIfNeeded(logPath string) {
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > maxAutoIndexLogSize {
		backup := logPath + ".1"
		_ = os.Remove(backup)
		_ = os.Rename(logPath, backup)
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
