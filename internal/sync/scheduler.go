// Package sync keeps the repositories of a server of many (serve --all
// --sync) current with their remotes: each is synced on a schedule
// (sync.interval) and when a push webhook names it. What one sync does is the
// caller's (fetch, then an update built in staging and swapped in); this
// package decides when, and that one repository is never synced twice at
// once.
package sync

import (
	"context"
	"log/slog"
	gosync "sync"
	"time"
)

// Func syncs one repository. Its error is logged; the next trigger tries
// again.
type Func func(ctx context.Context, repo string) error

// Options configure a Scheduler.
type Options struct {
	// Interval between scheduled syncs of every repository; 0 syncs only
	// when triggered (a webhook).
	Interval time.Duration
	// Repos are the ids that may be synced.
	Repos []string
	// Sync does the work for one repository.
	Sync Func
	// Logger receives failed syncs; nil discards them.
	Logger *slog.Logger
}

// repoState is one repository's place in the schedule. While a sync runs,
// pending records that another trigger came in: however many come, one more
// sync follows, because it reads the remote as it is then.
type repoState struct {
	running bool
	pending bool
}

// Scheduler runs syncs. Build it with NewScheduler.
type Scheduler struct {
	ctx  context.Context
	opts Options

	mu    gosync.Mutex
	state map[string]*repoState
	wg    gosync.WaitGroup
}

// NewScheduler prepares a scheduler whose syncs run under ctx.
func NewScheduler(ctx context.Context, opts Options) *Scheduler {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Scheduler{ctx: ctx, opts: opts, state: make(map[string]*repoState, len(opts.Repos))}
	for _, r := range opts.Repos {
		s.state[r] = &repoState{}
	}
	return s
}

// Run triggers every repository each interval until the context ends, then
// waits for the syncs in flight. With no interval it only waits.
func (s *Scheduler) Run() {
	defer s.Wait()
	if s.opts.Interval <= 0 {
		<-s.ctx.Done()
		return
	}
	t := time.NewTicker(s.opts.Interval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			for _, r := range s.opts.Repos {
				s.Trigger(r)
			}
		}
	}
}

// Trigger asks for a sync of repo. It reports false for a repository this
// scheduler does not sync. A sync already running for repo is followed by
// exactly one more, whatever number of triggers arrive while it runs.
func (s *Scheduler) Trigger(repo string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state[repo]
	if !ok {
		return false
	}
	if s.ctx.Err() != nil {
		return true
	}
	if st.running {
		st.pending = true
		return true
	}
	st.running = true
	s.wg.Add(1)
	go s.loop(repo, st)
	return true
}

// loop syncs repo until no trigger is pending.
func (s *Scheduler) loop(repo string, st *repoState) {
	defer s.wg.Done()
	for {
		if err := s.opts.Sync(s.ctx, repo); err != nil && s.ctx.Err() == nil {
			s.opts.Logger.Warn("repository sync failed", "repo", repo, "err", err)
		}
		s.mu.Lock()
		if !st.pending || s.ctx.Err() != nil {
			st.running, st.pending = false, false
			s.mu.Unlock()
			return
		}
		st.pending = false
		s.mu.Unlock()
	}
}

// Wait returns when no sync is running.
func (s *Scheduler) Wait() { s.wg.Wait() }
