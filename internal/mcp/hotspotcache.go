package mcp

import (
	"context"
	"slices"
	"sync"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
)

const (
	// hotspotSoftWait is how long context waits for the hotspot ranking
	// before answering without it. The ranking reads git log, which can
	// take seconds on a large repository; context does not wait for it, and
	// the next call answers from the cache.
	hotspotSoftWait = 25 * time.Millisecond
	// hotspotComputeTimeout bounds a ranking that outlives the call that
	// started it.
	hotspotComputeTimeout = 30 * time.Second
	// hotspotCacheSize is how many rankings are kept: the advisories' one and
	// a few the hotspots tool was asked for, per HEAD and index run.
	hotspotCacheSize = 8
)

// hotspotKey is what a ranking depends on: the repository's history up to
// HEAD, and the index run whose files it is ranked against. The run, not the
// index's content stamp: a save in watch mode changes the stamp, and ranking
// again on every save would leave context without hotspots while someone
// edits. A key with no head (HEAD unreadable) is never kept.
type hotspotKey struct {
	repo  string
	head  string
	runID int64
	// opts is what was ranked: window, limit, path, tests. Every field is
	// comparable, so two questions share a ranking only when they asked the
	// same one.
	opts hotspots.Options
}

// hotspotFlight is one ranking, in flight or done. rep and err are written
// before done is closed and only read after.
type hotspotFlight struct {
	done chan struct{}
	rep  *hotspots.Report
	err  error
}

// hotspotCache runs at most one ranking per key at a time and keeps the
// finished ones, at most hotspotCacheSize of them, evicting the oldest. It is
// shared by a server's scoped views, like the other caches over one index.
type hotspotCache struct {
	mu      sync.Mutex
	entries map[hotspotKey]*hotspotFlight
	order   []hotspotKey
}

func newHotspotCache() *hotspotCache {
	return &hotspotCache{entries: map[hotspotKey]*hotspotFlight{}}
}

// rank returns the ranking for key, starting it when none is cached or in
// flight. wait bounds how long to wait for it; zero waits until it finishes
// or ctx is done. ready is false when the wait ran out first, and the ranking
// carries on for the next call. It runs detached from ctx's cancellation, for
// that next call, within hotspotComputeTimeout.
//
// A ranking that failed, was cut short by its walk's time budget, or has no
// HEAD in its key is handed to the callers waiting on it and not kept.
func (c *hotspotCache) rank(ctx context.Context, key hotspotKey, wait time.Duration,
	compute func(context.Context) (*hotspots.Report, error)) (rep *hotspots.Report, ready bool, err error) {
	c.mu.Lock()
	f, ok := c.entries[key]
	if !ok {
		f = &hotspotFlight{done: make(chan struct{})}
		c.entries[key] = f
		c.order = append(c.order, key)
		for len(c.order) > hotspotCacheSize {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		go c.run(context.WithoutCancel(ctx), key, f, compute)
	}
	c.mu.Unlock()

	var timeout <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-f.done:
		return f.rep, true, f.err
	case <-timeout:
		return nil, false, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

func (c *hotspotCache) run(ctx context.Context, key hotspotKey, f *hotspotFlight,
	compute func(context.Context) (*hotspots.Report, error)) {
	ctx, cancel := context.WithTimeout(ctx, hotspotComputeTimeout)
	defer cancel()
	f.rep, f.err = compute(ctx)
	if f.err != nil || key.head == "" || f.rep == nil || f.rep.Partial {
		c.mu.Lock()
		if c.entries[key] == f {
			delete(c.entries, key)
			c.order = slices.DeleteFunc(c.order, func(k hotspotKey) bool { return k == key })
		}
		c.mu.Unlock()
	}
	close(f.done)
}

// rankHotspots ranks the repository's change hotspots for the advisories,
// through the cache, keyed by the HEAD read from the repository's files.
func (s *Server) rankHotspots(ctx context.Context, runID int64, wait time.Duration) (*hotspots.Report, bool, error) {
	return s.rankHotspotsFor(ctx, runID, hotspots.Options{
		Limit: hotspotAdvisoryRank, CommitWindow: hotspotAdvisoryWindow,
	}, wait, nil)
}

// rankHotspotsFor is one ranking through the cache: the same options on the
// same HEAD and index run are ranked once, and calls that arrive while it runs
// share it. A kept Report is shared by every caller and must not be modified.
func (s *Server) rankHotspotsFor(ctx context.Context, runID int64, opts hotspots.Options, wait time.Duration,
	onStep func(step, n int)) (*hotspots.Report, bool, error) {
	key := hotspotKey{repo: s.deps.Config.RepoRoot, runID: runID, opts: opts}
	if key.repo != "" {
		head, err := acquiregit.ResolveHeadSHA(ctx, key.repo)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}
		if err == nil {
			key.head = head
		}
	}
	return s.hotspots.rank(ctx, key, wait, func(ctx context.Context) (*hotspots.Report, error) {
		return hotspots.RankProgress(ctx, s.deps.History, s.deps.Registry, runID, opts, onStep)
	})
}
