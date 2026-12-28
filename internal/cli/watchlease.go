package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// One watcher per index. `graphlume watch`, `serve --watch` and the
// all-repositories watcher each take this lease before watching; a second
// one finds it held and leaves the work to the first instead of comparing the
// same tree and queueing for the same lock. Hooks see it too: a commit in a
// watched repository leaves reindex.pending for the watcher, which reads it
// within a second, instead of starting a second background pass.

// errAlreadyWatched is returned by watchLoop when another process holds the
// repository's watch lease.
var errAlreadyWatched = errors.New("this repository is already watched by another GraphLume process")

func watchLeasePath(metaDir string) string { return filepath.Join(metaDir, "watch.lock") }

// acquireWatchLease takes the repository's watch lease without waiting. It
// returns errAlreadyWatched, naming the holder's process id when known, if
// another process has it.
func acquireWatchLease(metaDir string) (*fs.FileLock, error) {
	path := watchLeasePath(metaDir)
	lock, err := fs.TryLock(path)
	if errors.Is(err, fs.ErrLocked) {
		if b, rerr := os.ReadFile(filepath.Clean(path)); rerr == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
				return nil, fmt.Errorf("%w (pid %d)", errAlreadyWatched, pid)
			}
		}
		return nil, errAlreadyWatched
	}
	if err != nil {
		return nil, err
	}
	// Who holds it, for the message above; the lock, not this, is the truth.
	_ = safefile.WriteNoFollow(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	return lock, nil
}

// watchTakeoverPoll is how often `serve --watch` tries again for a lease
// another process holds. A variable for tests.
var watchTakeoverPoll = 15 * time.Second

// watchWhenFree runs watch, and while another process watches the repository
// tries again every watchTakeoverPoll, until ctx ends: that process may stop
// long before this one, and nobody would watch then. The pass a watcher makes
// as it starts picks up what changed in between.
func watchWhenFree(ctx context.Context, log *slog.Logger, watch func() error) error {
	told := false
	for {
		err := watch()
		if !errors.Is(err, errAlreadyWatched) || ctx.Err() != nil {
			return err
		}
		if !told {
			told = true
			log.Info("another GraphLume process already watches this repository; --watch leaves it to that one and takes over if it stops")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(watchTakeoverPoll):
		}
	}
}

// watchedByOther reports whether a live watcher holds the repository's lease.
// It never creates the lease file.
func watchedByOther(metaDir string) bool {
	lock, err := lockfile.TryLockExisting(watchLeasePath(metaDir))
	if err != nil {
		return errors.Is(err, fs.ErrLocked)
	}
	_ = lock.Unlock()
	return false
}

// markPending leaves reindex.pending for a watcher or the next pass.
func markPending(metaDir string) {
	_ = safefile.WriteNoFollow(filepath.Join(metaDir, "reindex.pending"), []byte(strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600)
}
