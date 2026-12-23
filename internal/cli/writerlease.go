package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/lease"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/store"
)

// leaderPoll is how often the leader looks for a hint.
const leaderPoll = 250 * time.Millisecond

// useWriterLease reports whether serve processes of this index elect one
// writer: the key is on and the directory's locks can be trusted.
func useWriterLease(metaDir string, enabled bool) bool {
	if !enabled {
		return false
	}
	if strings.HasPrefix(metaDir, `\\`) {
		return false // a UNC path: an SMB share
	}
	if _, network := store.NetworkFileSystem(metaDir); network {
		return false
	}
	return true
}

// startLease runs the lease and, while this process leads, the hint poll.
// It returns a stop function, which returns once both goroutines have ended:
// Close closes the queue next, and a poll still running could otherwise
// submit to it after that.
func (r *editRefresher) startLease() func() {
	meta := filepath.Dir(r.lockPath)
	r.lease = lease.New(meta, lease.DefaultPoll)
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	leaseDone, pollDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(leaseDone)
		r.lease.Run(ctx)
	}()
	go func() {
		defer close(pollDone)
		r.pollHints(ctx, meta, leaderPoll, r.lease.IsLeader, r.leaderPass)
	}()
	return func() {
		cancel()
		<-leaseDone
		<-pollDone
	}
}

// pollHints submits pass for each new hint while leader reports true, until
// ctx ends. A hint counts as handled only once a pass for it reports done: a
// pass that gave up (the machine busy, another writer on the lock, an open or
// refresh error) or left work over leaves it, so a later poll submits it
// again. One pass is in flight at a time.
func (r *editRefresher) pollHints(ctx stdctx.Context, meta string, every time.Duration,
	leader func() bool, pass func(stdctx.Context) bool) {
	t := time.NewTicker(every)
	defer t.Stop()
	var (
		mu       sync.Mutex
		handled  time.Time // the newest hint a pass answered
		inFlight bool
	)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !leader() {
			continue
		}
		fi, err := os.Stat(filepath.Join(meta, "reindex.pending"))
		if err != nil {
			continue
		}
		hint := fi.ModTime()
		mu.Lock()
		skip := inFlight || !hint.After(handled)
		inFlight = inFlight || !skip
		mu.Unlock()
		if skip {
			continue
		}
		done := r.ensureQueue().Submit("drain", prioBackground, func(jctx stdctx.Context) {
			ok := pass(jctx)
			mu.Lock()
			defer mu.Unlock()
			if ok && hint.After(handled) {
				handled = hint
			}
		})
		// done closes when the job ran or was dropped unrun by a closing
		// queue; either way the next poll may submit again.
		go func() {
			<-done
			mu.Lock()
			inFlight = false
			mu.Unlock()
		}()
	}
}

// leaderPass is the leader's capped pass for a hint: the changed files, and
// the resolve queue other writers left, in slices. It reports whether the
// hint is answered; when not, pollHints submits it again.
func (r *editRefresher) leaderPass(ctx stdctx.Context) bool {
	if _, ok := git.OperationInProgress(r.g.Config().RepoRoot); ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	slot, err := acquireBackgroundSlot(ctx, lockWait) // before the lock: see governor.go
	if err != nil {
		return false // the machine is busy; the hint stays for the next poll
	}
	defer slot.Release()
	lock, err := acquireIndexLock(ctx, r.lockPath, prioBackground, lockWait, r.g.Config().Freshness.Fair())
	if err != nil {
		return false // another writer is on it; the hint stays for the next poll
	}
	defer func() { _ = lock.Unlock() }()
	if err := r.open(ctx); err != nil {
		return false
	}
	run, err := r.reg.CurrentRun(ctx)
	if err != nil {
		return false
	}
	meta := filepath.Dir(r.lockPath)
	began := time.Now()
	stats, err := pipeline.Refresh(ctx, r.reg, run.ID, r.walker, r.leaderRefreshOptions(run.ProducerVersion, meta))
	if err != nil {
		return false
	}
	if stats.Remaining > 0 {
		// More to do: touch the hint so the next poll continues, and report
		// not done in case the touch lands on the same modification time.
		_ = safefile.WriteNoFollow(filepath.Join(meta, "reindex.pending"), []byte("continue\n"), 0o600)
		return false
	}
	_ = writeRefreshStamp(meta, began)
	r.requestEmbed(run.ID)
	return true
}

// leaderRefreshOptions is the leader pass's capped refresh. It uses the
// configured engine and Go type-check scope, and the process's one type-check
// session, as an edit check does, so applying another process's hint does
// not load the dependency packages again.
func (r *editRefresher) leaderRefreshOptions(runningAs, meta string) pipeline.RefreshOptions {
	cfg := r.g.Config()
	return pipeline.RefreshOptions{
		RunningAs: runningAs, Root: cfg.RepoRoot,
		Vectors: r.g.semanticRuntime().vectors(),
		Batch:   autoIndexBatch, Budget: autoIndexBudget, ResolveCap: autoIndexResolveCap,
		BacklogDir:   meta,
		Engine:       pipeline.EngineFrom(cfg.IncrementalEngine),
		GoTypesScope: cfg.GoTypesScope,
		GoVariants:   pipeline.GoVariants{GOOS: cfg.GoGOOS, Tags: cfg.GoBuildTags},
		GoTypes:      goTypesSession(),
	}
}

// followerCheck is a follower's edit check: hint the leader and wait briefly
// for it to answer.
func (r *editRefresher) followerCheck(ctx stdctx.Context) devmcp.RefreshOutcome {
	if op, ok := git.OperationInProgress(r.g.Config().RepoRoot); ok {
		return devmcp.RefreshOutcome{LastCheck: r.last, HeldOp: op}
	}
	meta := filepath.Dir(r.lockPath)
	hint := time.Now()
	_ = safefile.WriteNoFollow(filepath.Join(meta, "reindex.pending"), []byte(hint.Format(time.RFC3339Nano)+"\n"), 0o600)
	if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil { //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		hint = fi.ModTime() // the file system's clock, which the leader compares
	}
	deadline := time.Now().Add(asyncEditWait)
	for time.Now().Before(deadline) {
		if st, err := readRefreshStamp(meta); err == nil && !st.Before(hint) {
			return devmcp.RefreshOutcome{LastCheck: st}
		}
		select {
		case <-ctx.Done():
			return devmcp.RefreshOutcome{Pending: 1}
		case <-time.After(20 * time.Millisecond):
		}
	}
	return devmcp.RefreshOutcome{Pending: 1}
}
