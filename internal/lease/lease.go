// Package lease elects one writer among the processes serving one index.
//
// The leader holds an advisory lock on <dir>/writer.lease for as long as it
// lives; the OS releases it when the process exits, however it exits. Every
// other process polls the lock and takes it over when it comes free. Between
// polls a follower also checks, cheaply and often, whether the pid the leader
// recorded is still running, and tries for the lease at once when it is not,
// so a dead leader is replaced in well under a poll period. The lease does not replace
// reindex.lock: it decides who tries to write, reindex.lock still serialises
// the writes themselves (a git hook or `graphlume index` may write too).
//
// Callers must not use a lease on a network file system: its advisory locks
// are not reliable there (see store.NetworkFileSystem).
package lease

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/proc"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

const leaseFile = "writer.lease"

// DefaultPoll is how often a follower tries to take the lease.
const DefaultPoll = 5 * time.Second

// holderCheck is how often a follower checks that the recorded leader still
// runs; capped at the poll period.
const holderCheck = 50 * time.Millisecond

// Lease is one process's claim on the writer role.
type Lease struct {
	dir  string
	poll time.Duration

	mu      sync.Mutex
	held    *lockfile.Lock
	stopped bool

	tries atomic.Int64 // attempts to take the lease, for tests to wait on
}

// New prepares a lease on dir (the index's metadata directory).
func New(dir string, poll time.Duration) *Lease {
	if poll <= 0 {
		poll = DefaultPoll
	}
	return &Lease{dir: dir, poll: poll}
}

// Run tries to take the lease now and then every poll period until ctx ends,
// keeping it once taken. It releases the lease when ctx ends.
func (l *Lease) Run(ctx context.Context) {
	t := time.NewTicker(l.poll)
	defer t.Stop()
	watch := time.NewTicker(min(holderCheck, l.poll))
	defer watch.Stop()
	for {
		l.try()
		l.wait(ctx, t.C, watch.C)
		if ctx.Err() != nil {
			l.Release()
			return
		}
	}
}

// wait returns at the next poll, when ctx ends, or as soon as this process
// is a follower and the recorded leader is no longer running.
func (l *Lease) wait(ctx context.Context, poll, watch <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll:
			return
		case <-watch:
			if !l.IsLeader() && holderDead(l.dir) {
				return
			}
		}
	}
}

// holderDead reports whether the pid the leader recorded names a process
// that no longer runs. An absent or unreadable pid file is not evidence of
// death: the regular poll covers it.
func holderDead(dir string) bool {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, leaseFile+".pid"))) //nolint:gosec // G703: a fixed name in the lease's own directory
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return false
	}
	return !proc.Alive(pid)
}

func (l *Lease) try() {
	defer l.tries.Add(1)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || l.held != nil {
		return
	}
	lk, err := lockfile.TryLock(filepath.Join(l.dir, leaseFile))
	if err != nil {
		return
	}
	l.held = lk
	_ = safefile.WriteNoFollow(filepath.Join(l.dir, leaseFile+".pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
}

// IsLeader reports whether this process holds the lease.
func (l *Lease) IsLeader() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held != nil
}

// Release gives the lease up for good.
func (l *Lease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopped = true
	if l.held != nil {
		_ = l.held.Unlock()
		l.held = nil
	}
}

// Held reports whether some process holds the lease of dir. It is decided
// by the lock alone: a holder may not have recorded its pid yet, or may
// have failed to.
func Held(dir string) bool {
	lk, err := lockfile.TryLock(filepath.Join(dir, leaseFile))
	if err != nil {
		return true
	}
	_ = lk.Unlock()
	return false
}

// Holder is the pid the current leader recorded, when there is a leader.
func Holder(dir string) (int, bool) {
	lk, err := lockfile.TryLock(filepath.Join(dir, leaseFile))
	if err == nil {
		_ = lk.Unlock()
		return 0, false // nobody holds it
	}
	b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, leaseFile+".pid")))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, err == nil
}
