package pipeline

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/store"
)

// incrementalInSlices applies changes in steps of batch files, stopping to
// start no new step once budget has passed. With batch <= 0, or a change that
// fits one step, it is exactly Incremental.
//
// A step is committed before the next begins, and files not reached still
// differ from the index, so a pass cut short loses nothing: the next one
// finds them again. This is what a pass that takes minutes needs, where one
// transaction-sized unit of work thrown away at a time limit would be started
// over, whole, by every trigger.
// The run's pending set (registry.SetPendingChanges) names the files not
// applied yet, so readers can tell which files are mid-update.
//
// A pass that fits atomic's limits, run under the index lock, is instead
// published whole: see incrementalAtomic. Either way a passive checkpoint
// follows, so the write-ahead log stays bounded.
func incrementalInSlices(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	changes []FileChange,
	opts IncrementalOptions,
	batch int,
	budget time.Duration,
	atomic AtomicPass,
) (IncrementalStats, error) {
	var work, touched []FileChange
	for _, ch := range changes {
		switch {
		case ch.Kind != ChangeSame:
			work = append(work, ch)
		case ch.Touched:
			touched = append(touched, ch)
		}
	}
	defer func() { _ = reg.CheckpointPassive(context.WithoutCancel(ctx)) }()
	if atomic.fits(len(work)) && atomic.LockHeld != nil && atomic.LockHeld() {
		return incrementalAtomic(ctx, reg, runID, walker, work, touched, opts, batch, budget, atomic)
	}
	if batch <= 0 || len(work) <= batch {
		s, err := Incremental(ctx, reg, runID, walker, changes, opts)
		if err != nil {
			return s, err
		}
		return s, reg.SetPendingChanges(ctx, runID, keptPending(s.VanishedKept))
	}
	return incrementalSliced(ctx, reg, runID, walker, work, touched, opts, batch, budget, time.Now(), false, len(work))
}

// incrementalSliced is the sliced pass over work: steps of batch files, each
// committed, until budget has passed since began or ShouldYield says so. A
// pass may stop before its first step only when an earlier part of it
// already applied files (yieldFirst). total is how many changed files the
// whole pass set out to apply, work being what is left of them, so progress
// reads "done of total" across an atomic pass that overran.
func incrementalSliced(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	work, touched []FileChange,
	opts IncrementalOptions,
	batch int,
	budget time.Duration,
	began time.Time,
	yieldFirst bool,
	passTotal int,
) (IncrementalStats, error) {
	if batch <= 0 {
		batch = len(work)
	}
	if err := reg.SetPendingChangesOf(ctx, runID, pendingOf(work), passTotal); err != nil {
		return IncrementalStats{}, err
	}
	var total IncrementalStats
	done := 0
	for done < len(work) {
		if (done > 0 || yieldFirst) && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {
			break
		}
		end := min(done+batch, len(work))
		step := append([]FileChange(nil), work[done:end]...)
		if end == len(work) {
			step = append(step, touched...)
		}
		s, err := Incremental(ctx, reg, runID, walker, step, opts)
		total.add(s)
		if err != nil {
			return total, err
		}
		applied := make([]string, 0, end-done)
		for _, ch := range work[done:end] {
			if !slices.Contains(s.VanishedKept, ch.Path) {
				applied = append(applied, ch.Path)
			}
		}
		if err := reg.DropPendingChanges(ctx, runID, applied); err != nil {
			return total, err
		}
		done = end
	}
	total.Remaining = int64(len(work) - done)
	return total, nil
}

// AtomicPass is when an incremental pass is published whole: as one write
// transaction (registry.BeginPass), so a reader sees the index before the
// pass or after it, never part way. No live index is copied or renamed: the
// pass writes the committed run in place, and WAL readers keep their
// snapshot until it commits, never blocked by it.
//
// A pass qualifies when its changed files number at most Files and their
// estimated cost fits Budget. Its files are written, then resolved and
// type-checked once, and only then published. If writing the files runs past
// twice Budget and the rest would take as long again, the pass stops
// writing, resolves and commits what it has applied (the rest named as
// pending) and goes on in today's yielding slices, so a writer in another
// process is not held behind a pass that turned out much larger than
// estimated (see overran). A larger pass keeps the slices throughout.
// The zero value is off.
type AtomicPass struct {
	// Files is index.atomic_pass_files; 0 turns atomic passes off.
	Files int
	// Budget is index.atomic_pass_budget.
	Budget time.Duration
	// LockHeld reports that the caller holds the index lock (reindex.lock).
	// The transaction begins only after it says so, which fixes the lock
	// order: index lock, then BEGIN IMMEDIATE, never a read later upgraded
	// to a write. nil, or false, keeps the pass sliced.
	LockHeld func() bool

	now     func() time.Time // the pass's clock; time.Now when nil (tests)
	began   func()           // called once BEGIN IMMEDIATE has run (tests)
	stepped func()           // called after each step inside the transaction (tests)
}

// overran reports whether a pass that has written so many of its total files
// stops writing, elapsed after the first of them: what the pass reads before
// it writes says nothing of how long the rest will take. Stopping is not free:
// what is left is a second pass, which chooses, resolves and restores proof
// over the whole run again, far longer than writing a few files (94 files on a
// 3,900-file repository: 4 s of writing, 40 s a pass). So past twice Budget it
// stops only when the rest, at the rate so far, would take as long again.
func (a AtomicPass) overran(elapsed time.Duration, written, total int) bool {
	if elapsed <= 2*a.Budget || written <= 0 {
		return false
	}
	return elapsed*time.Duration(total-written)/time.Duration(written) > 2*a.Budget
}

// atomicPerFile is the estimated cost of applying one changed file, by which
// a pass's estimated work is set against AtomicPass.Budget: 200 files, the
// default limit, estimate the default 2 s.
const atomicPerFile = 10 * time.Millisecond

// atomicStepFiles is the step of an atomic pass given no batch size. The
// overrun check runs before every file; a step is what the tests count.
var atomicStepFiles = 24

// fits reports whether a pass over work changed files qualifies.
func (a AtomicPass) fits(work int) bool {
	if a.Files <= 0 || a.Budget <= 0 || work == 0 || work > a.Files {
		return false
	}
	return time.Duration(work)*atomicPerFile <= a.Budget
}

// incrementalAtomic applies work inside one write pass, resolving and
// type-checking it once after its last file; see AtomicPass. batch is how
// many files a step is, which only the tests' stepped hook counts. A store with no separate writer (in memory) cannot
// hold a pass, and is applied in slices as before.
func incrementalAtomic(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	work, touched []FileChange,
	opts IncrementalOptions,
	batch int,
	budget time.Duration,
	a AtomicPass,
) (IncrementalStats, error) {
	now := a.now
	if now == nil {
		now = time.Now
	}
	wall := time.Now()
	pctx, pass, err := reg.BeginPass(ctx)
	if errors.Is(err, store.ErrNoWritePass) {
		return incrementalSliced(ctx, reg, runID, walker, work, touched, opts, batch, budget, wall, false, len(work))
	}
	if err != nil {
		return IncrementalStats{}, err
	}
	defer func() { _ = pass.Rollback(ctx) }() // after Commit, nothing
	if a.began != nil {
		a.began()
	}
	step := batch
	if step <= 0 {
		// One step for the whole pass would leave the overrun check below
		// nothing to check between.
		step = atomicStepFiles
	}
	// The pending set is written inside the transaction, so no reader sees
	// it unless the pass overruns and commits part way.
	if err := reg.SetPendingChanges(pctx, runID, pendingOf(work)); err != nil {
		return IncrementalStats{}, err
	}
	// One pass over all of it: the files are written one after another and
	// then resolved and type-checked once, at the end, inside the transaction.
	// Resolving after every step ran the Go type check, which covers the whole
	// module, once per step; that alone took a pass of two steps past twice
	// its budget, and the pass published its first step beside the old state
	// of the rest.
	var began time.Time
	written := 0
	one := opts
	one.overrun = func() bool {
		if written++; written == 1 {
			began = now()
		}
		if written%step == 0 && a.stepped != nil {
			a.stepped()
		}
		return a.overran(now().Sub(began), written, len(work))
	}
	changes := make([]FileChange, 0, len(work)+len(touched))
	changes = append(append(changes, work...), touched...)
	total, err := Incremental(pctx, reg, runID, walker, changes, one)
	if err != nil {
		return total, err
	}
	// Overrun: what is written is resolved, and is published with the rest
	// named as pending; the rest goes on in slices.
	left := unappliedOf(work, total.unapplied)
	total.unapplied = nil
	rest := make(map[string]bool, len(left)+len(total.VanishedKept))
	for _, ch := range left {
		rest[ch.Path] = true
	}
	for _, p := range total.VanishedKept {
		rest[p] = true
	}
	applied := make([]string, 0, len(work))
	for _, ch := range work {
		if !rest[ch.Path] {
			applied = append(applied, ch.Path)
		}
	}
	if err := reg.DropPendingChanges(pctx, runID, applied); err != nil {
		return total, err
	}
	if len(left) == 0 && a.stepped != nil {
		a.stepped() // the last step, which no overrun check follows
	}
	if err := pass.Commit(ctx); err != nil {
		return IncrementalStats{}, err
	}
	if len(left) == 0 {
		return total, nil
	}
	more, err := incrementalSliced(ctx, reg, runID, walker, left, touched, opts, batch, budget, wall, true, len(work))
	total.add(more)
	total.Remaining = more.Remaining
	return total, err
}

// incrementalSwitch applies a branch switch's work (every entry a change; see
// switchChanges) in one write pass: the caller holds the index lock, then
// BEGIN IMMEDIATE, as AtomicPass orders them, whatever the number of files.
// The files are evicted and re-added in that transaction one after another
// (parsed ahead, through the parse cache) and resolved once at its end, over
// the changed files and the files that refer to them, so edges into a changed
// file from an unchanged one are kept or bound again.
//
// When the writes overrun (AtomicPass.overran) they stop: what is written is resolved
// and committed, and the rest goes on in yielding slices, as an atomic pass
// that overran does. Without the lock, a budget, or a store that can hold a
// pass, the switch is applied as any change is.
func incrementalSwitch(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	work []FileChange,
	opts IncrementalOptions,
	batch int,
	budget time.Duration,
	a AtomicPass,
) (IncrementalStats, error) {
	if len(work) == 0 || a.Budget <= 0 || a.LockHeld == nil || !a.LockHeld() {
		return incrementalInSlices(ctx, reg, runID, walker, work, opts, batch, budget, a)
	}
	defer func() { _ = reg.CheckpointPassive(context.WithoutCancel(ctx)) }()
	now := a.now
	if now == nil {
		now = time.Now
	}
	wall := time.Now()
	pctx, pass, err := reg.BeginPass(ctx)
	if errors.Is(err, store.ErrNoWritePass) {
		return incrementalSliced(ctx, reg, runID, walker, work, nil, opts, batch, budget, wall, false, len(work))
	}
	if err != nil {
		return IncrementalStats{}, err
	}
	defer func() { _ = pass.Rollback(ctx) }() // after Commit, nothing
	if a.began != nil {
		a.began()
	}
	if err := reg.SetPendingChanges(pctx, runID, pendingOf(work)); err != nil {
		return IncrementalStats{}, err
	}
	one := opts
	var began time.Time
	written := 0
	one.overrun = func() bool {
		if written++; written == 1 {
			began = now()
		}
		return a.overran(now().Sub(began), written, len(work))
	}
	total, err := Incremental(pctx, reg, runID, walker, work, one)
	if err != nil {
		return total, err
	}
	left := unappliedOf(work, total.unapplied)
	rest := make(map[string]bool, len(left)+len(total.VanishedKept))
	for _, ch := range left {
		rest[ch.Path] = true
	}
	for _, p := range total.VanishedKept {
		rest[p] = true
	}
	applied := make([]string, 0, len(work))
	for _, ch := range work {
		if !rest[ch.Path] {
			applied = append(applied, ch.Path)
		}
	}
	if err := reg.DropPendingChanges(pctx, runID, applied); err != nil {
		return total, err
	}
	if err := pass.Commit(ctx); err != nil {
		return IncrementalStats{}, err
	}
	total.unapplied = nil
	if len(left) == 0 {
		return total, nil
	}
	more, err := incrementalSliced(ctx, reg, runID, walker, left, nil, opts, batch, budget, wall, true, len(work))
	total.add(more)
	total.Remaining = more.Remaining
	return total, err
}

// unappliedOf is the changes a pass stopped before: work's own entries, and a
// file the pass added to read again (an event-edge neighbour) as modified.
func unappliedOf(work []FileChange, paths []string) []FileChange {
	if len(paths) == 0 {
		return nil
	}
	byPath := make(map[string]FileChange, len(work))
	for _, ch := range work {
		byPath[ch.Path] = ch
	}
	out := make([]FileChange, 0, len(paths))
	for _, p := range paths {
		ch, ok := byPath[p]
		if !ok {
			ch = FileChange{Path: p, Kind: ChangeModified}
		}
		out = append(out, ch)
	}
	return out
}

// keptPending is the pending rows for files a pass left as they were because
// their symbols vanished unproven: status shows them until a pass applies them.
func keptPending(paths []string) []registry.PendingChange {
	var out []registry.PendingChange
	for _, p := range paths {
		out = append(out, registry.PendingChange{Path: p, Kind: string(ChangeModified)})
	}
	return out
}

// pendingOf is the pending-change rows for work: the files a sliced pass has
// not applied yet.
func pendingOf(work []FileChange) []registry.PendingChange {
	out := make([]registry.PendingChange, len(work))
	for i, ch := range work {
		out[i] = registry.PendingChange{Path: ch.Path, Kind: string(ch.Kind)}
	}
	return out
}

// add sums what another step did.
func (s *IncrementalStats) add(o IncrementalStats) {
	s.Examined += o.Examined
	s.VanishedKept = append(s.VanishedKept, o.VanishedKept...)
	s.ParseTooSlow = append(s.ParseTooSlow, o.ParseTooSlow...)
	s.Added += o.Added
	s.Modified += o.Modified
	s.Deleted += o.Deleted
	s.Unchanged += o.Unchanged
	s.Symbols += o.Symbols
	s.CompilerProofRestored += o.CompilerProofRestored
	s.CompilerProofProjects += o.CompilerProofProjects
	s.ReResolved += o.ReResolved
	s.IdentityFallbacks += o.IdentityFallbacks
	s.BodyOnlyDefinitions += o.BodyOnlyDefinitions
	s.CommentOnly += o.CommentOnly
	s.SummaryCutoffs += o.SummaryCutoffs
	s.DefinitionsBackfilled += o.DefinitionsBackfilled
	s.ScopedBinders += o.ScopedBinders
	s.ScopedClientCalls += o.ScopedClientCalls
	s.GoTypesFiles += o.GoTypesFiles
	s.GoTypesSessionHits += o.GoTypesSessionHits
	s.DurableFiles += o.DurableFiles
	// A path resolved again by two slices is one path, and the list stays
	// sorted, as ReResolvedPaths promises.
	if len(o.ReResolvedPaths) > 0 {
		seen := make(map[string]bool, len(s.ReResolvedPaths)+len(o.ReResolvedPaths))
		merged := make([]string, 0, len(s.ReResolvedPaths)+len(o.ReResolvedPaths))
		for _, p := range append(append([]string(nil), s.ReResolvedPaths...), o.ReResolvedPaths...) {
			if !seen[p] {
				seen[p] = true
				merged = append(merged, p)
			}
		}
		sort.Strings(merged)
		s.ReResolvedPaths = merged
	}
}

// parseAhead reads and parses the files of a change while an earlier one is
// being written, up to a few files ahead: writing a file is one transaction
// at a time, but extracting its facts is independent work, and doing both in
// turn kept a large change on one core.
type parseAhead struct {
	results []*aheadResult
	window  chan struct{}
	quit    chan struct{}
}

type aheadResult struct {
	facts FileFacts
	err   error
	ready chan struct{}
}

func startParseAhead(ctx context.Context, walker *fs.Walker, parsers parse.Registry, changes []FileChange, workers int) *parseAhead {
	if workers <= 0 {
		workers = min(4, max(1, runtime.NumCPU()))
	}
	a := &parseAhead{
		results: make([]*aheadResult, len(changes)),
		window:  make(chan struct{}, workers*3),
		quit:    make(chan struct{}),
	}
	var need []int
	for i, ch := range changes {
		if ch.Kind == ChangeAdded || ch.Kind == ChangeModified {
			a.results[i] = &aheadResult{ready: make(chan struct{})}
			need = append(need, i)
		}
	}
	if len(need) < 2 || workers == 1 {
		// Nothing to overlap: the loop parses each file itself.
		for _, i := range need {
			a.results[i] = nil
		}
		return a
	}
	running := make(chan struct{}, workers)
	go func() {
		for _, i := range need {
			select {
			case a.window <- struct{}{}:
			case <-a.quit:
				return
			case <-ctx.Done():
				return
			}
			select {
			case running <- struct{}{}:
			case <-a.quit:
				return
			case <-ctx.Done():
				return
			}
			go func(i int) {
				defer func() { <-running }()
				ch := changes[i]
				r := a.results[i]
				r.facts, r.err = reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason)
				close(r.ready)
			}(i)
		}
	}()
	return a
}

// facts is the file's facts: from the worker that parsed it ahead, or parsed
// here when it was not (a change too small to overlap, or one the workers
// were stopped before).
func (a *parseAhead) facts(ctx context.Context, i int, walker *fs.Walker, parsers parse.Registry, ch FileChange) (FileFacts, error) {
	r := a.results[i]
	if r == nil {
		return reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason)
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		return FileFacts{}, ctx.Err()
	}
	<-a.window
	return r.facts, r.err
}

// stop releases the workers still waiting for the consumer.
func (a *parseAhead) stop() { close(a.quit) }

// ErrBulkChange is returned by Refresh when the change is too large to apply
// in place. The caller rebuilds the index, which reads every file in parallel
// and is faster per file than an update by a wide margin.
type ErrBulkChange struct {
	Changed   int // files added, modified or deleted
	Files     int // files in the comparison
	Threshold int
}

func (e *ErrBulkChange) Error() string {
	return fmt.Sprintf("%d of %d files changed (an in-place update is used below %d); a rebuild is faster",
		e.Changed, e.Files, e.Threshold)
}

// bulkThreshold is the number of changed files from which a rebuild is the
// better choice, or 0 when the check is off. files is the size of the
// comparison, which lists every file of the tree.
func (o RefreshOptions) bulkThreshold(files int) int {
	if o.BulkMin <= 0 {
		return 0
	}
	n := o.BulkMin
	if o.BulkShare > 0 {
		n = max(n, files/o.BulkShare)
	}
	return n
}

// switchBulkShare is the bulk threshold of a branch switch whose files the
// parse cache holds: one in four of the run's files, against one in
// BulkShare for any other change. Measured (BenchmarkBranchSwitchBack, 620
// of 3000 files changed, both branches cached): the switch in place took
// 4.5 s and a cached rebuild with its resolve 10.6 s, so a quarter of the run
// is still inside what the bench shows faster in place.
const switchBulkShare = 4

// switchThreshold is the bulk threshold of a cached switch; zero when the
// bulk check is off.
func (o RefreshOptions) switchThreshold(files int) int {
	n := o.bulkThreshold(files)
	if n == 0 {
		return 0
	}
	return max(n, files/switchBulkShare)
}

// addedBulkShare is how many added files weigh as one changed file against
// the bulk threshold. A new file has no rows to withdraw and nothing bound to
// it yet, so it is applied in place far faster than a modified one. Measured
// on prometheus (1,797 files) with a 500-file subtree added: 18.4 s in place
// against 46 s for the rebuild and the resolve that follows it.
const addedBulkShare = 4

// bulkWork is the size of a change as the bulk threshold counts it: a
// modified or deleted file is one, addedBulkShare added files are one.
func bulkWork(changes []FileChange) int {
	added, other := 0, 0
	for _, ch := range changes {
		switch ch.Kind {
		case ChangeSame:
		case ChangeAdded:
			added++
		default:
			other++
		}
	}
	return other + (added+addedBulkShare-1)/addedBulkShare
}

func countWork(changes []FileChange) int {
	n := 0
	for _, ch := range changes {
		if ch.Kind != ChangeSame {
			n++
		}
	}
	return n
}

// drainResolveBacklog re-resolves the files earlier steps left, a step at a
// time, until none are left or the budget (counted from began) has passed. It
// returns how many are left. At least one step runs when there is a queue.
func drainResolveBacklog(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts IncrementalOptions,
	budget time.Duration,
	began time.Time,
) (int, error) {
	backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
	first := true
	for {
		paths, owed, err := backlog.load(ctx)
		if err != nil {
			return 0, fmt.Errorf("read the resolve queue: %w", err)
		}
		if len(paths) == 0 && !owed.Any() {
			return 0, nil
		}
		if !first && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {
			return len(paths), nil
		}
		first = false
		if len(paths) > 0 {
			plan, err := planReresolve(ctx, reg, runID, nil)
			if err != nil {
				return len(paths), fmt.Errorf("plan re-resolution: %w", err)
			}
			lim := resolveLimit{cap: opts.ResolveCap, take: true, backlog: backlog, owed: owed, root: opts.Root}
			resolved, err := reresolveIncremental(ctx, reg, runID, plan, 0, lim)
			if err != nil {
				return len(paths), fmt.Errorf("incremental resolve: %w", err)
			}
			left, owedNow, err := backlog.load(ctx)
			if err != nil {
				return len(paths), err
			}
			if len(left) > 0 {
				if len(resolved) == 0 {
					// Nothing moved: the files named are gone. Do not spin.
					return len(left), nil
				}
				// The type check waits for the last step; keep it owed.
				if err := backlog.save(ctx, left, owedNow.Or(owedFor(resolved))); err != nil {
					return len(left), err
				}
				continue
			}
			owed = owedNow.Or(owedFor(resolved))
		}
		if err := settleOwed(ctx, reg, runID, opts.Root, opts.GoTypes, opts.GoVariants, owed); err != nil {
			return 0, err
		}
		return 0, backlog.save(ctx, nil, registry.ResolveOwed{})
	}
}

// settleOwed runs the run-wide passes a queue deferred, once, when it is
// empty.
func settleOwed(ctx context.Context, reg *registry.Registry, runID int64, root string, session *gotypes.Session, gv GoVariants, owed registry.ResolveOwed) error {
	_, _, err := settleOwedChecked(ctx, reg, runID, root, session, gv, owed, nil, ResolveOptions{})
	return err
}

// afterGoTypesForTest, when set, runs each time a pass has type-checked Go.
var afterGoTypesForTest func()

// settleOwedChecked is settleOwed that also says whether the Go type check ran
// to completion: the compiler's edges kept across an edit stand only if it did
// (see registry.WithKeptGoCompilerEdges). sessionHits is the check's
// gotypes.Stats.SessionHits.
//
// goFiles, when non-nil, limits the type check to those files (see
// ScopedGoFiles); a settle of a persisted queue passes nil, because the files
// an earlier pass changed are not kept.
func settleOwedChecked(ctx context.Context, reg *registry.Registry, runID int64, root string, session *gotypes.Session, gv GoVariants, owed registry.ResolveOwed, goFiles []string, wide ResolveOptions) (typed bool, sessionHits int, err error) {
	if owed.Binders || owed.GoMounts || owed.RouteMounts != 0 {
		endBinders := phasetrace.Begin("update", "run-wide binders")
		err := RunWideBinders(ctx, reg, runID, withMounts(wide, owed))
		endBinders()
		if err != nil {
			return false, 0, fmt.Errorf("run-wide binders: %w", err)
		}
	}
	if owed.GoTypes {
		if root != "" {
			out := CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: root, Files: goFiles, Session: session, GOOS: gv.GOOS, Tags: gv.Tags})
			typed = out.Ran && out.Err == nil
			sessionHits = out.Check.SessionHits
			if afterGoTypesForTest != nil {
				afterGoTypesForTest()
			}
		}
		endMounts := phasetrace.Begin("update", "Go router mounts")
		_, _ = MountGoRouters(ctx, reg, runID)
		endMounts()
	}
	return typed, sessionHits, nil
}

// recoverQueuedChanges re-resolves the callers of files an earlier pass
// replaced and never re-resolved (a changed row is still queued). It returns
// how many files it re-resolved. With nothing queued it does nothing.
func recoverQueuedChanges(ctx context.Context, reg *registry.Registry, runID int64, opts IncrementalOptions) (int, error) {
	changes, err := reg.QueuedChanges(ctx, runID)
	if err != nil {
		return 0, fmt.Errorf("read queued changes: %w", err)
	}
	if len(changes) == 0 {
		return 0, nil
	}
	backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
	_, owed, err := backlog.load(ctx)
	if err != nil {
		return 0, fmt.Errorf("read the resolve queue: %w", err)
	}
	plan, err := planReresolve(ctx, reg, runID, nil)
	if err != nil {
		return 0, fmt.Errorf("plan re-resolution: %w", err)
	}
	lim := resolveLimit{cap: opts.ResolveCap, take: opts.ResolveCap > 0, backlog: backlog, owed: owed, root: opts.Root}
	resolved, err := reresolveIncremental(ctx, reg, runID, plan, registry.RouteLangsAll, lim)
	if err != nil {
		return 0, fmt.Errorf("incremental resolve: %w", err)
	}
	left, owedNow, err := backlog.load(ctx)
	if err != nil {
		return len(resolved), err
	}
	owedNow = owedNow.Or(owedFor(resolved))
	for _, c := range changes {
		if strings.HasSuffix(c.Path, ".go") {
			owedNow.GoTypes = true
		}
	}
	if lim.take && len(left) > 0 {
		return len(resolved), backlog.save(ctx, left, owedNow)
	}
	if err := settleOwed(ctx, reg, runID, opts.Root, opts.GoTypes, opts.GoVariants, owedNow); err != nil {
		return len(resolved), err
	}
	// Settled for the files resolved so far; the type check stays owed if a
	// queue this pass did not take holds more.
	return len(resolved), backlog.save(ctx, left, registry.ResolveOwed{GoTypes: len(left) > 0 && owedNow.GoTypes})
}

// withMounts is wide with the router-mount passes owed this settle left in.
func withMounts(wide ResolveOptions, owed registry.ResolveOwed) ResolveOptions {
	wide.SkipGoMounts = !owed.GoMounts
	wide.SkipRouteMounts = owed.RouteMounts == 0
	wide.RouteLangs = owed.RouteMounts
	return wide
}
