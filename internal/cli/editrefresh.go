package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/lease"
	"github.com/sutrakam/graphlume/internal/lockfile"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/sched"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// editRefresher re-indexes the files an agent changed before the server
// answers its next question (mcp.Refresher). See internal/mcp/refresh.go for
// why; this is how.
//
// THE COST, MEASURED. Comparing the working tree with the index (size and
// modification time, hashing only what differs) took 0.2 s on this
// repository's 1,900 files and 0.4-0.6 s on a 25,000-file one. Paid on every
// call that is too much, so a check runs at most every checkFloor, and the
// interval stretches to ten times the last check's duration: the check never
// takes more than about a tenth of the server's time, whatever the size of
// the tree. Re-indexing a changed file is the incremental path the watcher
// and the git hooks use, a few milliseconds a file.
//
// ONE WRITER AT A TIME. A git hook's background pass and `--watch` write the
// same index, and all three take .graphlume/reindex.lock. A call waits up to
// lockWait for it, long enough for a watcher's pass over a just-saved file to
// land so the answer includes it; past that the answer is given as the index
// stands and says another update was running.
//
// THE AGENT'S OWN CONNECTION STAYS READ-ONLY. The refresher opens its own
// writable handle, lazily, and never migrates the schema: an index that is
// behind this build is reported once and left for `graphlume migrate`.
type editRefresher struct {
	g        *Global
	dbPath   string
	lockPath string

	mu   sync.Mutex
	last time.Time // when the last check began
	// gitMark is the repository's HEAD and index-state token as of the last
	// call; a call that finds it changed (stash, reset --hard, checkout) checks
	// at once instead of waiting out the interval. markMu guards it: a check
	// holds mu for seconds and the comparison must not wait.
	markMu  sync.Mutex
	gitMark string
	// dirty is set by Invalidate (an edit tool wrote a file) and makes the
	// next Refresh check at once. Atomic rather than under mu: a check in
	// progress holds mu for seconds, and the edit's answer must not wait.
	dirty    atomic.Bool
	interval time.Duration
	// disk, when set, is the server's comparison of the files on disk with
	// the index: a stat of what it last saw that finds a difference makes
	// the next check run at once (so an edit made inside the interval is in
	// the next answer), and each check hands it its walk (seed). busyUntil
	// (Unix ns) is the back-off after another writer held the lock, which a
	// difference does not cut short.
	disk      *diskComparer
	busyUntil atomic.Int64

	disabled error // set once when checking cannot work for good

	// openFailures counts consecutive failures to open the writable handle;
	// openRetryAt is when the next attempt may run. A failure is retried
	// with a delay that doubles from openRetryFloor up to openRetryCeiling.
	openFailures int
	openRetryAt  time.Time
	openErr      error
	// now and openHook are test seams. openHook, when set, runs in place of
	// opening the handle; errStopAfterOpen from it ends the check cleanly.
	now      func() time.Time
	openHook func() error

	// Embedding is queued after a check, never run inside a call. embedWant
	// holds the run to embed (0 none); embedKick wakes the worker; embedStop
	// ends it on Close. embedHook is a test seam.
	embedOnce sync.Once
	embedWant atomic.Int64
	embedKick chan struct{}
	embedStop chan struct{}
	embedDone chan struct{}
	embedHook func(ctx stdctx.Context, runID int64)
	embedReg  atomic.Pointer[registry.Registry]

	// async is freshness.async_refresh: checks run on queue, off the call.
	async bool
	// answerWait is how long a call waits for its check without
	// freshness.async_refresh; past it the check goes on off the call. Zero
	// or less runs the check inside the call, to its end.
	answerWait time.Duration
	queue      *sched.Queue
	asyncMu    sync.Mutex // guards queue, queueClosed, asyncOut, asyncBusy
	// queueClosed is set by Close: ensureQueue hands out only a closed queue.
	queueClosed bool
	asyncOut    devmcp.RefreshOutcome // the last finished check, Refreshed not yet handed out
	asyncBusy   bool                  // a check is queued or running
	// queued is the check on the queue that has not started (refreshWithin),
	// and runningSince when the check now running began, zero when none is.
	queued       *queuedCheck
	runningSince time.Time
	checkHook    func(stdctx.Context) devmcp.RefreshOutcome // test seam replacing checkNow

	// lease is freshness.writer_lease: only the process holding it writes.
	lease     *lease.Lease
	stopLease func()

	db     *store.DB
	reg    *registry.Registry
	walker *fs.Walker

	// The work one call may do, so a branch switch of thousands of files
	// never blocks a tool call for minutes. See refreshInBackground.
	maxFiles   int           // files re-indexed inside one call
	syncBudget time.Duration // and about this long, when positive
	chunk      int           // files per background step

	// Background state. bgMu guards it; the goroutine never takes mu.
	bgMu        sync.Mutex
	bgPending   int      // changed files the background pass has yet to do
	bgDone      []string // files the finished background pass re-indexed, handed out once
	bgCancel    stdctx.CancelFunc
	bgFinished  chan struct{}
	beforeChunk func() // test hook, run before each background step
}

const (
	checkFloor   = 2 * time.Second
	checkCeiling = 30 * time.Second
	checkFactor  = 10
	lockWait     = 2 * time.Second

	openRetryFloor   = 2 * time.Second
	openRetryCeiling = 5 * time.Minute

	// asyncEditWait is how long, after the agent's own edit, a call waits for
	// the check so its answer includes that edit when the check is quick.
	asyncEditWait = 1500 * time.Millisecond

	// refreshMaxFiles bounds the files one call re-indexes before it answers.
	// Measured on a C repository: about 0.45 s fixed (resolving the changed
	// files' references) plus about 0.1 s a file, so 20 files is about 2.5 s,
	// the longest a tool call should wait. Anything beyond is finished by a
	// background pass that holds the same reindex.lock.
	refreshMaxFiles = 20
	// refreshSyncBudget is the time a call may spend before it answers, in
	// the same units: the files it takes are chosen so they fit, up to
	// refreshMaxFiles. The count alone put a call at 9 s on a loaded machine.
	refreshSyncBudget = 2500 * time.Millisecond
	// syncFirstStep is how many files a call re-indexes before it knows what
	// a file costs.
	syncFirstStep = 5
	// refreshChunk is the background pass's step: large enough to amortise the
	// fixed cost, small enough that Close and progress reports stay prompt.
	refreshChunk = 100
)

// refreshAnswerWait is how long a tool call waits for the edit check before
// it answers from the index as committed (editRefresher.answerWait): the
// longest a tool call should wait, as refreshSyncBudget is for the files it
// takes. A variable so the tests, which read a check's own outcome, run it
// inside the call.
var refreshAnswerWait = refreshSyncBudget

// errStopAfterOpen lets a test end a check cleanly right after the open step.
var errStopAfterOpen = errors.New("stop after open (test)")

func newEditRefresher(g *Global, dbPath string) *editRefresher {
	r := &editRefresher{
		g:          g,
		dbPath:     dbPath,
		lockPath:   filepath.Join(filepath.Dir(dbPath), "reindex.lock"),
		interval:   checkFloor,
		maxFiles:   refreshMaxFiles,
		syncBudget: refreshSyncBudget,
		chunk:      refreshChunk,
		now:        time.Now,
		async:      g.Config().Freshness.Async(),
		answerWait: refreshAnswerWait,
	}
	if r.async {
		r.queue = sched.New(priorityAging)
	}
	return r
}

// Refresh implements mcp.Refresher. The check runs on the refresher's queue,
// off the call, and the call waits for it: without freshness.async_refresh up
// to answerWait, which a check of a few files ends well inside, so the answer
// includes what it found; with it, up to asyncEditWait and only after the
// agent's own edit. A call that stops waiting answers from the index as
// committed and reports Pending, so the answer says a refresh is under way; a
// reader never sees an atomic pass part way (pipeline.AtomicPass). The files
// the check re-indexed are handed to the first call after it ends.
//
// Waiting without a limit put every tool call behind the whole check: 5 to
// 13 s after a one-file Go edit on a repository of 800 Go files, for the call
// that started the check and for each one that arrived while it ran.
func (r *editRefresher) Refresh(ctx stdctx.Context) devmcp.RefreshOutcome {
	if !r.async {
		if r.answerWait <= 0 {
			return r.run(ctx)
		}
		return r.refreshWithin(ctx)
	}
	ownEdit := r.dirty.Load()
	r.asyncMu.Lock()
	r.asyncBusy = true
	r.asyncMu.Unlock()
	queue := r.ensureQueue()
	done := queue.Submit("check", prioAgent, func(jctx stdctx.Context) {
		out := r.run(jctx)
		r.asyncMu.Lock()
		defer r.asyncMu.Unlock()
		r.asyncBusy = false
		out.Refreshed = append(r.asyncOut.Refreshed, out.Refreshed...)
		r.asyncOut = out
	})
	if ownEdit {
		select {
		case <-done:
		case <-time.After(asyncEditWait):
		case <-ctx.Done():
		}
	}
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	out := r.asyncOut
	r.asyncOut.Refreshed = nil
	if r.asyncBusy && out.Pending == 0 {
		// Unknown how many yet: one says "a check is under way".
		out.Pending = 1
	}
	return out
}

// queuedCheck is a check on the refresher's queue that has not started.
type queuedCheck struct {
	done <-chan struct{}
	// since is what a call's wait for the check is counted from: when it
	// was queued, or, queued behind a running check, when that one began.
	since time.Time
}

// refreshWithin is Refresh without freshness.async_refresh: the call waits
// for a check that starts after it arrived, up to answerWait.
//
// Calls share the one check that is queued and not yet started, so calls
// arriving faster than checks end never build a queue. The wait is counted
// once for a check, not once for each call: a call that arrives while a check
// has already run past answerWait answers at once.
func (r *editRefresher) refreshWithin(ctx stdctx.Context) devmcp.RefreshOutcome {
	queue := r.ensureQueue()
	r.asyncMu.Lock()
	job := r.queued
	if job == nil {
		job = &queuedCheck{since: time.Now()}
		if !r.runningSince.IsZero() {
			job.since = r.runningSince
		}
		r.queued = job
		job.done = queue.Submit("check", prioAgent, func(jctx stdctx.Context) {
			r.asyncMu.Lock()
			if r.queued == job {
				r.queued = nil
			}
			r.runningSince = time.Now()
			r.asyncMu.Unlock()
			out := r.run(jctx)
			r.asyncMu.Lock()
			defer r.asyncMu.Unlock()
			r.runningSince = time.Time{}
			out.Refreshed = append(r.asyncOut.Refreshed, out.Refreshed...)
			r.asyncOut = out
		})
	}
	wait := r.answerWait - time.Since(job.since)
	r.asyncMu.Unlock()

	finished := false
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-job.done:
			finished = true
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	} else {
		select {
		case <-job.done:
			finished = true
		default:
		}
	}
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	out := r.asyncOut
	r.asyncOut.Refreshed = nil
	if !finished && out.Pending == 0 {
		// Unknown how many yet: one says "a check is under way".
		out.Pending = 1
	}
	return out
}

// ensureQueue returns the refresher's queue, creating it on first use. After
// Close it returns a closed queue, which runs nothing, so a call racing Close
// cannot leave a queue (and its goroutine) behind.
func (r *editRefresher) ensureQueue() *sched.Queue {
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	if r.queue == nil {
		r.queue = sched.New(priorityAging)
		if r.queueClosed {
			r.queue.Close() // empty: returns at once
		}
	}
	return r.queue
}

// run is one check: checkNow, or the test seam.
func (r *editRefresher) run(ctx stdctx.Context) devmcp.RefreshOutcome {
	if r.gitMoved(ctx) {
		r.dirty.Store(true)
	}
	if r.disk != nil && time.Now().UnixNano() >= r.busyUntil.Load() && r.disk.suspect(ctx) {
		r.dirty.Store(true)
	}
	if r.lease != nil && !r.lease.IsLeader() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.dirty.Swap(false) && !r.last.IsZero() && time.Since(r.last) < r.interval {
			return devmcp.RefreshOutcome{LastCheck: r.last}
		}
		r.last = time.Now()
		return r.followerCheck(ctx)
	}
	if r.checkHook != nil {
		return r.checkHook(ctx)
	}
	return r.checkNow(ctx)
}

// gitMoved reports whether HEAD or the index state differs from the previous
// call's. The first call only records them. A mark that cannot be read counts
// as unchanged, so a repository without git costs nothing here.
func (r *editRefresher) gitMoved(ctx stdctx.Context) bool {
	mark, err := git.StateMark(ctx, r.g.Config().RepoRoot)
	if err != nil || mark == "" {
		return false
	}
	r.markMu.Lock()
	defer r.markMu.Unlock()
	moved := r.gitMark != "" && r.gitMark != mark
	r.gitMark = mark
	return moved
}

// checkNow is one check, run to the point of answering. Calls are serialised:
// one that arrives while a check runs waits for it, which is what makes its
// answer include the edits that check found.
func (r *editRefresher) checkNow(ctx stdctx.Context) devmcp.RefreshOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disabled != nil {
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: r.disabled}
	}
	if r.openFailures > 0 && r.now().Before(r.openRetryAt) {
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: r.openErr}
	}
	// A background pass is finishing an earlier call's work and holds the
	// lock: report its progress, and the files it re-indexed once it is done.
	if pending, done := r.background(); pending > 0 {
		return devmcp.RefreshOutcome{LastCheck: r.last, Pending: pending}
	} else if len(done) > 0 {
		return devmcp.RefreshOutcome{LastCheck: r.last, Refreshed: done}
	}
	pendingPath := filepath.Join(filepath.Dir(r.lockPath), "reindex.pending")
	hasPending := false
	if _, err := os.Stat(pendingPath); err == nil { //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		hasPending = true
	}
	throttle := r.interval
	if hasPending && throttle > checkFloor {
		throttle = checkFloor
	}
	if op, ok := git.OperationInProgress(r.g.Config().RepoRoot); ok {
		return devmcp.RefreshOutcome{LastCheck: r.last, HeldOp: op}
	}
	if !r.dirty.Swap(false) && !r.last.IsZero() && time.Since(r.last) < throttle {
		return devmcp.RefreshOutcome{LastCheck: r.last}
	}

	lock, err := acquireIndexLock(ctx, r.lockPath, prioAgent, lockWait, r.g.Config().Freshness.Fair())
	if err != nil {
		if errors.Is(err, fs.ErrLocked) {
			r.last = time.Now()
			// Back off so subsequent calls in a busy window don't repeatedly block for lockWait.
			if r.interval < checkCeiling {
				r.interval = min(max(r.interval, checkFloor)*2, checkCeiling)
			}
			r.busyUntil.Store(r.last.Add(r.interval).UnixNano())
			return devmcp.RefreshOutcome{LastCheck: r.last, Busy: true}
		}
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: err}
	}
	if r.disk != nil {
		r.disk.writing()
	}
	var pendingSeen time.Time
	if fi, err := os.Stat(pendingPath); err == nil { //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		pendingSeen = fi.ModTime()
	}
	handedOver := false
	defer func() {
		if !handedOver {
			_ = lock.Unlock()
		}
	}()

	var openErr error
	if r.openHook != nil {
		openErr = r.openHook()
	} else {
		openErr = r.open(ctx)
	}
	if errors.Is(openErr, errStopAfterOpen) {
		r.openFailures, r.openErr = 0, nil
		return devmcp.RefreshOutcome{LastCheck: r.last}
	}
	if openErr != nil {
		r.openFailures++
		delay := openRetryFloor << min(r.openFailures-1, 20)
		if delay > openRetryCeiling || delay <= 0 {
			delay = openRetryCeiling
		}
		r.openRetryAt, r.openErr = r.now().Add(delay), openErr
		r.g.Log().Warn("not checking edits before answering; will retry", "error", openErr, "retry_in", delay)
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: openErr}
	}
	r.openFailures, r.openErr = 0, nil
	run, err := r.reg.CurrentRun(ctx)
	if err != nil {
		// No committed index: the tools answer with guidance, and there is
		// nothing to bring up to date.
		return devmcp.RefreshOutcome{}
	}

	began := time.Now()
	// Diffed as the build that made the index. Diffing as this build would,
	// after an upgrade, mark every file changed and re-parse the repository
	// inside one request; that is `graphlume index`'s work, and it says so.
	changes, err := pipeline.DiffWith(ctx, r.reg, run.ID, r.walker, run.ProducerVersion, pipeline.DiffOptions{})
	took := time.Since(began)
	r.last = began
	r.interval = min(max(checkFloor, checkFactor*took), checkCeiling)
	if err != nil {
		return devmcp.RefreshOutcome{LastCheck: began, Err: fmt.Errorf("compare the working tree: %w", err)}
	}

	var paths []string
	touched := false
	for _, ch := range changes {
		switch {
		case ch.Kind != pipeline.ChangeSame:
			paths = append(paths, ch.Path)
		case ch.Touched:
			touched = true
		}
	}
	if len(paths) == 0 && !touched {
		// Nothing to write. Writing anyway would re-stamp the run, which
		// makes every cache in the server reload for no change at all.
		// Except the pending set: rows left by a pass killed between a step
		// and dropping its files name files as mid-update, and the tree
		// matches the index, so none is. Clearing them stamps nothing.
		if err := r.reg.SetPendingChanges(ctx, run.ID, nil); err != nil {
			return devmcp.RefreshOutcome{LastCheck: began, Err: fmt.Errorf("clear the pending set: %w", err)}
		}
		r.settled(pendingPath, pendingSeen, began)
		r.seedDisk(ctx, changes, began, nil)
		return devmcp.RefreshOutcome{LastCheck: began}
	}

	if r.maxFiles > 0 && len(paths) > r.maxFiles {
		out, err := r.refreshInBackground(ctx, run, changes, paths, began, lock, pendingSeen)
		handedOver = err == nil
		if err != nil {
			return devmcp.RefreshOutcome{LastCheck: began, Err: fmt.Errorf("re-index changed files: %w", err)}
		}
		return out
	}

	stats, err := pipeline.Refresh(ctx, r.reg, run.ID, r.walker, pipeline.RefreshOptions{
		RunningAs: run.ProducerVersion,
		// Inside a tool call: a queue of re-resolution an earlier pass left
		// is drained by `graphlume index` or the background writer.
		LeaveResolveQueue: true,
		Root:              r.g.Config().RepoRoot,
		Vectors:           r.g.semanticRuntime().vectors(),
		Engine:            pipeline.EngineFrom(r.g.Config().IncrementalEngine),
		GoTypesScope:      r.g.Config().GoTypesScope,
		GoVariants:        pipeline.GoVariants{GOOS: r.g.Config().GoGOOS, Tags: r.g.Config().GoBuildTags},
		GoTypes:           goTypesSession(),
		// reindex.lock is held (acquired above).
		Atomic: atomicPassUnderLock(r.g.Config()),
	})
	if err != nil {
		return devmcp.RefreshOutcome{LastCheck: began, Err: fmt.Errorf("re-index changed files: %w", err)}
	}
	r.requestEmbed(run.ID)
	r.settled(pendingPath, pendingSeen, began)
	if stats.Remaining == 0 {
		// The files a parse limit left as the index holds them still differ.
		r.seedDisk(ctx, changes, began, append(append([]string(nil), stats.VanishedKept...), stats.ParseTooSlow...))
	}
	r.g.Log().Info("re-indexed files changed since the last answer", "files", len(paths), "took", time.Since(began).Round(time.Millisecond))
	return devmcp.RefreshOutcome{LastCheck: began, Refreshed: paths}
}

// seedDisk hands the check's walk to the server's comparison with the files
// on disk, so the answer to this call does not walk the tree again.
func (r *editRefresher) seedDisk(ctx stdctx.Context, changes []pipeline.FileChange, began time.Time, remaining []string) {
	r.busyUntil.Store(0)
	if r.disk != nil {
		r.disk.seed(ctx, changes, r.walker.Dirs(), began, remaining)
	}
}

// settled records a successful check: the stamp for followers, and the
// pending trigger removed if no newer one arrived while the check ran.
func (r *editRefresher) settled(pendingPath string, seen, began time.Time) {
	if !seen.IsZero() {
		if fi, err := os.Stat(pendingPath); err == nil && !fi.ModTime().After(seen) { //nolint:gosec // G703: built from the project's own .graphlume directory or index path
			_ = os.Remove(pendingPath) //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		}
	}
	_ = writeRefreshStamp(filepath.Dir(r.lockPath), began)
}

// background reports the files a background pass has left, or, once it has
// finished, the files it re-indexed (once).
func (r *editRefresher) background() (pending int, done []string) {
	r.bgMu.Lock()
	defer r.bgMu.Unlock()
	if r.bgPending > 0 {
		return r.bgPending, nil
	}
	done, r.bgDone = r.bgDone, nil
	return 0, done
}

// refreshInBackground handles a change set larger than one call's budget: it
// re-indexes the first maxFiles files now, then hands the rest, and the
// reindex.lock, to a goroutine and answers with how many remain. Files the
// background pass has not reached still differ from the index, so a pass that
// fails part way loses nothing: the next check finds them again.
func (r *editRefresher) refreshInBackground(
	ctx stdctx.Context, run *model.IndexRun, changes []pipeline.FileChange, paths []string,
	began time.Time, lock *heldLock, pendingSeen time.Time,
) (devmcp.RefreshOutcome, error) {
	var work, touched []pipeline.FileChange
	for _, ch := range changes {
		switch {
		case ch.Kind != pipeline.ChangeSame:
			work = append(work, ch)
		case ch.Touched:
			touched = append(touched, ch)
		}
	}
	if _, err := r.reg.BackfillDefinitionText(ctx, run.ID); err != nil {
		return devmcp.RefreshOutcome{}, err
	}
	// The run's pending set names the files not applied yet, as a sliced
	// refresh records them (it replaces rows an earlier pass left); step
	// drops each batch once it is applied.
	pending := make([]registry.PendingChange, len(work))
	for i, ch := range work {
		pending[i] = registry.PendingChange{Path: ch.Path, Kind: string(ch.Kind)}
	}
	if err := r.reg.SetPendingChanges(ctx, run.ID, pending); err != nil {
		return devmcp.RefreshOutcome{}, err
	}
	// At most maxFiles files, and, when syncBudget is set, about that long:
	// the first step is a few files, and each later one is sized from what
	// the files so far cost, so a slow machine or a heavy file stops sooner
	// than a count would. Always at least the first step, so a call makes
	// progress however slow the files are.
	taken := 0
	started := time.Now()
	for taken < r.maxFiles {
		n := r.maxFiles - taken // no time cap: one step of every file allowed
		if r.syncBudget > 0 {
			n = min(syncFirstStep, n)
			if taken > 0 {
				elapsed := time.Since(started)
				perFile := elapsed / time.Duration(taken)
				if elapsed >= r.syncBudget || perFile <= 0 {
					break
				}
				n = min(int((r.syncBudget-elapsed)/perFile), r.maxFiles-taken)
				if n < 1 {
					break
				}
			}
		}
		if err := r.step(ctx, run, work[taken:taken+n]); err != nil {
			return devmcp.RefreshOutcome{}, err
		}
		taken += n
	}
	first := work[:taken]
	later := work[taken:]
	rest := append(append([]pipeline.FileChange(nil), later...), touched...)
	remaining := len(later)
	r.g.Log().Info("re-indexing a large edit in the background", "files", len(paths), "now", len(first), "remaining", remaining)

	bgCtx, cancel := stdctx.WithCancel(stdctx.Background())
	finished := make(chan struct{})
	r.bgMu.Lock()
	r.bgPending, r.bgCancel, r.bgFinished = remaining, cancel, finished
	r.bgMu.Unlock()
	go r.drain(bgCtx, run, rest, remaining, later, began, lock, finished, pendingSeen)

	refreshed := make([]string, 0, len(first))
	for _, ch := range first {
		refreshed = append(refreshed, ch.Path)
	}
	return devmcp.RefreshOutcome{LastCheck: began, Refreshed: refreshed, Pending: remaining}, nil
}

// step re-indexes one batch of changes and brings the run's recorded health
// and figures up to date, as pipeline.Refresh does after a pass.
func (r *editRefresher) step(ctx stdctx.Context, run *model.IndexRun, batch []pipeline.FileChange) error {
	stats, err := pipeline.Incremental(ctx, r.reg, run.ID, r.walker, batch, pipeline.IncrementalOptions{
		Resolve: true, Root: r.g.Config().RepoRoot, Vectors: r.g.semanticRuntime().vectors(),
		Engine:       pipeline.EngineFrom(r.g.Config().IncrementalEngine),
		GoTypesScope: r.g.Config().GoTypesScope,
		GoVariants:   pipeline.GoVariants{GOOS: r.g.Config().GoGOOS, Tags: r.g.Config().GoBuildTags},
		GoTypes:      goTypesSession(),
	})
	if err != nil {
		return err
	}
	applied := make([]string, 0, len(batch))
	for _, ch := range batch {
		if ch.Kind != pipeline.ChangeSame {
			applied = append(applied, ch.Path)
		}
	}
	if err := r.reg.DropPendingChanges(ctx, run.ID, applied); err != nil {
		return err
	}
	if stats.Added+stats.Modified+stats.Deleted > 0 {
		if err := r.reg.RefreshRunHealth(ctx, run.ID); err != nil {
			return err
		}
		return r.reg.RefreshRunStats(ctx, run.ID)
	}
	return nil
}

// drain re-indexes the rest in steps, then stamps the run as pipeline.Refresh
// does (only now: a half-finished pass has not made the index this build's
// work), and releases the lock. It is the lock's owner from the hand-over.
func (r *editRefresher) drain(
	ctx stdctx.Context, run *model.IndexRun, rest []pipeline.FileChange, pending int,
	listed []pipeline.FileChange, began time.Time, lock *heldLock, finished chan struct{}, pendingSeen time.Time,
) {
	defer close(finished)
	defer func() { _ = lock.Unlock(); r.requestEmbed(run.ID) }()
	var failure error
	yielded := false
	remaining := pending
	for len(rest) > 0 && failure == nil {
		if r.beforeChunk != nil {
			r.beforeChunk()
		}
		// A command (index, resolve, migrate...) waiting for the lock goes
		// first: stop between steps and let it in. What is left is still
		// changed on disk, so the next check picks it up, as after a failure.
		if commandWaiting(r.lockPath) {
			yielded = true
			break
		}
		n := min(r.chunk, len(rest))
		if err := r.step(ctx, run, rest[:n]); err != nil {
			failure = err
			break
		}
		for _, ch := range rest[:n] {
			if ch.Kind != pipeline.ChangeSame {
				remaining--
			}
		}
		rest = rest[n:]
		r.bgMu.Lock()
		// Never zero before the pass has stamped the run and listed what it
		// did: a call that saw zero would take the lock this goroutine still
		// holds, and find nothing to report.
		r.bgPending = max(remaining, 1)
		r.bgMu.Unlock()
	}
	if yielded {
		r.bgMu.Lock()
		r.bgPending = 0
		r.bgMu.Unlock()
		r.g.Log().Info("background re-index stepped aside for a waiting command; the next check picks up the rest", "left", remaining)
		return
	}
	if failure == nil {
		if err := r.reg.StampProducer(ctx, run.ID, run.ProducerVersion); err != nil {
			failure = err
		} else if err := r.reg.MarkUpdated(ctx, run.ID, began.Unix()); err != nil {
			failure = err
		} else {
			r.settled(filepath.Join(filepath.Dir(r.lockPath), "reindex.pending"), pendingSeen, began)
		}
	}
	r.bgMu.Lock()
	defer r.bgMu.Unlock()
	r.bgPending = 0
	if failure != nil {
		if ctx.Err() == nil {
			r.g.Log().Warn("background re-index stopped; the next check picks up the rest", "error", failure)
		}
		return
	}
	for _, ch := range listed {
		r.bgDone = append(r.bgDone, ch.Path)
	}
	r.g.Log().Info("background re-index finished", "files", len(listed), "took", time.Since(began).Round(time.Millisecond))
}

// requestEmbed asks for the run's new definitions to be embedded soon. It
// never blocks: requests made while one is pending fold into it.
func (r *editRefresher) requestEmbed(runID int64) {
	r.embedOnce.Do(r.startEmbedder)
	r.embedWant.Store(runID)
	select {
	case r.embedKick <- struct{}{}:
	default:
	}
}

func (r *editRefresher) startEmbedder() {
	r.embedKick = make(chan struct{}, 1)
	r.embedStop = make(chan struct{})
	r.embedDone = make(chan struct{})
	stop, kick, done := r.embedStop, r.embedKick, r.embedDone
	go func() {
		defer close(done)
		ctx, cancel := stdctx.WithCancel(stdctx.Background())
		defer cancel()
		go func() { <-stop; cancel() }()
		for {
			select {
			case <-stop:
				return
			case <-kick:
			}
			runID := r.embedWant.Swap(0)
			if runID == 0 {
				continue
			}
			if r.embedHook != nil {
				r.embedHook(ctx, runID)
				continue
			}
			slot, err := acquireBackgroundSlot(ctx, 0) // before the lock: see governor.go
			if err != nil {
				continue // the machine is busy; the next check asks again
			}
			lock, err := acquireIndexLock(ctx, r.lockPath, prioIdle, 0, r.g.Config().Freshness.Fair())
			if err != nil {
				slot.Release()
				// Busy: whoever holds the lock is writing, and the next
				// check after it asks again.
				continue
			}
			if reg := r.embedReg.Load(); reg != nil {
				r.g.semanticRuntime().embed(ctx, reg, runID)
			}
			_ = lock.Unlock()
			slot.Release()
		}
	}()
}

// open prepares the writable handle and the walker on first use.
func (r *editRefresher) open(ctx stdctx.Context) error {
	if r.reg != nil {
		return nil
	}
	db, err := openWritableCurrent(ctx, r.dbPath)
	if err != nil {
		return fmt.Errorf("open the index for writing: %w; run 'graphlume migrate' if the schema is behind", err)
	}
	if err := reRedactOnOpen(ctx, r.g, db); err != nil {
		_ = db.Close()
		return err
	}
	walker, err := fs.NewWalker(r.g.Config().RepoRoot, r.g.Config())
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("prepare discovery: %w", err)
	}
	r.db, r.reg, r.walker = db, registry.New(db), walker
	r.embedReg.Store(r.reg)
	return nil
}

// Close releases the writable handle.
func (r *editRefresher) Close() {
	if r.stopLease != nil {
		r.stopLease() // waits for the hint poll, so nothing submits after this
	}
	// Read under asyncMu, which ensureQueue holds, and closed outside it: the
	// queue's last jobs take asyncMu themselves.
	r.asyncMu.Lock()
	r.queueClosed = true
	queue := r.queue
	r.asyncMu.Unlock()
	if queue != nil {
		queue.Close()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bgMu.Lock()
	cancel, finished := r.bgCancel, r.bgFinished
	r.bgMu.Unlock()
	if cancel != nil {
		cancel()
		<-finished
	}
	if r.embedStop != nil {
		close(r.embedStop)
		<-r.embedDone
		r.embedStop = nil
	}
	if r.db != nil {
		_ = r.db.Close()
		r.db, r.reg = nil, nil
		r.embedReg.Store(nil)
	}
}

// lockWithin takes the index's write lock, waiting up to d for whoever holds
// it, and names this process in the sidecar. It returns fs.ErrLocked when d
// passes first.
func lockWithin(ctx stdctx.Context, path string, d time.Duration) (*heldLock, error) {
	l, err := lockfile.Within(ctx, path, d)
	if err != nil {
		return nil, err
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(path)}, nil
}

// Invalidate implements mcp.Invalidator: the next Refresh checks the working
// tree at once, whatever the throttle says.
func (r *editRefresher) Invalidate() { r.dirty.Store(true) }
