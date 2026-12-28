package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// indexLockWait is how long `index` and `resolve` wait for another writer
// that keeps the lock. The wait goes on while the lock changes hands (a
// watcher's or an edit check's short passes, which step aside for a waiting
// command), up to commandWaitCap times this in all; one holder that keeps
// it this long ends the wait.
//
// 30 seconds: long enough for the passes that are normally short (a git hook's
// or the watcher's incremental pass, another incremental `index`) to finish
// and let this command run on top of their result, and short enough that a
// script or CI job queued behind a full rebuild or a wedged process gets a
// clear message naming the holder instead of hanging in silence. A full
// rebuild can run longer than this, and then the second command stopping with
// "another index is running" is the right answer, not waiting behind it.
// A var so tests need not wait it out.
var indexLockWait = 30 * time.Second

type indexLockHeldKey struct{}

// withIndexLockHeld marks ctx as belonging to a caller that already holds the
// write lock (the hook's background pass), so the commands it runs in-process
// do not wait on a lock their own process holds.
func withIndexLockHeld(ctx stdctx.Context) stdctx.Context {
	return stdctx.WithValue(ctx, indexLockHeldKey{}, true)
}

// indexHold is a write command's hold on the index lock. A command that waits
// on a compiler indexer for minutes lets go meanwhile and takes the lock back
// to import, so watch, hooks and agent edits keep the index current.
type indexHold struct {
	dbPath string
	fair   bool
	// lent is true when the lock is a caller's (withIndexLockHeld): letting go
	// of it is not this command's to do.
	lent bool

	mu     sync.Mutex
	unlock func()
}

type indexHoldKey struct{}

// withIndexHold hands a command run in-process the caller's hold, which it may
// let go of and takes back before it returns without an error.
func withIndexHold(ctx stdctx.Context, h *indexHold) stdctx.Context {
	return stdctx.WithValue(ctx, indexHoldKey{}, h)
}

// holdIndex takes the index lock, or uses the hold ctx carries. done ends a
// hold taken here and leaves a caller's alone.
func holdIndex(ctx stdctx.Context, dbPath string, fair bool) (h *indexHold, done func(), err error) {
	if h, ok := ctx.Value(indexHoldKey{}).(*indexHold); ok {
		return h, func() {}, nil
	}
	lent, _ := ctx.Value(indexLockHeldKey{}).(bool)
	unlock, err := lockIndexFair(ctx, dbPath, fair)
	if err != nil {
		return nil, nil, err
	}
	h = &indexHold{dbPath: dbPath, fair: fair, lent: lent, unlock: unlock}
	return h, h.letGo, nil
}

// letGo releases the lock; a second call does nothing.
func (h *indexHold) letGo() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unlock != nil {
		h.unlock()
		h.unlock = nil
	}
}

// take takes the lock back after letGo, waiting behind other writers.
func (h *indexHold) take(ctx stdctx.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unlock != nil {
		return nil
	}
	unlock, err := lockIndexRetrying(ctx, h.dbPath, h.fair)
	if err != nil {
		return fmt.Errorf("take the index lock back: %w", err)
	}
	h.unlock = unlock
	return nil
}

// lockIndex takes .graphlume/reindex.lock, the one write lock that `serve`'s
// edit refresher, `watch` and the git hooks also take, and returns what
// releases it. It is held for the whole of a write command, and reclaiming
// abandoned runs happens only under it: with the lock held, a run that never
// committed is really abandoned, and without it the same rows may belong to a
// live indexer in another process.
//
// The lock is advisory and tied to the process, so a crashed holder never
// leaves it stuck.
func lockIndex(ctx stdctx.Context, dbPath string) (func(), error) {
	return lockIndexFair(ctx, dbPath, false)
}

// lockIndexFair is lockIndex with freshness.fair_lock's ticket queue when fair
// is true; commands that have their Global pass g.Config().Freshness.Fair().
func lockIndexFair(ctx stdctx.Context, dbPath string, fair bool) (func(), error) {
	if held, _ := ctx.Value(indexLockHeldKey{}).(bool); held {
		return func() {}, nil
	}
	// reindex.lock and its .pid are created in the index directory.
	if err := refuseLinkedIndexDir(filepath.Dir(dbPath)); err != nil {
		return nil, err
	}
	if err := refuseTrackedIndexDirAt(filepath.Dir(dbPath)); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(filepath.Dir(dbPath), "reindex.lock")
	endWait := phasetrace.Begin("lock", "wait for the index lock")
	lock, err := tryCommandLock(lockPath, fair)
	first := ""
	if errors.Is(err, fs.ErrLocked) {
		// Another run holds it: say so while waiting, or the wait reads as
		// a hang. Only a terminal sees it; nothing is added to piped output.
		// The wait goes on while the lock changes hands (fairlock.go): the
		// watcher and the edit check step aside for this command.
		first = lockHolderPID(lockPath)
		stop := busyOn(newTermGuard(os.Stderr), "Waiting for another GraphLume run to finish ("+lockHolder(lockPath)+")")
		lock, err = waitCommandLock(ctx, lockPath, indexLockWait, fair)
		stop()
	}
	endWait()
	if err != nil {
		if errors.Is(err, fs.ErrLocked) {
			return nil, lockTimeoutError(lockPath, first, fair)
		}
		return nil, fmt.Errorf("take the index lock: %w", err)
	}
	return func() { _ = lock.Unlock() }, nil
}

// lockTimeoutError is the answer when the wait for reindex.lock runs out.
// first is the pid that held the lock when the wait began. When another
// process holds it at the end, the lock changed hands during the wait: other
// writers took it in turn (a busy watcher, a git hook) and this one never got
// it, which the holder's short "running for" alone would leave unexplained.
func lockTimeoutError(lockPath, first string, fair bool) error {
	msg := fmt.Sprintf("another index is running (%s); waited %s. "+
		"Let it finish: starting a second one would do the same work again. "+
		"`graphlume status` shows the index once it is done. Lock: %s",
		lockHolder(lockPath), indexLockWait, lockPath)
	if now := lockHolderPID(lockPath); first != "" && now != "" && now != first {
		msg += ". The lock passed between other runs while this one waited"
		if !fair {
			msg += "; with freshness.fair_lock: true in the configuration, waiting runs take it in turn"
		}
	}
	return errors.New(msg)
}

// lockHolderPID is the pid in reindex.lock's sidecar, or "".
func lockHolderPID(lockPath string) string {
	b, err := os.ReadFile(filepath.Clean(lockPath + ".pid"))
	if err != nil {
		return ""
	}
	pid, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(pid)
}

// heldLock is reindex.lock held by this process, with the sidecar that names
// the holder. Unlock removes the sidecar first, then releases the lock.
type heldLock struct {
	*fs.FileLock
	pidPath string
}

func (h *heldLock) Unlock() error {
	if h == nil {
		return nil
	}
	_ = os.Remove(h.pidPath) //nolint:gosec // G703: built from the project's own .graphlume directory or index path
	return h.FileLock.Unlock()
}

// nameHolder writes the sidecar a waiting command reads: pid, the command as
// typed, then when it started, so a person can tell a rebuild from a stray hook.
// The fourth line, the start in nanoseconds, makes each taking of the lock
// distinct, so a waiting command sees it change hands even between two passes
// of one process in the same second.
func nameHolder(lockPath string) string {
	pidPath := lockPath + ".pid"
	now := time.Now()
	// Never through a link the repository put in its place.
	_ = safefile.WriteNoFollow(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"+lockCommand()+"\n"+
		strconv.FormatInt(now.Unix(), 10)+"\n"+strconv.FormatInt(now.UnixNano(), 10)+"\n"), 0o600)
	return pidPath
}

// lockHolder names the process that wrote its pid into the lock file.
func lockHolder(lockPath string) string {
	pidPath := lockPath + ".pid"
	b, err := os.ReadFile(filepath.Clean(pidPath)) //nolint:gosec // the index's own lock file, beside the index the command resolved
	if err != nil {
		b, err = os.ReadFile(filepath.Clean(lockPath)) //nolint:gosec // as above
		if err != nil {
			return "holder unknown"
		}
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	pid := strings.TrimSpace(lines[0])
	if pid == "" {
		return "holder unknown"
	}
	out := "pid " + pid
	if len(lines) > 1 && strings.TrimSpace(lines[1]) != "" {
		out += ", " + strings.TrimSpace(lines[1])
	}
	if len(lines) > 2 {
		if started, err := strconv.ParseInt(strings.TrimSpace(lines[2]), 10, 64); err == nil {
			out += ", running for " + time.Since(time.Unix(started, 0)).Round(time.Second).String()
		}
	}
	return out
}

// lockCommand is this process's command as a person typed it, bounded.
func lockCommand() string {
	args := os.Args
	if len(args) > 0 {
		args = append([]string{filepath.Base(args[0])}, args[1:]...)
	}
	cmd := strings.Join(args, " ")
	if len(cmd) > 120 {
		cmd = cmd[:120] + "…"
	}
	return strings.ReplaceAll(cmd, "\n", " ")
}
