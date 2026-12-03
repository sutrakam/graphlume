package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lease"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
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
// It returns a stop function.
func (r *editRefresher) startLease() func() {
	meta := filepath.Dir(r.lockPath)
	r.lease = lease.New(meta, lease.DefaultPoll)
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	go r.lease.Run(ctx)
	go func() {
		t := time.NewTicker(leaderPoll)
		defer t.Stop()
		var handled time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if !r.lease.IsLeader() {
				continue
			}
			fi, err := os.Stat(filepath.Join(meta, "reindex.pending"))
			if err != nil || !fi.ModTime().After(handled) {
				continue
			}
			handled = fi.ModTime()
			r.ensureQueue().Submit("drain", prioBackground, r.leaderPass)
		}
	}()
	return cancel
}

// leaderPass is the leader's capped pass for a hint: the changed files, and
// the resolve queue other writers left, in slices.
func (r *editRefresher) leaderPass(ctx stdctx.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot, err := acquireBackgroundSlot(ctx, lockWait) // before the lock: see governor.go
	if err != nil {
		return // the machine is busy; the hint stays for the next poll
	}
	defer slot.Release()
	lock, err := acquireIndexLock(ctx, r.lockPath, prioBackground, lockWait, r.g.Config().Freshness.FairLock)
	if err != nil {
		return // another writer is on it; the hint stays for the next poll
	}
	defer func() { _ = lock.Unlock() }()
	if err := r.open(ctx); err != nil {
		return
	}
	run, err := r.reg.CurrentRun(ctx)
	if err != nil {
		return
	}
	meta := filepath.Dir(r.lockPath)
	began := time.Now()
	stats, err := pipeline.Refresh(ctx, r.reg, run.ID, r.walker, pipeline.RefreshOptions{
		RunningAs: run.ProducerVersion, Root: r.g.Config().RepoRoot,
		Vectors: r.g.semanticRuntime().vectors(),
		Batch:   autoIndexBatch, Budget: autoIndexBudget, ResolveCap: autoIndexResolveCap,
		BacklogDir: meta,
	})
	if err != nil {
		return
	}
	if stats.Remaining > 0 {
		// More to do: touch the hint so the next poll continues.
		_ = os.WriteFile(filepath.Join(meta, "reindex.pending"), []byte("continue\n"), 0o600)
		return
	}
	_ = writeRefreshStamp(meta, began)
	r.requestEmbed(run.ID)
}

// followerCheck is a follower's edit check: hint the leader and wait briefly
// for it to answer.
func (r *editRefresher) followerCheck(ctx stdctx.Context) devmcp.RefreshOutcome {
	meta := filepath.Dir(r.lockPath)
	hint := time.Now()
	_ = os.WriteFile(filepath.Join(meta, "reindex.pending"), []byte(hint.Format(time.RFC3339Nano)+"\n"), 0o600)
	if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil {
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
