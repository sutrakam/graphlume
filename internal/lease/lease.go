// Package lease elects one writer among the processes serving one index.
//
// The leader holds an advisory lock on <dir>/writer.lease for as long as it
// lives; the OS releases it when the process exits, however it exits. Every
// other process polls the lock and takes it over when it comes free, so a
// dead leader is replaced within one poll period. The lease does not replace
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
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

const leaseFile = "writer.lease"

// DefaultPoll is how often a follower tries to take the lease.
const DefaultPoll = 5 * time.Second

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
	for {
		l.try()
		select {
		case <-ctx.Done():
			l.Release()
			return
		case <-t.C:
		}
	}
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
